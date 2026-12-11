package udp

import (
	"testing"

	"github.com/medivhc/fwdstack/internal/testutil"
	"github.com/medivhc/fwdstack/internal/trace"
)

func memoryTracer(t *testing.T) *trace.Tracer {
	t.Helper()
	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	return tr
}

func TestTraceEmitsSessionLifecycleAndIO(t *testing.T) {
	tr := memoryTracer(t)
	tx := &captureTx{}
	m := NewMux(Config{Trace: tr, MaxEndpoints: 8}, tx)

	local := mustAddrPort(t, "192.0.2.1:5353")
	ep, err := m.Bind(local)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	remote := mustAddrPort(t, "198.51.100.10:12345")

	in := testutil.BuildIPv4UDP(remote, local, []byte("hello"))
	info := parseIPv4(t, in)
	handled, err := m.Deliver(in, info)
	if err != nil || !handled {
		t.Fatalf("Deliver = %v, %v", handled, err)
	}
	if _, err := ep.WriteTo([]byte("reply"), remote); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if err := ep.Close(); err != nil {
		t.Fatalf("endpoint Close: %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("mux Close: %v", err)
	}

	want := map[string]bool{
		"udp.mux.open":       false,
		"udp.endpoint.bind":  false,
		"udp.deliver":        false,
		"udp.write":          false,
		"udp.endpoint.close": false,
		"udp.mux.close":      false,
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
