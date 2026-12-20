package nat

import (
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/testutil"
)

func benchNAT() *NAT {
	return New(Config{
		Enabled: true,
		SNAT: []SNATRule{{
			OutIf:  1,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     netip.MustParseAddr("203.0.113.1"),
		}},
		PortMin: 1024,
		PortMax: 65535,
	}, clock.NewVirtualClock(1))
}

// BenchmarkNATApplySNATRelease measures one full new-flow SNAT mapping
// lifecycle under the port allocator lock.
func BenchmarkNATApplySNATRelease(b *testing.B) {
	n := benchNAT()
	orig := conntrack.Tuple{
		Src: netip.MustParseAddr("10.0.0.2"), Dst: netip.MustParseAddr("198.51.100.20"),
		SPort: 40000, DPort: 53, Proto: 17,
	}
	e := newTestEntry(orig)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := n.ApplySNAT(e, 1); err != nil {
			b.Fatalf("ApplySNAT: %v", err)
		}
		if e.NAT.SrcXlate.String() != "203.0.113.1:40000" {
			b.Fatalf("SrcXlate = %s", e.NAT.SrcXlate)
		}
		n.Release(e)
	}
}

// BenchmarkNATRewriteForwardUDP measures IPv4 UDP SNAT rewriting including
// IPv4 header and UDP checksum recomputation.
func BenchmarkNATRewriteForwardUDP(b *testing.B) {
	n := benchNAT()
	e := newTestEntry(conntrack.Tuple{
		Src: netip.MustParseAddr("10.0.0.2"), Dst: netip.MustParseAddr("198.51.100.20"),
		SPort: 40000, DPort: 53, Proto: 17,
	})
	if err := n.ApplySNAT(e, 1); err != nil {
		b.Fatal(err)
	}
	buf := testutil.BuildIPv4UDP(netip.MustParseAddrPort("10.0.0.2:40000"), netip.MustParseAddrPort("198.51.100.20:53"), []byte("bench"))
	info, err := ip.Parse(buf.Bytes())
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := n.RewriteForward(e, buf, &info); err != nil {
			b.Fatalf("RewriteForward: %v", err)
		}
	}
	b.StopTimer()
	if info.Src.String() != "203.0.113.1" {
		b.Fatalf("src = %s", info.Src)
	}
	l4 := buf.Bytes()[info.L4Off : info.L4Off+info.L4Len]
	if ip.L4Checksum(info.Src, info.Dst, 17, l4) != 0 {
		b.Fatal("UDP checksum invalid after rewrite")
	}
}

// BenchmarkNATRewriteReplyUDP measures reply-direction SNAT rewriting, which
// restores the original internal destination and port.
func BenchmarkNATRewriteReplyUDP(b *testing.B) {
	n := benchNAT()
	e := newTestEntry(conntrack.Tuple{
		Src: netip.MustParseAddr("10.0.0.2"), Dst: netip.MustParseAddr("198.51.100.20"),
		SPort: 40000, DPort: 53, Proto: 17,
	})
	if err := n.ApplySNAT(e, 1); err != nil {
		b.Fatal(err)
	}
	buf := testutil.BuildIPv4UDP(netip.MustParseAddrPort("198.51.100.20:53"), netip.MustParseAddrPort("203.0.113.1:40000"), []byte("reply"))
	info, err := ip.Parse(buf.Bytes())
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := n.RewriteReply(e, buf, &info); err != nil {
			b.Fatalf("RewriteReply: %v", err)
		}
	}
	b.StopTimer()
	if info.Dst.String() != "10.0.0.2" {
		b.Fatalf("dst = %s", info.Dst)
	}
}

// BenchmarkNATNewFlowLookupMissAndDNAT measures the new-flow decision path:
// DNAT rule miss and SNAT mapping selection on a fresh entry.
func BenchmarkNATNewFlowDecide(b *testing.B) {
	n := New(Config{
		Enabled: true,
		DNAT: []DNATRule{{
			InIf: 1, Proto: 6, Dest: netip.MustParseAddrPort("203.0.113.1:8080"),
			To: netip.MustParseAddrPort("10.0.0.2:80"), Enabled: true,
		}},
		SNAT: []SNATRule{{
			OutIf: 1, Source: netip.MustParsePrefix("10.0.0.0/24"), To: netip.MustParseAddr("203.0.113.1"),
		}},
		PortMin: 1024, PortMax: 65535,
	}, clock.NewVirtualClock(1))
	orig := conntrack.Tuple{
		Src: netip.MustParseAddr("10.0.0.2"), Dst: netip.MustParseAddr("198.51.100.20"),
		SPort: 40000, DPort: 443, Proto: 6,
	}
	e := newTestEntry(orig)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.NAT = conntrack.NATInfo{}
		if n.ApplyDNAT(e, 1) {
			b.Fatal("unexpected DNAT match")
		}
		if err := n.ApplySNAT(e, 1); err != nil {
			b.Fatal(err)
		}
		n.Release(e)
	}
}
