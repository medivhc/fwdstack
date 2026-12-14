package bench

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/route"
)

// The forwarding benchmarks in this file exercise the part of the IPv4 fast
// path that is implemented today: parse the packet, decrement TTL, refresh the
// IPv4 header checksum and make the longest-prefix routing decision. NAT,
// conntrack, queueing and TUN I/O are not part of the measured loop because
// those stages are still stubs in this tree.
const (
	forwardBenchPayload = 1200
	forwardBenchTTL     = 64
)

// forwardBenchTable builds a route table with one /24 route per rule. Routes
// are added in ascending order and the packet targets the last entry. Lookup
// uses a longest-prefix index, so rule position no longer changes the scan;
// using the last rule still keeps the fixture honest when the index is rebuilt
// or a future implementation falls back to a linear path.
func forwardBenchTable(tb testing.TB, rules int) (route.Table, netip.Addr) {
	tb.Helper()
	tbl := route.New()
	for i := 0; i < rules; i++ {
		addr := netip.AddrFrom4([4]byte{10, byte(i / 256), byte(i % 256), 0})
		r := route.Route{
			Dst:     netip.PrefixFrom(addr, 24),
			IfIndex: 1,
			Metric:  10,
		}
		if err := tbl.Add(r); err != nil {
			tb.Fatalf("Add(%v): %v", r, err)
		}
	}
	last := netip.AddrFrom4([4]byte{10, byte((rules - 1) / 256), byte((rules - 1) % 256), 1})
	return tbl, last
}

// forwardBenchPacket builds one IPv4/UDP packet addressed at the route created
// for the final rule.
func forwardBenchPacket(tb testing.TB, dst netip.Addr) *pkt.Buffer {
	tb.Helper()
	src := netip.MustParseAddr("192.0.2.10")
	payload := fill(forwardBenchPayload, 0x5a)
	l4 := udpSegment(
		netip.AddrPortFrom(src, 12345),
		netip.AddrPortFrom(dst, 443),
		payload,
	)
	in := buildIPv4(src, dst, 17, l4)
	if _, err := ip.Parse(in.Bytes()); err != nil {
		tb.Fatalf("Parse: %v", err)
	}
	return in
}

// forwardBenchTableV6 mirrors forwardBenchTable with one /64 route per rule in
// 2001:db8::/32. The fixture exercises the same prefix-length index as IPv4 but
// with 128-bit keys and an IPv6 pseudo-header checksum on the packet path.
func forwardBenchTableV6(tb testing.TB, rules int) (route.Table, netip.Addr) {
	tb.Helper()
	tbl := route.New()
	for i := 0; i < rules; i++ {
		addr := netip.AddrFrom16([16]byte{
			0x20, 0x01, 0x0d, 0xb8,
			byte(i >> 8), byte(i), 0, 0,
			0, 0, 0, 0, 0, 0, 0, 0,
		})
		r := route.Route{
			Dst:     netip.PrefixFrom(addr, 64),
			IfIndex: 1,
			Metric:  10,
		}
		if err := tbl.Add(r); err != nil {
			tb.Fatalf("Add(%v): %v", r, err)
		}
	}
	last := netip.AddrFrom16([16]byte{
		0x20, 0x01, 0x0d, 0xb8,
		byte((rules - 1) >> 8), byte((rules - 1) % 256), 0, 0,
		0, 0, 0, 0, 0, 0, 0, 1,
	})
	return tbl, last
}

// buildIPv6 serializes an IPv6 packet with a 40-byte header. The caller has
// already filled in the transport checksum including the IPv6 pseudo-header.
func buildIPv6(src, dst netip.Addr, proto uint8, l4 []byte) *pkt.Buffer {
	raw := make([]byte, 40+len(l4))
	raw[0] = 0x60
	binary.BigEndian.PutUint16(raw[4:6], uint16(len(l4)))
	raw[6] = proto
	raw[7] = 64
	s, d := src.Unmap().As16(), dst.Unmap().As16()
	copy(raw[8:24], s[:])
	copy(raw[24:40], d[:])
	copy(raw[40:], l4)
	return &pkt.Buffer{B: raw, Len: len(raw)}
}

// forwardBenchPacketV6 builds one IPv6/UDP packet addressed at the route
// created for the final rule.
func forwardBenchPacketV6(tb testing.TB, dst netip.Addr) *pkt.Buffer {
	tb.Helper()
	src := netip.MustParseAddr("2001:db8:ffff::10")
	payload := fill(forwardBenchPayload, 0x6b)
	l4 := udpSegment(
		netip.AddrPortFrom(src, 12345),
		netip.AddrPortFrom(dst, 443),
		payload,
	)
	in := buildIPv6(src, dst, 17, l4)
	if info, err := ip.Parse(in.Bytes()); err != nil || info.Version != ip.V6 {
		tb.Fatalf("Parse: %v, version=%v", err, info.Version)
	}
	return in
}

// forwardBenchStepV6 is the IPv6 counterpart of forwardBenchStep: decrement the
// hop limit and make the longest-prefix routing decision. IPv6 has no header
// checksum to refresh.
func forwardBenchStepV6(pkt *pkt.Buffer, tbl route.Table, want route.Route) bool {
	pkt.B[7] = forwardBenchTTL
	info, err := ip.Parse(pkt.Bytes())
	if err != nil || info.TTL <= 1 {
		return false
	}
	pkt.B[7] = info.TTL - 1
	got, ok := tbl.Lookup(info.Dst)
	return ok && got.Dst == want.Dst && got.IfIndex == want.IfIndex
}

// forwardBenchStep runs one forwarding decision over pkt. It deliberately does
// not allocate so the benchmark can assert the zero-allocation property of the
// implemented fast-path operators.
func forwardBenchStep(pkt *pkt.Buffer, tbl route.Table, want route.Route) bool {
	pkt.B[8] = forwardBenchTTL
	info, err := ip.Parse(pkt.Bytes())
	if err != nil || info.TTL <= 1 {
		return false
	}
	pkt.B[8] = info.TTL - 1
	ip.UpdateChecksum(pkt.B, info)
	got, ok := tbl.Lookup(info.Dst)
	return ok && got.Dst == want.Dst && got.IfIndex == want.IfIndex
}

// benchmarkForwardIPv4 runs workers independent forwarding loops against one
// shared, read-only route table. Each worker owns a packet buffer because the
// loop rewrites the TTL and header checksum.
func benchmarkForwardIPv4(b *testing.B, rules, workers int) {
	b.Helper()
	tbl, dst := forwardBenchTable(b, rules)
	base := forwardBenchPacket(b, dst)
	want, ok := tbl.Lookup(dst)
	if !ok {
		b.Fatalf("Lookup(%v) failed for %d rules", dst, rules)
	}

	pkts := make([]*pkt.Buffer, workers)
	for i := range pkts {
		pkts[i] = base.Clone(nil)
	}

	b.SetBytes(int64(base.Len))
	b.ReportAllocs()
	b.ResetTimer()
	if workers == 1 {
		pkt := pkts[0]
		for i := 0; i < b.N; i++ {
			if !forwardBenchStep(pkt, tbl, want) {
				b.Fatal("forwarding decision failed")
			}
		}
		return
	}

	var next int32 = -1
	b.RunParallel(func(pb *testing.PB) {
		idx := int(atomic.AddInt32(&next, 1))
		if idx >= len(pkts) {
			b.Errorf("RunParallel started more than %d workers", len(pkts))
			return
		}
		pkt := pkts[idx]
		for pb.Next() {
			if !forwardBenchStep(pkt, tbl, want) {
				b.Errorf("forwarding decision failed")
				return
			}
		}
	})
	b.StopTimer()
}

// BenchmarkForwardIPv4Scaling measures forwarding throughput as the routing
// rule set grows from 1 to 1024 entries and as the number of workers grows.
// GOMAXPROCS is scoped to each worker count so RunParallel uses exactly that
// many goroutines. The reported bytes are whole IPv4 packets (20B IP + 8B UDP
// + 1200B payload).
func BenchmarkForwardIPv4Scaling(b *testing.B) {
	maxProcs := runtime.GOMAXPROCS(0)
	for _, rules := range []int{1, 16, 128, 1024} {
		rules := rules
		b.Run(fmt.Sprintf("rules=%d", rules), func(b *testing.B) {
			for _, workers := range []int{1, 2, 4, 8, 16, 20} {
				if workers > maxProcs {
					continue
				}
				workers := workers
				b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
					old := runtime.GOMAXPROCS(workers)
					defer runtime.GOMAXPROCS(old)
					benchmarkForwardIPv4(b, rules, workers)
				})
			}
		})
	}
}

// benchmarkForwardIPv6 mirrors benchmarkForwardIPv4 with IPv6/UDP packets and
// /64 routes. Workers still share one read-only table and own their packet
// buffer.
func benchmarkForwardIPv6(b *testing.B, rules, workers int) {
	b.Helper()
	tbl, dst := forwardBenchTableV6(b, rules)
	base := forwardBenchPacketV6(b, dst)
	want, ok := tbl.Lookup(dst)
	if !ok {
		b.Fatalf("Lookup(%v) failed for %d rules", dst, rules)
	}

	pkts := make([]*pkt.Buffer, workers)
	for i := range pkts {
		pkts[i] = base.Clone(nil)
	}

	b.SetBytes(int64(base.Len))
	b.ReportAllocs()
	b.ResetTimer()
	if workers == 1 {
		pkt := pkts[0]
		for i := 0; i < b.N; i++ {
			if !forwardBenchStepV6(pkt, tbl, want) {
				b.Fatal("forwarding decision failed")
			}
		}
		return
	}

	var next int32 = -1
	b.RunParallel(func(pb *testing.PB) {
		idx := int(atomic.AddInt32(&next, 1))
		if idx >= len(pkts) {
			b.Errorf("RunParallel started more than %d workers", len(pkts))
			return
		}
		pkt := pkts[idx]
		for pb.Next() {
			if !forwardBenchStepV6(pkt, tbl, want) {
				b.Errorf("forwarding decision failed")
				return
			}
		}
	})
	b.StopTimer()
}

// BenchmarkForwardIPv6Scaling is the IPv6 counterpart of
// BenchmarkForwardIPv4Scaling. The reported bytes are whole IPv6 packets
// (40B IP + 8B UDP + 1200B payload).
func BenchmarkForwardIPv6Scaling(b *testing.B) {
	maxProcs := runtime.GOMAXPROCS(0)
	for _, rules := range []int{1, 16, 128, 1024} {
		rules := rules
		b.Run(fmt.Sprintf("rules=%d", rules), func(b *testing.B) {
			for _, workers := range []int{1, 2, 4, 8, 16, 20} {
				if workers > maxProcs {
					continue
				}
				workers := workers
				b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
					old := runtime.GOMAXPROCS(workers)
					defer runtime.GOMAXPROCS(old)
					benchmarkForwardIPv6(b, rules, workers)
				})
			}
		})
	}
}

// forwardBenchGatewayTable builds a forwarding-shaped table: one directly
// connected /24 plus `rules` prefixes that all point at a gateway inside that
// /24. Real forwarding tables look like this. The snapshot resolves gateway
// reachability at control-plane time, so the packet path stays on the indexed
// route entry instead of walking a second index per match.
func forwardBenchGatewayTable(tb testing.TB, rules int) (route.Table, netip.Addr) {
	tb.Helper()
	tbl := route.New()
	connected := route.Route{
		Dst:     netip.MustParsePrefix("192.0.2.0/24"),
		IfIndex: 1,
	}
	if err := tbl.Add(connected); err != nil {
		tb.Fatalf("Add(%v): %v", connected, err)
	}
	gw := netip.MustParseAddr("192.0.2.1")
	for i := 0; i < rules; i++ {
		r := route.Route{
			Dst:     netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(i / 256), byte(i % 256), 0}), 24),
			Gateway: gw,
			IfIndex: 1,
			Metric:  10,
		}
		if err := tbl.Add(r); err != nil {
			tb.Fatalf("Add(%v): %v", r, err)
		}
	}
	last := netip.AddrFrom4([4]byte{10, byte((rules - 1) / 256), byte((rules - 1) % 256), 1})
	return tbl, last
}

// forwardBenchGatewayTableV6 is the IPv6 counterpart: one directly connected
// /48 and `rules` /64 prefixes via a gateway inside it.
func forwardBenchGatewayTableV6(tb testing.TB, rules int) (route.Table, netip.Addr) {
	tb.Helper()
	tbl := route.New()
	connected := route.Route{
		Dst:     netip.MustParsePrefix("2001:db8:ffff::/48"),
		IfIndex: 1,
	}
	if err := tbl.Add(connected); err != nil {
		tb.Fatalf("Add(%v): %v", connected, err)
	}
	gw := netip.MustParseAddr("2001:db8:ffff::1")
	for i := 0; i < rules; i++ {
		r := route.Route{
			Dst: netip.PrefixFrom(netip.AddrFrom16([16]byte{
				0x20, 0x01, 0x0d, 0xb8,
				0, 0, byte(i >> 8), byte(i),
				0, 0, 0, 0, 0, 0, 0, 0,
			}), 64),
			Gateway: gw,
			IfIndex: 1,
			Metric:  10,
		}
		if err := tbl.Add(r); err != nil {
			tb.Fatalf("Add(%v): %v", r, err)
		}
	}
	last := netip.AddrFrom16([16]byte{
		0x20, 0x01, 0x0d, 0xb8,
		0, 0, byte((rules - 1) >> 8), byte((rules - 1) % 256),
		0, 0, 0, 0, 0, 0, 0, 1,
	})
	return tbl, last
}

// BenchmarkForwardGateway measures the forwarding decision when every route
// uses a gateway. The bound snapshot resolves gateway reachability up front, so
// the packet path pays one longest-prefix probe instead of also walking the
// directly connected index of the egress interface.
func BenchmarkForwardGateway(b *testing.B) {
	const rules = 1024
	for _, tc := range []struct {
		name string
		v6   bool
	}{
		{"ipv4", false},
		{"ipv6", true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var (
				tbl  route.Table
				dst  netip.Addr
				base *pkt.Buffer
			)
			if tc.v6 {
				tbl, dst = forwardBenchGatewayTableV6(b, rules)
				base = forwardBenchPacketV6(b, dst)
			} else {
				tbl, dst = forwardBenchGatewayTable(b, rules)
				base = forwardBenchPacket(b, dst)
			}
			want, ok := tbl.Lookup(dst)
			if !ok {
				b.Fatalf("Lookup(%v) failed", dst)
			}
			pkt := base.Clone(nil)
			step := forwardBenchStep
			if tc.v6 {
				step = forwardBenchStepV6
			}
			b.SetBytes(int64(base.Len))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if !step(pkt, tbl, want) {
					b.Fatal("forwarding decision failed")
				}
			}
		})
	}
}

// BenchmarkForwardGatewayParallel runs 20 independent workers against one
// read-only gateway table. Each worker owns its packet buffer because the
// forwarding step rewrites the TTL and IPv4 header checksum.
func BenchmarkForwardGatewayParallel(b *testing.B) {
	const rules = 1024
	const workers = 20
	for _, tc := range []struct {
		name string
		v6   bool
	}{
		{"ipv4", false},
		{"ipv6", true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var (
				tbl  route.Table
				dst  netip.Addr
				base *pkt.Buffer
			)
			if tc.v6 {
				tbl, dst = forwardBenchGatewayTableV6(b, rules)
				base = forwardBenchPacketV6(b, dst)
			} else {
				tbl, dst = forwardBenchGatewayTable(b, rules)
				base = forwardBenchPacket(b, dst)
			}
			want, ok := tbl.Lookup(dst)
			if !ok {
				b.Fatalf("Lookup(%v) failed", dst)
			}
			pkts := make([]*pkt.Buffer, workers)
			for i := range pkts {
				pkts[i] = base.Clone(nil)
			}
			step := forwardBenchStep
			if tc.v6 {
				step = forwardBenchStepV6
			}
			old := runtime.GOMAXPROCS(workers)
			defer runtime.GOMAXPROCS(old)
			b.SetBytes(int64(base.Len))
			b.ReportAllocs()
			b.ResetTimer()
			var next int32 = -1
			b.RunParallel(func(pb *testing.PB) {
				idx := int(atomic.AddInt32(&next, 1))
				if idx >= len(pkts) {
					b.Errorf("RunParallel started more than %d workers", len(pkts))
					return
				}
				pkt := pkts[idx]
				for pb.Next() {
					if !step(pkt, tbl, want) {
						b.Errorf("forwarding decision failed")
						return
					}
				}
			})
			b.StopTimer()
		})
	}
}

// buildIPv6WithExtensions serializes an IPv6 packet whose transport segment is
// preceded by a hop-by-hop and a destination-options header. Both are 8 bytes
// (hdr ext len = 0). The caller supplies the IPv6 pseudo-header checksum, which
// is independent of the extension chain.
func buildIPv6WithExtensions(src, dst netip.Addr, proto uint8, l4 []byte) *pkt.Buffer {
	const ext = 16 // two 8-byte extension headers
	raw := make([]byte, 40+ext+len(l4))
	raw[0] = 0x60
	binary.BigEndian.PutUint16(raw[4:6], uint16(ext+len(l4)))
	raw[6] = 0 // hop-by-hop options
	raw[7] = 64
	s, d := src.Unmap().As16(), dst.Unmap().As16()
	copy(raw[8:24], s[:])
	copy(raw[24:40], d[:])
	raw[40] = 60    // next: destination options
	raw[41] = 0     // hdr ext len: (0+1)*8 bytes
	raw[48] = proto // next transport protocol
	raw[49] = 0
	copy(raw[40+ext:], l4)
	return &pkt.Buffer{B: raw, Len: len(raw)}
}

// BenchmarkForwardIPv6ExtensionHeader measures the IPv6 forwarding decision
// when the packet carries a two-header extension chain. It exercises the
// extension walk in ip.Parse in addition to the hop-limit update and 128-bit
// longest-prefix lookup used by BenchmarkForwardIPv6Scaling.
func BenchmarkForwardIPv6ExtensionHeader(b *testing.B) {
	rules := 1024
	tbl, dst := forwardBenchTableV6(b, rules)
	src := netip.MustParseAddr("2001:db8:ffff::10")
	payload := fill(forwardBenchPayload, 0x7c)
	base := buildIPv6WithExtensions(src, dst, 17, udpSegment(
		netip.AddrPortFrom(src, 12345),
		netip.AddrPortFrom(dst, 443),
		payload,
	))
	info, err := ip.Parse(base.Bytes())
	if err != nil {
		b.Fatalf("Parse: %v", err)
	}
	if info.IHL != 56 || info.Proto != 17 {
		b.Fatalf("Parse: IHL=%d proto=%d, want 56/17", info.IHL, info.Proto)
	}
	want, ok := tbl.Lookup(dst)
	if !ok {
		b.Fatalf("Lookup(%v) failed", dst)
	}

	b.SetBytes(int64(base.Len))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !forwardBenchStepV6(base, tbl, want) {
			b.Fatal("forwarding decision failed")
		}
	}
}

// buildIPv6ExtChain serializes an IPv6 packet preceded by depth 8-byte
// destination-options headers. The last header points at the transport
// protocol. depth is capped at 16 by the parser.
func buildIPv6ExtChain(src, dst netip.Addr, proto uint8, l4 []byte, depth int) *pkt.Buffer {
	raw := make([]byte, 40+depth*8+len(l4))
	raw[0] = 0x60
	binary.BigEndian.PutUint16(raw[4:6], uint16(depth*8+len(l4)))
	raw[6] = 60 // destination options
	raw[7] = 64
	s, d := src.Unmap().As16(), dst.Unmap().As16()
	copy(raw[8:24], s[:])
	copy(raw[24:40], d[:])
	for i := 0; i < depth; i++ {
		off := 40 + i*8
		raw[off] = 60
		if i == depth-1 {
			raw[off] = proto
		}
		raw[off+1] = 0 // (0+1)*8 bytes
	}
	copy(raw[40+depth*8:], l4)
	return &pkt.Buffer{B: raw, Len: len(raw)}
}

// BenchmarkForwardIPv6ExtChain measures the extension-header walk on the
// forwarding path at the parser's 16-header cap. The transport segment and the
// 1024-rule /64 table stay fixed, so the delta is the chain walk only.
func BenchmarkForwardIPv6ExtChain(b *testing.B) {
	rules := 1024
	tbl, dst := forwardBenchTableV6(b, rules)
	want, ok := tbl.Lookup(dst)
	if !ok {
		b.Fatalf("Lookup(%v) failed", dst)
	}
	src := netip.MustParseAddr("2001:db8:ffff::10")
	for _, depth := range []int{1, 4, 8, 12, 16} {
		depth := depth
		b.Run(fmt.Sprintf("depth=%d", depth), func(b *testing.B) {
			payload := fill(forwardBenchPayload, byte(0x40+depth))
			base := buildIPv6ExtChain(src, dst, 17, udpSegment(
				netip.AddrPortFrom(src, 12345),
				netip.AddrPortFrom(dst, 443),
				payload,
			), depth)
			info, err := ip.Parse(base.Bytes())
			if err != nil {
				b.Fatalf("Parse: %v", err)
			}
			if info.Proto != 17 || info.IHL != 40+depth*8 {
				b.Fatalf("Parse: IHL=%d proto=%d, want %d/17", info.IHL, info.Proto, 40+depth*8)
			}

			b.SetBytes(int64(base.Len))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if !forwardBenchStepV6(base, tbl, want) {
					b.Fatal("forwarding decision failed")
				}
			}
		})
	}
}

// forwardBenchTableV6Host builds one /128 route per rule. It is the edge case
// for the prefix index: every route sits at the maximum prefix length and the
// packet must hit the final, most recently inserted entry.
func forwardBenchTableV6Host(tb testing.TB, rules int) (route.Table, netip.Addr) {
	tb.Helper()
	tbl := route.New()
	for i := 0; i < rules; i++ {
		addr := netip.AddrFrom16([16]byte{
			0x20, 0x01, 0x0d, 0xb8,
			0, 0, 0, 0,
			0, 0, 0x01, byte(i >> 8), byte(i), 0x01,
		})
		r := route.Route{
			Dst:     netip.PrefixFrom(addr, 128),
			IfIndex: 1,
			Metric:  10,
		}
		if err := tbl.Add(r); err != nil {
			tb.Fatalf("Add(%v): %v", r, err)
		}
	}
	last := netip.AddrFrom16([16]byte{
		0x20, 0x01, 0x0d, 0xb8,
		0, 0, 0, 0,
		0, 0, 0x01, byte((rules - 1) >> 8), byte((rules - 1) % 256), 0x01,
	})
	return tbl, last
}

// forwardBenchTableV6Mixed builds rules /64 routes plus one overlapping /128
// host route. The packet targets the host route, so the lookup must prefer the
// longer prefix even though the /64 index entry also contains it.
func forwardBenchTableV6Mixed(tb testing.TB, rules int) (route.Table, netip.Addr) {
	tb.Helper()
	tbl := route.New()
	for i := 0; i < rules; i++ {
		addr := netip.AddrFrom16([16]byte{
			0x20, 0x01, 0x0d, 0xb8,
			byte(i >> 8), byte(i), 0, 0,
			0, 0, 0, 0, 0, 0, 0, 0,
		})
		r := route.Route{
			Dst:     netip.PrefixFrom(addr, 64),
			IfIndex: 1,
			Metric:  10,
		}
		if err := tbl.Add(r); err != nil {
			tb.Fatalf("Add(%v): %v", r, err)
		}
	}
	host := netip.MustParseAddr("2001:db8::1")
	r := route.Route{Dst: netip.PrefixFrom(host, 128), IfIndex: 2, Metric: 0}
	if err := tbl.Add(r); err != nil {
		tb.Fatalf("Add(%v): %v", r, err)
	}
	return tbl, host
}

// BenchmarkForwardIPv6HostRouteMixed measures longest-prefix selection when a
// /128 host route overlaps a table of /64 rules. It complements the all-/128
// case and checks that the host route wins without a linear scan.
func BenchmarkForwardIPv6HostRouteMixed(b *testing.B) {
	for _, rules := range []int{16, 128, 1024} {
		rules := rules
		b.Run(fmt.Sprintf("rules=%d", rules), func(b *testing.B) {
			tbl, dst := forwardBenchTableV6Mixed(b, rules)
			base := forwardBenchPacketV6(b, dst)
			want, ok := tbl.Lookup(dst)
			if !ok || want.Dst.Bits() != 128 || want.IfIndex != 2 {
				b.Fatalf("Lookup(%v) = %+v, %v; want /128 dev 2", dst, want, ok)
			}
			pkt := base.Clone(nil)

			b.SetBytes(int64(base.Len))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if !forwardBenchStepV6(pkt, tbl, want) {
					b.Fatal("forwarding decision failed")
				}
			}
		})
	}
}

// BenchmarkForwardIPv6HostRoute measures longest-prefix lookup when every rule
// is a /128 host route. It complements BenchmarkForwardIPv6Scaling (/64) and
// checks that the edge prefix length does not introduce a linear scan or
// allocation.
func BenchmarkForwardIPv6HostRoute(b *testing.B) {
	for _, rules := range []int{1, 16, 128, 1024} {
		rules := rules
		b.Run(fmt.Sprintf("rules=%d", rules), func(b *testing.B) {
			tbl, dst := forwardBenchTableV6Host(b, rules)
			base := forwardBenchPacketV6(b, dst)
			want, ok := tbl.Lookup(dst)
			if !ok {
				b.Fatalf("Lookup(%v) failed for %d host routes", dst, rules)
			}
			pkt := base.Clone(nil)

			b.SetBytes(int64(base.Len))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if !forwardBenchStepV6(pkt, tbl, want) {
					b.Fatal("forwarding decision failed")
				}
			}
		})
	}
}
