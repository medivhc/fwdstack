package forward

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/shaper"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/trace"
)

func pooledAQMUDP(t *testing.T, pool *pkt.Pool, srcPort uint16, payload string) *pkt.Buffer {
	t.Helper()
	raw := mustUDPPacket(t, fmt.Sprintf("10.0.0.2:%d", srcPort), "10.0.1.2:5353", []byte(payload))
	b := pool.Get()
	if b == nil {
		t.Fatal("pkt.Pool.Get returned nil")
	}
	copy(b.B, raw)
	b.Len = len(raw)
	return b
}

func udpPayload(t *testing.T, raw []byte) string {
	t.Helper()
	info, err := ip.Parse(raw)
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	l4 := raw[info.L4Off : info.L4Off+info.L4Len]
	if len(l4) < 8 {
		t.Fatalf("UDP header length = %d, want >= 8", len(l4))
	}
	return string(l4[8:])
}

func assertAQMDropTrace(t *testing.T, tr *trace.Tracer, wantByIfIndex map[string]int) {
	t.Helper()
	got := make(map[string]int)
	for _, ev := range tr.Snapshot() {
		if ev.Name != "forward.drop" {
			continue
		}
		if fmt.Sprint(ev.KV["reason"]) != "aqm" {
			t.Fatalf("forward.drop reason = %v, want aqm", ev.KV["reason"])
		}
		if gotBytes := fmt.Sprint(ev.KV["bytes"]); gotBytes != "31" {
			t.Fatalf("forward.drop bytes = %q, want 31", gotBytes)
		}
		got[fmt.Sprint(ev.KV["ifindex"])]++
	}
	if len(got) != len(wantByIfIndex) {
		t.Fatalf("forward.drop ifindex counts = %v, want %v", got, wantByIfIndex)
	}
	for ifIndex, want := range wantByIfIndex {
		if got[ifIndex] != want {
			t.Fatalf("forward.drop ifindex %q count = %d, want %d (all %v)", ifIndex, got[ifIndex], want, got)
		}
	}
}

func TestForwardShaperAQMDropDirectPathAndSend(t *testing.T) {
	const pktSize = 31
	pool := pkt.NewPool(64)
	shaped, err := shaper.New(queue.Config{
		Kind:  shaper.Kind,
		Limit: 4,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "100gbit",
			"burst":          "1mb",
			"drop_threshold": "2",
		},
	})
	if err != nil {
		t.Fatalf("shaper.New: %v", err)
	}
	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatalf("routes.Add: %v", err)
	}
	collector := stats.NewCollector()
	eng, err := New(config.Config{}, Dependencies{
		Pool:   pool,
		Routes: routes,
		Stats:  collector,
		Trace:  tr,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close(context.Background()) })
	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	if err := eng.AddInterface(Interface{
		ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun0: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Queue: shaped, Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun1: %v", err)
	}

	// Fill the AQM threshold directly so each forwarded packet hits the
	// early-drop path before the hard limit of four packets.
	for i, payload := range []string{"p1x", "p2x"} {
		if got := shaped.Enqueue(pooledAQMUDP(t, pool, uint16(40000+i), payload), 1); got != queue.ResultQueued {
			t.Fatalf("prefill Enqueue[%d] = %v, want ResultQueued", i, got)
		}
	}

	if v := eng.Ingest(0, pooledAQMUDP(t, pool, 40002, "drp"), 1); v != VerdictDrop {
		t.Fatalf("Ingest over AQM threshold verdict = %v, want VerdictDrop", v)
	}
	if got := len(outDev.written()); got != 0 {
		t.Fatalf("writes after Ingest AQM drop = %d, want 0", got)
	}
	pre := eng.Snapshot()
	if pre.Global.Packets != 1 || pre.Global.Drops != 1 ||
		pre.Ifaces[0].Counters.Packets != 1 || pre.Ifaces[0].Counters.Drops != 1 ||
		pre.Ifaces[1].Counters.Drops != 0 {
		t.Fatalf("engine stats after Ingest AQM drop = global %+v ifaces %+v", pre.Global, pre.Ifaces)
	}
	qStats := pre.Queues[1]
	if qStats.Packets != 2 || qStats.Bytes != 2*pktSize || qStats.Drops != 1 ||
		qStats.BacklogPackets != 2 || qStats.BacklogBytes != 2*pktSize ||
		qStats.Reason["aqm_drop"] != 1 || qStats.Reason["queue_full"] != 0 {
		t.Fatalf("queue stats after Ingest AQM drop = %+v", qStats)
	}
	if got := collector.Snapshot().Queues[1]; got.Drops != 1 || got.Reason["aqm_drop"] != 1 {
		t.Fatalf("collector queue stats after Ingest AQM drop = %+v", got)
	}
	assertAQMDropTrace(t, tr, map[string]int{"0": 1})

	// Send reports the distinct AQM sentinel on the direct egress path and
	// records exactly one more drop, not a queue_full drop.
	if err := eng.Send(pooledAQMUDP(t, pool, 40003, "snd"), 1); !errors.Is(err, ErrAQMDropped) || errors.Is(err, ErrEgressFull) {
		t.Fatalf("Send over AQM threshold = %v, want ErrAQMDropped (not ErrEgressFull)", err)
	}
	if got := len(outDev.written()); got != 0 {
		t.Fatalf("writes after Send AQM drop = %d, want 0", got)
	}
	post := eng.Snapshot()
	// Ingest records the drop on the ingress interface (0); Send, as a
	// locally originated packet, records it on the resolved egress (1).
	if post.Global.Drops != 2 || post.Ifaces[0].Counters.Drops != 1 || post.Ifaces[1].Counters.Drops != 1 {
		t.Fatalf("engine drops after Send AQM drop = global %d iface0 %d iface1 %d, want 2/1/1",
			post.Global.Drops, post.Ifaces[0].Counters.Drops, post.Ifaces[1].Counters.Drops)
	}
	qStats = post.Queues[1]
	if qStats.Packets != 2 || qStats.Bytes != 2*pktSize || qStats.Drops != 2 ||
		qStats.BacklogPackets != 2 || qStats.Reason["aqm_drop"] != 2 ||
		qStats.Reason["queue_full"] != 0 {
		t.Fatalf("queue stats after Send AQM drop = %+v", qStats)
	}
	assertAQMDropTrace(t, tr, map[string]int{"0": 1, "1": 1})

	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

type aqmNotifyQueue struct {
	queue.Discipline
	armed   chan struct{}
	results chan queue.Result
}

func (q *aqmNotifyQueue) NextDeadline(now int64) (int64, bool) {
	deadline, ok := q.Discipline.NextDeadline(now)
	if ok {
		select {
		case q.armed <- struct{}{}:
		default:
		}
	}
	return deadline, ok
}

func (q *aqmNotifyQueue) Enqueue(b *pkt.Buffer, now int64) queue.Result {
	res := q.Discipline.Enqueue(b, now)
	select {
	case q.results <- res:
	default:
	}
	return res
}

func (q *aqmNotifyQueue) waitResult(t *testing.T, want queue.Result) {
	t.Helper()
	select {
	case got := <-q.results:
		if got != want {
			t.Fatalf("Enqueue result = %v, want %v", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for Enqueue result %v", want)
	}
}

func TestRunEgressLoopAQMDropRecordsForwardDropAndKeepsDeadline(t *testing.T) {
	clk := clock.NewVirtualClock(1_000)
	pool := pkt.NewPool(64)
	shaped, err := shaper.New(queue.Config{
		Kind:  shaper.Kind,
		Limit: 4,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "800",
			"burst":          "35b",
			"drop_threshold": "2",
		},
	})
	if err != nil {
		t.Fatalf("shaper.New: %v", err)
	}
	q := &aqmNotifyQueue{
		Discipline: shaped,
		armed:      make(chan struct{}, 8),
		results:    make(chan queue.Result, 16),
	}
	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatalf("routes.Add: %v", err)
	}
	eng, err := New(config.Config{}, Dependencies{
		Clock:  clk,
		Pool:   pool,
		Routes: routes,
		Trace:  tr,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close(context.Background()) })
	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	t.Cleanup(func() {
		_ = inDev.Close()
		_ = outDev.Close()
	})
	if err := eng.AddInterface(Interface{
		ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun0: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Queue: q, Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun1: %v", err)
	}

	// Two 31-byte packets prefill the shaper. Under Run the first drains
	// immediately, leaving one queued and a blocked head.
	for i, payload := range []string{"p01", "p02"} {
		if got := q.Enqueue(pooledAQMUDP(t, pool, uint16(40000+i), payload), clk.Now()); got != queue.ResultQueued {
			t.Fatalf("prefill Enqueue[%d] = %v, want ResultQueued", i, got)
		}
		q.waitResult(t, queue.ResultQueued)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx) }()
	select {
	case <-q.armed:
	case <-time.After(2 * time.Second):
		t.Fatal("egress loop did not arm a shaper deadline")
	}
	if got := len(outDev.written()); got != 1 {
		t.Fatalf("writes after timer armed = %d, want 1", got)
	}
	select {
	case raw := <-outDev.writeCh:
		if got := udpPayload(t, raw); got != "p01" {
			t.Fatalf("first write payload = %q, want p01", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing immediate shaper write")
	}

	// Queue a third packet directly below the threshold, bringing the shaper
	// to count=2 with a blocked head.
	if got := q.Enqueue(pooledAQMUDP(t, pool, 40002, "p03"), clk.Now()); got != queue.ResultQueued {
		t.Fatalf("Enqueue p03 below threshold = %v, want ResultQueued", got)
	}
	q.waitResult(t, queue.ResultQueued)

	// Ingest hands the packet to the active egress owner; that owner's
	// enqueue is rejected by the AQM threshold and records the forward drop.
	if v := eng.Ingest(0, pooledAQMUDP(t, pool, 40003, "p04"), clk.Now()); v != VerdictForward {
		t.Fatalf("Ingest handoff verdict = %v, want VerdictForward", v)
	}
	q.waitResult(t, queue.ResultAQMDropped)
	if got := len(outDev.written()); got != 1 {
		t.Fatalf("writes after AQM drop = %d, want 1", got)
	}
	if got := len(tr.Snapshot()); got == 0 {
		t.Fatal("trace snapshot is empty")
	}
	assertAQMDropTrace(t, tr, map[string]int{"1": 1})

	snap := eng.Snapshot()
	if snap.Global.Packets != 1 || snap.Global.Drops != 1 ||
		snap.Ifaces[0].Counters.Drops != 0 || snap.Ifaces[1].Counters.Drops != 1 {
		t.Fatalf("engine stats after egress AQM drop = global %+v ifaces %+v", snap.Global, snap.Ifaces)
	}
	qStats := snap.Queues[1]
	if qStats.Packets != 3 || qStats.Bytes != 93 || qStats.Drops != 1 ||
		qStats.BacklogPackets != 2 || qStats.BacklogBytes != 62 ||
		qStats.Reason["aqm_drop"] != 1 || qStats.Reason["queue_full"] != 0 {
		t.Fatalf("queue stats after egress AQM drop = %+v", qStats)
	}

	// The rejected packet must not perturb the blocked queue or its deadline:
	// p02 writes at 270ms, then p03 at the next 310ms, and p04 never writes.
	clk.Advance(270 * time.Millisecond)
	select {
	case raw := <-outDev.writeCh:
		if got := udpPayload(t, raw); got != "p02" {
			t.Fatalf("second write payload = %q, want p02", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing p02 write at 270ms")
	}
	clk.Advance(310 * time.Millisecond)
	select {
	case raw := <-outDev.writeCh:
		if got := udpPayload(t, raw); got != "p03" {
			t.Fatalf("third write payload = %q, want p03", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing p03 write 310ms after p02")
	}
	time.Sleep(5 * time.Millisecond)
	select {
	case raw := <-outDev.writeCh:
		t.Fatalf("unexpected extra write after AQM drop: payload %q", udpPayload(t, raw))
	default:
	}

	_ = inDev.Close()
	_ = outDev.Close()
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
	if final.Packets != 3 || final.Bytes != 93 || final.Drops != 1 ||
		final.BacklogPackets != 0 || final.BacklogBytes != 0 ||
		final.Reason["aqm_drop"] != 1 || final.Reason["queue_full"] != 0 {
		t.Fatalf("final queue stats after Close = %+v", final)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
