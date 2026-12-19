package forward

import (
	"bytes"
	"context"
	"io"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// benchSinkDevice discards egress packets so the forward benchmarks measure
// the engine path without retaining an unbounded write history.
type benchSinkDevice struct {
	name string
	mtu  int
}

func (d *benchSinkDevice) Read([][]byte, []int, int) (int, error) { return 0, io.EOF }
func (d *benchSinkDevice) Write(bufs [][]byte, _ int) (int, error) {
	return len(bufs), nil
}
func (d *benchSinkDevice) MTU() (int, error)          { return d.mtu, nil }
func (d *benchSinkDevice) Name() (string, error)      { return d.name, nil }
func (d *benchSinkDevice) Events() <-chan tunio.Event { return nil }
func (d *benchSinkDevice) BatchSize() int             { return 1 }
func (d *benchSinkDevice) Close() error               { return nil }

func newIngestBenchEngine(b *testing.B, v6 bool) (*Engine, *pkt.Pool, []byte) {
	b.Helper()
	routes := route.New()
	inDev := &benchSinkDevice{name: "tun0", mtu: 1500}
	outDev := &benchSinkDevice{name: "tun1", mtu: 1500}
	var raw []byte
	var err error
	if v6 {
		if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("2001:db8:2::/64"), IfIndex: 1}); err != nil {
			b.Fatalf("routes.Add: %v", err)
		}
		raw, err = buildUDPPacket(
			netip.MustParseAddrPort("[2001:db8:1::2]:40000"),
			netip.MustParseAddrPort("[2001:db8:2::2]:5353"),
			bytes.Repeat([]byte("f"), 64),
		)
	} else {
		if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
			b.Fatalf("routes.Add: %v", err)
		}
		raw, err = buildUDPPacket(
			netip.MustParseAddrPort("10.0.0.2:40000"),
			netip.MustParseAddrPort("10.0.1.2:5353"),
			bytes.Repeat([]byte("f"), 64),
		)
	}
	if err != nil {
		b.Fatalf("buildUDPPacket: %v", err)
	}
	pool := pkt.NewPool(65535)
	eng, err := New(config.Config{}, Dependencies{Routes: routes, Pool: pool})
	if err != nil {
		b.Fatalf("forward.New: %v", err)
	}
	if v6 {
		if err := eng.AddInterface(Interface{
			ID: 0, Device: inDev,
			Addrs:   []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/64")},
			Forward: true,
		}); err != nil {
			b.Fatalf("AddInterface 0: %v", err)
		}
		if err := eng.AddInterface(Interface{
			ID: 1, Device: outDev,
			Addrs:   []netip.Prefix{netip.MustParsePrefix("2001:db8:2::/64")},
			Forward: true,
		}); err != nil {
			b.Fatalf("AddInterface 1: %v", err)
		}
	} else {
		if err := eng.AddInterface(Interface{
			ID: 0, Device: inDev,
			Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")},
			Forward: true,
		}); err != nil {
			b.Fatalf("AddInterface 0: %v", err)
		}
		if err := eng.AddInterface(Interface{
			ID: 1, Device: outDev,
			Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")},
			Forward: true,
		}); err != nil {
			b.Fatalf("AddInterface 1: %v", err)
		}
	}
	b.Cleanup(func() { _ = eng.Close(context.Background()) })
	return eng, pool, raw
}

func runIngestBench(b *testing.B, eng *Engine, pool *pkt.Pool, raw []byte) {
	b.Helper()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get()
		if cap(buf.B) < len(raw) {
			buf.B = make([]byte, len(raw))
		} else {
			buf.B = buf.B[:len(raw)]
		}
		copy(buf.B, raw)
		buf.Len = len(raw)
		if got := eng.Ingest(0, buf, int64(i+1)); got != VerdictForward {
			b.Fatalf("Ingest verdict = %v, want VerdictForward", got)
		}
	}
}

// BenchmarkForwardIngestUDP measures the P51 hot forwarding path for an IPv4
// UDP datagram: pool acquisition + packet copy into the pooled buffer, parse,
// header checksum validation, stats accounting, route lookup, TTL decrement,
// synchronous egress write and buffer release.
func BenchmarkForwardIngestUDP(b *testing.B) {
	eng, pool, raw := newIngestBenchEngine(b, false)
	runIngestBench(b, eng, pool, raw)
}

// BenchmarkForwardIngestUDPIPv6 measures the same forwarding path for an IPv6
// UDP datagram (no IPv4 header checksum, IPv6 hop-limit decrement).
func BenchmarkForwardIngestUDPIPv6(b *testing.B) {
	eng, pool, raw := newIngestBenchEngine(b, true)
	runIngestBench(b, eng, pool, raw)
}

// BenchmarkForwardSendUDP measures the locally generated UDP reply path used
// by CLI UDP echo endpoints: header/UDP construction and checksum, pool
// acquisition and copy, route lookup, egress write and release.
func BenchmarkForwardSendUDP(b *testing.B) {
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.0.0/24"), IfIndex: 0}); err != nil {
		b.Fatalf("routes.Add: %v", err)
	}
	pool := pkt.NewPool(65535)
	eng, err := New(config.Config{}, Dependencies{Routes: routes, Pool: pool})
	if err != nil {
		b.Fatalf("forward.New: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 0, Device: &benchSinkDevice{name: "tun0", mtu: 1500},
		Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")},
		Forward: true,
	}); err != nil {
		b.Fatalf("AddInterface: %v", err)
	}
	b.Cleanup(func() { _ = eng.Close(context.Background()) })

	src := netip.MustParseAddrPort("10.0.0.1:5353")
	dst := netip.MustParseAddrPort("10.0.0.2:41000")
	payload := bytes.Repeat([]byte("p"), 64)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := eng.SendUDP(src, dst, payload); err != nil {
			b.Fatalf("SendUDP: %v", err)
		}
	}
}
