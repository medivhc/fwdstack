package forward

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/shaper"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/trace"
)

// p65NewSendUDPEngine builds an Engine with an IPv6 topology where interface 1
// owns the given queue. Both devices are in-memory so writes and drops can be
// inspected.
func p65NewSendUDPEngine(t *testing.T, q queue.Discipline, pool *pkt.Pool, tr *trace.Tracer, collector *stats.Collector) (*Engine, *memDevice) {
	t.Helper()
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("2001:db8:2::/64"), IfIndex: 1}); err != nil {
		t.Fatalf("routes.Add: %v", err)
	}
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
	dev0 := newMemDevice("tun0")
	dev1 := newMemDevice("tun1")
	t.Cleanup(func() {
		_ = dev0.Close()
		_ = dev1.Close()
	})
	if err := eng.AddInterface(Interface{
		ID: 0, Device: dev0, Addrs: []netip.Prefix{netip.MustParsePrefix("2001:db8:1::1/64")}, Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun0: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 1, Device: dev1, Addrs: []netip.Prefix{netip.MustParsePrefix("2001:db8:2::1/64")}, Queue: q, Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun1: %v", err)
	}
	return eng, dev1
}

// p65SendUDPPayload is a 3-byte payload so the locally generated IPv6/UDP
// packet is 51 bytes, matching the P64/P65 IPv6 contract wire size.
const p65SendUDPPayload = "aqm"

// TestP65ForwardSendUDPFairAQMDropIPv6 fixes the locally generated SendUDP
// boundary for the flow-fair queue on IPv6: with the shared drop_threshold=1
// already met, SendUDP returns ErrAQMDropped (not ErrEgressFull), records
// exactly one aqm_drop on egress 1 with no tun1 write, and emits
// forward.drop(reason=aqm, bytes=51). The queue snapshot keeps one queued
// packet and one aqm_drop reason.
func TestP65ForwardSendUDPFairAQMDropIPv6(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := shaper.NewFair(queue.Config{
		Kind:  shaper.FairKind,
		Limit: 4,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "100gbit",
			"burst":          "1mb",
			"flows":          "2",
			"quantum":        "1500",
			"drop_threshold": "1",
		},
	})
	if err != nil {
		t.Fatalf("shaper.NewFair: %v", err)
	}
	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	collector := stats.NewCollector()
	eng, dev1 := p65NewSendUDPEngine(t, q, pool, tr, collector)

	if got := q.Enqueue(p65IPv6AQMBuffer(t, pool, 40000), 1); got != queue.ResultQueued {
		t.Fatalf("prefill fair queue = %v, want ResultQueued", got)
	}
	err = eng.SendUDP(
		netip.MustParseAddrPort("[2001:db8:2::1]:5353"),
		netip.MustParseAddrPort("[2001:db8:2::2]:5678"),
		[]byte(p65SendUDPPayload),
	)
	if !errors.Is(err, ErrAQMDropped) || errors.Is(err, ErrEgressFull) {
		t.Fatalf("SendUDP over fair AQM threshold = %v, want ErrAQMDropped (not ErrEgressFull)", err)
	}
	if got := len(dev1.written()); got != 0 {
		t.Fatalf("tun1 writes after SendUDP AQM drop = %d, want 0", got)
	}
	if got := q.Stats(); got.Packets != 1 || got.Bytes != 51 || got.Drops != 1 ||
		got.BacklogPackets != 1 || got.BacklogBytes != 51 ||
		got.Reason["aqm_drop"] != 1 || got.Reason["queue_full"] != 0 || len(got.Reason) != 1 {
		t.Fatalf("fair queue stats after SendUDP AQM drop = %+v", got)
	}
	if got := collector.Snapshot().Queues[1]; got.Drops != 1 || got.Reason["aqm_drop"] != 1 {
		t.Fatalf("collector queue stats after SendUDP AQM drop = %+v", got)
	}
	snap := eng.Snapshot()
	if snap.Global.Drops != 1 || snap.Global.Packets != 0 || snap.Ifaces[1].Counters.Drops != 1 {
		t.Fatalf("engine stats after SendUDP AQM drop = global %+v ifaces %+v", snap.Global, snap.Ifaces)
	}
	assertForwardDrop(t, tr, "aqm", "1", "51", 1)
}

// TestP65ForwardSendUDPPrioAQMDropIPv6 is the strict-priority counterpart: the
// shared drop_threshold=1 already holds one queued band packet, so a locally
// generated SendUDP is rejected with ErrAQMDropped, records one aqm_drop on
// egress 1, writes nothing, and emits forward.drop(reason=aqm, bytes=51) even
// though the new packet is DSCP 46 (high band) — the shared threshold precedes
// band classification.
func TestP65ForwardSendUDPPrioAQMDropIPv6(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := shaper.NewPrio(queue.Config{
		Kind:  shaper.PrioKind,
		Limit: 4,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "100gbit",
			"burst":          "1mb",
			"bands":          "2",
			"dscp":           "46=0",
			"default_band":   "1",
			"drop_threshold": "1",
		},
	})
	if err != nil {
		t.Fatalf("shaper.NewPrio: %v", err)
	}
	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	collector := stats.NewCollector()
	eng, dev1 := p65NewSendUDPEngine(t, q, pool, tr, collector)

	if got := q.Enqueue(p65IPv6AQMBuffer(t, pool, 40000), 1); got != queue.ResultQueued {
		t.Fatalf("prefill prio queue = %v, want ResultQueued", got)
	}
	err = eng.SendUDP(
		netip.MustParseAddrPort("[2001:db8:2::1]:5353"),
		netip.MustParseAddrPort("[2001:db8:2::2]:5678"),
		[]byte(p65SendUDPPayload),
	)
	if !errors.Is(err, ErrAQMDropped) || errors.Is(err, ErrEgressFull) {
		t.Fatalf("SendUDP over prio AQM threshold = %v, want ErrAQMDropped (not ErrEgressFull)", err)
	}
	if got := len(dev1.written()); got != 0 {
		t.Fatalf("tun1 writes after SendUDP AQM drop = %d, want 0", got)
	}
	if got := q.Stats(); got.Packets != 1 || got.Bytes != 51 || got.Drops != 1 ||
		got.BacklogPackets != 1 || got.BacklogBytes != 51 ||
		got.Reason["aqm_drop"] != 1 || got.Reason["queue_full"] != 0 || len(got.Reason) != 1 {
		t.Fatalf("prio queue stats after SendUDP AQM drop = %+v", got)
	}
	snap := eng.Snapshot()
	if snap.Global.Drops != 1 || snap.Ifaces[1].Counters.Drops != 1 {
		t.Fatalf("engine stats after SendUDP AQM drop = global %+v ifaces %+v", snap.Global, snap.Ifaces)
	}
	assertForwardDrop(t, tr, "aqm", "1", "51", 1)
}

// p65IPv6AQMBuffer builds a pooled 51-byte IPv6/UDP packet (40 IPv6 + 8 UDP +
// 3 payload bytes) with DSCP 46/ECT(0) and the given source port. It is only
// used to pre-fill an AQM queue so the next SendUDP hits the shared threshold.
func p65IPv6AQMBuffer(t *testing.T, pool *pkt.Pool, srcPort uint16) *pkt.Buffer {
	t.Helper()
	raw, err := buildUDPPacket(
		netip.AddrPortFrom(netip.MustParseAddr("2001:db8:1::2"), srcPort),
		netip.MustParseAddrPort("[2001:db8:2::2]:5353"),
		[]byte(p65SendUDPPayload),
	)
	if err != nil {
		t.Fatalf("buildUDPPacket: %v", err)
	}
	if len(raw) != 51 {
		t.Fatalf("IPv6/UDP packet length = %d, want 51", len(raw))
	}
	tc := uint8(46<<2 | 2)
	raw[0] = (raw[0] & 0xf0) | tc>>4
	raw[1] = tc<<4 | (raw[1] & 0x0f)
	b := pool.Get()
	if b == nil {
		t.Fatal("pkt.Pool.Get returned nil")
	}
	copy(b.B, raw)
	b.Len = len(raw)
	return b
}
