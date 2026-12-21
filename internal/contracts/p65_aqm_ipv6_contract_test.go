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

// p65IPv6UDP builds a pooled 51-byte IPv6/UDP packet (40 IPv6 + 8 UDP + 3
// payload bytes) with the given DSCP/ECN traffic class. The size matches the
// P64 IPv6 contract packets so token-bucket deadlines stay uniform.
func p65IPv6UDP(t *testing.T, pool *pkt.Pool, src, dst netip.Addr, srcPort uint16, payload string, dscp, ecn uint8) *pkt.Buffer {
	t.Helper()
	raw := buildIPv6UDP(
		netip.AddrPortFrom(src, srcPort),
		netip.AddrPortFrom(dst, 5353), []byte(payload)).Bytes()
	if len(raw) != p65PacketLen {
		t.Fatalf("IPv6/UDP packet length = %d, want %d", len(raw), p65PacketLen)
	}
	tc := dscp<<2 | ecn
	raw[0] = (raw[0] & 0xf0) | tc>>4
	raw[1] = tc<<4 | (raw[1] & 0x0f)
	b := pool.Get()
	if b == nil {
		t.Fatal("pool.Get returned nil")
	}
	copy(b.B, raw)
	b.Len = len(raw)
	return b
}

// p65PacketLen is the wire length of every p65IPv6UDP packet: 40 IPv6 + 8 UDP
// + 3 payload bytes.
const p65PacketLen = 51

// p65Want is one expected egress write on an IPv6 AQM datapath.
type p65Want struct {
	srcPort uint16
	payload string
	dscp    uint8
	ecn     uint8
}

// p65AssertIPv6Writes pins the wire shape of every IPv6/UDP packet the engine
// wrote: 51 bytes, hop limit decremented to 63, preserved addresses/DSCP and
// the expected ECN codepoint in both the parsed header and the raw traffic
// class bits, a valid UDP pseudo-header checksum and the original payload.
func p65AssertIPv6Writes(t *testing.T, writes [][]byte, src, dst netip.Addr, want []p65Want) {
	t.Helper()
	if len(writes) != len(want) {
		t.Fatalf("writes = %d, want %d", len(writes), len(want))
	}
	for i, w := range want {
		raw := writes[i]
		if len(raw) != p65PacketLen {
			t.Fatalf("write[%d] length = %d, want %d", i, len(raw), p65PacketLen)
		}
		info, err := ip.Parse(raw)
		if err != nil {
			t.Fatalf("parse write[%d]: %v", i, err)
		}
		if info.Version != ip.V6 || info.Proto != protoUDP || info.TTL != 63 ||
			info.Src != src || info.Dst != dst ||
			info.DSCP != w.dscp || info.ECN != w.ecn {
			t.Fatalf("write[%d] header = %+v, want dscp=%d ecn=%d", i, info, w.dscp, w.ecn)
		}
		if got := (raw[1] >> 4) & 0x03; got != w.ecn {
			t.Fatalf("write[%d] IPv6 traffic-class ECN bits = %d, want %d", i, got, w.ecn)
		}
		l4 := raw[info.L4Off : info.L4Off+info.L4Len]
		if binary.BigEndian.Uint16(l4[0:2]) != w.srcPort ||
			binary.BigEndian.Uint16(l4[2:4]) != 5353 ||
			ip.L4Checksum(info.Src, info.Dst, protoUDP, l4) != 0 ||
			string(l4[8:]) != w.payload {
			t.Fatalf("write[%d] udp = src %d dst %d payload %q, want %+v", i,
				binary.BigEndian.Uint16(l4[0:2]), binary.BigEndian.Uint16(l4[2:4]), l4[8:], w)
		}
	}
}

// p65AssertQueueAQM requires the live queue, the stats.Collector and the
// engine snapshot to agree exactly on an IPv6 AQM queue: accepted packets,
// aqm_drop-only reasons, no ECN marks and the expected backlog.
func p65AssertQueueAQM(t *testing.T, name string, st queue.Stats, packets, drops uint64, backlog int) {
	t.Helper()
	if st.Packets != packets || st.Bytes != packets*p65PacketLen || st.Drops != drops ||
		st.ECNMarks != 0 || st.BacklogPackets != backlog ||
		st.BacklogBytes != backlog*p65PacketLen ||
		st.Reason["aqm_drop"] != drops || st.Reason["queue_full"] != 0 ||
		st.Reason["flow_full"] != 0 || st.Reason["flow_table_full"] != 0 ||
		st.Reason["exceeds_burst"] != 0 || len(st.Reason) != 1 {
		t.Fatalf("%s stats = %+v, want %d packets/%dB/%d aqm drops/backlog %d only",
			name, st, packets, packets*p65PacketLen, drops, backlog)
	}
}

// TestContractFairAQMThresholdIPv6ForwardRunAndStats fixes the
// config -> registry -> forward.Engine.Run boundary for flow-fair AQM early
// drops on IPv6. Shared drop_threshold=3 and per-flow flow_drop_threshold=2
// (flow_limit=4) are exercised over the IPv6 header, which has no header
// checksum. Flow A's third queued packet is rejected by the per-flow threshold
// while the shared count is 2; flow B fills the shared queue to 3 and its next
// packet is rejected by the shared threshold (not flow_full/flow_table_full).
// Accepted packets drain in DRR order at the exact virtual-clock deadlines,
// queue/collector/engine snapshots agree on two aqm_drop reasons and no ECN
// marks, and Close releases every pooled buffer.
func TestContractFairAQMThresholdIPv6ForwardRunAndStats(t *testing.T) {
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
		cfg.Queues[0].Limit != 6 || cfg.Queues[0].Raw["burst"] != "53b" ||
		cfg.Queues[0].Raw["quantum"] != "51" ||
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
	ingest := func(srcPort uint16, payload string, want forward.Verdict, wantRes queue.Result) {
		t.Helper()
		if v := eng.Ingest(0, p65IPv6UDP(t, pool, src, dst, srcPort, payload, 0, 0), clk.Now()); v != want {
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
	p65AssertQueueAQM(t, "fair before Run", fair.Stats(), 4, 2, 3)
	p65AssertQueueAQM(t, "collector before Run", collector.Snapshot().Queues[1], 4, 2, 3)
	p65AssertQueueAQM(t, "engine before Run", eng.Snapshot().Queues[1], 4, 2, 3)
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
	// The 53-byte bucket sent the immediate 51-byte packet and left 2 bytes.
	// The first queued packet needs 49 B = 392 bits at 800 bit/s = 490 ms;
	// every later packet needs a full 51 B = 408 bits = 510 ms.
	advance(490*time.Millisecond, 1, "a02 write at 490ms")
	advance(510*time.Millisecond, 2, "b01 write 510ms after a02")
	advance(510*time.Millisecond, 3, "a03 write 510ms after b01")
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 4 {
		t.Fatalf("writes after fair drain = %d, want 4", got)
	}
	p65AssertIPv6Writes(t, dev1.written(), src, dst, []p65Want{
		{40001, "a01", 0, 0}, {40001, "a02", 0, 0}, {40002, "b01", 0, 0}, {40001, "a03", 0, 0},
	})
	p65AssertQueueAQM(t, "fair after Run", fair.Stats(), 4, 2, 0)
	p65AssertQueueAQM(t, "collector after Run", collector.Snapshot().Queues[1], 4, 2, 0)
	p65AssertQueueAQM(t, "engine after Run", eng.Snapshot().Queues[1], 4, 2, 0)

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
	p65AssertQueueAQM(t, "fair after Close", fair.Stats(), 4, 2, 0)
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

// TestContractPrioAQMThresholdIPv6ForwardRunAndStats fixes the prio queue AQM
// boundary on IPv6: shared drop_threshold=2 rejects packets in any band once
// the queue already holds two packets, including high-priority DSCP 46 traffic
// that would otherwise preempt the low band. Accepted low/high packets still
// drain in strict-priority order at exact virtual-clock deadlines, with only
// aqm_drop recorded in queue, collector and engine snapshots.
func TestContractPrioAQMThresholdIPv6ForwardRunAndStats(t *testing.T) {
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
		cfg.Queues[0].Limit != 4 || cfg.Queues[0].Raw["drop_threshold"] != "2" ||
		cfg.Queues[0].Raw["dscp"] != "46=0" ||
		cfg.Queues[0].Raw["default_band"] != "1" {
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
	ingest := func(srcPort uint16, payload string, dscp uint8, want forward.Verdict, wantRes queue.Result) {
		t.Helper()
		if v := eng.Ingest(0, p65IPv6UDP(t, pool, src, dst, srcPort, payload, dscp, 0), clk.Now()); v != want {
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
	p65AssertQueueAQM(t, "prio before Run", prio.Stats(), 3, 2, 2)
	p65AssertQueueAQM(t, "collector before Run", collector.Snapshot().Queues[1], 3, 2, 2)
	p65AssertQueueAQM(t, "engine before Run", eng.Snapshot().Queues[1], 3, 2, 2)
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
	advance(490*time.Millisecond, 1, "h02 write at 490ms")
	advance(510*time.Millisecond, 2, "l01 write 510ms after h02")
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 3 {
		t.Fatalf("writes after prio drain = %d, want 3", got)
	}
	p65AssertIPv6Writes(t, dev1.written(), src, dst, []p65Want{
		{40000, "h01", 46, 0}, {40002, "h02", 46, 0}, {40001, "l01", 0, 0},
	})
	p65AssertQueueAQM(t, "prio after Run", prio.Stats(), 3, 2, 0)
	p65AssertQueueAQM(t, "collector after Run", collector.Snapshot().Queues[1], 3, 2, 0)
	p65AssertQueueAQM(t, "engine after Run", eng.Snapshot().Queues[1], 3, 2, 0)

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
