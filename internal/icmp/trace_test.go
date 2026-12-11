package icmp

import (
	"errors"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/testutil"
	"github.com/medivhc/fwdstack/internal/trace"
)

func TestTraceEmitsErrorsAndRateLimiting(t *testing.T) {
	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	defer tr.Close()

	orig := testutil.BuildIPv4UDP(
		mustAddrPort(t, "198.51.100.10:1000"),
		mustAddrPort(t, "192.0.2.1:2000"),
		[]byte("x"),
	)
	info, err := ip.Parse(orig.Bytes())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	now := int64(0)
	h := NewHandler(Config{
		Rate:  1,
		Burst: 1,
		Trace: tr,
		Now:   func() int64 { return now },
	}, &captureTx{})

	if err := h.SendError(ErrDestUnreach, orig, info, 0); err != nil {
		t.Fatalf("SendError: %v", err)
	}
	if err := h.SendError(ErrDestUnreach, orig, info, 0); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("second SendError = %v, want ErrRateLimited", err)
	}

	want := map[string]bool{"icmp.error": false, "icmp.rate_limited": false}
	traceID := tr.Root().TraceID
	for _, ev := range tr.Snapshot() {
		if _, ok := want[ev.Name]; !ok {
			continue
		}
		if ev.TraceID != traceID {
			t.Fatalf("event %q trace = %d, want %d", ev.Name, ev.TraceID, traceID)
		}
		want[ev.Name] = true
	}
	for name, seen := range want {
		if !seen {
			t.Fatalf("missing trace event %q", name)
		}
	}
}
