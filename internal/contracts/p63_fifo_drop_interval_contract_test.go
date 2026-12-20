package contracts_test

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/forward"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/trace"
)

// TestContractFIFODropIntervalForwardAndStats fixes the config -> registry ->
// forward.Engine boundary for the P62 FIFO `drop_interval` sampler. config.Parse
// accepts ecn_threshold=1/drop_threshold=2/drop_interval=2 on a limit=4 fifo and
// the registry constructs *fifo.FIFO with BatchDequeuer while rejecting every
// out-of-range or non-integer interval. With the queue pre-filled to the drop
// threshold, AQM candidates alternate deterministically: odd candidates are
// rejected (Send -> ErrAQMDropped, Ingest -> VerdictDrop, no device write) and
// even candidates are admitted, then drained together with the pre-filled
// packets in FIFO order with ECT->CE marking. Stats agree across the queue,
// stats.Collector and the engine snapshot, and forward.drop(reason=aqm) is
// recorded once per rejected candidate on the rejecting interface.
func TestContractFIFODropIntervalForwardAndStats(t *testing.T) {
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
    kind: fifo
    limit: 4
    raw:
      ecn_threshold: "1"
      drop_threshold: "2"
      drop_interval: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != fifo.Kind ||
		cfg.Queues[0].Raw["drop_interval"] != "2" {
		t.Fatalf("parsed queues = %+v", cfg.Queues)
	}
	pool := pkt.NewPool(65535)
	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}
	qc := cfg.Queues[0]
	discipline, err := reg.New(queue.Config{Kind: qc.Kind, Limit: qc.Limit, Raw: qc.Raw, Pool: pool})
	if err != nil {
		t.Fatalf("registry New(fifo): %v", err)
	}
	q, ok := discipline.(*fifo.FIFO)
	if !ok {
		t.Fatalf("registry New(fifo) = %T, want *fifo.FIFO", discipline)
	}
	if _, ok := discipline.(queue.BatchDequeuer); !ok {
		t.Fatalf("registry New(fifo) = %T does not implement BatchDequeuer", discipline)
	}
	for _, bad := range []string{"0", "-1", "65536", "x", "", "  "} {
		_, err := reg.New(queue.Config{
			Kind: fifo.Kind, Limit: 4, Pool: pool,
			Raw: map[string]string{"drop_threshold": "2", "drop_interval": bad},
		})
		if !errors.Is(err, queue.ErrInvalidConfig) {
			t.Fatalf("registry New(drop_interval=%q) = %v, want ErrInvalidConfig", bad, err)
		}
	}

	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	collector := stats.NewCollector()
	eng, err := forward.New(cfg, forward.Dependencies{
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

	prefill := func(payload string, srcPort uint16) {
		t.Helper()
		if got := q.Enqueue(p60PooledUDP(t, pool, srcPort, 5353, payload, 10, 2), 1); got != queue.ResultQueued {
			t.Fatalf("prefill %s Enqueue = %v, want ResultQueued", payload, got)
		}
	}

	// Phase A: two pre-filled packets reach drop_threshold=2, so the first
	// AQM candidate (counter 1, odd) is rejected by Send.
	prefill("q01", 40000)
	prefill("q02", 40001)
	if err := eng.Send(p60PooledUDP(t, pool, 40002, 5353, "c01", 46, 2), 1); !errors.Is(err, forward.ErrAQMDropped) || errors.Is(err, forward.ErrEgressFull) {
		t.Fatalf("Send first AQM candidate = %v, want ErrAQMDropped (not ErrEgressFull)", err)
	}
	if got := len(dev1.written()); got != 0 {
		t.Fatalf("writes after rejected candidate = %d, want 0", got)
	}

	// Phase B: the second candidate (counter 2, even) is admitted and the
	// whole queue drains in FIFO order, marking every ECT packet CE because
	// ecn_threshold=1.
	if v := eng.Ingest(0, p60PooledUDP(t, pool, 40003, 5353, "c02", 46, 2), 1); v != forward.VerdictForward {
		t.Fatalf("Ingest admitted candidate verdict = %v, want VerdictForward", v)
	}
	p61AssertWrites(t, dev1.written(), []p61WriteWant{
		{40000, "q01", 64, 10, 3},
		{40001, "q02", 64, 10, 3},
		{40003, "c02", 63, 46, 3},
	})
	for name, st := range map[string]queue.Stats{
		"queue":     q.Stats(),
		"collector": collector.Snapshot().Queues[1],
		"engine":    eng.Snapshot().Queues[1],
	} {
		if st.Packets != 3 || st.Bytes != 93 || st.Drops != 1 || st.ECNMarks != 3 ||
			st.BacklogPackets != 0 || st.BacklogBytes != 0 ||
			st.Reason["aqm_drop"] != 1 || len(st.Reason) != 1 {
			t.Fatalf("%s stats after first pair = %+v, want 3 packets/93B/1 drop/3 marks/aqm_drop=1", name, st)
		}
	}

	// Phase C: re-fill to the threshold; the third candidate (counter 3, odd)
	// is rejected through Ingest and therefore attributed to ingress iface 0.
	prefill("q03", 40004)
	prefill("q04", 40005)
	if v := eng.Ingest(0, p60PooledUDP(t, pool, 40006, 5353, "c03", 0, 0), 2); v != forward.VerdictDrop {
		t.Fatalf("Ingest third candidate verdict = %v, want VerdictDrop", v)
	}
	if got := len(dev1.written()); got != 3 {
		t.Fatalf("writes after second rejected candidate = %d, want 3", got)
	}

	// Phase D: the fourth candidate (counter 4, even) is admitted and drains
	// with the two pre-filled packets.
	if err := eng.Send(p60PooledUDP(t, pool, 40007, 5353, "c04", 34, 1), 2); err != nil {
		t.Fatalf("Send fourth AQM candidate = %v, want nil", err)
	}
	writes := dev1.written()
	if len(writes) != 6 {
		t.Fatalf("total writes = %d, want 6", len(writes))
	}
	// Locally generated Send traffic keeps TTL 64 (only Ingest decrements),
	// while the two pre-filled packets were enqueued with TTL 64 as well.
	p61AssertWrites(t, writes[3:], []p61WriteWant{
		{40004, "q03", 64, 10, 3},
		{40005, "q04", 64, 10, 3},
		{40007, "c04", 64, 34, 3},
	})

	post := eng.Snapshot()
	if post.Global.Drops != 2 || post.Ifaces[0].Counters.Drops != 1 || post.Ifaces[1].Counters.Drops != 1 {
		t.Fatalf("forward drops = global %d iface0 %d iface1 %d, want 2/1/1",
			post.Global.Drops, post.Ifaces[0].Counters.Drops, post.Ifaces[1].Counters.Drops)
	}
	for name, st := range map[string]queue.Stats{
		"queue":     q.Stats(),
		"collector": collector.Snapshot().Queues[1],
		"engine":    post.Queues[1],
	} {
		if st.Packets != 6 || st.Bytes != 186 || st.Drops != 2 || st.ECNMarks != 6 ||
			st.BacklogPackets != 0 || st.BacklogBytes != 0 ||
			st.Reason["aqm_drop"] != 2 || st.Reason["queue_full"] != 0 || len(st.Reason) != 1 {
			t.Fatalf("%s stats after sampled AQM = %+v, want 6 packets/186B/2 drops/6 marks/aqm_drop=2", name, st)
		}
	}
	dropByIface := map[string]int{}
	for _, ev := range tr.Snapshot() {
		if ev.Name != "forward.drop" {
			continue
		}
		if fmt.Sprint(ev.KV["reason"]) != "aqm" || fmt.Sprint(ev.KV["bytes"]) != "31" {
			t.Fatalf("forward.drop kv = %+v, want reason=aqm bytes=31", ev.KV)
		}
		dropByIface[fmt.Sprint(ev.KV["ifindex"])]++
	}
	if fmt.Sprint(dropByIface) != fmt.Sprint(map[string]int{"0": 1, "1": 1}) {
		t.Fatalf("forward.drop ifindex counts = %v, want map[0:1 1:1]", dropByIface)
	}

	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
