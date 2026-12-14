package bench

import (
	"math"
	"net/netip"
	"sort"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/testutil"
)

// The data-plane median gate pins the FS-iter 3x5 medians documented in
// docs/benchmarks.md §34 (fs-next-bench) for the packet/ICMP/UDP, TCP and IPv6 edge cases
// that are not covered by TestHotPathPerformanceGate (§30). Each case runs
// three times in-process and the median is compared with the recorded
// 15-sample median. Timing is a coarse guardrail (shared development
// machine); allocation budgets follow §12.6 and stay the deterministic
// signal. 20-worker and latency cases stay out: their ns/op depends on
// GOMAXPROCS and scheduler tail latency.
const (
	dataPathWarnFactor = 1.30 // re-measure boundary, logged only
	dataPathFailFactor = 2.50 // same coarse ns budget policy as §7.1
	dataPathRounds     = 3
)

type dataPathCase struct {
	name      string
	fn        func(*testing.B)
	baseNS    float64
	baseBytes float64
	baseAlloc float64
	checkNS   bool
}

func TestDataPlaneMedianGate(t *testing.T) {
	if testing.Short() {
		t.Skip("data-plane median gate skipped in -short mode")
	}
	if testutil.RaceEnabled {
		t.Skip("data-plane median gate skipped under -race")
	}
	setGateBenchtime()
	scale := testutil.PerfScale(t)

	cases := []dataPathCase{
		{
			name:      "IPv4Reassembly",
			fn:        BenchmarkIPv4Reassembly,
			baseNS:    6441.00,
			baseBytes: 12056,
			baseAlloc: 10,
			checkNS:   true,
		},
		{
			name:      "ICMPEchoIPv4",
			fn:        BenchmarkICMPEchoIPv4,
			baseNS:    245.60,
			baseBytes: 240,
			baseAlloc: 3,
			checkNS:   true,
		},
		{
			name:      "ICMPErrorIPv4",
			fn:        BenchmarkICMPErrorIPv4,
			baseNS:    337.50,
			baseBytes: 224,
			baseAlloc: 5,
			checkNS:   true,
		},
		{
			name:      "UDPLocalDeliverIPv4",
			fn:        BenchmarkUDPLocalDeliverIPv4,
			baseNS:    957.40,
			baseBytes: 1344,
			baseAlloc: 2,
			checkNS:   true,
		},
		{
			name:      "ICMPv6Echo",
			fn:        BenchmarkICMPv6Echo,
			baseNS:    258.30,
			baseBytes: 256,
			baseAlloc: 3,
			checkNS:   true,
		},
		{
			name:      "ICMPv6Error",
			fn:        BenchmarkICMPv6Error,
			baseNS:    467.80,
			baseBytes: 280,
			baseAlloc: 5,
			checkNS:   true,
		},
		{
			name:      "UDPLocalDeliverIPv6",
			fn:        BenchmarkUDPLocalDeliverIPv6,
			baseNS:    974.60,
			baseBytes: 1344,
			baseAlloc: 2,
			checkNS:   true,
		},
		{
			name:      "ForwardIPv6ExtensionHeader",
			fn:        BenchmarkForwardIPv6ExtensionHeader,
			baseNS:    96.99,
			baseBytes: 0,
			baseAlloc: 0,
			checkNS:   true,
		},
		{
			name:      "TCPThroughput",
			fn:        BenchmarkTCPThroughput,
			baseNS:    3272.00,
			baseBytes: 1760,
			baseAlloc: 6,
			checkNS:   true,
		},
		{
			name:      "TCPManyConnections",
			fn:        BenchmarkTCPManyConnections,
			baseNS:    3673.00,
			baseBytes: 1760,
			baseAlloc: 6,
			checkNS:   true,
		},
		{
			name:      "TCPConcurrentThroughput",
			fn:        BenchmarkTCPConcurrentThroughput,
			baseNS:    553.90,
			baseBytes: 1760,
			baseAlloc: 6,
			checkNS:   false,
		},
		{
			name:      "ForwardIPv6ExtChain/depth=1",
			fn:        dataPathExtChainV6(1),
			baseNS:    97.34,
			baseBytes: 0,
			baseAlloc: 0,
			checkNS:   true,
		},
		{
			name:      "ForwardIPv6ExtChain/depth=4",
			fn:        dataPathExtChainV6(4),
			baseNS:    100.10,
			baseBytes: 0,
			baseAlloc: 0,
			checkNS:   true,
		},
		{
			name:      "ForwardIPv6ExtChain/depth=8",
			fn:        dataPathExtChainV6(8),
			baseNS:    107.50,
			baseBytes: 0,
			baseAlloc: 0,
			checkNS:   true,
		},
		{
			name:      "ForwardIPv6ExtChain/depth=12",
			fn:        dataPathExtChainV6(12),
			baseNS:    116.00,
			baseBytes: 0,
			baseAlloc: 0,
			checkNS:   true,
		},
		{
			name:      "ForwardIPv6ExtChain/depth=16",
			fn:        dataPathExtChainV6(16),
			baseNS:    124.70,
			baseBytes: 0,
			baseAlloc: 0,
			checkNS:   true,
		},
		{
			name:      "ForwardIPv6HostRoute/rules=1",
			fn:        dataPathHostRouteV6(1),
			baseNS:    75.10,
			baseBytes: 0,
			baseAlloc: 0,
			checkNS:   true,
		},
		{
			name:      "ForwardIPv6HostRoute/rules=16",
			fn:        dataPathHostRouteV6(16),
			baseNS:    94.43,
			baseBytes: 0,
			baseAlloc: 0,
			checkNS:   true,
		},
		{
			name:      "ForwardIPv6HostRoute/rules=128",
			fn:        dataPathHostRouteV6(128),
			baseNS:    93.84,
			baseBytes: 0,
			baseAlloc: 0,
			checkNS:   true,
		},
		{
			name:      "ForwardIPv6HostRoute/rules=1024",
			fn:        dataPathHostRouteV6(1024),
			baseNS:    92.66,
			baseBytes: 0,
			baseAlloc: 0,
			checkNS:   true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			medianNS, maxBytes, maxAllocs := dataPathMedian(t, tc.fn)
			if tc.checkNS {
				warnBudget := tc.baseNS * dataPathWarnFactor * scale
				failBudget := tc.baseNS * dataPathFailFactor * scale
				switch {
				case medianNS > failBudget:
					t.Errorf("median ns/op = %.2f, budget %.2f (FS baseline %.2f x%.2f, %s=%.2f)",
						medianNS, failBudget, tc.baseNS, dataPathFailFactor,
						testutil.PerfScaleEnv, scale)
				case medianNS > warnBudget:
					t.Logf("median ns/op = %.2f is above the %.0f%% FS boundary %.2f",
						medianNS, (dataPathWarnFactor-1)*100, warnBudget)
				}
			}
			if tc.baseBytes == 0 {
				if maxBytes > 0 {
					t.Errorf("B/op = %.0f, want 0 on the data path", maxBytes)
				}
			} else if maxBytes > tc.baseBytes*1.5 {
				t.Errorf("B/op = %.0f, budget %.0f (FS baseline %.0f)",
					maxBytes, tc.baseBytes*1.5, tc.baseBytes)
			}
			allocBudget := math.Ceil(tc.baseAlloc * 1.25)
			if tc.baseAlloc == 0 {
				allocBudget = 0
			}
			if maxAllocs > allocBudget {
				t.Errorf("allocs/op = %.0f, budget %.0f (FS baseline %.0f)",
					maxAllocs, allocBudget, tc.baseAlloc)
			}
		})
	}
}

// dataPathMedian runs fn dataPathRounds times and returns the median ns/op
// plus the worst allocation counts across rounds, so a benchmark that only
// allocates occasionally cannot hide behind a median.
func dataPathMedian(t *testing.T, fn func(*testing.B)) (medianNS, maxBytes, maxAllocs float64) {
	t.Helper()
	ns := make([]float64, 0, dataPathRounds)
	for i := 0; i < dataPathRounds; i++ {
		res := testing.Benchmark(fn)
		if res.N == 0 {
			t.Fatal("benchmark produced no iterations")
		}
		ns = append(ns, float64(res.NsPerOp()))
		if got := float64(res.AllocedBytesPerOp()); got > maxBytes {
			maxBytes = got
		}
		if got := float64(res.AllocsPerOp()); got > maxAllocs {
			maxAllocs = got
		}
	}
	sort.Float64s(ns)
	return ns[len(ns)/2], maxBytes, maxAllocs
}

// The two closures below mirror the single sub-cases of
// BenchmarkForwardIPv6ExtChain and BenchmarkForwardIPv6HostRoute; testing.Benchmark
// cannot read nested sub-benchmark results, so the gate builds the same
// fixtures directly.
func dataPathExtChainV6(depth int) func(*testing.B) {
	return func(b *testing.B) {
		tbl, dst := forwardBenchTableV6(b, 1024)
		want, ok := tbl.Lookup(dst)
		if !ok {
			b.Fatalf("Lookup(%v) failed", dst)
		}
		src := netip.MustParseAddr("2001:db8:ffff::10")
		payload := fill(forwardBenchPayload, byte(0x40+depth))
		base := buildIPv6ExtChain(src, dst, 17, udpSegment(
			netip.AddrPortFrom(src, 12345),
			netip.AddrPortFrom(dst, 443),
			payload,
		), depth)
		if _, err := ip.Parse(base.Bytes()); err != nil {
			b.Fatalf("Parse: %v", err)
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
}

func dataPathHostRouteV6(rules int) func(*testing.B) {
	return func(b *testing.B) {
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
	}
}
