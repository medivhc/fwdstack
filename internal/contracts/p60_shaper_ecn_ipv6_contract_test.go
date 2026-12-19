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

// TestContractShaperECNThresholdIPv6ForwardRunAndStats fixes the config ->
// queue factory -> forward.Engine.Run egress-owner boundary for shaper
// threshold ECN marking on IPv6. With a queued-packet threshold of 2, a
// 49-byte packet limit of 4, an 800 bit/s rate and a 53-byte burst, an
// immediate first IPv6/UDP packet leaves its ECT(0) intact below the threshold.
// Four FIFO-queued 49-byte packets then drain at exact virtual-clock deadlines
// (450 ms, then 490 ms each): the two heads dequeued while count >= 2 have
// ECT(0)/ECT(1) rewritten to CE in the IPv6 traffic class while preserving DSCP
// and UDP checksums, a Not-ECT packet is left alone above the threshold, and
// the final packet is dequeued below the threshold with its ECT(1) intact. The
// aggregate, collector and engine snapshots report exactly two ECN marks, and
// Close releases every pooled buffer after cancellation.
func TestContractShaperECNThresholdIPv6ForwardRunAndStats(t *testing.T) {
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
    limit: 4
    raw:
      rate: "800"
      burst: "53b"
      ecn_threshold: "2"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.Kind ||
		cfg.Queues[0].Limit != 4 || cfg.Queues[0].Raw["rate"] != "800" ||
		cfg.Queues[0].Raw["burst"] != "53b" || cfg.Queues[0].Raw["ecn_threshold"] != "2" {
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
	ingest := func(srcPort uint16, payload string, dscp, ecn uint8) forward.Verdict {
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
		copy(b.B, raw)
		b.Len = len(raw)
		return eng.Ingest(0, b, clk.Now())
	}

	// The queue is empty for the immediate first packet, so even though it
	// carries ECT(0) it is below the threshold of 2 and leaves untouched.
	if v := ingest(40000, "i", 46, 2); v != forward.VerdictForward {
		t.Fatalf("immediate Ingest verdict = %v, want VerdictForward", v)
	}
	q.waitResult(t, queue.ResultQueued)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after first Ingest = %d, want 1", got)
	}

	// Four queued packets fill the limit. FIFO drains a01, b01, c01, d01.
	// Only the first three dequeues observe count >= 2.
	requireIngest := func(srcPort uint16, payload string, dscp, ecn uint8) {
		t.Helper()
		if v := ingest(srcPort, payload, dscp, ecn); v != forward.VerdictForward {
			t.Fatalf("Ingest payload=%q dscp=%d ecn=%d verdict = %v, want VerdictForward",
				payload, dscp, ecn, v)
		}
		q.waitResult(t, queue.ResultQueued)
	}
	requireIngest(40001, "a", 10, 2) // ECT(0), count 4 >= 2: marked CE
	requireIngest(40002, "b", 0, 0)  // Not-ECT, count 3 >= 2: unchanged
	requireIngest(40003, "c", 34, 1) // ECT(1), count 2 >= 2: marked CE
	requireIngest(40004, "d", 34, 1) // ECT(1), count 1 < 2: unchanged
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}

	pre := eng.Snapshot().Queues[1]
	if pre.Packets != 5 || pre.Bytes != 245 || pre.Drops != 0 ||
		pre.ECNMarks != 0 || pre.BacklogPackets != 4 || pre.BacklogBytes != 196 ||
		len(pre.Reason) != 0 {
		t.Fatalf("shaper IPv6 snapshot before Run = %+v", pre)
	}
	if preCollector := collector.Snapshot().Queues[1]; preCollector.ECNMarks != 0 ||
		preCollector.BacklogPackets != 4 {
		t.Fatalf("collector shaper IPv6 snapshot before Run = %+v", preCollector)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx) }()

	select {
	case <-q.armed:
	case <-time.After(2 * time.Second):
		t.Fatal("egress loop did not arm a shaper deadline")
	}
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after timer armed = %d, want 1", got)
	}

	advanceDeadline := func(offset time.Duration, wantWrites int, what string, wantArmed bool) {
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
	// The 53-byte bucket sends the 49-byte first packet and leaves 4 bytes.
	// Each queued 49-byte packet needs 45 bytes = 360 bits for the first,
	// 360/800 = 450 ms; subsequent packets need 49 bytes = 392 bits = 490 ms.
	advanceDeadline(450*time.Millisecond, 1, "a01 write at 450ms", true)
	advanceDeadline(490*time.Millisecond, 2, "b01 write 490ms after a01", true)
	advanceDeadline(490*time.Millisecond, 3, "c01 write 490ms after b01", true)
	advanceDeadline(490*time.Millisecond, 4, "d01 write 490ms after c01", false)

	wantWrites := []struct {
		srcPort uint16
		payload string
		dscp    uint8
		ecn     uint8
	}{
		{40000, "i", 46, 2}, // immediate, count 1 < 2: ECT(0) preserved
		{40001, "a", 10, 3}, // count 4 >= 2: ECT(0) -> CE
		{40002, "b", 0, 0},  // count 3 >= 2: Not-ECT unchanged
		{40003, "c", 34, 3}, // count 2 >= 2: ECT(1) -> CE
		{40004, "d", 34, 1}, // count 1 < 2: ECT(1) preserved
	}
	writes := dev1.written()
	if len(writes) != len(wantWrites) {
		t.Fatalf("writes = %d, want %d", len(writes), len(wantWrites))
	}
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

	post := shaped.Stats()
	if post.Packets != 5 || post.Bytes != 245 || post.Drops != 0 ||
		post.ECNMarks != 2 || post.BacklogPackets != 0 || post.BacklogBytes != 0 {
		t.Fatalf("shaper IPv6 stats after Run = %+v, want 5 packets/245B/2 ECN marks/0 backlog", post)
	}
	collectorShaper := collector.Snapshot().Queues[1]
	if collectorShaper.ECNMarks != 2 || collectorShaper.Packets != 5 ||
		collectorShaper.BacklogPackets != 0 {
		t.Fatalf("collector shaper IPv6 snapshot after Run = %+v, want 2 ECN marks", collectorShaper)
	}
	engShaper := eng.Snapshot().Queues[1]
	if engShaper.ECNMarks != 2 || engShaper.Packets != 5 || engShaper.Drops != 0 {
		t.Fatalf("engine shaper IPv6 snapshot after Run = %+v, want 2 ECN marks", engShaper)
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
	if final.Packets != 5 || final.Bytes != 245 || final.Drops != 0 ||
		final.ECNMarks != 2 || final.BacklogPackets != 0 || final.BacklogBytes != 0 {
		t.Fatalf("final shaper IPv6 snapshot after Close = %+v", final)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
