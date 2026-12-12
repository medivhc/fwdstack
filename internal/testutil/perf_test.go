package testutil

import (
	"math"
	"testing"
)

func TestParsePerfScale(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    float64
		wantErr bool
	}{
		{name: "unset defaults to one", raw: "", want: 1.0},
		{name: "integer", raw: "2", want: 2},
		{name: "fraction", raw: "0.5", want: 0.5},
		{name: "decimal", raw: "1.75", want: 1.75},
		{name: "zero is rejected", raw: "0", wantErr: true},
		{name: "negative is rejected", raw: "-1", wantErr: true},
		{name: "not a number", raw: "fast", wantErr: true},
		{name: "NaN is rejected", raw: "NaN", wantErr: true},
		{name: "positive infinity is rejected", raw: "+Inf", wantErr: true},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got, err := parsePerfScale(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parsePerfScale(%q) = %v, want error", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parsePerfScale(%q): %v", tc.raw, err)
			}
			if math.Abs(got-tc.want) > 1e-12 {
				t.Fatalf("parsePerfScale(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestPerfScaleReadsEnvironment(t *testing.T) {
	t.Setenv(PerfScaleEnv, "3.5")
	if got := PerfScale(t); got != 3.5 {
		t.Fatalf("PerfScale() = %v, want 3.5", got)
	}
}

func TestPerfScaleDefaultsToOne(t *testing.T) {
	t.Setenv(PerfScaleEnv, "")
	if got := PerfScale(t); got != 1.0 {
		t.Fatalf("PerfScale() = %v, want 1.0", got)
	}
}
