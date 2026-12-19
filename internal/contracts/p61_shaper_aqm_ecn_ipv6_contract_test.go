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

// TestContractShaperAQMAndECNInterplayIPv6ForwardRunAndStats fixes the
// config -> registry -> forward.Engine.Run boundary where a shaper combines
// drop_threshold=2 and ecn_threshold=2. The immediate IPv6/UDP packet leaves
// ECT(0) untouched; a second ECT(0) packet and a third ECT(1) packet fill the
// queue to the AQM threshold; the fourth packet is rejected with
// ResultAQMDropped and VerdictDrop, records one aqm_drop/forward drop and is
// never written or ECN-marked. At the exact virtual-clock deadlines the first
// queued packet drains while count=2 and is marked CE, while the final packet
// drains at count=1 below the ECN threshold and keeps ECT(1). Queue, collector
// and engine snapshots agree on one ECN mark and one AQM drop, and Close
// balances the shared pool.
func TestContractShaperAQMAndECNInterplayIPv6ForwardRunAndStats(t *testing.T) {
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
    kind: shaper
    limit: 3
    raw:
      rate: "800"
      burst: "53b"
      ecn_threshold: "2"
      drop_threshold: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.Kind ||
		cfg.Queues[0].Limit != 3 || cfg.Queues[0].Raw["rate"] != "800" ||
		cfg.Queues[0].Raw["burst"] != "53b" ||
		cfg.Queues[0].Raw["ecn_threshold"] != "2" ||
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

	srcAddr := netip.MustParseAddr("2001:db8:1::2")
	dstAddr := netip.MustParseAddr("2001:db8:2::2")
	ingest := func(srcPort uint16, payload string, dscp, ecn uint8, want forward.Verdict, wantRes queue.Result) {
		t.Helper()
		raw := buildIPv6UDP(
			netip.AddrPortFrom(srcAddr, srcPort),
			netip.AddrPortFrom(dstAddr, 5353), []byte(payload)).Bytes()
		if len(raw) != 49 {
			t.Fatalf("IPv6/UDP packet length = %d, want 49", len(raw))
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
		if got := eng.Ingest(0, b, clk.Now()); got != want {
			t.Fatalf("Ingest payload=%q verdict = %v, want %v", payload, got, want)
		}
		q.waitResult(t, wantRes)
	}

	ingest(40000, "i", 46, 2, forward.VerdictForward, queue.ResultQueued)  // immediate, count 1 < 2
	ingest(40001, "a", 10, 2, forward.VerdictForward, queue.ResultQueued)  // queued count 1
	ingest(40002, "b", 34, 1, forward.VerdictForward, queue.ResultQueued)  // queued count 2
	ingest(40003, "c", 46, 1, forward.VerdictDrop, queue.ResultAQMDropped) // rejected, not marked
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}
	p61AssertQueueStats := func(st queue.Stats, packets uint64, drops, marks, aqm uint64, backlog int) {
		t.Helper()
		if st.Packets != packets || st.Bytes != packets*49 || st.Drops != drops ||
			st.ECNMarks != marks || st.BacklogPackets != backlog || st.BacklogBytes != backlog*49 ||
			st.Reason["aqm_drop"] != aqm || st.Reason["queue_full"] != 0 ||
			st.Reason["exceeds_burst"] != 0 || len(st.Reason) != 1 {
			t.Fatalf("queue stats = %+v, want %d packets/%dB/%d drops/%d marks/backlog %d/aqm %d only",
				st, packets, packets*49, drops, marks, backlog, aqm)
		}
	}
	p61AssertQueueStats(shaped.Stats(), 3, 1, 0, 1, 2)
	p61AssertQueueStats(collector.Snapshot().Queues[1], 3, 1, 0, 1, 2)
	p61AssertQueueStats(eng.Snapshot().Queues[1], 3, 1, 0, 1, 2)
	if snap := eng.Snapshot(); snap.Global.Packets != 4 || snap.Global.Drops != 1 ||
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
	// The 53-byte bucket sends the immediate 49-byte packet and leaves 4 B.
	// The first queued packet needs 45 B = 360 bits at 800 bit/s = 450 ms;
	// the next packet needs a full 49 B = 392 bits = 490 ms.
	advance(450*time.Millisecond, 1, "queued ECT(0) packet at 450ms", true)
	advance(490*time.Millisecond, 2, "final ECT(1) packet at 490ms", false)
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 3 {
		t.Fatalf("writes after drain = %d, want 3 (rejected packet must not write)", got)
	}

	wantWrites := []struct {
		srcPort uint16
		payload string
		dscp    uint8
		ecn     uint8
	}{
		{40000, "i", 46, 2}, // immediate, count 1 < 2: ECT(0) preserved
		{40001, "a", 10, 3}, // drained at count 2 >= 2: ECT(0) -> CE
		{40002, "b", 34, 1}, // drained at count 1 < 2: ECT(1) preserved
	}
	writes := dev1.written()
	for i, want := range wantWrites {
		if len(writes[i]) != 49 {
			t.Fatalf("write[%d] length = %d, want 49", i, len(writes[i]))
		}
		info, err := ip.Parse(writes[i])
		if err != nil {
			t.Fatalf("parse write[%d]: %v", i, err)
		}
		if info.Version != ip.V6 || info.Proto != protoUDP || info.TTL != 63 ||
			info.Src != srcAddr || info.Dst != dstAddr ||
			info.DSCP != want.dscp || info.ECN != want.ecn {
			t.Fatalf("write[%d] header = %+v, want dscp=%d ecn=%d", i, info, want.dscp, want.ecn)
		}
		if got := (writes[i][1] >> 4) & 0x03; got != want.ecn {
			t.Fatalf("write[%d] IPv6 traffic-class ECN bits = %d, want %d", i, got, want.ecn)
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

	p61AssertQueueStats(shaped.Stats(), 3, 1, 1, 1, 0)
	p61AssertQueueStats(collector.Snapshot().Queues[1], 3, 1, 1, 1, 0)
	p61AssertQueueStats(eng.Snapshot().Queues[1], 3, 1, 1, 1, 0)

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
	p61AssertQueueStats(eng.Snapshot().Queues[1], 3, 1, 1, 1, 0)
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
