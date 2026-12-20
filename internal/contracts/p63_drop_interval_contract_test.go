package contracts_test

import (
	"context"
	"errors"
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

func p63AssertStats(t *testing.T, name string, st queue.Stats, packets, drops uint64, backlog int, aqm, full uint64) {
	t.Helper()
	if st.Packets != packets || st.Bytes != packets*31 || st.Drops != drops ||
		st.BacklogPackets != backlog || st.BacklogBytes != backlog*31 ||
		st.Reason["aqm_drop"] != aqm || st.Reason["queue_full"] != full ||
		st.ECNMarks != 0 {
		t.Fatalf("%s stats = %+v, want %d packets/%dB/%d drops/backlog %d/aqm_drop %d/queue_full %d",
			name, st, packets, packets*31, drops, backlog, aqm, full)
	}
	wantKeys := 0
	if aqm > 0 {
		wantKeys++
	}
	if full > 0 {
		wantKeys++
	}
	if len(st.Reason) != wantKeys {
		t.Fatalf("%s reason keys = %v, want exactly %d", name, st.Reason, wantKeys)
	}
}

// TestContractShaperDropIntervalForwardRunAndStats fixes the P63
// config -> registry -> forward.Engine -> stats/trace boundary for the
// deterministic AQM sampling interval that P62 introduced on fifo and P63
// extended to shaper/prio/fair.
//
// shaper limit=4, drop_threshold=2, drop_interval=2, rate=800 bit/s,
// burst=35 B: the first packet writes immediately, the next two fill the
// queue to the drop threshold, then the sampler alternates
// drop/admit/drop/admit across the four AQM candidates. Only the two admitted
// candidates join the queue, so the hard limit (4) is reached on the fourth
// admitted packet and the following packet is a queue_full drop. The queued
// packets then drain at exact virtual-clock deadlines.
func TestContractShaperDropIntervalForwardRunAndStats(t *testing.T) {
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
    kind: shaper
    limit: 4
    raw:
      rate: "800"
      burst: "35b"
      drop_threshold: "2"
      drop_interval: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.Kind ||
		cfg.Queues[0].Raw["drop_threshold"] != "2" ||
		cfg.Queues[0].Raw["drop_interval"] != "2" {
		t.Fatalf("parsed shaper queue config = %+v", cfg.Queues)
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
	if err := shaper.Register(reg); err != nil {
		t.Fatalf("shaper.Register: %v", err)
	}
	qc := cfg.Queues[0]
	discipline, err := reg.New(queue.Config{Kind: qc.Kind, Limit: qc.Limit, Raw: qc.Raw, Pool: pool})
	if err != nil {
		t.Fatalf("registry New(shaper): %v", err)
	}
	shaped, ok := discipline.(*shaper.Shaper)
	if !ok {
		t.Fatalf("registry New(shaper) = %T, want *shaper.Shaper", discipline)
	}
	if _, ok := discipline.(queue.BatchDequeuer); !ok {
		t.Fatalf("registry New(shaper) = %T does not implement BatchDequeuer", discipline)
	}
	// Registry-level validation of the new interval bounds.
	for _, bad := range []string{"0", "-1", "65536", "half", ""} {
		if _, err := reg.New(queue.Config{
			Kind: shaper.Kind, Limit: 4, Pool: pool,
			Raw: map[string]string{"rate": "800", "burst": "35b", "drop_interval": bad},
		}); !errors.Is(err, queue.ErrInvalidConfig) {
			t.Fatalf("registry New(shaper, drop_interval=%q) = %v, want ErrInvalidConfig", bad, err)
		}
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

	ingest := func(srcPort uint16, payload string, want forward.Verdict, wantRes queue.Result) {
		t.Helper()
		if v := eng.Ingest(0, p60PooledUDP(t, pool, srcPort, 5353, payload, 0, 0), clk.Now()); v != want {
			t.Fatalf("Ingest %q verdict = %v, want %v", payload, v, want)
		}
		q.waitResult(t, wantRes)
	}
	ingest(40000, "p01", forward.VerdictForward, queue.ResultQueued) // immediate write
	ingest(40001, "p02", forward.VerdictForward, queue.ResultQueued) // count 1
	ingest(40002, "p03", forward.VerdictForward, queue.ResultQueued) // count 2, threshold reached
	ingest(40003, "p04", forward.VerdictDrop, queue.ResultAQMDropped)
	ingest(40004, "p05", forward.VerdictForward, queue.ResultQueued) // count 3
	ingest(40005, "p06", forward.VerdictDrop, queue.ResultAQMDropped)
	ingest(40006, "p07", forward.VerdictForward, queue.ResultQueued) // count 4 == limit
	ingest(40007, "p08", forward.VerdictDrop, queue.ResultDropped)   // hard queue_full

	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	p63AssertStats(t, "shaper", shaped.Stats(), 5, 3, 4, 2, 1)
	p63AssertStats(t, "collector", collector.Snapshot().Queues[1], 5, 3, 4, 2, 1)
	p63AssertStats(t, "engine", eng.Snapshot().Queues[1], 5, 3, 4, 2, 1)
	if snap := eng.Snapshot(); snap.Global.Drops != 3 || snap.Global.Packets != 8 ||
		snap.Ifaces[0].Counters.Drops != 3 || snap.Ifaces[1].Counters.Drops != 0 {
		t.Fatalf("forward before Run = global %+v ifaces %+v", snap.Global, snap.Ifaces)
	}
	// Two aqm drops and one queue_full drop reach forward.drop.
	reasons := map[string]int{}
	for _, ev := range tr.Snapshot() {
		if ev.Name == "forward.drop" {
			reasons[ev.KV["reason"].(string)]++
		}
	}
	if reasons["aqm"] != 2 || reasons["queue_full"] != 1 || len(reasons) != 2 {
		t.Fatalf("forward.drop reasons = %v, want aqm=2 queue_full=1", reasons)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx) }()
	select {
	case <-q.armed:
	case <-time.After(2 * time.Second):
		t.Fatal("egress loop did not arm a shaper deadline")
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
	advance(270*time.Millisecond, 1, "p02 write at 270ms")
	advance(310*time.Millisecond, 2, "p03 write 310ms after p02")
	advance(310*time.Millisecond, 3, "p05 write 310ms after p03")
	advance(310*time.Millisecond, 4, "p07 write 310ms after p05")
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 5 {
		t.Fatalf("writes after interval drain = %d, want 5", got)
	}
	// Admitted candidates keep FIFO order; the sampled drops never appear.
	p60AssertWrites(t, dev1.written(), []p60WriteWant{
		{40000, "p01", 0},
		{40001, "p02", 0},
		{40002, "p03", 0},
		{40004, "p05", 0},
		{40006, "p07", 0},
	})
	p63AssertStats(t, "shaper drained", shaped.Stats(), 5, 3, 0, 2, 1)
	p63AssertStats(t, "collector drained", collector.Snapshot().Queues[1], 5, 3, 0, 2, 1)
	p63AssertStats(t, "engine drained", eng.Snapshot().Queues[1], 5, 3, 0, 2, 1)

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

// TestContractFairFlowDropIntervalForwardAndStats fixes the fair per-flow
// sampler: flow_drop_threshold=1 with flow_drop_interval=2 keeps one of every
// two candidates for an existing flow, and each flow counts independently, so
// a second flow starts its own sampling sequence. A shared drop_threshold of 0
// keeps the shared path disabled, isolating the per-flow interval.
func TestContractFairFlowDropIntervalForwardAndStats(t *testing.T) {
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
    limit: 8
    raw:
      rate: "800"
      burst: "35b"
      flows: "4"
      flow_drop_threshold: "1"
      flow_drop_interval: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.FairKind ||
		cfg.Queues[0].Raw["flow_drop_threshold"] != "1" ||
		cfg.Queues[0].Raw["flow_drop_interval"] != "2" {
		t.Fatalf("parsed fair queue config = %+v", cfg.Queues)
	}
	pool := pkt.NewPool(65535)
	collector := stats.NewCollector()

	reg := queue.NewRegistry()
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
	for _, bad := range []string{"0", "-1", "65536", "x", ""} {
		if _, err := reg.New(queue.Config{
			Kind: shaper.FairKind, Limit: 8, Pool: pool,
			Raw: map[string]string{"rate": "1000", "flow_drop_interval": bad},
		}); !errors.Is(err, queue.ErrInvalidConfig) {
			t.Fatalf("registry New(fair, flow_drop_interval=%q) = %v, want ErrInvalidConfig", bad, err)
		}
	}

	eng, err := forward.New(cfg, forward.Dependencies{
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
		Queue:   discipline,
		Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun1: %v", err)
	}

	// Each source port is a separate flow. The 35-byte bucket admits exactly
	// one 31-byte packet, so the priming packet x01 drains and consumes the
	// initial tokens; every later packet stays queued and the per-flow
	// sampler therefore sees a stable, non-empty flow.
	ingest := func(srcPort uint16, payload string, want forward.Verdict) {
		t.Helper()
		if v := eng.Ingest(0, p60PooledUDP(t, pool, srcPort, 5353, payload, 0, 0), 1); v != want {
			t.Fatalf("Ingest %q verdict = %v, want %v", payload, v, want)
		}
	}
	ingest(40000, "x01", forward.VerdictForward) // primed bucket, writes immediately
	ingest(40001, "a01", forward.VerdictForward) // new flow A -> queued
	ingest(40001, "a02", forward.VerdictDrop)    // A candidate 1 -> aqm drop
	ingest(40001, "a03", forward.VerdictForward) // A candidate 2 -> queued
	ingest(40001, "a04", forward.VerdictDrop)    // A candidate 3 -> aqm drop
	ingest(40002, "b01", forward.VerdictForward) // new flow B -> queued
	ingest(40002, "b02", forward.VerdictDrop)    // B candidate 1 -> aqm drop
	ingest(40002, "b03", forward.VerdictForward) // B candidate 2 -> queued

	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes = %d, want 1 (only the priming packet)", got)
	}
	for name, st := range map[string]queue.Stats{
		"queue":     discipline.Stats(),
		"collector": collector.Snapshot().Queues[1],
		"engine":    eng.Snapshot().Queues[1],
	} {
		// 5 accepted enqueues: the priming packet plus a01/a03/b01/b03.
		if st.Packets != 5 || st.Bytes != 155 || st.Drops != 3 ||
			st.BacklogPackets != 4 || st.BacklogBytes != 124 ||
			st.Reason["aqm_drop"] != 3 || st.Reason["flow_full"] != 0 ||
			st.Reason["queue_full"] != 0 || st.Reason["flow_table_full"] != 0 ||
			len(st.Reason) != 1 {
			t.Fatalf("%s stats = %+v, want 5 packets/155B/3 aqm_drop/4 backlog", name, st)
		}
	}
	if snap := eng.Snapshot(); snap.Global.Drops != 3 || snap.Ifaces[0].Counters.Drops != 3 {
		t.Fatalf("forward drops = global %d iface0 %d, want 3/3",
			snap.Global.Drops, snap.Ifaces[0].Counters.Drops)
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
