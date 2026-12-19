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

// TestContractFairECNThresholdForwardRunAndStats fixes the config -> queue
// factory -> forward.Engine.Run egress-owner boundary for the fair queue
// shared and per-flow threshold ECN marking. With rate 800 bit/s, burst 35b,
// two flows, quantum 31, ecn_threshold 5 and flow_ecn_threshold 2, an
// immediate first ECT(0) packet drains below both thresholds untouched. Five
// queue packets then fill the limit with flow A holding three packets and
// flow B two; DRR drains A1, B1, A2, B2, A3 at exact virtual-clock deadlines
// (270 ms then 310 ms each). A1 is marked by both thresholds, B1 and A2 are
// marked by the per-flow threshold alone after the shared count falls below
// 5, while B2 (ECT(0)) and A3 (Not-ECT) drain below both thresholds and stay
// unchanged. Queue, collector and engine snapshots report exactly three ECN
// marks, and Close releases every pooled buffer after cancellation.
func TestContractFairECNThresholdForwardRunAndStats(t *testing.T) {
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
    limit: 5
    raw:
      rate: "800"
      burst: "35b"
      flows: "2"
      quantum: "31"
      ecn_threshold: "5"
      flow_ecn_threshold: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.FairKind ||
		cfg.Queues[0].Limit != 5 || cfg.Queues[0].Raw["rate"] != "800" ||
		cfg.Queues[0].Raw["burst"] != "35b" || cfg.Queues[0].Raw["flows"] != "2" ||
		cfg.Queues[0].Raw["quantum"] != "31" ||
		cfg.Queues[0].Raw["ecn_threshold"] != "5" ||
		cfg.Queues[0].Raw["flow_ecn_threshold"] != "2" {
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
	fair, ok := discipline.(*shaper.Fair)
	if !ok {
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
	// bucket sends the first packet immediately and leaves 4 bytes; every
	// later packet needs 31 bytes. The first later packet needs 27 refilled
	// bytes = 216 bits at 800 bits/s = 270 ms; subsequent packets wait 310 ms.
	ingest := func(srcPort uint16, payload string, dscp, ecn uint8) forward.Verdict {
		t.Helper()
		b := p55PooledUDP(t, pool,
			netip.AddrPortFrom(netip.MustParseAddr("10.0.0.2"), srcPort),
			netip.AddrPortFrom(netip.MustParseAddr("10.0.1.2"), 5353), []byte(payload))
		b.B[1] = dscp<<2 | ecn
		ip.UpdateChecksum(b.B[:b.Len], ip.Info{Version: ip.V4, IHL: 20})
		return eng.Ingest(0, b, clk.Now())
	}

	// The empty queue gives this immediate flow C packet count 1 < 5 and
	// flow count 1 < 2, so its ECT(0) codepoint is preserved.
	if v := ingest(40000, "i01", 46, 2); v != forward.VerdictForward {
		t.Fatalf("immediate Ingest verdict = %v, want VerdictForward", v)
	}
	q.waitResult(t, queue.ResultQueued)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after immediate Ingest = %d, want 1", got)
	}

	// Flow A (port 40001) queues three packets and flow B (port 40002) queues
	// two. Interleaved arrival fixes the DRR ring A then B; quantum 31 sends
	// one 31-byte packet per flow per visit, so dequeue order is A1, B1, A2,
	// B2, A3. Counts at dequeue are (total, selected flow): (5,3), (4,2),
	// (3,2), (2,1), (1,1).
	requireIngest := func(srcPort uint16, payload string, dscp, ecn uint8) {
		t.Helper()
		if v := ingest(srcPort, payload, dscp, ecn); v != forward.VerdictForward {
			t.Fatalf("Ingest payload=%q verdict = %v, want VerdictForward", payload, v)
		}
		q.waitResult(t, queue.ResultQueued)
	}
	requireIngest(40001, "a01", 10, 2) // flow A ECT(0)
	requireIngest(40002, "b01", 46, 1) // flow B ECT(1)
	requireIngest(40001, "a02", 34, 1) // flow A ECT(1)
	requireIngest(40002, "b02", 46, 2) // flow B ECT(0)
	requireIngest(40001, "a03", 0, 0)  // flow A Not-ECT
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}

	pre := eng.Snapshot().Queues[1]
	if pre.Packets != 6 || pre.Bytes != 186 || pre.Drops != 0 ||
		pre.ECNMarks != 0 || pre.BacklogPackets != 5 || pre.BacklogBytes != 155 ||
		len(pre.Reason) != 0 {
		t.Fatalf("fair snapshot before Run = %+v", pre)
	}
	if preCollector := collector.Snapshot().Queues[1]; preCollector.ECNMarks != 0 ||
		preCollector.BacklogPackets != 5 || preCollector.Packets != 6 {
		t.Fatalf("collector fair snapshot before Run = %+v", preCollector)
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
	advanceDeadline(270*time.Millisecond, 1, "A1 write at 270ms", true)
	advanceDeadline(310*time.Millisecond, 2, "B1 write 310ms after A1", true)
	advanceDeadline(310*time.Millisecond, 3, "A2 write 310ms after B1", true)
	advanceDeadline(310*time.Millisecond, 4, "B2 write 310ms after A2", true)
	advanceDeadline(310*time.Millisecond, 5, "A3 write 310ms after B2", false)

	wantWrites := []struct {
		srcPort uint16
		payload string
		dscp    uint8
		ecn     uint8
	}{
		{40000, "i01", 46, 2}, // immediate, below both thresholds: preserved
		{40001, "a01", 10, 3}, // (5,3): shared and flow thresholds -> CE
		{40002, "b01", 46, 3}, // (4,2): flow threshold alone -> CE
		{40001, "a02", 34, 3}, // (3,2): flow threshold alone -> CE
		{40002, "b02", 46, 2}, // (2,1): below both thresholds, ECT(0) preserved
		{40001, "a03", 0, 0},  // (1,1): below both thresholds, Not-ECT preserved
	}
	writes := dev1.written()
	if len(writes) != len(wantWrites) {
		t.Fatalf("writes = %d, want %d", len(writes), len(wantWrites))
	}
	for i, want := range wantWrites {
		info, err := ip.Parse(writes[i])
		if err != nil {
			t.Fatalf("parse write[%d]: %v", i, err)
		}
		if info.Version != ip.V4 || info.Proto != protoUDP || info.TTL != 63 ||
			info.Src.String() != "10.0.0.2" || info.Dst.String() != "10.0.1.2" ||
			info.DSCP != want.dscp || info.ECN != want.ecn {
			t.Fatalf("write[%d] header = %+v, want dscp=%d ecn=%d", i, info, want.dscp, want.ecn)
		}
		if !ip.ValidateChecksum(writes[i], info) {
			t.Fatalf("write[%d] IPv4 checksum invalid", i)
		}
		l4 := writes[i][info.L4Off : info.L4Off+info.L4Len]
		if binary.BigEndian.Uint16(l4[0:2]) != want.srcPort ||
			binary.BigEndian.Uint16(l4[2:4]) != 5353 ||
			ip.L4Checksum(info.Src, info.Dst, protoUDP, l4) != 0 ||
			string(l4[8:]) != want.payload {
			t.Fatalf("write[%d] udp = src %d dst %d payload %q, want %+v", i,
				binary.BigEndian.Uint16(l4[0:2]), binary.BigEndian.Uint16(l4[2:4]), l4[8:], want)
		}
	}

	post := fair.Stats()
	if post.Packets != 6 || post.Bytes != 186 || post.Drops != 0 ||
		post.ECNMarks != 3 || post.BacklogPackets != 0 || post.BacklogBytes != 0 {
		t.Fatalf("fair stats after Run = %+v, want 6 packets/186B/3 ECN marks/0 backlog", post)
	}
	collectorFair := collector.Snapshot().Queues[1]
	if collectorFair.ECNMarks != 3 || collectorFair.Packets != 6 ||
		collectorFair.BacklogPackets != 0 {
		t.Fatalf("collector fair snapshot after Run = %+v, want 3 ECN marks", collectorFair)
	}
	engFair := eng.Snapshot().Queues[1]
	if engFair.ECNMarks != 3 || engFair.Packets != 6 || engFair.Drops != 0 {
		t.Fatalf("engine fair snapshot after Run = %+v, want 3 ECN marks", engFair)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop after cancellation")
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	final := eng.Snapshot().Queues[1]
	if final.Packets != 6 || final.Bytes != 186 || final.Drops != 0 ||
		final.ECNMarks != 3 || final.BacklogPackets != 0 || final.BacklogBytes != 0 {
		t.Fatalf("final fair snapshot after Close = %+v", final)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
