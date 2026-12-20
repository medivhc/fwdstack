package forward

import (
	"bytes"
	"context"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/shaper"
	"github.com/medivhc/fwdstack/internal/route"
)

// newP67FairIPv6BenchEngine builds a forward.Engine on an IPv6 topology whose
// egress interface 1 owns a fair queue configured with the supplied AQM raw
// parameters. The queue is returned so each benchmark can inspect occupancy,
// flow table state and drop reasons directly.
func newP67FairIPv6BenchEngine(b *testing.B, raw map[string]string) (*Engine, *pkt.Pool, *shaper.Fair) {
	b.Helper()
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("2001:db8:2::/64"), IfIndex: 1}); err != nil {
		b.Fatalf("routes.Add: %v", err)
	}
	pool := pkt.NewPool(65535)
	reg := queue.NewRegistry()
	if err := shaper.RegisterFair(reg); err != nil {
		b.Fatalf("shaper.RegisterFair: %v", err)
	}
	discipline, err := reg.New(queue.Config{Kind: shaper.FairKind, Limit: 64, Raw: raw, Pool: pool})
	if err != nil {
		b.Fatalf("registry New(fair): %v", err)
	}
	q, ok := discipline.(*shaper.Fair)
	if !ok {
		b.Fatalf("registry New(fair) = %T, want *shaper.Fair", discipline)
	}
	eng, err := New(config.Config{}, Dependencies{Routes: routes, Pool: pool, Queues: reg})
	if err != nil {
		b.Fatalf("forward.New: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 0, Device: &benchSinkDevice{name: "tun0", mtu: 1500},
		Addrs:   []netip.Prefix{netip.MustParsePrefix("2001:db8:1::1/64")},
		Forward: true,
	}); err != nil {
		b.Fatalf("AddInterface 0: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 1, Device: &benchSinkDevice{name: "tun1", mtu: 1500},
		Addrs: []netip.Prefix{netip.MustParsePrefix("2001:db8:2::1/64")},
		Queue: q, Forward: true,
	}); err != nil {
		b.Fatalf("AddInterface 1: %v", err)
	}
	b.Cleanup(func() { _ = eng.Close(context.Background()) })
	return eng, pool, q
}

// p67IPv6BenchRaw builds a 64-byte IPv6/UDP packet (40 IPv6 + 8 UDP + 16
// payload) from 2001:db8:1::2 to 2001:db8:2::2:5353 with the given source port
// and DSCP/ECN traffic class.
func p67IPv6BenchRaw(b *testing.B, srcPort uint16, dscp, ecn uint8) []byte {
	b.Helper()
	raw, err := buildUDPPacket(
		netip.AddrPortFrom(netip.MustParseAddr("2001:db8:1::2"), srcPort),
		netip.MustParseAddrPort("[2001:db8:2::2]:5353"),
		bytes.Repeat([]byte("f"), 16),
	)
	if err != nil {
		b.Fatalf("buildUDPPacket: %v", err)
	}
	if len(raw) != 64 {
		b.Fatalf("IPv6/UDP benchmark packet length = %d, want 64", len(raw))
	}
	tc := dscp<<2 | ecn
	raw[0] = (raw[0] & 0xf0) | tc>>4
	raw[1] = tc<<4 | (raw[1] & 0x0f)
	return raw
}

// p67IPv6BenchPacket copies the fixed IPv6 template into a pooled buffer.
func p67IPv6BenchPacket(b *testing.B, pool *pkt.Pool, tmpl []byte) *pkt.Buffer {
	b.Helper()
	return pooledBenchBuffer(pool, tmpl)
}

// BenchmarkForwardFairSharedAQMDropRejectIPv6 measures the engine reject path
// of the IPv6 fair shared-threshold sampler. drop_threshold=1 is pre-filled so
// every iteration covers IPv6 Ingest parse/route/TTL decrement, 5-tuple
// FlowHash annotation, the fair Enqueue shared-threshold check (which precedes
// flow lookup) and aqm_drop release, with no flow created and no device write.
func BenchmarkForwardFairSharedAQMDropRejectIPv6(b *testing.B) {
	eng, pool, q := newP67FairIPv6BenchEngine(b, map[string]string{
		"rate":           "1gbit",
		"burst":          "64kb",
		"flows":          "8",
		"quantum":        "1500",
		"drop_threshold": "1",
	})
	tmpl := p67IPv6BenchRaw(b, 40000, 46, 2)
	if got := q.Enqueue(p67IPv6BenchPacket(b, pool, tmpl), 0); got != queue.ResultQueued {
		b.Fatalf("prefill Enqueue = %v, want ResultQueued", got)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if v := eng.Ingest(0, p67IPv6BenchPacket(b, pool, tmpl), int64(i+1)); v != VerdictDrop {
			b.Fatalf("Ingest verdict = %v, want VerdictDrop", v)
		}
	}
	b.StopTimer()
	st := q.Stats()
	if st.Packets != 1 || st.Drops != uint64(b.N) || st.Reason["aqm_drop"] != uint64(b.N) ||
		st.Reason["flow_full"] != 0 || st.Reason["flow_table_full"] != 0 ||
		st.ECNMarks != 0 || st.BacklogPackets != 1 || len(st.Reason) != 1 {
		b.Fatalf("fair shared IPv6 stats = %+v, want 1 packet/%d aqm drops/1 backlog", st, b.N)
	}
	if got := len(q.Stats().Reason); got != 1 {
		b.Fatalf("fair shared IPv6 reason entries = %d, want 1", got)
	}
}

// BenchmarkForwardFairPerFlowAQMDropRejectIPv6 measures the engine reject path
// of the IPv6 fair per-flow AQM threshold with the shared threshold disabled:
// the pre-filled flow matches the loop packet's IPv6 5-tuple FlowHash and has
// flow_limit=4 > flow_drop_threshold=1, so each iteration passes the hard
// flow_limit check and is dropped by the existing flow's sampler with aqm_drop
// (no flow_full/flow_table churn).
func BenchmarkForwardFairPerFlowAQMDropRejectIPv6(b *testing.B) {
	eng, pool, q := newP67FairIPv6BenchEngine(b, map[string]string{
		"rate":                "1gbit",
		"burst":               "64kb",
		"flows":               "8",
		"quantum":             "1500",
		"flow_limit":          "4",
		"flow_drop_threshold": "1",
	})
	tmpl := p67IPv6BenchRaw(b, 40001, 46, 2)
	info, err := ip.Parse(tmpl)
	if err != nil {
		b.Fatalf("ip.Parse template: %v", err)
	}
	prefill := p67IPv6BenchPacket(b, pool, tmpl)
	prefill.Meta.FlowHash = flowHash(info, tmpl)
	if got := q.Enqueue(prefill, 0); got != queue.ResultQueued {
		b.Fatalf("prefill Enqueue = %v, want ResultQueued", got)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if v := eng.Ingest(0, p67IPv6BenchPacket(b, pool, tmpl), int64(i+1)); v != VerdictDrop {
			b.Fatalf("Ingest verdict = %v, want VerdictDrop", v)
		}
	}
	b.StopTimer()
	st := q.Stats()
	if st.Packets != 1 || st.Drops != uint64(b.N) || st.Reason["aqm_drop"] != uint64(b.N) ||
		st.Reason["flow_full"] != 0 || st.Reason["flow_table_full"] != 0 ||
		st.Reason["queue_full"] != 0 || st.ECNMarks != 0 ||
		st.BacklogPackets != 1 || len(st.Reason) != 1 {
		b.Fatalf("fair per-flow IPv6 stats = %+v, want 1 packet/%d aqm drops/1 backlog", st, b.N)
	}
}
