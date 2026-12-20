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

// p64IPv6UDP builds a pooled 51-byte IPv6/UDP packet (40 IPv6 + 8 UDP + 3
// payload bytes) with the given DSCP/ECN traffic class. The UDP checksum uses
// the IPv6 pseudo-header, so a zero result is encoded as 0xffff.
func p64IPv6UDP(t *testing.T, pool *pkt.Pool, src, dst netip.Addr, srcPort uint16, payload string, dscp, ecn uint8) *pkt.Buffer {
	t.Helper()
	raw := buildIPv6UDP(
		netip.AddrPortFrom(src, srcPort),
		netip.AddrPortFrom(dst, 5353), []byte(payload)).Bytes()
	if len(raw) != p64PacketLen {
		t.Fatalf("IPv6/UDP packet length = %d, want %d", len(raw), p64PacketLen)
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

// p64PacketLen is the wire length of every p64IPv6UDP packet: 40 IPv6 + 8 UDP
// + 3 payload bytes.
const p64PacketLen = 51

// p64Want is one expected egress write on the IPv6 threshold-ECN path.
type p64Want struct {
	srcPort uint16
	payload string
	dscp    uint8
	ecn     uint8
}

// p64AssertIPv6Writes pins the wire shape of every IPv6/UDP packet the engine
// wrote: 49 bytes, hop limit decremented to 63, preserved addresses/DSCP and
// the expected ECN codepoint in both the parsed header and the raw traffic
// class bits, a valid UDP pseudo-header checksum and the original payload.
func p64AssertIPv6Writes(t *testing.T, writes [][]byte, src, dst netip.Addr, want []p64Want) {
	t.Helper()
	if len(writes) != len(want) {
		t.Fatalf("writes = %d, want %d", len(writes), len(want))
	}
	for i, w := range want {
		raw := writes[i]
		if len(raw) != p64PacketLen {
			t.Fatalf("write[%d] length = %d, want %d", i, len(raw), p64PacketLen)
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

// p64AssertQueueSnapshots requires the live queue, the stats.Collector and the
// engine snapshot to agree exactly on a threshold-ECN IPv6 queue.
func p64AssertQueueSnapshots(t *testing.T, name string, st queue.Stats, packets uint64, marks uint64, backlog int) {
	t.Helper()
	if st.Packets != packets || st.Bytes != packets*p64PacketLen || st.Drops != 0 ||
		st.ECNMarks != marks || st.BacklogPackets != backlog || st.BacklogBytes != backlog*p64PacketLen ||
		len(st.Reason) != 0 {
		t.Fatalf("%s stats = %+v, want %d packets/%dB/0 drops/%d marks/backlog %d only",
			name, st, packets, packets*p64PacketLen, marks, backlog)
	}
}

// TestContractFairECNThresholdIPv6ForwardRunAndStats fixes the config ->
// registry -> forward.Engine.Run boundary for flow-fair threshold ECN marking
// on IPv6. The shared ecn_threshold=4 and flow_ecn_threshold=2 combination is
// exercised over the IPv6 traffic-class field, which has no header checksum:
// an immediate ECT(0) packet drains below both thresholds untouched, then five
// queued packets (flow A three, flow B two) drain in DRR order A1/B1/A2/B2/A3
// at the exact virtual-clock deadlines. A1 and B1 are marked by the shared
// threshold alone, A2 by the per-flow threshold after the shared count falls
// below 4, and B2 (ECT(0)) plus A3 (Not-ECT) drain below both thresholds
// unchanged. Queue, collector and engine snapshots agree on three marks, and
// Close releases every pooled buffer.
func TestContractFairECNThresholdIPv6ForwardRunAndStats(t *testing.T) {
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
    limit: 5
    raw:
      rate: "800"
      burst: "53b"
      flows: "2"
      quantum: "51"
      ecn_threshold: "4"
      flow_ecn_threshold: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.FairKind ||
		cfg.Queues[0].Limit != 5 || cfg.Queues[0].Raw["burst"] != "53b" ||
		cfg.Queues[0].Raw["quantum"] != "51" ||
		cfg.Queues[0].Raw["ecn_threshold"] != "4" ||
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
	ingest := func(srcPort uint16, payload string, dscp, ecn uint8) {
		t.Helper()
		if v := eng.Ingest(0, p64IPv6UDP(t, pool, src, dst, srcPort, payload, dscp, ecn), clk.Now()); v != forward.VerdictForward {
			t.Fatalf("Ingest payload=%q verdict = %v, want VerdictForward", payload, v)
		}
		q.waitResult(t, queue.ResultQueued)
	}

	// The empty queue gives this immediate flow C packet counts 1/1, below the
	// shared threshold 4 and the per-flow threshold 2: ECT(0) is preserved.
	ingest(40000, "i01", 46, 2)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after immediate Ingest = %d, want 1", got)
	}

	// Flow A (port 40001) queues three packets, flow B (port 40002) two.
	// Interleaved arrival fixes the DRR ring A then B; quantum 51 sends one
	// 51-byte packet per flow per visit, so the order is A1, B1, A2, B2, A3.
	// Counts at dequeue are (total, selected flow): (5,3), (4,2), (3,2),
	// (2,1), (1,1).
	ingest(40001, "a01", 10, 2) // flow A ECT(0)
	ingest(40002, "b01", 46, 1) // flow B ECT(1)
	ingest(40001, "a02", 34, 1) // flow A ECT(1)
	ingest(40002, "b02", 46, 2) // flow B ECT(0)
	ingest(40001, "a03", 0, 0)  // flow A Not-ECT
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	p64AssertQueueSnapshots(t, "fair before Run", fair.Stats(), 6, 0, 5)
	p64AssertQueueSnapshots(t, "collector before Run", collector.Snapshot().Queues[1], 6, 0, 5)
	p64AssertQueueSnapshots(t, "engine before Run", eng.Snapshot().Queues[1], 6, 0, 5)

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
	advance(490*time.Millisecond, 1, "A1 write at 490ms", true)
	advance(510*time.Millisecond, 2, "B1 write 510ms after A1", true)
	advance(510*time.Millisecond, 3, "A2 write 510ms after B1", true)
	advance(510*time.Millisecond, 4, "B2 write 510ms after A2", true)
	advance(510*time.Millisecond, 5, "A3 write 510ms after B2", false)
	time.Sleep(5 * time.Millisecond)

	p64AssertIPv6Writes(t, dev1.written(), src, dst, []p64Want{
		{40000, "i01", 46, 2}, // immediate, below both thresholds: preserved
		{40001, "a01", 10, 3}, // (5,3): shared threshold -> CE
		{40002, "b01", 46, 3}, // (4,2): shared threshold -> CE
		{40001, "a02", 34, 3}, // (3,2): per-flow threshold alone -> CE
		{40002, "b02", 46, 2}, // (2,1): below both, ECT(0) preserved
		{40001, "a03", 0, 0},  // (1,1): below both, Not-ECT preserved
	})
	p64AssertQueueSnapshots(t, "fair after Run", fair.Stats(), 6, 3, 0)
	p64AssertQueueSnapshots(t, "collector after Run", collector.Snapshot().Queues[1], 6, 3, 0)
	p64AssertQueueSnapshots(t, "engine after Run", eng.Snapshot().Queues[1], 6, 3, 0)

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
	p64AssertQueueSnapshots(t, "engine after Close", eng.Snapshot().Queues[1], 6, 3, 0)
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

// TestContractPrioECNThresholdIPv6ForwardRunAndStats fixes the config ->
// registry -> forward.Engine.Run boundary for strict-priority threshold ECN
// marking on IPv6. With ecn_threshold=2 the immediate DSCP 46 ECT(0) packet
// drains at count 1 and stays ECT(0); four queued packets then drain in strict
// priority order h01/h02 (band 0, DSCP 46) before l01/l02 (band 1). h01 is
// marked CE at count 4, h02 is Not-ECT and stays 0, l01 is marked CE at count
// 2, and l02 drains at count 1 keeping ECT(1). Only the IPv6 traffic-class ECN
// bits change; DSCP, addresses, hop limit and UDP checksums are preserved.
func TestContractPrioECNThresholdIPv6ForwardRunAndStats(t *testing.T) {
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
      ecn_threshold: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.PrioKind ||
		cfg.Queues[0].Limit != 4 || cfg.Queues[0].Raw["bands"] != "2" ||
		cfg.Queues[0].Raw["dscp"] != "46=0" ||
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
	ingest := func(srcPort uint16, payload string, dscp, ecn uint8) {
		t.Helper()
		if v := eng.Ingest(0, p64IPv6UDP(t, pool, src, dst, srcPort, payload, dscp, ecn), clk.Now()); v != forward.VerdictForward {
			t.Fatalf("Ingest payload=%q verdict = %v, want VerdictForward", payload, v)
		}
		q.waitResult(t, queue.ResultQueued)
	}

	// Immediate band-0 packet: count 1 < 2, so ECT(0) is preserved.
	ingest(40000, "i01", 46, 2)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after immediate Ingest = %d, want 1", got)
	}
	// Two band-0 packets (DSCP 46) and two band-1 packets (DSCP 10/34).
	// Arrival order is h01, l01, h02, l02, but strict priority must emit
	// h01, h02, l01, l02. Counts at dequeue are 4, 3, 2, 1.
	ingest(40001, "h01", 46, 2) // band 0 ECT(0)
	ingest(40002, "l01", 10, 1) // band 1 ECT(1)
	ingest(40003, "h02", 46, 0) // band 0 Not-ECT
	ingest(40004, "l02", 34, 1) // band 1 ECT(1)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	p64AssertQueueSnapshots(t, "prio before Run", prio.Stats(), 5, 0, 4)
	p64AssertQueueSnapshots(t, "collector before Run", collector.Snapshot().Queues[1], 5, 0, 4)
	p64AssertQueueSnapshots(t, "engine before Run", eng.Snapshot().Queues[1], 5, 0, 4)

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
	advance(490*time.Millisecond, 1, "h01 write at 490ms", true)
	advance(510*time.Millisecond, 2, "h02 write 510ms after h01", true)
	advance(510*time.Millisecond, 3, "l01 write 510ms after h02", true)
	advance(510*time.Millisecond, 4, "l02 write 510ms after l01", false)
	time.Sleep(5 * time.Millisecond)

	p64AssertIPv6Writes(t, dev1.written(), src, dst, []p64Want{
		{40000, "i01", 46, 2}, // immediate, count 1 < 2: ECT(0) preserved
		{40001, "h01", 46, 3}, // count 4 >= 2: ECT(0) -> CE
		{40003, "h02", 46, 0}, // count 3 >= 2 but Not-ECT: unchanged
		{40002, "l01", 10, 3}, // count 2 >= 2: ECT(1) -> CE
		{40004, "l02", 34, 1}, // count 1 < 2: ECT(1) preserved
	})
	p64AssertQueueSnapshots(t, "prio after Run", prio.Stats(), 5, 2, 0)
	p64AssertQueueSnapshots(t, "collector after Run", collector.Snapshot().Queues[1], 5, 2, 0)
	p64AssertQueueSnapshots(t, "engine after Run", eng.Snapshot().Queues[1], 5, 2, 0)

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
	p64AssertQueueSnapshots(t, "engine after Close", eng.Snapshot().Queues[1], 5, 2, 0)
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
