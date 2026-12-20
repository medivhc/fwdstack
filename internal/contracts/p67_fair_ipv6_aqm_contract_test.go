package contracts_test

import (
	"context"
	"fmt"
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
	"github.com/medivhc/fwdstack/internal/trace"
)

// p67AssertFairAQMStats pins the aggregated queue snapshot for the IPv6 fair
// AQM contract: 7 accepted 51-byte packets, 7 drops split across aqm_drop,
// flow_full and queue_full, the expected ECN mark count, and the requested
// backlog.
func p67AssertFairAQMStats(t *testing.T, name string, st queue.Stats, marks uint64, backlog int) {
	t.Helper()
	if st.Packets != 7 || st.Bytes != 7*p64PacketLen || st.Drops != 7 ||
		st.ECNMarks != marks || st.BacklogPackets != backlog ||
		st.BacklogBytes != backlog*p64PacketLen ||
		st.Reason["aqm_drop"] != 5 || st.Reason["flow_full"] != 1 ||
		st.Reason["queue_full"] != 1 || len(st.Reason) != 3 {
		t.Fatalf("%s stats = %+v, want 7 packets/357B/7 drops/aqm_drop=5 flow_full=1 queue_full=1/%d marks/backlog %d",
			name, st, marks, backlog)
	}
}

// TestContractFairAQMFlowLimitIPv6ForwardRunAndStats fixes the config ->
// registry -> forward.Engine.Run boundary for fair AQM on IPv6 with flow_limit,
// flow_drop_threshold, drop_interval and flow_drop_interval all active. The
// immediate ECT(0) packet drains untouched; then:
//   - flow A's per-flow sampler drops a03 (candidate 1) and admits a04
//     (candidate 2); a05 hits the hard flow_limit=3 first and records
//     flow_full instead of aqm_drop;
//   - flow B (identified by forward's IPv6 5-tuple FlowHash) fills the queue to
//     the shared drop_threshold=4, after which every candidate is decided by
//     the shared sampler: b02 (cand 1) drops before flow lookup, b03 (cand 2)
//     is admitted, b04 (cand 3) drops, b05 (cand 4) passes the shared sampler
//     but is then dropped by flow B's independent per-flow sampler (cand 1),
//     b06 (cand 5) drops, b07 (cand 6) passes both samplers, and b08 hits the
//     hard queue limit (queue_full) before the shared sampler.
//
// The accepted packets drain in DRR order A1/B1/A2/B2/A3/B3 at exact
// virtual-clock deadlines, ecn_threshold=2 marks the first five ECT packets
// CE while the final Not-ECT packet stays unchanged, and queue/collector/engine
// stats plus forward.drop trace agree on every rejection.
func TestContractFairAQMFlowLimitIPv6ForwardRunAndStats(t *testing.T) {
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
      flow_limit: "3"
      ecn_threshold: "2"
      drop_threshold: "4"
      drop_interval: "2"
      flow_drop_threshold: "2"
      flow_drop_interval: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.FairKind ||
		cfg.Queues[0].Limit != 6 || cfg.Queues[0].Raw["flow_limit"] != "3" ||
		cfg.Queues[0].Raw["drop_threshold"] != "4" ||
		cfg.Queues[0].Raw["drop_interval"] != "2" ||
		cfg.Queues[0].Raw["flow_drop_threshold"] != "2" ||
		cfg.Queues[0].Raw["flow_drop_interval"] != "2" ||
		cfg.Queues[0].Raw["ecn_threshold"] != "2" {
		t.Fatalf("parsed fair queue config = %+v", cfg.Queues)
	}
	clk := clock.NewVirtualClock(1_000)
	pool := pkt.NewPool(65535)
	collector := stats.NewCollector()
	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })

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
		results:    make(chan queue.Result, 32),
	}

	eng, err := forward.New(cfg, forward.Dependencies{
		Clock:  clk,
		Pool:   pool,
		Routes: routes,
		Queues: reg,
		Stats:  collector,
		Trace:  tr,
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
			t.Fatalf("Ingest %q verdict = %v, want %v", payload, v, want)
		}
		q.waitResult(t, wantRes)
	}

	// Immediate packet drains at count 1 < ecn_threshold=2, leaving 2 bytes
	// of bucket tokens; every later packet must wait for a token refill.
	ingest(40000, "i01", 46, 2, forward.VerdictForward, queue.ResultQueued)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after immediate Ingest = %d, want 1", got)
	}

	// Flow A: new flow admitted; per-flow sampler drops/admits/drops; flow
	// limit wins over a per-flow candidate at a05.
	ingest(40001, "a01", 10, 2, forward.VerdictForward, queue.ResultQueued)
	ingest(40001, "a02", 34, 1, forward.VerdictForward, queue.ResultQueued)
	ingest(40001, "a03", 46, 2, forward.VerdictDrop, queue.ResultAQMDropped)
	ingest(40001, "a04", 10, 2, forward.VerdictForward, queue.ResultQueued)
	ingest(40001, "a05", 46, 1, forward.VerdictDrop, queue.ResultDropped)
	// Flow B: b01 reaches the shared threshold; b02/b04/b06 use the shared
	// sampler; b03 is admitted, b05 passes shared then hits flow B's own
	// sampler, b07 passes both, b08 fills the hard limit.
	ingest(40002, "b01", 46, 2, forward.VerdictForward, queue.ResultQueued)
	ingest(40002, "b02", 34, 1, forward.VerdictDrop, queue.ResultAQMDropped)
	ingest(40002, "b03", 46, 2, forward.VerdictForward, queue.ResultQueued)
	ingest(40002, "b04", 34, 1, forward.VerdictDrop, queue.ResultAQMDropped)
	ingest(40002, "b05", 46, 2, forward.VerdictDrop, queue.ResultAQMDropped)
	ingest(40002, "b06", 34, 1, forward.VerdictDrop, queue.ResultAQMDropped)
	ingest(40002, "b07", 0, 0, forward.VerdictForward, queue.ResultQueued)
	ingest(40002, "b08", 46, 2, forward.VerdictDrop, queue.ResultDropped)

	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	p67AssertFairAQMStats(t, "fair before Run", fair.Stats(), 0, 6)
	p67AssertFairAQMStats(t, "collector before Run", collector.Snapshot().Queues[1], 0, 6)
	p67AssertFairAQMStats(t, "engine before Run", eng.Snapshot().Queues[1], 0, 6)
	if snap := eng.Snapshot(); snap.Global.Packets != 14 || snap.Global.Drops != 7 ||
		snap.Ifaces[0].Counters.Drops != 7 || snap.Ifaces[1].Counters.Drops != 0 {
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
	// The 53-byte bucket sent the immediate 51-byte packet and left 2 bytes.
	// The first queued packet needs 49 B = 392 bits at 800 bit/s = 490 ms;
	// every later packet needs a full 51 B = 408 bits = 510 ms.
	advance(490*time.Millisecond, 1, "a01 write at 490ms", true)
	advance(510*time.Millisecond, 2, "b01 write 510ms after a01", true)
	advance(510*time.Millisecond, 3, "a02 write 510ms after b01", true)
	advance(510*time.Millisecond, 4, "b03 write 510ms after a02", true)
	advance(510*time.Millisecond, 5, "a04 write 510ms after b03", true)
	advance(510*time.Millisecond, 6, "b07 write 510ms after a04", false)
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 7 {
		t.Fatalf("writes after fair IPv6 drain = %d, want 7", got)
	}

	p64AssertIPv6Writes(t, dev1.written(), src, dst, []p64Want{
		{40000, "i01", 46, 2}, // immediate, count 1 < 2: ECT(0) preserved
		{40001, "a01", 10, 3}, // count 6 >= 2: ECT(0) -> CE
		{40002, "b01", 46, 3}, // count 5 >= 2: ECT(0) -> CE
		{40001, "a02", 34, 3}, // count 4 >= 2: ECT(1) -> CE
		{40002, "b03", 46, 3}, // count 3 >= 2: ECT(0) -> CE
		{40001, "a04", 10, 3}, // count 2 >= 2: ECT(0) -> CE
		{40002, "b07", 0, 0},  // count 1 < 2, Not-ECT: unchanged
	})
	p67AssertFairAQMStats(t, "fair after Run", fair.Stats(), 5, 0)
	p67AssertFairAQMStats(t, "collector after Run", collector.Snapshot().Queues[1], 5, 0)
	p67AssertFairAQMStats(t, "engine after Run", eng.Snapshot().Queues[1], 5, 0)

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
	p67AssertFairAQMStats(t, "engine after Close", eng.Snapshot().Queues[1], 5, 0)
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}

	dropReasons := map[string]int{}
	for _, ev := range tr.Snapshot() {
		if ev.Name != "forward.drop" {
			continue
		}
		if fmt.Sprint(ev.KV["bytes"]) != "51" {
			t.Fatalf("forward.drop kv = %+v, want bytes=51", ev.KV)
		}
		dropReasons[fmt.Sprint(ev.KV["reason"])]++
	}
	if fmt.Sprint(dropReasons) != fmt.Sprint(map[string]int{"aqm": 5, "queue_full": 2}) {
		t.Fatalf("forward.drop reasons = %v, want map[aqm:5 queue_full:2]", dropReasons)
	}
}
