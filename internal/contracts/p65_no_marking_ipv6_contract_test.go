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

// p65AssertAQMSnapshots requires the live queue, the stats.Collector and the
// engine snapshot to agree exactly on an IPv6 AQM queue that early-drops
// without any ECN marking: every accepted packet is p64PacketLen bytes, the
// only drop reason is aqm_drop, and no threshold ever marks a packet.
func p65AssertAQMSnapshots(t *testing.T, name string, st queue.Stats, packets, drops uint64, backlog int) {
	t.Helper()
	if st.Packets != packets || st.Bytes != packets*p64PacketLen || st.Drops != drops ||
		st.ECNMarks != 0 || st.BacklogPackets != backlog ||
		st.BacklogBytes != backlog*p64PacketLen ||
		st.Reason["aqm_drop"] != drops || st.Reason["queue_full"] != 0 ||
		st.Reason["flow_full"] != 0 || st.Reason["flow_table_full"] != 0 ||
		st.Reason["exceeds_burst"] != 0 || len(st.Reason) != 1 {
		t.Fatalf("%s stats = %+v, want %d packets/%dB/%d aqm drops/0 marks/backlog %d only",
			name, st, packets, packets*p64PacketLen, drops, backlog)
	}
}

// TestContractFairAQMThresholdIPv6NoMarkingForwardRunAndStats fixes the config ->
// registry -> forward.Engine.Run boundary for flow-fair early-drop on IPv6,
// which §14 lists as uncovered (the earlier IPv6 fair contract only covered
// the ecn_threshold/flow_ecn_threshold marking pair, and the AQM contract only
// ran IPv4). The shared drop_threshold=3 and per-flow flow_drop_threshold=2
// are exercised over the IPv6 traffic-class field: an immediate ECT(0) packet
// drains untouched, then flow A queues two packets and its third is dropped by
// the per-flow threshold while the shared count is still 2; flow B fills the
// shared queue to 3 and its second packet is dropped by the shared threshold
// rather than flow_full/flow_table_full. The three accepted packets drain in
// DRR order at the exact virtual-clock deadlines with no ECN marking at all,
// and queue/collector/engine snapshots agree on two aqm_drop reasons.
func TestContractFairAQMThresholdIPv6NoMarkingForwardRunAndStats(t *testing.T) {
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
    limit: 6
    raw:
      rate: "800"
      burst: "53b"
      flows: "2"
      quantum: "51"
      flow_limit: "4"
      drop_threshold: "3"
      flow_drop_threshold: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.FairKind ||
		cfg.Queues[0].Limit != 6 ||
		cfg.Queues[0].Raw["flow_limit"] != "4" ||
		cfg.Queues[0].Raw["drop_threshold"] != "3" ||
		cfg.Queues[0].Raw["flow_drop_threshold"] != "2" {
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
		if v := eng.Ingest(0, p64IPv6UDP(t, pool, src, dst, srcPort, payload, dscp, ecn), clk.Now()); v != want {
			t.Fatalf("Ingest payload=%q verdict = %v, want %v", payload, v, want)
		}
		q.waitResult(t, wantRes)
	}

	// Empty queue: this immediate flow-C packet drains at once and leaves 2
	// bytes of the 53-byte bucket.
	ingest(40000, "i01", 46, 2, forward.VerdictForward, queue.ResultQueued)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after immediate Ingest = %d, want 1", got)
	}

	// Flow A fills two slots; its third packet hits flow_drop_threshold=2
	// while the shared count is 2, so the shared threshold is not involved.
	ingest(40001, "a01", 10, 2, forward.VerdictForward, queue.ResultQueued)
	ingest(40001, "a02", 34, 1, forward.VerdictForward, queue.ResultQueued)
	ingest(40001, "a03", 46, 1, forward.VerdictDrop, queue.ResultAQMDropped)
	// Flow B then raises the shared count to 3; its second packet is rejected
	// by the shared threshold before any flow-table lookup.
	ingest(40002, "b01", 46, 2, forward.VerdictForward, queue.ResultQueued)
	ingest(40002, "b02", 10, 1, forward.VerdictDrop, queue.ResultAQMDropped)

	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	p65AssertAQMSnapshots(t, "fair before Run", fair.Stats(), 4, 2, 3)
	p65AssertAQMSnapshots(t, "collector before Run", collector.Snapshot().Queues[1], 4, 2, 3)
	p65AssertAQMSnapshots(t, "engine before Run", eng.Snapshot().Queues[1], 4, 2, 3)
	if snap := eng.Snapshot(); snap.Global.Packets != 6 || snap.Global.Drops != 2 ||
		snap.Ifaces[0].Counters.Drops != 2 || snap.Ifaces[1].Counters.Drops != 0 {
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
	advance := func(offset time.Duration, wantWrites int, what string, wantArmed bool) {
		t.Helper()
		clk.Advance(offset - time.Nanosecond)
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
	// The 53-byte bucket sent the immediate 51-byte packet and left 2 bytes:
	// the first queued packet needs 49 B = 392 bits at 800 bit/s = 490 ms and
	// every later packet needs a full 51 B = 408 bits = 510 ms.
	advance(490*time.Millisecond, 1, "a01 write at 490ms", true)
	advance(510*time.Millisecond, 2, "b01 write 510ms after a01", true)
	advance(510*time.Millisecond, 3, "a02 write 510ms after b01", false)
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 4 {
		t.Fatalf("writes after fair drain = %d, want 4", got)
	}

	p64AssertIPv6Writes(t, dev1.written(), src, dst, []p64Want{
		{40000, "i01", 46, 2}, // immediate, no ecn_threshold: ECT(0) preserved
		{40001, "a01", 10, 2}, // ECT(0) preserved: AQM-only queue
		{40002, "b01", 46, 2}, // ECT(0) preserved
		{40001, "a02", 34, 1}, // ECT(1) preserved: no marking on the drop path
	})
	p65AssertAQMSnapshots(t, "fair after Run", fair.Stats(), 4, 2, 0)
	p65AssertAQMSnapshots(t, "collector after Run", collector.Snapshot().Queues[1], 4, 2, 0)
	p65AssertAQMSnapshots(t, "engine after Run", eng.Snapshot().Queues[1], 4, 2, 0)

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
	p65AssertAQMSnapshots(t, "fair after Close", eng.Snapshot().Queues[1], 4, 2, 0)
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

// TestContractPrioAQMThresholdIPv6NoMarkingForwardRunAndStats fixes the strict-priority
// counterpart on IPv6: drop_threshold=2 with bands=2/dscp=46=0/default_band=1.
// The immediate high-band packet drains, one low-band and one high-band packet
// fill the shared queue to the threshold, and the next packet of either band is
// rejected with aqm_drop, proving the shared threshold applies before band
// classification and leaves band state untouched. The two accepted packets
// drain high-band first at the exact virtual-clock deadlines, all without ECN
// marking.
func TestContractPrioAQMThresholdIPv6NoMarkingForwardRunAndStats(t *testing.T) {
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
    limit: 4
    raw:
      rate: "800"
      burst: "53b"
      bands: "2"
      dscp: "46=0"
      default_band: "1"
      drop_threshold: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.PrioKind ||
		cfg.Queues[0].Limit != 4 ||
		cfg.Queues[0].Raw["dscp"] != "46=0" ||
		cfg.Queues[0].Raw["drop_threshold"] != "2" {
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
		if v := eng.Ingest(0, p64IPv6UDP(t, pool, src, dst, srcPort, payload, dscp, ecn), clk.Now()); v != want {
			t.Fatalf("Ingest payload=%q verdict = %v, want %v", payload, v, want)
		}
		q.waitResult(t, wantRes)
	}

	ingest(40000, "i01", 46, 2, forward.VerdictForward, queue.ResultQueued)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after immediate Ingest = %d, want 1", got)
	}
	ingest(40001, "l01", 10, 2, forward.VerdictForward, queue.ResultQueued) // band 1
	ingest(40002, "h02", 46, 1, forward.VerdictForward, queue.ResultQueued) // band 0
	ingest(40003, "h03", 46, 0, forward.VerdictDrop, queue.ResultAQMDropped)
	ingest(40004, "l02", 10, 1, forward.VerdictDrop, queue.ResultAQMDropped)

	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	p65AssertAQMSnapshots(t, "prio before Run", prio.Stats(), 3, 2, 2)
	p65AssertAQMSnapshots(t, "collector before Run", collector.Snapshot().Queues[1], 3, 2, 2)
	p65AssertAQMSnapshots(t, "engine before Run", eng.Snapshot().Queues[1], 3, 2, 2)
	if snap := eng.Snapshot(); snap.Global.Packets != 5 || snap.Global.Drops != 2 ||
		snap.Ifaces[0].Counters.Drops != 2 {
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
	advance := func(offset time.Duration, wantWrites int, what string, wantArmed bool) {
		t.Helper()
		clk.Advance(offset - time.Nanosecond)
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
	advance(490*time.Millisecond, 1, "h02 write at 490ms", true)
	advance(510*time.Millisecond, 2, "l01 write 510ms after h02", false)
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 3 {
		t.Fatalf("writes after prio drain = %d, want 3", got)
	}

	p64AssertIPv6Writes(t, dev1.written(), src, dst, []p64Want{
		{40000, "i01", 46, 2}, // immediate, ECT(0) preserved
		{40002, "h02", 46, 1}, // band 0 drains first, ECT(1) preserved
		{40001, "l01", 10, 2}, // band 1 next, ECT(0) preserved
	})
	p65AssertAQMSnapshots(t, "prio after Run", prio.Stats(), 3, 2, 0)
	p65AssertAQMSnapshots(t, "collector after Run", collector.Snapshot().Queues[1], 3, 2, 0)
	p65AssertAQMSnapshots(t, "engine after Run", eng.Snapshot().Queues[1], 3, 2, 0)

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
	p65AssertAQMSnapshots(t, "prio after Close", eng.Snapshot().Queues[1], 3, 2, 0)
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
