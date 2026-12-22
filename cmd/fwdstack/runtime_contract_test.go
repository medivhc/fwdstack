package main

// CLI runtime contract tests for trace paths and route field mapping.
//
// docs/TRACE.md promises that trace_path "-" stays memory-only and that an
// unusable trace location degrades instead of blocking startup. The lifecycle
// trace test in daemon_test.go only covers the happy path with a writable
// NDJSON file, so these tests pin the boundary behavior through the public CLI
// command as well as the CLI-to-route index/field mapping.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// TestContractDataplaneTraceMemoryOnly pins trace_path "-": the daemon starts
// and stops normally, reports trace=-, exits 0, and leaves the working
// directory empty even after tracer Close.
func TestContractDataplaneTraceMemoryOnly(t *testing.T) {
	work := t.TempDir()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	if err := os.Chdir(work); err != nil {
		t.Fatalf("Chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })

	cfgPath := contractFile(t, "trace: true\ntrace_path: \"-\"\n")
	code, stdout, stderr := contractRun("-config", cfgPath, "-run-for=1ms")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stdout=%q stderr=%q)", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "fwdstack: data plane started") ||
		!strings.Contains(stdout, "trace=-") ||
		!strings.Contains(stdout, "data plane stopped (run_for_elapsed)") {
		t.Fatalf("stdout = %q, want started trace=- and stopped run_for_elapsed", stdout)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
	entries, err := os.ReadDir(work)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("memory-only trace wrote %d file(s) in working directory: %v", len(entries), entries)
	}
}

// TestContractDataplaneTraceDegradedFallback pins startup when trace storage
// is unusable: the probe degrades to the in-memory ring, the lifecycle still
// starts and stops with exit 0, stderr carries one warning, the start line
// marks trace_degraded=true, and the blocker is not replaced or written through.
func TestContractDataplaneTraceDegradedFallback(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	tracePath := filepath.Join(blocker, "trace.ndjson")
	cfgPath := contractFile(t, fmt.Sprintf("trace: true\ntrace_path: %q\n", tracePath))

	code, stdout, stderr := contractRun("-config", cfgPath, "-run-for=1ms")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stdout=%q stderr=%q)", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "fwdstack: data plane started") ||
		!strings.Contains(stdout, "forwarding=udp") ||
		!strings.Contains(stdout, "trace_degraded=true") ||
		!strings.Contains(stdout, "data plane stopped (run_for_elapsed)") {
		t.Fatalf("stdout = %q, want started/stopped lifecycle with trace_degraded=true", stdout)
	}
	if !strings.Contains(stderr, "fwdstack: warn: trace persistence degraded:") ||
		strings.Count(stderr, "\n") != 1 {
		t.Fatalf("stderr = %q, want one degraded warning line", stderr)
	}
	info, err := os.Stat(blocker)
	if err != nil {
		t.Fatalf("Stat(blocker): %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("blocker mode = %v, want regular file", info.Mode())
	}
	body, err := os.ReadFile(blocker)
	if err != nil {
		t.Fatalf("ReadFile(blocker): %v", err)
	}
	if string(body) != "not a directory" {
		t.Fatalf("blocker contents = %q, want unchanged", body)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "blocker" {
		t.Fatalf("degraded trace created unexpected files in %s: %v", dir, entries)
	}
}

// TestContractDataplaneRouteFieldMapping pins how CLI route config maps to the
// route.add events: iface names resolve to configured interface indexes,
// metric is preserved, and gateway is recorded only when configured.
func TestContractDataplaneRouteFieldMapping(t *testing.T) {
	dir := t.TempDir()
	cfg := contractConfig3(2)
	cfg.Trace = true
	cfg.TracePath = filepath.Join(dir, "trace.ndjson")
	cfg.Routes = []config.RouteConfig{
		{Dst: "203.0.113.0/24", Iface: "tun1", Metric: 7},
		{Dst: "0.0.0.0/0", Gateway: "203.0.113.1", Iface: "tun1", Metric: 100},
	}

	signals := make(chan os.Signal, 1)
	signals <- syscall.SIGTERM
	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
		Signals: signals,
		OpenDevice: func(tc tunio.Config) (tunio.Device, error) {
			return &contractDevice{name: tc.Name}, nil
		},
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}

	counts, events := traceCounts(t, dir)
	if counts["route.add"] != 2 {
		t.Fatalf("route.add count = %d, want 2 (all: %v)", counts["route.add"], counts)
	}
	byDst := make(map[string]traceEventKV)
	for _, ev := range events {
		if ev.name == "route.add" {
			dst, _ := ev.kv["dst"].(string)
			byDst[dst] = ev
		}
	}
	for _, tc := range []struct {
		dst     string
		gateway string
		metric  string
	}{
		{dst: "203.0.113.0/24", gateway: "", metric: "7"},
		{dst: "0.0.0.0/0", gateway: "203.0.113.1", metric: "100"},
	} {
		ev, ok := byDst[tc.dst]
		if !ok {
			t.Fatalf("missing route.add for %s (events: %+v)", tc.dst, byDst)
		}
		if got := fmt.Sprint(ev.kv["ifindex"]); got != "1" {
			t.Fatalf("%s route.add ifindex = %v, want 1", tc.dst, ev.kv["ifindex"])
		}
		if got := fmt.Sprint(ev.kv["metric"]); got != tc.metric {
			t.Fatalf("%s route.add metric = %v, want %s", tc.dst, ev.kv["metric"], tc.metric)
		}
		if tc.gateway == "" {
			if got, ok := ev.kv["gateway"]; ok {
				t.Fatalf("%s route.add unexpected gateway = %v", tc.dst, got)
			}
		} else if got := fmt.Sprint(ev.kv["gateway"]); got != tc.gateway {
			t.Fatalf("%s route.add gateway = %v, want %s", tc.dst, ev.kv["gateway"], tc.gateway)
		}
	}
}
