package forward

import (
	"bytes"
	"context"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/route"
)

// BenchmarkForwardIngestUDPConntrackNAT measures the steady-state IPv4 UDP
// forwarding fast path with conntrack lookup/update and SNAT header+UDP
// checksum rewrite enabled, for a single already-established flow.
func BenchmarkForwardIngestUDPConntrackNAT(b *testing.B) {
	clk := clock.NewVirtualClock(1)
	n := nat.New(nat.Config{
		Enabled: true,
		SNAT: []nat.SNATRule{{
			OutIf:  1,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     netip.MustParseAddr("203.0.113.1"),
		}},
	}, clk)
	ct := conntrack.New(conntrack.Config{MaxEntries: 1024, OnDelete: n.Release}, clk)
	defer ct.Close()
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("198.51.100.0/24"), IfIndex: 1}); err != nil {
		b.Fatal(err)
	}
	pool := pkt.NewPool(65535)
	eng, err := New(config.Config{}, Dependencies{
		Clock: clk, Routes: routes, Pool: pool, Conntrack: ct, NAT: n,
	})
	if err != nil {
		b.Fatal(err)
	}
	if err := eng.AddInterface(Interface{
		ID: 0, Device: &benchSinkDevice{name: "tun0", mtu: 1500},
		Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")},
		Forward: true,
	}); err != nil {
		b.Fatal(err)
	}
	if err := eng.AddInterface(Interface{
		ID: 1, Device: &benchSinkDevice{name: "tun1", mtu: 1500},
		Addrs:   []netip.Prefix{netip.MustParsePrefix("203.0.113.1/24")},
		Forward: true,
	}); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = eng.Close(context.Background()) })

	raw, err := buildUDPPacket(
		netip.MustParseAddrPort("10.0.0.2:40000"),
		netip.MustParseAddrPort("198.51.100.20:53"),
		bytes.Repeat([]byte("f"), 64),
	)
	if err != nil {
		b.Fatal(err)
	}
	// Pre-create the flow so b.N measures steady-state lookup/update/NAT.
	eng.Ingest(0, pooledBenchBuffer(pool, raw), 1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pooledBenchBuffer(pool, raw)
		if got := eng.Ingest(0, buf, int64(i+2)); got != VerdictForward {
			b.Fatalf("Ingest verdict = %v, want VerdictForward", got)
		}
	}
}
