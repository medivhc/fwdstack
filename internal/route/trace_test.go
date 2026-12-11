package route

import (
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/trace"
)

func TestTraceEmitsControlPlaneTransitions(t *testing.T) {
	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	defer tr.Close()

	tbl := NewWithTrace(tr)
	if err := tbl.Add(r("10.0.0.0/8", "", "", 1, 10)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := tbl.Replace(r("10.0.0.0/8", "", "", 1, 20)); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if _, ok := tbl.Lookup(netip.MustParseAddr("192.0.2.1")); ok {
		t.Fatal("Lookup unexpectedly succeeded")
	}
	if !tbl.Remove(netip.MustParsePrefix("10.0.0.0/8"), 1) {
		t.Fatal("Remove returned false")
	}

	want := map[string]bool{
		"route.add":         false,
		"route.replace":     false,
		"route.remove":      false,
		"route.lookup_miss": false,
	}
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
