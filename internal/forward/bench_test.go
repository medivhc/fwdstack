package forward

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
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

func pooledBenchBuffer(pool *pkt.Pool, raw []byte) *pkt.Buffer {
	buf := pool.Get()
	if cap(buf.B) < len(raw) {
		buf.B = make([]byte, len(raw))
	} else {
		buf.B = buf.B[:len(raw)]
	}
	copy(buf.B, raw)
	buf.Len = len(raw)
	return buf
}

func runIngestBench(b *testing.B, eng *Engine, pool *pkt.Pool, raw []byte) {
	b.Helper()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pooledBenchBuffer(pool, raw)
		if got := eng.Ingest(0, buf, int64(i+1)); got != VerdictForward {
			b.Fatalf("Ingest verdict = %v, want VerdictForward", got)
		}
	}
}

func benchIPv4Fragments(raw []byte, firstLen int, id uint16) (first, second []byte) {
	makeFrag := func(offset, n int, more bool) []byte {
		frag := make([]byte, 20+n)
		copy(frag[:20], raw[:20])
		binary.BigEndian.PutUint16(frag[2:4], uint16(len(frag)))
		binary.BigEndian.PutUint16(frag[4:6], id)
		flags := uint16(offset / 8)
		if more {
			flags |= 0x2000
		}
		binary.BigEndian.PutUint16(frag[6:8], flags)
		ip.UpdateChecksum(frag, ip.Info{Version: ip.V4, IHL: 20})
		copy(frag[20:], raw[20+offset:20+offset+n])
		return frag
	}
	l4Len := len(raw) - 20
	return makeFrag(0, firstLen, true), makeFrag(firstLen, l4Len-firstLen, false)
}

func benchIPv6Fragments(raw []byte, firstLen int, id uint32) (first, second []byte) {
	makeFrag := func(offset, n int, more bool) []byte {
		frag := make([]byte, 40+8+n)
		copy(frag[:40], raw[:40])
		binary.BigEndian.PutUint16(frag[4:6], uint16(8+n))
		frag[6] = 44 // Fragment header
		frag[40] = raw[6]
		off := uint16(offset)
		if more {
			off |= 0x1
		}
		binary.BigEndian.PutUint16(frag[42:44], off)
		binary.BigEndian.PutUint32(frag[44:48], id)
		copy(frag[48:], raw[40+offset:40+offset+n])
		return frag
	}
	l4Len := len(raw) - 40
	return makeFrag(0, firstLen, true), makeFrag(firstLen, l4Len-firstLen, false)
}

func runFragmentIngestBench(b *testing.B, eng *Engine, pool *pkt.Pool, first, second []byte) {
	b.Helper()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := eng.Ingest(0, pooledBenchBuffer(pool, second), int64(i*2+1)); got != VerdictDrop {
			b.Fatalf("partial fragment verdict = %v, want VerdictDrop", got)
		}
		if got := eng.Ingest(0, pooledBenchBuffer(pool, first), int64(i*2+2)); got != VerdictForward {
			b.Fatalf("completing fragment verdict = %v, want VerdictForward", got)
		}
	}
	b.StopTimer()
	if got := pool.Outstanding(); got != 0 {
		b.Fatalf("pool outstanding after fragment forwarding = %d, want 0", got)
	}
}

// BenchmarkForwardIngestIPv4Fragments measures a two-fragment IPv4 UDP pair
// (second fragment first, then the first fragment) through Engine.Ingest,
// including IPv4 reassembly, route lookup, TTL decrement, synchronous egress
// write and buffer release.
func BenchmarkForwardIngestIPv4Fragments(b *testing.B) {
	eng, pool, raw := newIngestBenchEngine(b, false)
	first, second := benchIPv4Fragments(raw, 24, 0x5151)
	runFragmentIngestBench(b, eng, pool, first, second)
}

// BenchmarkForwardIngestIPv6Fragments measures the P52 IPv6 fragment
// reassembly path through Engine.Ingest for an out-of-order two-fragment pair,
// including Fragment-header removal, hop-limit decrement and synchronous
// egress write.
func BenchmarkForwardIngestIPv6Fragments(b *testing.B) {
	eng, pool, raw := newIngestBenchEngine(b, true)
	first, second := benchIPv6Fragments(raw, 24, 0x5252)
	runFragmentIngestBench(b, eng, pool, first, second)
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
