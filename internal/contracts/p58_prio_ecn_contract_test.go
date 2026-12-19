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

// TestContractPrioECNThresholdForwardRunAndStats fixes the config -> queue
// factory -> forward.Engine.Run egress-owner boundary for prio threshold ECN
// marking. With a shared queued-packet threshold of 2, an immediate first
// packet leaves its ECT(0) intact, then four queued packets drain in strict
// priority order: the two high-priority heads are dequeued while the shared
// count is >= 2 and ECT(0)/ECT(1) are rewritten to CE with a valid IPv4
// checksum, a Not-ECT packet is left alone even above the threshold, and the
// final packet is dequeued below the threshold with its ECT(1) intact. The
// aggregate and queue snapshots report exactly two ECN marks, and Close
// releases every pooled buffer after cancellation.
func TestContractPrioECNThresholdForwardRunAndStats(t *testing.T) {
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
      ecn_threshold: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.PrioKind ||
		cfg.Queues[0].Limit != 4 || cfg.Queues[0].Raw["rate"] != "800" ||
		cfg.Queues[0].Raw["burst"] != "35b" || cfg.Queues[0].Raw["bands"] != "2" ||
		cfg.Queues[0].Raw["dscp"] != "46=0" || cfg.Queues[0].Raw["default_band"] != "1" ||
		cfg.Queues[0].Raw["ecn_threshold"] != "2" {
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
	prio, ok := discipline.(*shaper.Prio)
	if !ok {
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

	ingest := func(srcPort, dstPort uint16, payload string, dscp, ecn uint8) forward.Verdict {
		t.Helper()
		b := p55PooledUDP(t, pool,
			netip.AddrPortFrom(netip.MustParseAddr("10.0.0.2"), srcPort),
			netip.AddrPortFrom(netip.MustParseAddr("10.0.1.2"), dstPort), []byte(payload))
		b.B[1] = dscp<<2 | ecn
		ip.UpdateChecksum(b.B[:b.Len], ip.Info{Version: ip.V4, IHL: 20})
		return eng.Ingest(0, b, clk.Now())
	}

	// The queue is empty for the immediate first packet, so even though it
	// carries ECT(0) it is below the threshold of 2 and leaves untouched.
	if v := ingest(40000, 5353, "i01", 46, 2); v != forward.VerdictForward {
		t.Fatalf("immediate Ingest verdict = %v, want VerdictForward", v)
	}
	q.waitResult(t, queue.ResultQueued)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after first Ingest = %d, want 1", got)
	}

	// Four queued packets fill the limit. Input order is low, high, low, high;
	// strict priority drains band 0 in FIFO order (h01, h02) before band 1
	// (l01, l02). Only the first three dequeues observe count >= 2.
	requireIngest := func(srcPort uint16, payload string, dscp, ecn uint8) {
		t.Helper()
		if v := ingest(srcPort, 5353, payload, dscp, ecn); v != forward.VerdictForward {
			t.Fatalf("Ingest payload=%q dscp=%d ecn=%d verdict = %v, want VerdictForward",
				payload, dscp, ecn, v)
		}
		q.waitResult(t, queue.ResultQueued)
	}
	requireIngest(40001, "l01", 0, 0)  // Not-ECT low band, above threshold
	requireIngest(40002, "h01", 46, 2) // ECT(0) high band
	requireIngest(40003, "l02", 0, 1)  // ECT(1) low band, below threshold
	requireIngest(40004, "h02", 46, 1) // ECT(1) high band
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}

	pre := eng.Snapshot().Queues[1]
	if pre.Packets != 5 || pre.Bytes != 155 || pre.Drops != 0 ||
		pre.ECNMarks != 0 || pre.BacklogPackets != 4 || pre.BacklogBytes != 124 ||
		len(pre.Reason) != 0 {
		t.Fatalf("prio snapshot before Run = %+v", pre)
	}
	if preCollector := collector.Snapshot().Queues[1]; preCollector.ECNMarks != 0 ||
		preCollector.BacklogPackets != 4 {
		t.Fatalf("collector prio snapshot before Run = %+v", preCollector)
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
	advanceDeadline(270*time.Millisecond, 1, "H01 write at 270ms", true)
	advanceDeadline(310*time.Millisecond, 2, "H02 write 310ms after H01", true)
	advanceDeadline(310*time.Millisecond, 3, "L01 write 310ms after H02", true)
	advanceDeadline(310*time.Millisecond, 4, "L02 write 310ms after L01", false)

	wantWrites := []struct {
		srcPort uint16
		payload string
		dscp    uint8
		ecn     uint8
	}{
		{40000, "i01", 46, 2}, // immediate, count 1 < 2: ECT(0) preserved
		{40002, "h01", 46, 3}, // count 4 >= 2: ECT(0) -> CE
		{40004, "h02", 46, 3}, // count 3 >= 2: ECT(1) -> CE
		{40001, "l01", 0, 0},  // count 2 >= 2: Not-ECT unchanged
		{40003, "l02", 0, 1},  // count 1 < 2: ECT(1) preserved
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

	post := prio.Stats()
	if post.Packets != 5 || post.Bytes != 155 || post.Drops != 0 ||
		post.ECNMarks != 2 || post.BacklogPackets != 0 || post.BacklogBytes != 0 {
		t.Fatalf("prio stats after Run = %+v, want 5 packets/155B/2 ECN marks/0 backlog", post)
	}
	collectorPrio := collector.Snapshot().Queues[1]
	if collectorPrio.ECNMarks != 2 || collectorPrio.Packets != 5 ||
		collectorPrio.BacklogPackets != 0 {
		t.Fatalf("collector prio snapshot after Run = %+v, want 2 ECN marks", collectorPrio)
	}
	engPrio := eng.Snapshot().Queues[1]
	if engPrio.ECNMarks != 2 || engPrio.Packets != 5 || engPrio.Drops != 0 {
		t.Fatalf("engine prio snapshot after Run = %+v, want 2 ECN marks", engPrio)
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
	if final.Packets != 5 || final.Bytes != 155 || final.Drops != 0 ||
		final.ECNMarks != 2 || final.BacklogPackets != 0 || final.BacklogBytes != 0 {
		t.Fatalf("final prio snapshot after Close = %+v", final)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
