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

// newAQMKindBenchEngine builds an Engine whose egress interface 1 owns a
// shaper-family queue (fair or prio) configured with an AQM drop threshold. The
// queue is returned so the benchmark can assert occupancy and drop reasons.
func newAQMKindBenchEngine(b *testing.B, kind string, register func(queue.Registry) error, raw map[string]string) (*Engine, *pkt.Pool, queue.Discipline) {
	b.Helper()
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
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
		Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")},
		Forward: true,
	}); err != nil {
		b.Fatalf("AddInterface 0: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 1, Device: &benchSinkDevice{name: "tun1", mtu: 1500},
		Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")},
		Queue: q, Forward: true,
	}); err != nil {
		b.Fatalf("AddInterface 1: %v", err)
	}
	b.Cleanup(func() { _ = eng.Close(context.Background()) })
	return eng, pool, q
}

// aqmKindBenchPacket builds a pooled 64-byte IPv4/UDP packet with the given
// DSCP/ECN and a fixed 36-byte payload.
func aqmKindBenchPacket(b *testing.B, pool *pkt.Pool, srcPort uint16, dscp, ecn uint8) *pkt.Buffer {
	b.Helper()
	raw, err := buildUDPPacket(
		netip.AddrPortFrom(netip.MustParseAddr("10.0.0.2"), srcPort),
		netip.MustParseAddrPort("10.0.1.2:5353"),
		bytes.Repeat([]byte("f"), 36),
	)
	if err != nil {
		b.Fatalf("buildUDPPacket: %v", err)
	}
	raw[1] = dscp<<2 | ecn
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	return pooledBenchBuffer(pool, raw)
}

// BenchmarkForwardFairAQMDropReject measures the engine reject path for the
// flow-fair queue once its shared AQM threshold is met. The queue is
// pre-filled to drop_threshold=1, so every iteration covers Ingest
// parse/checksum/stats/route/TTL decrement, the fair Enqueue shared-threshold
// check (before any flow lookup or DRR work), aqm_drop accounting and buffer
// release, with no device write.
func BenchmarkForwardFairAQMDropReject(b *testing.B) {
	eng, pool, q := newAQMKindBenchEngine(b, shaper.FairKind, shaper.RegisterFair, map[string]string{
		"rate":           "1gbit",
		"burst":          "64kb",
		"flows":          "8",
		"quantum":        "1500",
		"drop_threshold": "1",
	})
	if got := q.Enqueue(aqmKindBenchPacket(b, pool, 40000, 46, 2), 0); got != queue.ResultQueued {
		b.Fatalf("prefill Enqueue = %v, want ResultQueued", got)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if v := eng.Ingest(0, aqmKindBenchPacket(b, pool, uint16(40001+i%1024), 46, 2), int64(i+1)); v != VerdictDrop {
			b.Fatalf("Ingest verdict = %v, want VerdictDrop", v)
		}
	}
	b.StopTimer()
	st := q.Stats()
	if st.Packets != 1 || st.Drops != uint64(b.N) || st.Reason["aqm_drop"] != uint64(b.N) ||
		st.ECNMarks != 0 || st.BacklogPackets != 1 || len(st.Reason) != 1 {
		b.Fatalf("fair stats after benchmark = %+v, want 1 packet/%d aqm drops/1 backlog/0 marks", st, b.N)
	}
}

// BenchmarkForwardPrioAQMDropReject measures the same engine reject path for
// the strict-priority queue. drop_threshold=1 is pre-filled, so each iteration
// covers the prio Enqueue shared-threshold check that precedes band
// classification, plus the aqm_drop accounting, without touching band state.
func BenchmarkForwardPrioAQMDropReject(b *testing.B) {
	eng, pool, q := newAQMKindBenchEngine(b, shaper.PrioKind, shaper.RegisterPrio, map[string]string{
		"rate":           "1gbit",
		"burst":          "64kb",
		"bands":          "2",
		"dscp":           "46=0",
		"default_band":   "1",
		"drop_threshold": "1",
	})
	if got := q.Enqueue(aqmKindBenchPacket(b, pool, 40000, 46, 2), 0); got != queue.ResultQueued {
		b.Fatalf("prefill Enqueue = %v, want ResultQueued", got)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if v := eng.Ingest(0, aqmKindBenchPacket(b, pool, uint16(40001+i%1024), 46, 2), int64(i+1)); v != VerdictDrop {
			b.Fatalf("Ingest verdict = %v, want VerdictDrop", v)
		}
	}
	b.StopTimer()
	st := q.Stats()
	if st.Packets != 1 || st.Drops != uint64(b.N) || st.Reason["aqm_drop"] != uint64(b.N) ||
		st.ECNMarks != 0 || st.BacklogPackets != 1 || len(st.Reason) != 1 {
		b.Fatalf("prio stats after benchmark = %+v, want 1 packet/%d aqm drops/1 backlog/0 marks", st, b.N)
	}
}
