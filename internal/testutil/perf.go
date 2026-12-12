package testutil

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"testing"
)

// PerfScaleEnv is the environment variable that scales timing (ns/op) budgets
// in the performance gates. It exists because absolute ns/op baselines are
// only meaningful on hardware comparable to the machine that recorded them;
// shared or slower CI runners regularly exceed them without any regression.
//
// The default is 1.0, so a normal run keeps the documented budgets. Set it to
// a ratio such as 2 or 3 on a slower machine, or 0.5 to tighten the gate after
// a deliberate optimization. Allocation budgets (B/op and allocs/op) are
// deterministic and are never scaled.
const PerfScaleEnv = "FWDSTACK_PERF_SCALE"

// PerfScale returns the timing-budget multiplier from PerfScaleEnv. An unset
// variable means 1.0. Invalid, zero, negative, NaN or infinite values fail the
// test with an actionable message instead of silently changing the gate.
func PerfScale(tb testing.TB) float64 {
	tb.Helper()
	scale, err := parsePerfScale(os.Getenv(PerfScaleEnv))
	if err != nil {
		tb.Fatalf("invalid %s: %v", PerfScaleEnv, err)
	}
	return scale
}

func parsePerfScale(raw string) (float64, error) {
	if raw == "" {
		return 1.0, nil
	}
	scale, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a number", raw)
	}
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale <= 0 {
		return 0, fmt.Errorf("%q must be a finite number greater than 0", raw)
	}
	return scale, nil
}
