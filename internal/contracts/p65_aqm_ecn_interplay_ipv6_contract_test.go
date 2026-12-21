package contracts_test

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/forward"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/queue/shaper"
	"github.com/medivhc/fwdstack/internal/stats"
)

// p65AssertQueueAQMECN requires the queue, collector and engine snapshots to
// agree on an IPv6 queue that both marks and drops: accepted packets, exact
// byte count, aqm_drop-only reasons, the expected CE marks and backlog.
func p65AssertQueueAQMECN(t *testing.T, name string, st queue.Stats, packets, drops, marks uint64, backlog int) {
	t.Helper()
	if st.Packets != packets || st.Bytes != packets*p65PacketLen || st.Drops != drops ||
		st.ECNMarks != marks || st.BacklogPackets != backlog ||
		st.BacklogBytes != backlog*p65PacketLen ||
		st.Reason["aqm_drop"] != drops || len(st.Reason) != 1 {
		t.Fatalf("%s stats = %+v, want %d packets/%dB/%d aqm drops/%d marks/backlog %d only",
			name, st, packets, packets*p65PacketLen, drops, marks, backlog)
	}
}

// TestContractFairAQMECNInterplayIPv6ForwardRunAndStats fixes the interaction
// of early AQM drops and threshold ECN marking for the flow-fair queue over
// IPv6. Shared drop_threshold=4, shared ecn_threshold=3 and
// flow_ecn_threshold=2 are configured together: an immediate ECT(0) packet
// drains below every threshold untouched, flow A and flow B then fill the
// shared queue to 4, and the fifth packet is rejected by the shared AQM
// threshold without being marked or counted. The four queued packets drain in
// DRR order A1/B1/A2/A3 at the exact virtual-clock deadlines while the counts
// fall 4/3/2/1, so A1 and B1 are marked CE by the shared threshold, A2 by the
// per-flow threshold alone (shared count already 2), and the Not-ECT A3 stays 0
// below both. Queue, collector and engine snapshots agree on 3 marks and 1
// aqm_drop, and Close balances the pool.
func TestContractFairAQMECNInterplayIPv6ForwardRunAndStats(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: ["2001:db8:1::1/64"]
    forward: true
  - name: tun1
    mtu: 1500
    addrs: ["2001:db8:2::1/64"]
    forward: true
routes:
  - dst: "2001:db8:1::/64"
    iface: tun0
  - dst: "2001:db8:2::/64"
    iface: tun1
queues:
  - iface: 1
    kind: fair
    limit: 8
    raw:
      rate: "800"
      burst: "53b"
      flows: "2"
      quantum: "51"
      drop_threshold: "4"
      ecn_threshold: "3"
      flow_ecn_threshold: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.FairKind ||
		cfg.Queues[0].Raw["drop_threshold"] != "4" ||
		cfg.Queues[0].Raw["ecn_threshold"] != "3" ||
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
		Addrs:   []netip.Prefix{netip.MustParsePrefix("2001:db8:1::1/64")},
		Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun0: %v", err)
	}
	if err := eng.AddInterface(forward.Interface{
		ID: 1, Name: "tun1", Device: dev1, MTU: 1500,
		Addrs:   []netip.Prefix{netip.MustParsePrefix("2001:db8:2::1/64")},
		Queue:   q,
		Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun1: %v", err)
	}

	src := netip.MustParseAddr("2001:db8:1::2")
	dst := netip.MustParseAddr("2001:db8:2::2")
	ingest := func(srcPort uint16, payload string, dscp, ecn uint8, want forward.Verdict, wantRes queue.Result) {
		t.Helper()
		if v := eng.Ingest(0, p65IPv6UDP(t, pool, src, dst, srcPort, payload, dscp, ecn), clk.Now()); v != want {
			t.Fatalf("Ingest %q verdict = %v, want %v", payload, v, want)
		}
		q.waitResult(t, wantRes)
	}
	// The empty queue drains this immediate flow-C packet at count 1, below the
	// shared threshold 3 and the per-flow threshold 2, so ECT(0) is preserved.
	ingest(40000, "i01", 46, 2, forward.VerdictForward, queue.ResultQueued)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after immediate Ingest = %d, want 1", got)
	}
	// Flow A (port 40001) queues three packets and flow B (port 40002) one,
	// which fills the shared count to 4. Interleaved arrival fixes the DRR ring
	// A then B; quantum 51 sends one 51-byte packet per flow per visit, so the
	// drain order is A1, B1, A2, A3 with counts 4/3/2/1.
	ingest(40001, "a01", 10, 2, forward.VerdictForward, queue.ResultQueued) // A count 1, shared 1
	ingest(40002, "b01", 46, 1, forward.VerdictForward, queue.ResultQueued) // B count 1, shared 2
	ingest(40001, "a02", 34, 1, forward.VerdictForward, queue.ResultQueued) // A count 2, shared 3
	ingest(40001, "a03", 0, 0, forward.VerdictForward, queue.ResultQueued)  // A count 3, shared 4
	// Shared count 4 >= drop_threshold 4: the next packet is rejected by AQM
	// and must not be marked or counted.
	ingest(40001, "a04", 46, 2, forward.VerdictDrop, queue.ResultAQMDropped)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	p65AssertQueueAQMECN(t, "fair before Run", fair.Stats(), 5, 1, 0, 4)
	p65AssertQueueAQMECN(t, "collector before Run", collector.Snapshot().Queues[1], 5, 1, 0, 4)
	p65AssertQueueAQMECN(t, "engine before Run", eng.Snapshot().Queues[1], 5, 1, 0, 4)
	if snap := eng.Snapshot(); snap.Global.Drops != 1 || snap.Global.Packets != 6 ||
		snap.Ifaces[0].Counters.Drops != 1 || snap.Ifaces[1].Counters.Drops != 0 {
		t.Fatalf("forward before Run = global %+v ifaces %+v", snap.Global, snap.Ifaces)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx) }()
	select {
	case <-q.armed:
	case <-time.After(2 * time.Second):
		t.Fatal("egress loop did not arm a fair deadline")
	}
	advance := func(offset time.Duration, wantWrites int, what string) {
		t.Helper()
		clk.Advance(offset - time.Nanosecond)
		time.Sleep(5 * time.Millisecond)
		if got := len(dev1.written()); got != wantWrites {
			t.Fatalf("writes 1ns before %s = %d, want %d", what, got, wantWrites)
		}
		clk.Advance(time.Nanosecond)
		p55WaitFor(t, what, func() bool { return len(dev1.written()) == wantWrites+1 })
	}
	// The 53-byte bucket sent the immediate 51-byte packet and left 2 bytes.
	// The first queued packet needs 49 B = 392 bits at 800 bit/s = 490 ms;
	// every later packet needs a full 51 B = 408 bits = 510 ms.
	advance(490*time.Millisecond, 1, "a01 write at 490ms")
	advance(510*time.Millisecond, 2, "b01 write 510ms after a01")
	advance(510*time.Millisecond, 3, "a02 write 510ms after b01")
	advance(510*time.Millisecond, 4, "a03 write 510ms after a02")
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 5 {
		t.Fatalf("writes after fair drain = %d, want 5", got)
	}
	p65AssertIPv6Writes(t, dev1.written(), src, dst, []p65Want{
		{40000, "i01", 46, 2}, // immediate, below all thresholds
		{40001, "a01", 10, 3}, // shared count 4 >= 3 -> CE
		{40002, "b01", 46, 3}, // shared count 3 >= 3 -> CE
		{40001, "a02", 34, 3}, // shared 2 < 3, flow A count 2 >= 2 -> CE
		{40001, "a03", 0, 0},  // shared 1 < 3, flow A count 1 < 2 -> Not-ECT
	})
	p65AssertQueueAQMECN(t, "fair after Run", fair.Stats(), 5, 1, 3, 0)
	p65AssertQueueAQMECN(t, "collector after Run", collector.Snapshot().Queues[1], 5, 1, 3, 0)
	p65AssertQueueAQMECN(t, "engine after Run", eng.Snapshot().Queues[1], 5, 1, 3, 0)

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
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

// TestContractPrioAQMECNInterplayIPv6ForwardRunAndStats fixes the same
// interaction for the strict-priority queue over IPv6: drop_threshold=3 and
// ecn_threshold=2 with DSCP 46 -> band 0. An immediate ECT(0) high-band packet
// drains at count 1 below the ECN threshold; a low ECT(1) and a high ECT(0)
// packet then fill the queue to 3, and both a high ECT(1) and a low packet are
// rejected by the shared AQM threshold without marking. The three queued
// packets drain strictly by band at the exact deadlines with counts 3/2/1, so
// the high head is marked CE, the first low packet is marked CE, and the
// Not-ECT low tail is untouched. Snapshots agree on 2 marks and 2 aqm_drop.
func TestContractPrioAQMECNInterplayIPv6ForwardRunAndStats(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: ["2001:db8:1::1/64"]
    forward: true
  - name: tun1
    mtu: 1500
    addrs: ["2001:db8:2::1/64"]
    forward: true
routes:
  - dst: "2001:db8:1::/64"
    iface: tun0
  - dst: "2001:db8:2::/64"
    iface: tun1
queues:
  - iface: 1
    kind: prio
    limit: 6
    raw:
      rate: "800"
      burst: "53b"
      bands: "2"
      dscp: "46=0"
      default_band: "1"
      drop_threshold: "3"
      ecn_threshold: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.PrioKind ||
		cfg.Queues[0].Raw["drop_threshold"] != "3" ||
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
		Addrs:   []netip.Prefix{netip.MustParsePrefix("2001:db8:1::1/64")},
		Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun0: %v", err)
	}
	if err := eng.AddInterface(forward.Interface{
		ID: 1, Name: "tun1", Device: dev1, MTU: 1500,
		Addrs:   []netip.Prefix{netip.MustParsePrefix("2001:db8:2::1/64")},
		Queue:   q,
		Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun1: %v", err)
	}

	src := netip.MustParseAddr("2001:db8:1::2")
	dst := netip.MustParseAddr("2001:db8:2::2")
	ingest := func(srcPort uint16, payload string, dscp, ecn uint8, want forward.Verdict, wantRes queue.Result) {
		t.Helper()
		if v := eng.Ingest(0, p65IPv6UDP(t, pool, src, dst, srcPort, payload, dscp, ecn), clk.Now()); v != want {
			t.Fatalf("Ingest %q verdict = %v, want %v", payload, v, want)
		}
		q.waitResult(t, wantRes)
	}
	ingest(40000, "i01", 46, 2, forward.VerdictForward, queue.ResultQueued) // immediate, count 1 < 2
	ingest(40001, "l01", 10, 1, forward.VerdictForward, queue.ResultQueued) // count 1
	ingest(40002, "h01", 46, 2, forward.VerdictForward, queue.ResultQueued) // count 2
	ingest(40003, "l02", 34, 0, forward.VerdictForward, queue.ResultQueued) // count 3
	ingest(40004, "h02", 46, 1, forward.VerdictDrop, queue.ResultAQMDropped)
	ingest(40005, "l03", 0, 2, forward.VerdictDrop, queue.ResultAQMDropped)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	p65AssertQueueAQMECN(t, "prio before Run", prio.Stats(), 4, 2, 0, 3)
	p65AssertQueueAQMECN(t, "collector before Run", collector.Snapshot().Queues[1], 4, 2, 0, 3)
	p65AssertQueueAQMECN(t, "engine before Run", eng.Snapshot().Queues[1], 4, 2, 0, 3)
	if snap := eng.Snapshot(); snap.Global.Drops != 2 || snap.Global.Packets != 6 ||
		snap.Ifaces[0].Counters.Drops != 2 || snap.Ifaces[1].Counters.Drops != 0 {
		t.Fatalf("forward before Run = global %+v ifaces %+v", snap.Global, snap.Ifaces)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx) }()
	select {
	case <-q.armed:
	case <-time.After(2 * time.Second):
		t.Fatal("egress loop did not arm a prio deadline")
	}
	advance := func(offset time.Duration, wantWrites int, what string) {
		t.Helper()
		clk.Advance(offset - time.Nanosecond)
		time.Sleep(5 * time.Millisecond)
		if got := len(dev1.written()); got != wantWrites {
			t.Fatalf("writes 1ns before %s = %d, want %d", what, got, wantWrites)
		}
		clk.Advance(time.Nanosecond)
		p55WaitFor(t, what, func() bool { return len(dev1.written()) == wantWrites+1 })
	}
	advance(490*time.Millisecond, 1, "h01 write at 490ms")
	advance(510*time.Millisecond, 2, "l01 write 510ms after h01")
	advance(510*time.Millisecond, 3, "l02 write 510ms after l01")
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 4 {
		t.Fatalf("writes after prio drain = %d, want 4", got)
	}
	p65AssertIPv6Writes(t, dev1.written(), src, dst, []p65Want{
		{40000, "i01", 46, 2}, // immediate, count 1 < 2
		{40002, "h01", 46, 3}, // (3): shared threshold 2 -> CE
		{40001, "l01", 10, 3}, // (2): shared threshold 2 -> CE
		{40003, "l02", 34, 0}, // (1): Not-ECT below threshold, unchanged
	})
	p65AssertQueueAQMECN(t, "prio after Run", prio.Stats(), 4, 2, 2, 0)
	p65AssertQueueAQMECN(t, "collector after Run", collector.Snapshot().Queues[1], 4, 2, 2, 0)
	p65AssertQueueAQMECN(t, "engine after Run", eng.Snapshot().Queues[1], 4, 2, 2, 0)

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
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
