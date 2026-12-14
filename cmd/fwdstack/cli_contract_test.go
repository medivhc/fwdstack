package main

// CLI contract tests for cmd/fwdstack.
//
// The command is deliberately a configuration tool while the forwarding data
// plane is incomplete. These tests pin the operator-visible contract: exit
// codes, where output goes, aggregate validation, stable messages and safe
// concurrent invocations.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
)

func contractFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fwdstack.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func contractRun(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

// TestContractExitCodeMatrix pins the documented exit-code table.
func TestContractExitCodeMatrix(t *testing.T) {
	valid := contractFile(t, "ifaces:\n  - name: tun0\n")
	invalid := contractFile(t, "log_level: verbose\ntcp:\n  max_conns: 0\n")
	daemon := contractFile(t, "trace: false\n")

	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string // required substring; empty forbids non-empty stdout
		wantStderr string // required substring; empty forbids non-empty stderr
	}{
		{"no arguments", nil, 2, "", "usage: fwdstack"},
		{"help", []string{"-h"}, 0, "", "usage: fwdstack"},
		{"long help", []string{"--help"}, 0, "", "usage: fwdstack"},
		{"version", []string{"-version"}, 0, "fwdstack", ""},
		{"unknown flag", []string{"-nope"}, 2, "", "flag provided but not defined"},
		{"unexpected argument", []string{"-config", valid, "extra"}, 2, "", "unexpected argument"},
		{"config required for check", []string{"-check-config"}, 2, "", "-config is required"},
		{"config required for print", []string{"-print-config"}, 2, "", "-config is required"},
		{"empty config path", []string{"-config=", "-check-config"}, 2, "", "-config is required"},
		{"modes are exclusive", []string{"-config", valid, "-check-config", "-print-config"}, 2, "", "mutually exclusive"},
		{"valid check", []string{"-config", valid, "-check-config"}, 0, "configuration OK", ""},
		{"valid print", []string{"-config", valid, "-print-config"}, 0, "log_level: info", ""},
		{"invalid check", []string{"-config", invalid, "-check-config"}, 1, "", "invalid configuration"},
		{"invalid print", []string{"-config", invalid, "-print-config"}, 1, "", "invalid configuration"},
		{"invalid default mode", []string{"-config", invalid}, 1, "", "invalid configuration"},
		{"valid default mode", []string{"-config", daemon, "-run-for=1ms"}, 0, "data plane started", ""},
		{"missing file", []string{"-config", filepath.Join(t.TempDir(), "missing.yaml"), "-check-config"}, 1, "", "no such file"},
		{"directory", []string{"-config", t.TempDir(), "-check-config"}, 1, "", "is a directory"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := contractRun(tt.args...)
			if code != tt.wantCode {
				t.Fatalf("exit code = %d, want %d (stdout=%q stderr=%q)", code, tt.wantCode, stdout, stderr)
			}
			if tt.wantStdout == "" {
				if stdout != "" {
					t.Fatalf("stdout = %q, want empty", stdout)
				}
			} else if !strings.Contains(stdout, tt.wantStdout) {
				t.Fatalf("stdout = %q, want %q", stdout, tt.wantStdout)
			}
			if tt.wantStderr == "" {
				if stderr != "" {
					t.Fatalf("stderr = %q, want empty", stderr)
				}
			} else if !strings.Contains(stderr, tt.wantStderr) {
				t.Fatalf("stderr = %q, want %q", stderr, tt.wantStderr)
			}
		})
	}
}

// TestContractInvalidConfigReportsEveryProblem verifies that -check-config
// surfaces the whole aggregate error, not just the first problem.
func TestContractInvalidConfigReportsEveryProblem(t *testing.T) {
	path := contractFile(t, `
log_level: verbose
nat:
  mode: magic
tcp:
  max_conns: 0
  congestion: bbr
`)
	code, stdout, stderr := contractRun("-config", path, "-check-config")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1 (stdout=%q stderr=%q)", code, stdout, stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty on failure", stdout)
	}
	for _, want := range []string{"invalid configuration", "log_level", "nat.mode", "tcp.max_conns", "tcp.congestion"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr %q does not contain %q", stderr, want)
		}
	}
	if !strings.HasPrefix(stderr, "fwdstack: ") {
		t.Fatalf("stderr = %q, want fwdstack prefix", stderr)
	}
}

// TestContractErrorMessageIsStable runs the same bad file repeatedly and across
// modes. Validation happens before the data-plane refusal, so all paths must
// report the identical aggregate error.
func TestContractErrorMessageIsStable(t *testing.T) {
	path := contractFile(t, "log_level: verbose\ntcp:\n  max_conns: 0\n")

	_, _, first := contractRun("-config", path, "-check-config")
	if first == "" {
		t.Fatal("first run produced no error")
	}
	for i := 0; i < 3; i++ {
		code, stdout, stderr := contractRun("-config", path, "-check-config")
		if code != 1 || stdout != "" {
			t.Fatalf("run %d: code=%d stdout=%q", i, code, stdout)
		}
		if stderr != first {
			t.Fatalf("run %d changed error:\n first: %s\n  next: %s", i, first, stderr)
		}
	}

	code, stdout, stderr := contractRun("-config", path)
	if code != 1 || stdout != "" {
		t.Fatalf("default mode: code=%d stdout=%q", code, stdout)
	}
	if stderr != first {
		t.Fatalf("default mode error differs:\n check: %s\n   run: %s", first, stderr)
	}
}

// TestContractPrintConfigRoundTrip verifies that -print-config emits a
// complete, valid, self-contained effective configuration.
func TestContractPrintConfigRoundTrip(t *testing.T) {
	path := contractFile(t, "ifaces:\n  - name: tun0\n")
	code, stdout, stderr := contractRun("-config", path, "-print-config")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}

	cfg, err := config.Parse([]byte(stdout))
	if err != nil {
		t.Fatalf("printed config is not parseable: %v\n%s", err, stdout)
	}
	if len(cfg.Ifaces) != 1 || cfg.Ifaces[0].Name != "tun0" || cfg.Ifaces[0].MTU != config.DefaultMTU {
		t.Fatalf("printed ifaces = %+v", cfg.Ifaces)
	}
	if cfg.TCP.MaxConns != 1024 || cfg.NAT.Mode != "endpoint-dependent" {
		t.Fatalf("printed config lost defaults: %+v", cfg)
	}
	if !strings.Contains(stdout, "log_level: info") || !strings.Contains(stdout, "trace_path: ./out/trace.ndjson") {
		t.Fatalf("printed config missing defaults:\n%s", stdout)
	}

	// The output must be usable directly as an input file.
	roundTrip := contractFile(t, stdout)
	code, _, stderr = contractRun("-config", roundTrip, "-check-config")
	if code != 0 {
		t.Fatalf("printed config rejected: code=%d stderr=%q", code, stderr)
	}
}

// TestContractOversizedConfigRejected checks the documented 4 MiB cap through
// the CLI as well as the library.
func TestContractOversizedConfigRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "huge.yaml")
	if err := os.WriteFile(path, bytes.Repeat([]byte("a"), 4<<20+1), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := contractRun("-config", path, "-check-config")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q, want empty", stdout)
	}
	if !strings.Contains(stderr, "limit") {
		t.Fatalf("stderr = %q, want size-limit detail", stderr)
	}
}

// TestContractConcurrentInvocations proves that run keeps all flag state local
// and produces identical results under concurrent use.
func TestContractConcurrentInvocations(t *testing.T) {
	path := contractFile(t, "ifaces:\n  - name: tun0\n")
	invalid := contractFile(t, "log_level: verbose\n")

	_, wantPrint, wantPrintErr := contractRun("-config", path, "-print-config")
	if wantPrintErr != "" {
		t.Fatalf("baseline print stderr = %q", wantPrintErr)
	}
	_, _, wantCheckErr := contractRun("-config", invalid, "-check-config")
	if wantCheckErr == "" {
		t.Fatal("baseline invalid check produced no error")
	}

	const workers = 16
	var wg sync.WaitGroup
	errCh := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			code, stdout, stderr := contractRun("-config", path, "-print-config")
			if code != 0 || stderr != "" {
				errCh <- "print: unexpected exit/output"
				return
			}
			if stdout != wantPrint {
				errCh <- "print: output changed"
				return
			}

			code, stdout, stderr = contractRun("-config", invalid, "-check-config")
			if code != 1 || stdout != "" {
				errCh <- "invalid: unexpected exit/output"
				return
			}
			if stderr != wantCheckErr {
				errCh <- "invalid: error changed"
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for msg := range errCh {
		t.Error(msg)
	}
}
