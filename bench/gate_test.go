package bench

import (
	"flag"
	"math"
	"testing"

	"github.com/medivhc/fwdstack/internal/testutil"
)

// gateCase pins one data-plane baseline. The reference numbers were refreshed
// in P17 from the fixed-single-core medians documented in docs/benchmarks.md
// §12. Timing budgets are deliberately loose because the measurements run on a
// shared development machine; allocation budgets are tight and are the primary
// regression signal.
type gateCase struct {
	name      string
	fn        func(*testing.B)
	baseNS    float64
	baseBytes float64
	baseAlloc float64
	nsFactor  float64 // 0 disables the timing check
}

func TestPerformanceGate(t *testing.T) {
	if testing.Short() {
		t.Skip("performance gate skipped in -short mode")
	}
	if testutil.RaceEnabled {
		t.Skip("performance gate skipped under -race")
	}
	setGateBenchtime()
	// Timing budgets are ns/op figures recorded on the baseline host; scale
	// them on slower machines. Allocation budgets stay fixed.
	scale := testutil.PerfScale(t)

	cases := []gateCase{
		{
			name:      "IPv4Reassembly",
			fn:        BenchmarkIPv4Reassembly,
			baseNS:    6384,
			baseBytes: 12056,
			baseAlloc: 10,
			nsFactor:  4,
		},
		{
			name:      "ICMPEchoIPv4",
			fn:        BenchmarkICMPEchoIPv4,
			baseNS:    241.1,
			baseBytes: 240,
			baseAlloc: 3,
			nsFactor:  6,
		},
		{
			name:      "ICMPErrorIPv4",
			fn:        BenchmarkICMPErrorIPv4,
			baseNS:    336.2,
			baseBytes: 224,
			baseAlloc: 5,
			nsFactor:  6,
		},
		{
			name:      "UDPLocalDeliverIPv4",
			fn:        BenchmarkUDPLocalDeliverIPv4,
			baseNS:    964.7,
			baseBytes: 1344,
			baseAlloc: 2,
			nsFactor:  4,
		},
		{
			name:      "TCPThroughput",
			fn:        BenchmarkTCPThroughput,
			baseNS:    3285,
			baseBytes: 1760,
			baseAlloc: 6,
			nsFactor:  5,
		},
		{
			name:      "TCPManyConnections",
			fn:        BenchmarkTCPManyConnections,
			baseNS:    3831,
			baseBytes: 1760,
			baseAlloc: 6,
			nsFactor:  6,
		},
		{
			name:      "TCPConcurrentThroughput",
			fn:        BenchmarkTCPConcurrentThroughput,
			baseNS:    687.8,
			baseBytes: 1760,
			baseAlloc: 6,
			// ns/op depends on GOMAXPROCS; gate allocations only.
			nsFactor: 0,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			res := testing.Benchmark(tc.fn)
			if res.N == 0 {
				t.Fatal("benchmark produced no iterations")
			}
			ns := float64(res.NsPerOp())
			bytes := float64(res.AllocedBytesPerOp())
			allocs := float64(res.AllocsPerOp())

			nsBudget := tc.baseNS * tc.nsFactor * scale
			if tc.nsFactor > 0 && ns > nsBudget {
				t.Errorf("ns/op = %.1f, budget %.1f (P17 %.1f x%.1f, %s=%.2f)",
					ns, nsBudget, tc.baseNS, tc.nsFactor, testutil.PerfScaleEnv, scale)
			}
			if bytes > tc.baseBytes*1.5 {
				t.Errorf("B/op = %.0f, budget %.0f (P17 %.0f)",
					bytes, tc.baseBytes*1.5, tc.baseBytes)
			}
			if allocs > math.Ceil(tc.baseAlloc*1.25) {
				t.Errorf("allocs/op = %.0f, budget %.0f (P17 %.0f)",
					allocs, math.Ceil(tc.baseAlloc*1.25), tc.baseAlloc)
			}
		})
	}
}

// setGateBenchtime shortens the default 1s benchmark window unless the caller
// explicitly supplied -benchtime. The gate needs enough samples for stable
// allocation counts, not a full throughput measurement.
func setGateBenchtime() {
	set := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "test.benchtime" {
			set = true
		}
	})
	if !set {
		_ = flag.Set("test.benchtime", "300ms")
	}
}
