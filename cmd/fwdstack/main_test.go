package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/version"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fwdstack.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	got := stdout.String()
	if !strings.Contains(got, "fwdstack") {
		t.Fatalf("stdout = %q", got)
	}
	if !strings.Contains(got, version.Version) || !strings.Contains(got, "commit") {
		t.Fatalf("stdout = %q, want version %q and commit metadata", got, version.Version)
	}
}

func TestRunPlatformInfo(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-platform-info"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	got := stdout.String()
	for _, want := range []string{"goos=", "goarch=", "cgo=", "tun_backend=", "config_dir=", "state_dir=", "shutdown_signals="} {
		if !strings.Contains(got, want) {
			t.Fatalf("stdout = %q, want %q", got, want)
		}
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestRunNoArgsPrintsUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "usage: fwdstack") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-h"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(stderr.String(), "usage: fwdstack") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestExampleConfigValid(t *testing.T) {
	path := filepath.Join("..", "..", "examples", "fwdstack.yaml")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-config", path, "-check-config"}, &stdout, &stderr); code != 0 {
		t.Fatalf("example config rejected: exit %d, stderr %s", code, stderr.String())
	}
}

func TestRunCheckConfigOK(t *testing.T) {
	path := writeConfig(t, "ifaces:\n  - name: tun0\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-config", path, "-check-config"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "configuration OK") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestRunCheckConfigReportsAllProblems(t *testing.T) {
	path := writeConfig(t, "log_level: verbose\ntcp:\n  max_conns: 0\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-config", path, "-check-config"}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	got := stderr.String()
	for _, want := range []string{"invalid configuration", "log_level", "tcp.max_conns"} {
		if !strings.Contains(got, want) {
			t.Fatalf("stderr %q does not contain %q", got, want)
		}
	}
}

func TestRunPrintConfig(t *testing.T) {
	path := writeConfig(t, "ifaces:\n  - name: tun0\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-config", path, "-print-config"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	cfg, err := config.Parse(stdout.Bytes())
	if err != nil {
		t.Fatalf("printed config is not parseable: %v\n%s", err, stdout.String())
	}
	if len(cfg.Ifaces) != 1 || cfg.Ifaces[0].Name != "tun0" {
		t.Fatalf("round-trip ifaces = %+v", cfg.Ifaces)
	}
	if !strings.Contains(stdout.String(), "log_level: info") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestRunUsageErrors(t *testing.T) {
	path := writeConfig(t, "ifaces:\n  - name: tun0\n")
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"mutually exclusive", []string{"-config", path, "-check-config", "-print-config"}, "mutually exclusive"},
		{"config required", []string{"-check-config"}, "-config is required"},
		{"negative run-for", []string{"-config", path, "-run-for=-1s"}, "-run-for must be >= 0"},
		{"run-for with check", []string{"-config", path, "-check-config", "-run-for=1ms"}, "only valid when starting"},
		{"unexpected argument", []string{"-config", path, "extra"}, "unexpected argument"},
		{"unknown flag", []string{"-nope"}, "flag provided but not defined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, &stdout, &stderr); code != 2 {
				t.Fatalf("exit code = %d, want 2", code)
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Fatalf("stderr %q does not contain %q", stderr.String(), tt.want)
			}
		})
	}
}

func TestRunWithoutModeStartsAndStopsDataplane(t *testing.T) {
	path := writeConfig(t, "trace: false\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-config", path, "-run-for=1ms"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "data plane started") {
		t.Fatalf("stdout = %q, want start line", stdout.String())
	}
	if !strings.Contains(stdout.String(), "data plane stopped (run_for_elapsed)") {
		t.Fatalf("stdout = %q, want stop line", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestRunInvalidConfigFails(t *testing.T) {
	path := writeConfig(t, "ifaces:\n  - name: tun0\nnope: true\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-config", path, "-check-config"}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "nope") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}
