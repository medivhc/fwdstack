package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
)

func TestP74LogLevelDebugEmitsDiagnostics(t *testing.T) {
	cfg, err := config.Parse([]byte("log_level: debug\n"))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 1_000_000, &stdout, &stderr, daemonOptions{
		Signals: make(chan os.Signal, 1),
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"fwdstack: debug: dataplane: starting log_level=debug",
		"fwdstack: debug: dataplane: routes installed count=0",
		"fwdstack: debug: dataplane: queues ready count=0",
		"fwdstack: debug: dataplane: interfaces attached count=0",
		"fwdstack: debug: dataplane: stopping reason=run_for_elapsed",
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want %q", stderr.String(), want)
		}
	}
	if !strings.Contains(stdout.String(), "data plane stopped (run_for_elapsed)") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestP74LogLevelInfoOmitsDebugDiagnostics(t *testing.T) {
	cfg := config.Default()
	if cfg.LogLevel != "info" {
		t.Fatalf("default log level = %q, want info", cfg.LogLevel)
	}
	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 1_000_000, &stdout, &stderr, daemonOptions{
		Signals: make(chan os.Signal, 1),
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty at log_level=info", stderr.String())
	}
}

func TestP74LogLevelErrorSuppressesTraceDegradedWarning(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	tracePath := filepath.Join(blocker, "trace.ndjson")
	cfg, err := config.Parse([]byte(fmt.Sprintf("log_level: error\ntrace: true\ntrace_path: %q\n", tracePath)))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 1_000_000, &stdout, &stderr, daemonOptions{
		Signals: make(chan os.Signal, 1),
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want warning suppressed at log_level=error", stderr.String())
	}
	if !strings.Contains(stdout.String(), "trace_degraded=true") {
		t.Fatalf("stdout = %q, want trace_degraded=true even when warning is suppressed", stdout.String())
	}
}

func TestP74LogLevelWarnShowsTraceDegradedWarning(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	tracePath := filepath.Join(blocker, "trace.ndjson")
	cfg, err := config.Parse([]byte(fmt.Sprintf("log_level: WARNING\ntrace: true\ntrace_path: %q\n", tracePath)))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if cfg.LogLevel != "warn" {
		t.Fatalf("normalized log level = %q, want warn", cfg.LogLevel)
	}
	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 1_000_000, &stdout, &stderr, daemonOptions{
		Signals: make(chan os.Signal, 1),
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "fwdstack: warn: trace persistence degraded:") {
		t.Fatalf("stderr = %q, want degraded warning at warn level", stderr.String())
	}
	if strings.Contains(stderr.String(), "fwdstack: debug:") {
		t.Fatalf("stderr = %q, debug diagnostics leaked at warn level", stderr.String())
	}
}

func TestP74RuntimeTraceDegradationWarnsOnce(t *testing.T) {
	dir := t.TempDir()
	tracePath := filepath.Join(dir, "trace.ndjson")
	cfg, err := config.Parse([]byte(fmt.Sprintf("log_level: info\ntrace: true\ntrace_path: %q\n", tracePath)))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	var stdout, stderr lockedBuffer
	signals := make(chan os.Signal, 1)
	done := make(chan int, 1)
	go func() {
		done <- runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
			Signals:             signals,
			TraceHealthInterval: 20 * time.Millisecond,
		})
	}()
	waitForOutput(t, &stdout, "data plane started", done, 3*time.Second)
	if strings.Contains(stdout.String(), "trace_degraded=true") {
		t.Fatalf("stdout = %q, unexpectedly degraded at startup", stdout.String())
	}

	// Replace the live trace directory with a regular file so the next flush
	// fails and the periodic health check degrades persistence at runtime.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}
	if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(stderr.String(), "trace persistence degraded") {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for runtime degradation warning; stderr=%q", stderr.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Wait a few more health intervals to ensure the callback is not repeated.
	time.Sleep(80 * time.Millisecond)
	if got := strings.Count(stderr.String(), "trace persistence degraded"); got != 1 {
		t.Fatalf("degraded warning count = %d, want 1 (stderr=%q)", got, stderr.String())
	}

	signals <- syscall.SIGTERM
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit code = %d, stdout=%q stderr=%q", code, stdout.String(), stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runDataplane did not stop after signal")
	}
	if !strings.Contains(stdout.String(), "data plane stopped (signal:terminated)") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}
