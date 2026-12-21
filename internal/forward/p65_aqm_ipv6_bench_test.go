package forward

import (
	"bytes"
	"context"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/shaper"
	"github.com/medivhc/fwdstack/internal/route"
)

// newAQMIPv6BenchEngine builds an Engine whose egress interface 1 owns a
// shaper-family queue (fair or prio) configured with a shared AQM drop
// threshold, on an IPv6 topology. The queue is returned so the benchmark can
// assert occupancy and drop reasons.
func newAQMIPv6BenchEngine(b *testing.B, kind string, register func(queue.Registry) error, raw map[string]string) (*Engine, *pkt.Pool, queue.Discipline) {
	b.Helper()
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("2001:db8:2::/64"), IfIndex: 1}); err != nil {
		b.Fatalf("routes.Add: %v", err)
	}
	pool := pkt.NewPool(65535)
	reg := queue.NewRegistry()
	if err := register(reg); err != nil {
		b.Fatalf("register %s: %v", kind, err)
	}
	q, err := reg.New(queue.Config{Kind: kind, Limit: 64, Raw: raw, Pool: pool})
	if err != nil {
		b.Fatalf("registry New(%s): %v", kind, err)
	}
	eng, err := New(config.Config{}, Dependencies{Routes: routes, Pool: pool, Queues: reg})
	if err != nil {
		b.Fatalf("forward.New: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 0, Device: &benchSinkDevice{name: "tun0", mtu: 1500},
		Addrs:   []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/64")},
		Forward: true,
	}); err != nil {
		b.Fatalf("AddInterface 0: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 1, Device: &benchSinkDevice{name: "tun1", mtu: 1500},
		Addrs: []netip.Prefix{netip.MustParsePrefix("2001:db8:2::/64")},
		Queue: q, Forward: true,
	}); err != nil {
		b.Fatalf("AddInterface 1: %v", err)
	}
	b.Cleanup(func() { _ = eng.Close(context.Background()) })
	return eng, pool, q
}

// aqmIPv6BenchPacket builds a pooled 51-byte IPv6/UDP packet (40 IPv6 + 8 UDP
// + 3 payload bytes) with the given DSCP/ECN traffic class. 51 bytes keeps the
// per-packet token cost uniform with the IPv6 contract tests.
func aqmIPv6BenchPacket(b *testing.B, pool *pkt.Pool, srcPort uint16, dscp, ecn uint8) *pkt.Buffer {
	b.Helper()
	raw, err := buildUDPPacket(
		netip.AddrPortFrom(netip.MustParseAddr("2001:db8:1::2"), srcPort),
		netip.MustParseAddrPort("[2001:db8:2::2]:5353"),
		bytes.Repeat([]byte("f"), 3),
	)
	if err != nil {
		b.Fatalf("buildUDPPacket: %v", err)
	}
	if len(raw) != 51 {
		b.Fatalf("IPv6/UDP packet length = %d, want 51", len(raw))
	}
	tc := dscp<<2 | ecn
	raw[0] = (raw[0] & 0xf0) | tc>>4
	raw[1] = tc<<4 | (raw[1] & 0x0f)
	return pooledBenchBuffer(pool, raw)
}

// BenchmarkForwardFairAQMDropRejectIPv6 measures the engine reject path for the
// flow-fair queue once its shared AQM threshold is met, over IPv6. The queue is
// pre-filled to drop_threshold=1, so every iteration covers Ingest
// parse/stats/route/TTL decrement on the IPv6 header (no IPv4 checksum
// validation), the fair Enqueue shared-threshold check (before any flow lookup
// or DRR work), aqm_drop accounting and buffer release, with no device write.
func BenchmarkForwardFairAQMDropRejectIPv6(b *testing.B) {
	eng, pool, q := newAQMIPv6BenchEngine(b, shaper.FairKind, shaper.RegisterFair, map[string]string{
		"rate":           "1gbit",
		"burst":          "64kb",
		"flows":          "8",
		"quantum":        "1500",
		"drop_threshold": "1",
	})
	if got := q.Enqueue(aqmIPv6BenchPacket(b, pool, 40000, 46, 2), 0); got != queue.ResultQueued {
		b.Fatalf("prefill Enqueue = %v, want ResultQueued", got)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if v := eng.Ingest(0, aqmIPv6BenchPacket(b, pool, uint16(40001+i%1024), 46, 2), int64(i+1)); v != VerdictDrop {
			b.Fatalf("Ingest verdict = %v, want VerdictDrop", v)
		}
	}
	b.StopTimer()
	st := q.Stats()
	if st.Packets != 1 || st.Bytes != 51 || st.Drops != uint64(b.N) ||
		st.Reason["aqm_drop"] != uint64(b.N) || st.ECNMarks != 0 ||
		st.BacklogPackets != 1 || st.BacklogBytes != 51 || len(st.Reason) != 1 {
		b.Fatalf("fair IPv6 stats after benchmark = %+v, want 1 packet/51B/%d aqm drops/1 backlog/0 marks", st, b.N)
	}
}

// BenchmarkForwardPrioAQMDropRejectIPv6 measures the same engine reject path
// for the strict-priority queue over IPv6. drop_threshold=1 is pre-filled, so
// each iteration covers the prio Enqueue shared-threshold check that precedes
// DSCP band classification, plus aqm_drop accounting, without touching band
// state.
func BenchmarkForwardPrioAQMDropRejectIPv6(b *testing.B) {
	eng, pool, q := newAQMIPv6BenchEngine(b, shaper.PrioKind, shaper.RegisterPrio, map[string]string{
		"rate":           "1gbit",
		"burst":          "64kb",
		"bands":          "2",
		"dscp":           "46=0",
		"default_band":   "1",
		"drop_threshold": "1",
	})
	if got := q.Enqueue(aqmIPv6BenchPacket(b, pool, 40000, 46, 2), 0); got != queue.ResultQueued {
		b.Fatalf("prefill Enqueue = %v, want ResultQueued", got)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if v := eng.Ingest(0, aqmIPv6BenchPacket(b, pool, uint16(40001+i%1024), 46, 2), int64(i+1)); v != VerdictDrop {
			b.Fatalf("Ingest verdict = %v, want VerdictDrop", v)
		}
	}
	b.StopTimer()
	st := q.Stats()
	if st.Packets != 1 || st.Bytes != 51 || st.Drops != uint64(b.N) ||
		st.Reason["aqm_drop"] != uint64(b.N) || st.ECNMarks != 0 ||
		st.BacklogPackets != 1 || st.BacklogBytes != 51 || len(st.Reason) != 1 {
		b.Fatalf("prio IPv6 stats after benchmark = %+v, want 1 packet/51B/%d aqm drops/1 backlog/0 marks", st, b.N)
	}
}
