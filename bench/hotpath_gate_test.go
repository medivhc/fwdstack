package bench

import (
	"runtime"
	"sort"
	"testing"

	"github.com/medivhc/fwdstack/internal/testutil"
)

// The hot-path gate pins the P38 medians documented in docs/benchmarks.md
// §29: pure lookup and single-core forwarding at the rule counts where the
// P37 integer-key index has to stay flat. The two gateway cases pin the P43
// medians from §34, which cover the P40 gateway-folded index with the P43
// precomputed masks. Each case is measured three times in-process and the
// gate compares the median of those runs against the recorded 3x5 median.
// Timing is a coarse guardrail because these numbers come from a shared
// development machine; the deterministic signal is the allocation budget,
// which must stay at 0 B/op and 0 allocs/op.
const (
	hotPathWarnFactor = 1.20 // docs §7 re-measure boundary, logged only
	hotPathFailFactor = 2.50 // same coarse ns budget policy as §7.1
	hotPathRounds     = 3
)

type hotPathCase struct {
	name   string
	fn     func(*testing.B)
	baseNS float64
}

func TestHotPathPerformanceGate(t *testing.T) {
	if testing.Short() {
		t.Skip("hot-path performance gate skipped in -short mode")
	}
	if testutil.RaceEnabled {
		t.Skip("hot-path performance gate skipped under -race")
	}
	setGateBenchtime()
	scale := testutil.PerfScale(t)

	cases := []hotPathCase{
		{"lookup/ipv4/rules=1", hotPathLookupV4(1), 26.11},
		{"lookup/ipv4/rules=16", hotPathLookupV4(16), 28.29},
		{"lookup/ipv4/rules=128", hotPathLookupV4(128), 28.54},
		{"lookup/ipv4/rules=1024", hotPathLookupV4(1024), 26.81},
		{"lookup/ipv6/rules=1", hotPathLookupV6(1), 24.53},
		{"lookup/ipv6/rules=16", hotPathLookupV6(16), 37.99},
		{"lookup/ipv6/rules=128", hotPathLookupV6(128), 38.61},
		{"lookup/ipv6/rules=1024", hotPathLookupV6(1024), 36.55},
		{"forward/ipv4/rules=1", hotPathForwardV4(1), 83.55},
		{"forward/ipv4/rules=16", hotPathForwardV4(16), 79.36},
		{"forward/ipv4/rules=128", hotPathForwardV4(128), 80.17},
		{"forward/ipv4/rules=1024", hotPathForwardV4(1024), 79.36},
		{"forward/ipv6/rules=1", hotPathForwardV6(1), 75.84},
		{"forward/ipv6/rules=16", hotPathForwardV6(16), 95.84},
		{"forward/ipv6/rules=128", hotPathForwardV6(128), 96.53},
		{"forward/ipv6/rules=1024", hotPathForwardV6(1024), 97.05},
		{"forward/ipv4/gateway=1024", hotPathForwardGatewayV4(1024), 82.07},
		{"forward/ipv6/gateway=1024", hotPathForwardGatewayV6(1024), 100.15},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			medianNS, maxBytes, maxAllocs := hotPathMedian(t, tc.fn)
			warnBudget := tc.baseNS * hotPathWarnFactor * scale
			failBudget := tc.baseNS * hotPathFailFactor * scale
			switch {
			case medianNS > failBudget:
				t.Errorf("median ns/op = %.2f, budget %.2f (P38 %.2f x%.2f, %s=%.2f)",
					medianNS, failBudget, tc.baseNS, hotPathFailFactor,
					testutil.PerfScaleEnv, scale)
			case medianNS > warnBudget:
				t.Logf("median ns/op = %.2f is above the %.0f%% P38 boundary %.2f",
					medianNS, (hotPathWarnFactor-1)*100, warnBudget)
			}
			if maxBytes > 0 {
				t.Errorf("B/op = %.0f, want 0 on the hot path", maxBytes)
			}
			if maxAllocs > 0 {
				t.Errorf("allocs/op = %.0f, want 0 on the hot path", maxAllocs)
			}
		})
	}
}

// hotPathMedian runs fn hotPathRounds times and returns the median ns/op plus
// the worst allocation counts across rounds. Worst-case allocations catch a
// benchmark that only allocates occasionally, which a median would hide.
func hotPathMedian(t *testing.T, fn func(*testing.B)) (medianNS, maxBytes, maxAllocs float64) {
	t.Helper()
	ns := make([]float64, 0, hotPathRounds)
	for i := 0; i < hotPathRounds; i++ {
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

// The closures below mirror the documented single-core measurements: the
// lookup cases use the same /24 and /64 fixtures as the route benchmarks, and
// the forwarding cases run benchmarkForward* with one worker, which the
// scaling benchmarks pin to GOMAXPROCS=1.

func hotPathLookupV4(rules int) func(*testing.B) {
	return func(b *testing.B) {
		tbl, dst := forwardBenchTable(b, rules)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, ok := tbl.Lookup(dst); !ok {
				b.Fatal("lookup failed")
			}
		}
	}
}

func hotPathLookupV6(rules int) func(*testing.B) {
	return func(b *testing.B) {
		tbl, dst := forwardBenchTableV6(b, rules)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, ok := tbl.Lookup(dst); !ok {
				b.Fatal("lookup failed")
			}
		}
	}
}

func hotPathForwardV4(rules int) func(*testing.B) {
	return func(b *testing.B) {
		old := runtime.GOMAXPROCS(1)
		defer runtime.GOMAXPROCS(old)
		benchmarkForwardIPv4(b, rules, 1)
	}
}

func hotPathForwardV6(rules int) func(*testing.B) {
	return func(b *testing.B) {
		old := runtime.GOMAXPROCS(1)
		defer runtime.GOMAXPROCS(old)
		benchmarkForwardIPv6(b, rules, 1)
	}
}

// hotPathForwardGateway* pin the gateway-shaped table from P40: one directly
// connected link route plus 1024 prefixes resolved through its gateway. The
// P40 index folds gateway reachability into the snapshot, so these cases keep
// the single-probe fast path honest.
func hotPathForwardGatewayV4(rules int) func(*testing.B) {
	return func(b *testing.B) {
		old := runtime.GOMAXPROCS(1)
		defer runtime.GOMAXPROCS(old)
		tbl, dst := forwardBenchGatewayTable(b, rules)
		base := forwardBenchPacket(b, dst)
		want, ok := tbl.Lookup(dst)
		if !ok {
			b.Fatalf("Lookup(%v) failed", dst)
		}
		pkt := base.Clone(nil)
		b.SetBytes(int64(base.Len))
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if !forwardBenchStep(pkt, tbl, want) {
				b.Fatal("forwarding decision failed")
			}
		}
	}
}

func hotPathForwardGatewayV6(rules int) func(*testing.B) {
	return func(b *testing.B) {
		old := runtime.GOMAXPROCS(1)
		defer runtime.GOMAXPROCS(old)
		tbl, dst := forwardBenchGatewayTableV6(b, rules)
		base := forwardBenchPacketV6(b, dst)
		want, ok := tbl.Lookup(dst)
		if !ok {
			b.Fatalf("Lookup(%v) failed", dst)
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
