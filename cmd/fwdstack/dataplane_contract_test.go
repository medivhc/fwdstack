package main

// CLI data-plane lifecycle contract tests.
//
// These tests pin the externally visible behaviour that operators and release
// smoke scripts depend on when the command runs the daemon lifecycle: startup
// errors are reported before any device is opened, a later interface failure
// closes already-opened interfaces in reverse order, shutdown closes every
// device even when one close fails, close failures produce exit code 1 while
// still flushing trace, and context cancellation tears down the same way as a
// signal. daemon_test.go covers the trace-backed happy path and bounded run;
// this file fixes the failure and shutdown boundaries around it.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/tunio"
)

type contractDevice struct {
	name      string
	closeErr  error
	closes    *[]string
	closeRuns *[]int
	closed    int
}

func (d *contractDevice) Read([][]byte, []int, int) (int, error) { return 0, nil }
func (d *contractDevice) Write([][]byte, int) (int, error)       { return 0, nil }
func (d *contractDevice) MTU() (int, error)                      { return config.DefaultMTU, nil }
func (d *contractDevice) Name() (string, error)                  { return d.name, nil }
func (d *contractDevice) Events() <-chan tunio.Event             { return nil }
func (d *contractDevice) BatchSize() int                         { return 1 }
func (d *contractDevice) Close() error {
	d.closed++
	if d.closes != nil {
		*d.closes = append(*d.closes, d.name)
	}
	if d.closeRuns != nil {
		*d.closeRuns = append(*d.closeRuns, d.closed)
	}
	return d.closeErr
}

func contractConfig3(n int) config.Config {
	cfg := config.Default()
	for i := 0; i < n; i++ {
		name := "tun" + string(rune('0'+i))
		cfg.Ifaces = append(cfg.Ifaces, config.IfaceConfig{Name: name, MTU: config.DefaultMTU})
	}
	return cfg
}

func traceCounts(t *testing.T, dir string) (map[string]int, []traceEventKV) {
	t.Helper()
	events := queryTraceEvents(t, dir)
	counts := eventNames(events)
	fields := make([]traceEventKV, 0, len(events))
	for _, ev := range events {
		fields = append(fields, traceEventKV{name: ev.Name, kv: ev.KV})
	}
	return counts, fields
}

type traceEventKV struct {
	name string
	kv   map[string]any
}

// TestContractDataplaneRouteFailureBeforeDeviceOpen pins the route-install
// phase of startup: an unparseable destination or gateway fails with exit 1,
// reports the route index and field on stderr, never opens an interface, and
// still records dataplane.start.error/stage=route plus a flushed trace.stop.
func TestContractDataplaneRouteFailureBeforeDeviceOpen(t *testing.T) {
	cases := []struct {
		name    string
		dst     string
		gateway string
		wantErr string
	}{
		{
			name:    "bad-destination",
			dst:     "not-a-prefix",
			wantErr: `route 0: parse dst "not-a-prefix"`,
		},
		{
			name:    "bad-gateway",
			dst:     "10.0.0.0/24",
			gateway: "not-an-ip",
			wantErr: `route 0: parse gateway "not-an-ip"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := contractConfig3(1)
			cfg.Trace = true
			cfg.TracePath = filepath.Join(dir, "trace.ndjson")
			cfg.Routes = []config.RouteConfig{{
				Dst:     tc.dst,
				Gateway: tc.gateway,
				Iface:   "tun0",
				Metric:  7,
			}}

			openCalls := 0
			var stdout, stderr bytes.Buffer
			code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
				Signals: make(chan os.Signal, 1),
				OpenDevice: func(tunio.Config) (tunio.Device, error) {
					openCalls++
					return nil, errors.New("device must not be opened before routes install")
				},
			})
			if code != 1 {
				t.Fatalf("exit code = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
			}
			if openCalls != 0 {
				t.Fatalf("OpenDevice calls = %d, want 0", openCalls)
			}
			if got := stderr.String(); !strings.HasPrefix(got, "fwdstack: ") || !strings.Contains(got, tc.wantErr) {
				t.Fatalf("stderr = %q, want prefix and %q", got, tc.wantErr)
			}
			if strings.Contains(stdout.String(), "data plane started") {
				t.Fatalf("stdout = %q, must not print start line on route failure", stdout.String())
			}
			if !strings.Contains(stdout.String(), "data plane stopped (startup_error)") {
				t.Fatalf("stdout = %q, want startup_error stop line", stdout.String())
			}

			counts, events := traceCounts(t, dir)
			for _, want := range []string{"dataplane.start", "dataplane.start.error", "dataplane.stop", "trace.stop"} {
				if counts[want] != 1 {
					t.Fatalf("%s count = %d, want 1 (all: %v)", want, counts[want], counts)
				}
			}
			if counts["route.add"] != 0 || counts["iface.open"] != 0 {
				t.Fatalf("unexpected route.add/iface.open events: %v", counts)
			}
			for _, ev := range events {
				switch ev.name {
				case "dataplane.start.error":
					if ev.kv["stage"] != "route" {
						t.Fatalf("startup error stage = %v, want route", ev.kv["stage"])
					}
				case "dataplane.stop":
					if ev.kv["reason"] != "startup_error" {
						t.Fatalf("stop reason = %v, want startup_error", ev.kv["reason"])
					}
				}
			}
		})
	}
}

// TestContractDataplaneMultiInterfaceReverseCloseOrder pins the successful
// multi-interface shutdown order: interfaces close in reverse open order, the
// stop line reports the signal reason, and the trace has one iface.close per
// opened interface.
func TestContractDataplaneMultiInterfaceReverseCloseOrder(t *testing.T) {
	dir := t.TempDir()
	cfg := contractConfig3(3)
	cfg.Trace = true
	cfg.TracePath = filepath.Join(dir, "trace.ndjson")

	var opens, closes []string
	devices := make(map[string]*contractDevice)
	signals := make(chan os.Signal, 1)
	signals <- syscall.SIGTERM

	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
		Signals: signals,
		OpenDevice: func(tc tunio.Config) (tunio.Device, error) {
			opens = append(opens, tc.Name)
			dev := &contractDevice{name: tc.Name, closes: &closes}
			devices[tc.Name] = dev
			return dev, nil
		},
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if want := []string{"tun0", "tun1", "tun2"}; !reflect.DeepEqual(opens, want) {
		t.Fatalf("open order = %v, want %v", opens, want)
	}
	if want := []string{"tun2", "tun1", "tun0"}; !reflect.DeepEqual(closes, want) {
		t.Fatalf("close order = %v, want reverse open order %v", closes, want)
	}
	for name, dev := range devices {
		if dev.closed != 1 {
			t.Fatalf("%s closed %d times, want 1", name, dev.closed)
		}
	}
	if got := stdout.String(); !strings.Contains(got, "ifaces=3, routes=0") ||
		!strings.Contains(got, "data plane stopped (signal:terminated)") {
		t.Fatalf("stdout = %q", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}

	counts, _ := traceCounts(t, dir)
	for name, want := range map[string]int{
		"dataplane.start": 1, "iface.open": 3, "iface.close": 3,
		"dataplane.signal": 1, "dataplane.stop": 1, "trace.stop": 1,
	} {
		if counts[name] != want {
			t.Fatalf("%s count = %d, want %d (all: %v)", name, counts[name], want, counts)
		}
	}
}

// TestContractDataplanePartialStartupFailureClosesOpenedInReverse pins the
// failure during interface opening: already-opened devices are closed in
// reverse order, no start line is printed, the failing interface is named in
// stderr, and trace records the iface stage error before trace.stop.
func TestContractDataplanePartialStartupFailureClosesOpenedInReverse(t *testing.T) {
	dir := t.TempDir()
	cfg := contractConfig3(3)
	cfg.Trace = true
	cfg.TracePath = filepath.Join(dir, "trace.ndjson")
	cfg.Routes = []config.RouteConfig{{Dst: "10.0.0.0/24", Iface: "tun0", Metric: 7}}

	var opens, closes []string
	devices := make(map[string]*contractDevice)
	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
		Signals: make(chan os.Signal, 1),
		OpenDevice: func(tc tunio.Config) (tunio.Device, error) {
			if tc.Name == "tun2" {
				return nil, errors.New("operation not permitted")
			}
			opens = append(opens, tc.Name)
			dev := &contractDevice{name: tc.Name, closes: &closes}
			devices[tc.Name] = dev
			return dev, nil
		},
	})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	if want := []string{"tun0", "tun1"}; !reflect.DeepEqual(opens, want) {
		t.Fatalf("successful opens = %v, want %v", opens, want)
	}
	if want := []string{"tun1", "tun0"}; !reflect.DeepEqual(closes, want) {
		t.Fatalf("cleanup order = %v, want %v", closes, want)
	}
	for name, dev := range devices {
		if dev.closed != 1 {
			t.Fatalf("%s closed %d times, want 1", name, dev.closed)
		}
	}
	if got := stderr.String(); !strings.Contains(got, "open interface tun2: operation not permitted") {
		t.Fatalf("stderr = %q, want failing interface and cause", got)
	}
	if strings.Contains(stdout.String(), "data plane started") {
		t.Fatalf("stdout = %q, must not print start line", stdout.String())
	}
	if !strings.Contains(stdout.String(), "data plane stopped (startup_error)") {
		t.Fatalf("stdout = %q, want startup_error stop line", stdout.String())
	}

	counts, events := traceCounts(t, dir)
	for name, want := range map[string]int{
		"route.add": 1, "iface.open": 2, "iface.close": 2,
		"dataplane.start.error": 1, "dataplane.stop": 1, "trace.stop": 1,
	} {
		if counts[name] != want {
			t.Fatalf("%s count = %d, want %d (all: %v)", name, counts[name], want, counts)
		}
	}
	for _, ev := range events {
		if ev.name == "dataplane.start.error" {
			if ev.kv["stage"] != "iface" {
				t.Fatalf("startup error stage = %v, want iface", ev.kv["stage"])
			}
			if got, _ := ev.kv["error"].(string); !strings.Contains(got, "tun2") {
				t.Fatalf("startup error = %v, want mention of tun2", ev.kv["error"])
			}
		}
	}
}

// TestContractDataplaneCloseFailureStillStopsAndExitsOne pins teardown when a
// device close fails: every remaining device is still closed, the failure is
// reported on stderr, the process exits 1, the stop line is still printed, and
// trace.stop is flushed. The close error also emits iface.close.error.
func TestContractDataplaneCloseFailureStillStopsAndExitsOne(t *testing.T) {
	dir := t.TempDir()
	cfg := contractConfig3(2)
	cfg.Trace = true
	cfg.TracePath = filepath.Join(dir, "trace.ndjson")

	var closes []string
	var closeCounts []int
	signals := make(chan os.Signal, 1)
	signals <- syscall.SIGTERM
	devices := make(map[string]*contractDevice)
	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
		Signals: signals,
		OpenDevice: func(tc tunio.Config) (tunio.Device, error) {
			dev := &contractDevice{name: tc.Name, closes: &closes, closeRuns: &closeCounts}
			if tc.Name == "tun0" {
				dev.closeErr = errors.New("close failed")
			}
			devices[tc.Name] = dev
			return dev, nil
		},
	})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	if want := []string{"tun1", "tun0"}; !reflect.DeepEqual(closes, want) {
		t.Fatalf("close attempts = %v, want every device in reverse order %v", closes, want)
	}
	for name, dev := range devices {
		if dev.closed != 1 {
			t.Fatalf("%s closed %d times, want 1", name, dev.closed)
		}
	}
	if got := stderr.String(); !strings.Contains(got, "fwdstack: close interface: close failed") {
		t.Fatalf("stderr = %q, want close interface error", got)
	}
	if got := stdout.String(); !strings.Contains(got, "data plane started") ||
		!strings.Contains(got, "data plane stopped (signal:terminated)") {
		t.Fatalf("stdout = %q, want started and stopped lines despite close error", got)
	}

	counts, _ := traceCounts(t, dir)
	for name, want := range map[string]int{
		"iface.close": 1, "iface.close.error": 1,
		"dataplane.stop": 1, "trace.stop": 1,
	} {
		if counts[name] != want {
			t.Fatalf("%s count = %d, want %d (all: %v)", name, counts[name], want, counts)
		}
	}
}

// TestContractDataplaneContextCancellationClosesDevice pins the non-signal
// shutdown path used by embedders and tests: a cancelled context produces the
// context_done stop reason, closes opened devices, writes no trace when
// tracing is off, and leaves stderr empty.
func TestContractDataplaneContextCancellationClosesDevice(t *testing.T) {
	dir := t.TempDir()
	cfg := contractConfig3(1)
	cfg.Trace = false
	cfg.TracePath = filepath.Join(dir, "trace.ndjson")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var closes []string
	dev := &contractDevice{name: "tun0", closes: &closes}
	opened := 0
	var stdout, stderr bytes.Buffer
	code := runDataplane(ctx, cfg, 0, &stdout, &stderr, daemonOptions{
		Signals: make(chan os.Signal, 1),
		OpenDevice: func(tunio.Config) (tunio.Device, error) {
			opened++
			return dev, nil
		},
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if opened != 1 || dev.closed != 1 || !reflect.DeepEqual(closes, []string{"tun0"}) {
		t.Fatalf("opened=%d closed=%d closes=%v, want one open and one close", opened, dev.closed, closes)
	}
	if got := stdout.String(); !strings.Contains(got, "data plane started") ||
		!strings.Contains(got, "data plane stopped (context_done)") {
		t.Fatalf("stdout = %q, want started + context_done stop", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("trace disabled but wrote files: %v", entries)
	}
}
