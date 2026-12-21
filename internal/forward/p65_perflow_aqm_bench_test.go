package forward

import (
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/shaper"
)

// BenchmarkForwardFairFlowAQMDropReject measures the engine reject path for the
// fair queue when only the per-flow threshold is armed. §60 covered the shared
// drop_threshold, which short-circuits before the flow lookup; here
// drop_threshold=0 and flow_drop_threshold=1, so every iteration additionally
// walks the flow-table lookup, the flow_limit check and the per-flow
// flow_drop_threshold comparison before recording aqm_drop. The queue is
// pre-filled with one packet of flow A so that flow exists and is over its
// threshold, and each iteration reuses the same source port to hit it.
func BenchmarkForwardFairFlowAQMDropReject(b *testing.B) {
	eng, pool, q := newAQMKindBenchEngine(b, shaper.FairKind, shaper.RegisterFair, map[string]string{
		"rate":                "1gbit",
		"burst":               "64kb",
		"flows":               "8",
		"quantum":             "1500",
		"flow_limit":          "4",
		"flow_drop_threshold": "1",
	})
	prefill := aqmKindBenchPacket(b, pool, 40000, 46, 2)
	// The engine annotates FlowHash from the 5-tuple before enqueueing, so the
	// direct prefill must carry the same hash or it would occupy a different
	// flow slot and the per-flow threshold would never match.
	prefillInfo, err := ip.Parse(prefill.Bytes())
	if err != nil {
		b.Fatalf("ip.Parse prefill: %v", err)
	}
	prefill.Meta.FlowHash = flowHash(prefillInfo, prefill.Bytes())
	if got := q.Enqueue(prefill, 0); got != queue.ResultQueued {
		b.Fatalf("prefill Enqueue = %v, want ResultQueued", got)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if v := eng.Ingest(0, aqmKindBenchPacket(b, pool, 40000, 46, 2), int64(i+1)); v != VerdictDrop {
			b.Fatalf("Ingest verdict = %v, want VerdictDrop", v)
		}
	}
	b.StopTimer()
	st := q.Stats()
	if st.Packets != 1 || st.Drops != uint64(b.N) || st.Reason["aqm_drop"] != uint64(b.N) ||
		st.ECNMarks != 0 || st.BacklogPackets != 1 || len(st.Reason) != 1 {
		b.Fatalf("fair per-flow stats after benchmark = %+v, want 1 packet/%d aqm drops/1 backlog/0 marks", st, b.N)
	}
}

// aqmIPv6BenchPacketGuard documents the wire shape used above so a future edit
// cannot silently swap the IPv6 template for an IPv4 one.
var _ = func() bool {
	raw, err := buildUDPPacket(
		netip.AddrPortFrom(netip.MustParseAddr("2001:db8:1::2"), 40000),
		netip.MustParseAddrPort("[2001:db8:2::2]:5353"),
		[]byte("f65"),
	)
	if err != nil || len(raw) != 51 || raw[0]>>4 != 6 || raw[6] != 17 {
		panic("p65 IPv6 benchmark template is not a 51-byte IPv6/UDP packet")
	}
	info, err := ip.Parse(raw)
	if err != nil || info.Version != ip.V6 || info.Proto != 17 || info.TTL != 64 {
		panic("p65 IPv6 benchmark template does not parse as IPv6/UDP")
	}
	return true
}()
