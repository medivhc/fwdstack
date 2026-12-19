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

func p60PooledUDP(t *testing.T, pool *pkt.Pool, srcPort, dstPort uint16, payload string, dscp, ecn uint8) *pkt.Buffer {
	t.Helper()
	b := p55PooledUDP(t, pool,
		netip.AddrPortFrom(netip.MustParseAddr("10.0.0.2"), srcPort),
		netip.AddrPortFrom(netip.MustParseAddr("10.0.1.2"), dstPort), []byte(payload))
	b.B[1] = dscp<<2 | ecn
	ip.UpdateChecksum(b.B[:b.Len], ip.Info{Version: ip.V4, IHL: 20})
	return b
}

type p60WriteWant struct {
	srcPort uint16
	payload string
	dscp    uint8
}

func p60AssertWrites(t *testing.T, writes [][]byte, want []p60WriteWant) {
	t.Helper()
	if len(writes) != len(want) {
		t.Fatalf("writes = %d, want %d", len(writes), len(want))
	}
	for i, w := range want {
		raw := writes[i]
		if len(raw) != 31 {
			t.Fatalf("write[%d] length = %d, want 31", i, len(raw))
		}
		info, err := ip.Parse(raw)
		if err != nil {
			t.Fatalf("parse write[%d]: %v", i, err)
		}
		if info.Version != ip.V4 || info.Proto != protoUDP || info.TTL != 63 ||
			info.Src.String() != "10.0.0.2" || info.Dst.String() != "10.0.1.2" ||
			info.DSCP != w.dscp {
			t.Fatalf("write[%d] header = %+v, want dscp %d", i, info, w.dscp)
		}
		if !ip.ValidateChecksum(raw, info) {
			t.Fatalf("write[%d] IPv4 checksum invalid", i)
		}
		l4 := raw[info.L4Off : info.L4Off+info.L4Len]
		if binary.BigEndian.Uint16(l4[0:2]) != w.srcPort ||
			ip.L4Checksum(info.Src, info.Dst, protoUDP, l4) != 0 ||
			string(l4[8:]) != w.payload {
			t.Fatalf("write[%d] udp src=%d payload=%q, want src=%d payload=%q", i,
				binary.BigEndian.Uint16(l4[0:2]), l4[8:], w.srcPort, w.payload)
		}
	}
}

func p60AssertQueueStats(t *testing.T, st queue.Stats, packets, drops uint64, backlog int, aqm uint64) {
	t.Helper()
	if st.Packets != packets || st.Bytes != packets*31 || st.Drops != drops ||
		st.BacklogPackets != backlog || st.BacklogBytes != backlog*31 ||
		st.Reason["aqm_drop"] != aqm || st.Reason["queue_full"] != 0 ||
		st.Reason["flow_full"] != 0 || st.Reason["flow_table_full"] != 0 ||
		st.Reason["exceeds_burst"] != 0 || len(st.Reason) != 1 {
		t.Fatalf("queue stats = %+v, want %d packets/%dB/%d drops/backlog %d/aqm_drop %d only",
			st, packets, packets*31, drops, backlog, aqm)
	}
}

// TestContractShaperAQMDropThresholdForwardRunAndStats fixes the
// config -> registry -> forward.Engine direct/Run -> stats boundary for shaper
// early AQM drops. The first packet passes immediately; two later packets fill
// the queue to the drop_threshold of 2; the next Ingest is consumed with
// VerdictDrop and recorded once as aqm_drop/forward drop without touching the
// egress device. The two queued packets then drain at the exact virtual-clock
// deadline, and Close leaves zero backlog and a balanced pool.
func TestContractShaperAQMDropThresholdForwardRunAndStats(t *testing.T) {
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
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.Kind ||
		cfg.Queues[0].Raw["drop_threshold"] != "2" {
		t.Fatalf("parsed shaper queue config = %+v", cfg.Queues)
	}
	clk := clock.NewVirtualClock(1_000)
	pool := pkt.NewPool(65535)
	collector := stats.NewCollector()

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

	ingest := func(srcPort uint16, payload string, want forward.Verdict, wantRes queue.Result) {
		t.Helper()
		if v := eng.Ingest(0, p60PooledUDP(t, pool, srcPort, 5353, payload, 0, 0), clk.Now()); v != want {
			t.Fatalf("Ingest %q verdict = %v, want %v", payload, v, want)
		}
		q.waitResult(t, wantRes)
	}
	ingest(40000, "p01", forward.VerdictForward, queue.ResultQueued) // immediate write
	ingest(40001, "p02", forward.VerdictForward, queue.ResultQueued) // count 1
	ingest(40002, "p03", forward.VerdictForward, queue.ResultQueued) // count 2
	ingest(40003, "p04", forward.VerdictDrop, queue.ResultAQMDropped)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	p60AssertQueueStats(t, shaped.Stats(), 3, 1, 2, 1)
	p60AssertQueueStats(t, collector.Snapshot().Queues[1], 3, 1, 2, 1)
	p60AssertQueueStats(t, eng.Snapshot().Queues[1], 3, 1, 2, 1)
	if snap := eng.Snapshot(); snap.Global.Drops != 1 || snap.Global.Packets != 4 ||
		snap.Ifaces[0].Counters.Drops != 1 || snap.Ifaces[1].Counters.Drops != 0 {
		t.Fatalf("forward before Run = global %+v ifaces %+v", snap.Global, snap.Ifaces)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx) }()
	select {
	case <-q.armed:
	case <-time.After(2 * time.Second):
		t.Fatal("egress loop did not arm a shaper deadline")
	}
	clk.Advance(269_999_999 * time.Nanosecond)
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes 1ns before deadline = %d, want 1", got)
	}
	clk.Advance(time.Nanosecond)
	p55WaitFor(t, "p02 write at 270ms", func() bool { return len(dev1.written()) == 2 })
	clk.Advance(309_999_999 * time.Nanosecond)
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 2 {
		t.Fatalf("writes 1ns before second deadline = %d, want 2", got)
	}
	clk.Advance(time.Nanosecond)
	p55WaitFor(t, "p03 write 310ms after p02", func() bool { return len(dev1.written()) == 3 })
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 3 {
		t.Fatalf("writes after AQM drop and drain = %d, want 3", got)
	}
	p60AssertWrites(t, dev1.written(), []p60WriteWant{
		{40000, "p01", 0}, {40001, "p02", 0}, {40002, "p03", 0},
	})
	p60AssertQueueStats(t, shaped.Stats(), 3, 1, 0, 1)
	p60AssertQueueStats(t, collector.Snapshot().Queues[1], 3, 1, 0, 1)
	p60AssertQueueStats(t, eng.Snapshot().Queues[1], 3, 1, 0, 1)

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
	p60AssertQueueStats(t, eng.Snapshot().Queues[1], 3, 1, 0, 1)
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

// TestContractFairAQMDropThresholdForwardRunAndStats fixes the fair queue AQM
// boundary: shared drop_threshold=3 and per-flow flow_drop_threshold=2. A
// fourth packet for an existing flow is dropped by the per-flow threshold
// while the shared count is below its threshold; a second flow fills the
// shared queue to 3, and its next packet is dropped by the shared threshold
// (not flow_full/flow_table_full). Accepted packets drain in DRR order at
// exact virtual-clock deadlines with forward/queue stats recording only
// aqm_drop.
func TestContractFairAQMDropThresholdForwardRunAndStats(t *testing.T) {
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
      flow_limit: "4"
      drop_threshold: "3"
      flow_drop_threshold: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.FairKind ||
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

	ingest := func(srcPort uint16, payload string, want forward.Verdict, wantRes queue.Result) {
		t.Helper()
		if v := eng.Ingest(0, p60PooledUDP(t, pool, srcPort, 5353, payload, 0, 0), clk.Now()); v != want {
			t.Fatalf("Ingest %q verdict = %v, want %v", payload, v, want)
		}
		q.waitResult(t, wantRes)
	}
	ingest(40001, "a01", forward.VerdictForward, queue.ResultQueued) // immediate, flow A gone
	ingest(40001, "a02", forward.VerdictForward, queue.ResultQueued) // A count 1
	ingest(40001, "a03", forward.VerdictForward, queue.ResultQueued) // A flow count 2
	ingest(40001, "a04", forward.VerdictDrop, queue.ResultAQMDropped)
	ingest(40002, "b01", forward.VerdictForward, queue.ResultQueued) // shared count 3
	ingest(40002, "b02", forward.VerdictDrop, queue.ResultAQMDropped)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	p60AssertQueueStats(t, collector.Snapshot().Queues[1], 4, 2, 3, 2)
	p60AssertQueueStats(t, eng.Snapshot().Queues[1], 4, 2, 3, 2)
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
	advance(270*time.Millisecond, 1, "a02 write at 270ms")
	advance(310*time.Millisecond, 2, "b01 write 310ms after a02")
	advance(310*time.Millisecond, 3, "a03 write 310ms after b01")
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 4 {
		t.Fatalf("writes after fair drain = %d, want 4", got)
	}
	p60AssertWrites(t, dev1.written(), []p60WriteWant{
		{40001, "a01", 0}, {40001, "a02", 0}, {40002, "b01", 0}, {40001, "a03", 0},
	})
	p60AssertQueueStats(t, collector.Snapshot().Queues[1], 4, 2, 0, 2)
	p60AssertQueueStats(t, eng.Snapshot().Queues[1], 4, 2, 0, 2)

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
	p60AssertQueueStats(t, eng.Snapshot().Queues[1], 4, 2, 0, 2)
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

// TestContractPrioAQMDropThresholdForwardRunAndStats fixes the prio queue AQM
// boundary: shared drop_threshold=2 drops packets in any band once the queue
// already holds two packets, even high-priority ones. Accepted low/high
// packets still drain in strict priority order at exact virtual-clock
// deadlines, with only aqm_drop recorded in forward and queue stats.
func TestContractPrioAQMDropThresholdForwardRunAndStats(t *testing.T) {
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
      drop_threshold: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.PrioKind ||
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
	ingest := func(srcPort uint16, payload string, dscp uint8, want forward.Verdict, wantRes queue.Result) {
		t.Helper()
		if v := eng.Ingest(0, p60PooledUDP(t, pool, srcPort, 5353, payload, dscp, 0), clk.Now()); v != want {
			t.Fatalf("Ingest %q verdict = %v, want %v", payload, v, want)
		}
		q.waitResult(t, wantRes)
	}
	ingest(40000, "h01", 46, forward.VerdictForward, queue.ResultQueued) // immediate
	ingest(40001, "l01", 0, forward.VerdictForward, queue.ResultQueued)  // count 1
	ingest(40002, "h02", 46, forward.VerdictForward, queue.ResultQueued) // count 2
	ingest(40003, "h03", 46, forward.VerdictDrop, queue.ResultAQMDropped)
	ingest(40004, "l02", 0, forward.VerdictDrop, queue.ResultAQMDropped)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	p60AssertQueueStats(t, collector.Snapshot().Queues[1], 3, 2, 2, 2)
	p60AssertQueueStats(t, eng.Snapshot().Queues[1], 3, 2, 2, 2)
	if snap := eng.Snapshot(); snap.Global.Drops != 2 || snap.Global.Packets != 5 ||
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
	advance(270*time.Millisecond, 1, "h02 write at 270ms")
	advance(310*time.Millisecond, 2, "l01 write 310ms after h02")
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 3 {
		t.Fatalf("writes after prio drain = %d, want 3", got)
	}
	p60AssertWrites(t, dev1.written(), []p60WriteWant{
		{40000, "h01", 46}, {40002, "h02", 46}, {40001, "l01", 0},
	})
	p60AssertQueueStats(t, collector.Snapshot().Queues[1], 3, 2, 0, 2)
	p60AssertQueueStats(t, eng.Snapshot().Queues[1], 3, 2, 0, 2)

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
	p60AssertQueueStats(t, eng.Snapshot().Queues[1], 3, 2, 0, 2)
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
