package bench

import (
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
