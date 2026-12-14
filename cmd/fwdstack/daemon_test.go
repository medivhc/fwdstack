package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"medivhc/tracekit"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// fakeDevice lets the daemon lifecycle test exercise iface.open/iface.close
// without /dev/net/tun or CAP_NET_ADMIN.
type fakeDevice struct {
	name   string
	closed bool
}

func (d *fakeDevice) Read([][]byte, []int, int) (int, error) { return 0, io.EOF }
func (d *fakeDevice) Write([][]byte, int) (int, error)       { return 0, nil }
func (d *fakeDevice) MTU() (int, error)                      { return config.DefaultMTU, nil }
func (d *fakeDevice) Name() (string, error)                  { return d.name, nil }
func (d *fakeDevice) Events() <-chan tunio.Event             { return nil }
func (d *fakeDevice) BatchSize() int                         { return 1 }
func (d *fakeDevice) Close() error {
	d.closed = true
	return nil
}

func queryTraceEvents(t *testing.T, dir string) []tracekit.Event {
	t.Helper()
	events, err := tracekit.Query(tracekit.QueryFilter{Dir: dir})
	if err != nil {
		t.Fatalf("tracekit.Query: %v", err)
	}
	if len(events) == 0 {
		t.Fatalf("no trace events in %s", dir)
	}
	return events
}

func eventNames(events []tracekit.Event) map[string]int {
	out := make(map[string]int, len(events))
	for _, ev := range events {
		out[ev.Name]++
	}
	return out
}

// TestRunDataplaneLifecycleTrace is the end-to-end contract behind the P44 CLI
// wiring: startup installs routes, opens interfaces, a shutdown signal is
// recorded, and teardown closes interfaces before trace.stop. The events are
// read back through tracekit.Query, the same path "tracekit query" uses.
func TestRunDataplaneLifecycleTrace(t *testing.T) {
	dir := t.TempDir()
	tracePath := filepath.Join(dir, "trace.ndjson")

	cfg := config.Default()
	cfg.Trace = true
	cfg.TracePath = tracePath
	cfg.Ifaces = []config.IfaceConfig{{
		Name:    "tun0",
		MTU:     1400,
		Addrs:   []string{"10.0.0.1/24"},
		Forward: true,
	}}
	cfg.Routes = []config.RouteConfig{{
		Dst:    "10.0.0.0/24",
		Iface:  "tun0",
		Metric: 7,
	}}

	dev := &fakeDevice{name: "tun0"}
	signals := make(chan os.Signal, 1)
	signals <- syscall.SIGTERM

	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
		Signals: signals,
		OpenDevice: func(tunio.Config) (tunio.Device, error) {
			return dev, nil
		},
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if !dev.closed {
		t.Fatal("interface was not closed during shutdown")
	}
	for _, want := range []string{
		"data plane started",
		"ifaces=1",
		"routes=1",
		"forwarding=not_assembled",
		"data plane stopped (signal:terminated)",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("stdout = %q, want %q", stdout.String(), want)
		}
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}

	events := queryTraceEvents(t, dir)
	names := eventNames(events)
	for _, want := range []string{
		"trace.start", "dataplane.start", "route.add",
		"iface.open", "dataplane.signal", "iface.close",
		"dataplane.stop", "trace.stop",
	} {
		if names[want] != 1 {
			t.Fatalf("%s count = %d, want 1 (all events: %v)", want, names[want], names)
		}
	}

	root := events[0].TraceID
	if root == 0 {
		t.Fatal("root trace id is zero")
	}
	byName := make(map[string]tracekit.Event, len(events))
	for _, ev := range events {
		if ev.TraceID != root {
			t.Fatalf("%s trace id = %d, want root %d", ev.Name, ev.TraceID, root)
		}
		byName[ev.Name] = ev
	}
	if got := byName["dataplane.start"].KV["forwarding"]; got != "not_assembled" {
		t.Fatalf("dataplane.start forwarding = %v, want not_assembled", got)
	}
	if got := byName["dataplane.signal"].KV["signal"]; got != "terminated" {
		t.Fatalf("dataplane.signal signal = %v, want terminated", got)
	}
	if got := byName["dataplane.stop"].KV["reason"]; got != "signal:terminated" {
		t.Fatalf("dataplane.stop reason = %v, want signal:terminated", got)
	}
	if got := byName["route.add"].KV["dst"]; got != "10.0.0.0/24" {
		t.Fatalf("route.add dst = %v, want 10.0.0.0/24", got)
	}
	if got := byName["iface.open"].KV["iface"]; got != "tun0" {
		t.Fatalf("iface.open iface = %v, want tun0", got)
	}
}

// TestRunDataplaneStartupErrorTrace pins the failure path: a device open error
// must be visible as dataplane.start.error, must stop the lifecycle, and must
// still flush trace.stop so the operator sees why the daemon exited.
func TestRunDataplaneStartupErrorTrace(t *testing.T) {
	dir := t.TempDir()
	tracePath := filepath.Join(dir, "trace.ndjson")

	cfg := config.Default()
	cfg.Trace = true
	cfg.TracePath = tracePath
	cfg.Ifaces = []config.IfaceConfig{{Name: "tun0", MTU: config.DefaultMTU}}

	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
		Signals: make(chan os.Signal, 1),
		OpenDevice: func(tunio.Config) (tunio.Device, error) {
			return nil, errors.New("operation not permitted")
		},
	})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1 (stdout=%q)", code, stdout.String())
	}
	if !strings.Contains(stderr.String(), "open interface tun0") ||
		!strings.Contains(stderr.String(), "operation not permitted") {
		t.Fatalf("stderr = %q, want interface open error", stderr.String())
	}
	if !strings.Contains(stdout.String(), "data plane stopped (startup_error)") {
		t.Fatalf("stdout = %q, want startup_error stop", stdout.String())
	}

	events := queryTraceEvents(t, dir)
	names := eventNames(events)
	for _, want := range []string{
		"dataplane.start", "dataplane.start.error", "dataplane.stop", "trace.stop",
	} {
		if names[want] != 1 {
			t.Fatalf("%s count = %d, want 1 (all events: %v)", want, names[want], names)
		}
	}
	if names["iface.open"] != 0 {
		t.Fatalf("iface.open count = %d, want 0 on open failure", names["iface.open"])
	}
	for _, ev := range events {
		if ev.Name != "dataplane.start.error" {
			continue
		}
		if got := ev.KV["stage"]; got != "iface" {
			t.Fatalf("startup error stage = %v, want iface", got)
		}
		if got, _ := ev.KV["error"].(string); !strings.Contains(got, "operation not permitted") {
			t.Fatalf("startup error field = %v", got)
		}
	}
}

// TestRunDataplaneBoundedRun checks the diagnostics mode used by smoke tests:
// it exits cleanly without a signal and records run_for_elapsed.
func TestRunDataplaneBoundedRun(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Trace = true
	cfg.TracePath = filepath.Join(dir, "trace.ndjson")

	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 2_000_000, &stdout, &stderr, daemonOptions{
		Signals: make(chan os.Signal, 1),
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "data plane stopped (run_for_elapsed)") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	events := queryTraceEvents(t, dir)
	names := eventNames(events)
	if names["dataplane.signal"] != 0 {
		t.Fatalf("unexpected signal event: %v", names)
	}
	for _, ev := range events {
		if ev.Name == "dataplane.stop" && ev.KV["reason"] != "run_for_elapsed" {
			t.Fatalf("stop reason = %v, want run_for_elapsed", ev.KV["reason"])
		}
	}
}

// TestRunDataplaneTraceDisabled verifies the no-op tracer path stays silent on
// disk and still gives the operator start/stop lines.
func TestRunDataplaneTraceDisabled(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Trace = false
	cfg.TracePath = filepath.Join(dir, "trace.ndjson")

	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 1_000_000, &stdout, &stderr, daemonOptions{
		Signals: make(chan os.Signal, 1),
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "trace=off") {
		t.Fatalf("stdout = %q, want trace=off", stdout.String())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("trace disabled but wrote %d files: %v", len(entries), entries)
	}
}
