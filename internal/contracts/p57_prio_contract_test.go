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

// TestContractPrioForwardRunStrictPriorityDeadlineDropsAndClose fixes the
// config -> queue factory -> forward.Engine.Run egress-owner boundary for the
// multi-band strict-priority shaping queue. Ingest annotates DSCP/ECN from the
// IPv4 TOS byte, band 0 (DSCP 46) drains in FIFO order before band 1 despite
// band 1 being enqueued earlier, the shared 800 bit/s / 35 byte token bucket
// wakes the egress owner at exact virtual-clock deadlines, exceeds_burst and
// queue_full drops are aggregated into the stats snapshot, and Close releases
// every pooled buffer including a blocked packet.
func TestContractPrioForwardRunStrictPriorityDeadlineDropsAndClose(t *testing.T) {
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
    kind: prio
    limit: 4
    raw:
      rate: "800"
      burst: "35b"
      bands: "2"
      dscp: "46=0"
      default_band: "1"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.PrioKind ||
		cfg.Queues[0].Limit != 4 || cfg.Queues[0].Raw["rate"] != "800" ||
		cfg.Queues[0].Raw["burst"] != "35b" || cfg.Queues[0].Raw["bands"] != "2" ||
		cfg.Queues[0].Raw["dscp"] != "46=0" || cfg.Queues[0].Raw["default_band"] != "1" {
		t.Fatalf("parsed prio queue config = %+v", cfg.Queues)
	}
	clk := clock.NewVirtualClock(1_000)
	pool := pkt.NewPool(65535)
	collector := stats.NewCollector()

	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}
	if err := shaper.RegisterPrio(reg); err != nil {
		t.Fatalf("shaper.RegisterPrio: %v", err)
	}
	qc := cfg.Queues[0]
	discipline, err := reg.New(queue.Config{Kind: qc.Kind, Limit: qc.Limit, Raw: qc.Raw, Pool: pool})
	if err != nil {
		t.Fatalf("registry New(prio): %v", err)
	}
	if _, ok := discipline.(*shaper.Prio); !ok {
		t.Fatalf("registry New(prio) = %T, want *shaper.Prio", discipline)
	}
	if _, ok := discipline.(queue.BatchDequeuer); !ok {
		t.Fatalf("registry New(prio) = %T does not implement BatchDequeuer", discipline)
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
	// bucket sends the first packet immediately and leaves 4 bytes; every
	// later packet needs 31 bytes. The first later packet needs 27 refilled
	// bytes = 216 bits at 800 bits/s = 270 ms; subsequent packets wait 310 ms.
	ingest := func(srcPort, dstPort uint16, payload string, dscp, ecn uint8) forward.Verdict {
		t.Helper()
		b := p55PooledUDP(t, pool,
			netip.AddrPortFrom(netip.MustParseAddr("10.0.0.2"), srcPort),
			netip.AddrPortFrom(netip.MustParseAddr("10.0.1.2"), dstPort), []byte(payload))
		b.B[1] = dscp<<2 | ecn
		ip.UpdateChecksum(b.B[:b.Len], ip.Info{Version: ip.V4, IHL: 20})
		return eng.Ingest(0, b, clk.Now())
	}
	requireIngest := func(srcPort, dstPort uint16, payload string, dscp, ecn uint8, want forward.Verdict) {
		t.Helper()
		if v := ingest(srcPort, dstPort, payload, dscp, ecn); v != want {
			t.Fatalf("Ingest payload=%q dscp=%d ecn=%d verdict = %v, want %v",
				payload, dscp, ecn, v, want)
		}
	}

	requireIngest(40000, 5353, "h01", 46, 1, forward.VerdictForward) // band 0, synchronous immediate write
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after first Ingest = %d, want 1", got)
	}
	// A 36-byte packet exceeds the 35-byte bucket and is dropped even though
	// the queue is currently empty, consuming and returning its pooled buffer.
	requireIngest(40099, 5353, "12345678", 46, 1, forward.VerdictDrop)
	q.waitResult(t, queue.ResultDropped)

	// Enqueue band 1 first, then two band 0 packets interleaved with band 1.
	// Strict priority must emit both band 0 packets (h02, h03) before l01/l02,
	// whereas a FIFO would emit l01, h02, l02, h03.
	requireIngest(40001, 5353, "l01", 0, 2, forward.VerdictForward)
	requireIngest(40002, 5353, "h02", 46, 3, forward.VerdictForward)
	requireIngest(40003, 5353, "l02", 0, 1, forward.VerdictForward)
	requireIngest(40004, 5353, "h03", 46, 2, forward.VerdictForward)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	q.waitResult(t, queue.ResultQueued)

	// The queue limit is 4 and four packets are queued, so the next packet is
	// dropped with queue_full and its buffer returned to the shared pool.
	requireIngest(40005, 5353, "l05", 0, 0, forward.VerdictDrop)
	q.waitResult(t, queue.ResultDropped)

	pre := eng.Snapshot().Queues[1]
	if pre.Packets != 5 || pre.Bytes != 155 || pre.Drops != 2 ||
		pre.BacklogPackets != 4 || pre.BacklogBytes != 124 ||
		pre.Reason["exceeds_burst"] != 1 || pre.Reason["queue_full"] != 1 {
		t.Fatalf("prio snapshot before Run = %+v", pre)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx) }()

	select {
	case <-q.armed:
	case <-time.After(2 * time.Second):
		t.Fatal("egress loop did not arm a prio deadline")
	}
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after timer armed = %d, want 1", got)
	}

	// Advance to 1 ns before each exact deadline, assert no write, then cross
	// the deadline by 1 ns and wait for the selected highest-priority packet.
	advanceDeadline := func(deadlineOffset time.Duration, wantWrites int, what string, wantArmed bool) {
		t.Helper()
		clk.Advance(deadlineOffset - time.Nanosecond)
		time.Sleep(5 * time.Millisecond)
		if got := len(dev1.written()); got != wantWrites {
			t.Fatalf("writes 1ns before %s = %d, want %d", what, got, wantWrites)
		}
		clk.Advance(time.Nanosecond)
		p55WaitFor(t, what, func() bool { return len(dev1.written()) == wantWrites+1 })
		if wantArmed {
			select {
			case <-q.armed:
			case <-time.After(2 * time.Second):
				t.Fatalf("egress loop did not arm the next deadline after %s", what)
			}
		}
	}
	advanceDeadline(270*time.Millisecond, 1, "H02 write at 270ms", true)
	advanceDeadline(310*time.Millisecond, 2, "H03 write 310ms after H02", true)
	advanceDeadline(310*time.Millisecond, 3, "L01 write 310ms after H03", true)
	// The final packet drains the queue, so no further timer is armed.
	advanceDeadline(310*time.Millisecond, 4, "L02 write 310ms after L01", false)

	writes := dev1.written()
	wantWrites := []struct {
		srcPort uint16
		src     string
		dstPort uint16
		payload string
		dscp    uint8
		ecn     uint8
	}{
		{40000, "10.0.0.2", 5353, "h01", 46, 1},
		{40002, "10.0.0.2", 5353, "h02", 46, 3},
		{40004, "10.0.0.2", 5353, "h03", 46, 2},
		{40001, "10.0.0.2", 5353, "l01", 0, 2},
		{40003, "10.0.0.2", 5353, "l02", 0, 1},
	}
	if len(writes) != len(wantWrites) {
		t.Fatalf("writes = %d, want %d", len(writes), len(wantWrites))
	}
	for i, want := range wantWrites {
		info, err := ip.Parse(writes[i])
		if err != nil {
			t.Fatalf("parse write[%d]: %v", i, err)
		}
		if info.Version != ip.V4 || info.Proto != protoUDP || info.TTL != 63 ||
			info.Src.String() != want.src || info.Dst.String() != "10.0.1.2" ||
			info.DSCP != want.dscp || info.ECN != want.ecn {
			t.Fatalf("write[%d] header = %+v, want dscp=%d ecn=%d", i, info, want.dscp, want.ecn)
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

	// Queue one more blocked packet at the exhausted bucket, stop Run, then
	// Close must drain it and return every pooled buffer while preserving
	// accepted/drop statistics.
	requireIngest(40006, 5353, "d01", 0, 0, forward.VerdictForward)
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
	if final.Packets != 6 || final.Bytes != 186 || final.Drops != 2 ||
		final.BacklogPackets != 0 || final.BacklogBytes != 0 ||
		final.Reason["exceeds_burst"] != 1 || final.Reason["queue_full"] != 1 {
		t.Fatalf("final prio snapshot after Close = %+v", final)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
