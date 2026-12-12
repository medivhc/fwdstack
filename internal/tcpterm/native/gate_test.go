package native

import (
	"flag"
	"math"
	"testing"

	"github.com/medivhc/fwdstack/internal/testutil"
)

// TestPerformanceGate pins the TCP termination baseline recorded in
// docs/benchmarks.md §12 (P17 recalibration). Timing budgets are intentionally
// loose on this shared machine; allocation budgets are tight because they are
// deterministic and catch hot-path churn.
func TestPerformanceGate(t *testing.T) {
	if testing.Short() {
		t.Skip("performance gate skipped in -short mode")
	}
	if testutil.RaceEnabled {
		t.Skip("performance gate skipped under -race")
	}
	setGateBenchtime()
	// Timing budgets are absolute ns/op figures recorded on the baseline host.
	// Scale them on slower (or deliberately tuned) machines without touching
	// the deterministic allocation budgets.
	scale := testutil.PerfScale(t)

	cases := []struct {
		name      string
		fn        func(*testing.B)
		baseNS    float64
		baseBytes float64
		baseAlloc float64
		nsFactor  float64
	}{
		{"Handshake", BenchmarkHandshake, 32939, 9304, 107, 4},
		{"TCPDataLoopback", BenchmarkTCPDataLoopback, 3562, 1760, 6, 5},
		{"BuildTCPPacket", BenchmarkBuildTCPPacket, 1300, 1616, 2, 2.5},
		{"ParseSegment", BenchmarkParseSegment, 701, 0, 0, 4},
		{"TokenBucketAllow", BenchmarkTokenBucketAllow, 3.654, 0, 0, 20},
		{"StatsSnapshot", BenchmarkStatsSnapshot, 4.885, 0, 0, 11},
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
			if ns > nsBudget {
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
// explicitly supplied -benchtime.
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
