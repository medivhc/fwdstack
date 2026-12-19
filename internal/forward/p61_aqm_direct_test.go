package forward

import (
	"context"
	"errors"
	"fmt"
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

// TestP61ForwardSendUDPAQMDropAndHardLimitDistinction fixes the discrepancy
// between an AQM threshold rejection and a hard queue_full rejection on the
// locally generated SendUDP path. SendUDP into a shaper whose AQM threshold is
// already met returns ErrAQMDropped (not ErrEgressFull), records exactly one
// aqm_drop/forward drop on the resolved egress and emits forward.drop with
// reason=aqm and bytes=31. SendUDP into a full queue without AQM returns
// ErrEgressFull (not ErrAQMDropped), records queue_full and emits
// reason=queue_full; neither path writes to its device.
func TestP61ForwardSendUDPAQMDropAndHardLimitDistinction(t *testing.T) {
	pool := pkt.NewPool(64)
	aqmQueue, err := shaper.New(queue.Config{
		Kind:  shaper.Kind,
		Limit: 4,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "100gbit",
			"burst":          "1mb",
			"drop_threshold": "1",
		},
	})
	if err != nil {
		t.Fatalf("shaper.New AQM: %v", err)
	}
	fullQueue, err := shaper.New(queue.Config{
		Kind:  shaper.Kind,
		Limit: 1,
		Pool:  pool,
		Raw: map[string]string{
			"rate":  "100gbit",
			"burst": "1mb",
		},
	})
	if err != nil {
		t.Fatalf("shaper.New full: %v", err)
	}
	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatalf("routes.Add iface1: %v", err)
	}
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.2.0/24"), IfIndex: 2}); err != nil {
		t.Fatalf("routes.Add iface2: %v", err)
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
	dev0 := newMemDevice("tun0")
	dev1 := newMemDevice("tun1")
	dev2 := newMemDevice("tun2")
	t.Cleanup(func() {
		_ = dev0.Close()
		_ = dev1.Close()
		_ = dev2.Close()
	})
	if err := eng.AddInterface(Interface{
		ID: 0, Device: dev0, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun0: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 1, Device: dev1, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Queue: aqmQueue, Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun1: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 2, Device: dev2, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.2.1/24")}, Queue: fullQueue, Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun2: %v", err)
	}
	if got := aqmQueue.Enqueue(pooledAQMUDP(t, pool, 40000, "prefill"), 1); got != queue.ResultQueued {
		t.Fatalf("prefill AQM queue = %v, want ResultQueued", got)
	}
	if got := fullQueue.Enqueue(pooledAQMUDP(t, pool, 40001, "prefill"), 1); got != queue.ResultQueued {
		t.Fatalf("prefill full queue = %v, want ResultQueued", got)
	}

	// 20 IPv4 + 8 UDP + 3 payload bytes = 31 bytes.
	err = eng.SendUDP(
		netip.MustParseAddrPort("10.0.1.1:5353"),
		netip.MustParseAddrPort("10.0.1.2:5678"),
		[]byte("aqm"),
	)
	if !errors.Is(err, ErrAQMDropped) || errors.Is(err, ErrEgressFull) {
		t.Fatalf("SendUDP over AQM threshold = %v, want ErrAQMDropped (not ErrEgressFull)", err)
	}
	if got := len(dev1.written()); got != 0 {
		t.Fatalf("tun1 writes after SendUDP AQM drop = %d, want 0", got)
	}
	if got := collector.Snapshot().Queues[1]; got.Packets != 1 || got.Bytes != 35 ||
		got.Drops != 1 || got.BacklogPackets != 1 || got.BacklogBytes != 35 ||
		got.Reason["aqm_drop"] != 1 || got.Reason["queue_full"] != 0 {
		t.Fatalf("AQM queue stats after SendUDP = %+v", got)
	}
	pre := eng.Snapshot()
	if pre.Global.Drops != 1 || pre.Global.Packets != 0 ||
		pre.Ifaces[1].Counters.Drops != 1 || pre.Ifaces[2].Counters.Drops != 0 {
		t.Fatalf("engine stats after SendUDP AQM drop = global %+v ifaces %+v", pre.Global, pre.Ifaces)
	}
	assertForwardDrop(t, tr, "aqm", "1", "31", 1)

	// Hard limit without AQM remains ErrEgressFull, distinct from AQM.
	err = eng.SendUDP(
		netip.MustParseAddrPort("10.0.2.1:5353"),
		netip.MustParseAddrPort("10.0.2.2:5678"),
		[]byte("ful"),
	)
	if !errors.Is(err, ErrEgressFull) || errors.Is(err, ErrAQMDropped) {
		t.Fatalf("SendUDP over hard limit = %v, want ErrEgressFull (not ErrAQMDropped)", err)
	}
	if got := len(dev2.written()); got != 0 {
		t.Fatalf("tun2 writes after SendUDP hard drop = %d, want 0", got)
	}
	if got := collector.Snapshot().Queues[2]; got.Packets != 1 || got.Bytes != 35 ||
		got.Drops != 1 || got.BacklogPackets != 1 || got.BacklogBytes != 35 ||
		got.Reason["queue_full"] != 1 || got.Reason["aqm_drop"] != 0 {
		t.Fatalf("full queue stats after SendUDP = %+v", got)
	}
	post := eng.Snapshot()
	if post.Global.Drops != 2 || post.Ifaces[1].Counters.Drops != 1 || post.Ifaces[2].Counters.Drops != 1 {
		t.Fatalf("engine stats after SendUDP hard drop = global %+v ifaces %+v", post.Global, post.Ifaces)
	}
	assertForwardDrop(t, tr, "queue_full", "2", "31", 2)

	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

func assertForwardDrop(t *testing.T, tr *trace.Tracer, wantReason, wantIfIndex, wantBytes string, wantTotal int) {
	t.Helper()
	var total, matched int
	for _, ev := range tr.Snapshot() {
		if ev.Name != "forward.drop" {
			continue
		}
		total++
		if fmt.Sprint(ev.KV["reason"]) != wantReason {
			continue
		}
		matched++
		if got := fmt.Sprint(ev.KV["ifindex"]); got != wantIfIndex {
			t.Fatalf("forward.drop reason=%s ifindex = %q, want %s", wantReason, got, wantIfIndex)
		}
		if got := fmt.Sprint(ev.KV["bytes"]); got != wantBytes {
			t.Fatalf("forward.drop reason=%s bytes = %q, want %s", wantReason, got, wantBytes)
		}
	}
	if total != wantTotal || matched != 1 {
		t.Fatalf("forward.drop total = %d reason=%s matched = %d, want total %d and one match",
			total, wantReason, matched, wantTotal)
	}
}
