package contracts_test

import (
	"context"
	"encoding/binary"
	"net/netip"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/forward"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/queue/shaper"
	"github.com/medivhc/fwdstack/internal/stats"
)

// TestContractFairForwardRunDRRDeadlineDropsAndClose fixes the config ->
// queue factory -> forward.Engine.Run egress-owner boundary for the flow-fair
// DRR shaping queue. Two UDP five-tuples are annotated with distinct FlowHash
// values by Ingest and alternate through the shared 800 bit/s / 35 byte token
// bucket at exact virtual-clock deadlines (B, A, B, A after the immediate
// first packet), while flow_full, flow_table_full and exceeds_burst drops are
// aggregated into the stats snapshot and Close releases every pooled buffer.
func TestContractFairForwardRunDRRDeadlineDropsAndClose(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: [10.0.0.1/24]
    forward: true
  - name: tun1
    mtu: 1500
    addrs: [10.0.1.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
  - dst: 10.0.1.0/24
    iface: tun1
queues:
  - iface: 1
    kind: fair
    limit: 6
    raw:
      rate: "800"
      burst: "35b"
      flows: "2"
      quantum: "31"
      flow_limit: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.FairKind ||
		cfg.Queues[0].Raw["rate"] != "800" || cfg.Queues[0].Raw["burst"] != "35b" ||
		cfg.Queues[0].Raw["flows"] != "2" || cfg.Queues[0].Raw["quantum"] != "31" ||
		cfg.Queues[0].Raw["flow_limit"] != "2" {
		t.Fatalf("parsed fair queue config = %+v", cfg.Queues)
	}
	clk := clock.NewVirtualClock(1_000)
	pool := pkt.NewPool(65535)
	collector := stats.NewCollector()

	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}
	if err := shaper.RegisterFair(reg); err != nil {
		t.Fatalf("shaper.RegisterFair: %v", err)
	}
	qc := cfg.Queues[0]
	discipline, err := reg.New(queue.Config{Kind: qc.Kind, Limit: qc.Limit, Raw: qc.Raw, Pool: pool})
	if err != nil {
		t.Fatalf("registry New(fair): %v", err)
	}
	if _, ok := discipline.(*shaper.Fair); !ok {
		t.Fatalf("registry New(fair) = %T, want *shaper.Fair", discipline)
	}
	if _, ok := discipline.(queue.BatchDequeuer); !ok {
		t.Fatalf("registry New(fair) = %T does not implement BatchDequeuer", discipline)
	}
	q := &p55DeadlineQueue{
		Discipline: discipline,
		armed:      make(chan struct{}, 8),
		results:    make(chan queue.Result, 16),
	}

	eng, err := forward.New(cfg, forward.Dependencies{
		Clock:  clk,
		Pool:   pool,
		Routes: routes,
		Queues: reg,
		Stats:  collector,
	})
	if err != nil {
		t.Fatalf("forward.New: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close(context.Background()) })

	dev0 := &contractDevice{name: "tun0"}
	dev1 := &contractDevice{name: "tun1"}
	if err := eng.AddInterface(forward.Interface{
		ID: 0, Name: "tun0", Device: dev0, MTU: 1500,
		Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")},
		Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun0: %v", err)
	}
	if err := eng.AddInterface(forward.Interface{
		ID: 1, Name: "tun1", Device: dev1, MTU: 1500,
		Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")},
		Queue:   q,
		Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun1: %v", err)
	}

	// 31-byte IPv4/UDP packets: 20 IPv4 + 8 UDP + 3 payload. The 35-byte
	// bucket sends A1 immediately and leaves 4 bytes; every later packet needs
	// 31 bytes. The first later packet needs 27 refilled bytes = 216 bits at
	// 800 bits/s = 270 ms; subsequent packets wait 310 ms each.
	ingest := func(srcPort, dstPort uint16, payload string) forward.Verdict {
		t.Helper()
		return eng.Ingest(0, p55PooledUDP(t, pool,
			netip.AddrPortFrom(netip.MustParseAddr("10.0.0.2"), srcPort),
			netip.AddrPortFrom(netip.MustParseAddr("10.0.1.2"), dstPort), []byte(payload)), clk.Now())
	}
	requireIngest := func(srcPort, dstPort uint16, payload string, want forward.Verdict) {
		t.Helper()
		if v := ingest(srcPort, dstPort, payload); v != want {
			t.Fatalf("Ingest payload=%q verdict = %v, want %v", payload, v, want)
		}
	}
	requireIngest(40000, 5353, "a01", forward.VerdictForward) // flow A, synchronous immediate write
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after first Ingest = %d, want 1", got)
	}
	// Flow B and A alternate in the queue; each flow has at most two packets.
	requireIngest(40001, 5353, "b01", forward.VerdictForward)
	requireIngest(40000, 5353, "a02", forward.VerdictForward)
	requireIngest(40001, 5353, "b02", forward.VerdictForward)
	requireIngest(40000, 5353, "a03", forward.VerdictForward)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	q.waitResult(t, queue.ResultQueued)

	// Per-flow cap, active-flow table cap and bucket cap all drop at enqueue
	// and return the consumed buffers to the shared pool.
	requireIngest(40000, 5353, "a04", forward.VerdictDrop)
	q.waitResult(t, queue.ResultDropped)
	requireIngest(40002, 5353, "c01", forward.VerdictDrop)
	q.waitResult(t, queue.ResultDropped)
	requireIngest(40003, 5354, "12345678", forward.VerdictDrop) // 36 B packet > 35 B bucket
	q.waitResult(t, queue.ResultDropped)

	pre := eng.Snapshot().Queues[1]
	if pre.Packets != 5 || pre.Bytes != 155 || pre.Drops != 3 ||
		pre.BacklogPackets != 4 || pre.BacklogBytes != 124 ||
		pre.Reason["flow_full"] != 1 || pre.Reason["flow_table_full"] != 1 ||
		pre.Reason["exceeds_burst"] != 1 {
		t.Fatalf("fair snapshot before Run = %+v", pre)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx) }()

	select {
	case <-q.armed:
	case <-time.After(2 * time.Second):
		t.Fatal("egress loop did not arm a fair deadline")
	}
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after timer armed = %d, want 1", got)
	}

	// Advance to 1 ns before each exact deadline, assert no write, then cross
	// the deadline by 1 ns and wait for the next DRR-selected flow's packet.
	advanceDeadline := func(deadlineOffset time.Duration, wantWrites int, what string) {
		t.Helper()
		clk.Advance(deadlineOffset - time.Nanosecond)
		time.Sleep(5 * time.Millisecond)
		if got := len(dev1.written()); got != wantWrites {
			t.Fatalf("writes 1ns before %s = %d, want %d", what, got, wantWrites)
		}
		clk.Advance(time.Nanosecond)
		p55WaitFor(t, what, func() bool { return len(dev1.written()) == wantWrites+1 })
		select {
		case <-q.armed:
		case <-time.After(2 * time.Second):
			t.Fatalf("egress loop did not arm the next deadline after %s", what)
		}
	}
	advanceDeadline(270*time.Millisecond, 1, "B1 write at 270ms")
	advanceDeadline(310*time.Millisecond, 2, "A2 write 310ms after B1")
	advanceDeadline(310*time.Millisecond, 3, "B2 write 310ms after A2")
	// The final packet drains the queue, so no further timer is armed.
	clk.Advance(309_999_999 * time.Nanosecond)
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 4 {
		t.Fatalf("writes 1ns before A3 = %d, want 4", got)
	}
	clk.Advance(time.Nanosecond)
	p55WaitFor(t, "A3 write 310ms after B2", func() bool { return len(dev1.written()) == 5 })

	writes := dev1.written()
	wantWrites := []struct {
		srcPort uint16
		dstPort uint16
		payload string
	}{
		{40000, 5353, "a01"},
		{40001, 5353, "b01"},
		{40000, 5353, "a02"},
		{40001, 5353, "b02"},
		{40000, 5353, "a03"},
	}
	for i, want := range wantWrites {
		info, err := ip.Parse(writes[i])
		if err != nil {
			t.Fatalf("parse write[%d]: %v", i, err)
		}
		if info.Version != ip.V4 || info.Proto != protoUDP || info.TTL != 63 ||
			info.Src.String() != "10.0.0.2" || info.Dst.String() != "10.0.1.2" {
			t.Fatalf("write[%d] header = %+v", i, info)
		}
		l4 := writes[i][info.L4Off : info.L4Off+info.L4Len]
		if binary.BigEndian.Uint16(l4[0:2]) != want.srcPort ||
			binary.BigEndian.Uint16(l4[2:4]) != want.dstPort ||
			ip.L4Checksum(info.Src, info.Dst, protoUDP, l4) != 0 ||
			string(l4[8:]) != want.payload {
			t.Fatalf("write[%d] udp = src %d dst %d payload %q, want %+v", i,
				binary.BigEndian.Uint16(l4[0:2]), binary.BigEndian.Uint16(l4[2:4]), l4[8:], want)
		}
		if !ip.ValidateChecksum(writes[i], info) {
			t.Fatalf("write[%d] IPv4 checksum invalid", i)
		}
	}

	// Queue one more blocked packet, stop Run, then Close must drain it and
	// return every pooled buffer while preserving accepted/drop statistics.
	requireIngest(40004, 5353, "d01", forward.VerdictForward)
	q.waitResult(t, queue.ResultQueued)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop after cancellation")
	}
	if got := len(dev1.written()); got != 5 {
		t.Fatalf("writes after cancellation = %d, want 5", got)
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	final := eng.Snapshot().Queues[1]
	if final.Packets != 6 || final.Bytes != 186 || final.Drops != 3 ||
		final.BacklogPackets != 0 || final.BacklogBytes != 0 ||
		final.Reason["flow_full"] != 1 || final.Reason["flow_table_full"] != 1 ||
		final.Reason["exceeds_burst"] != 1 {
		t.Fatalf("final fair snapshot after Close = %+v", final)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
