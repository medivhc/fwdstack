package main

// Core API contract tests for cmd/fwdstack and the config/platform libraries.
//
// The project has no network server yet, so the "core API" is the process
// boundary operators script against: the CLI invocations, the YAML document
// accepted by -config, and the four Go entry points (config.Load/Parse/Write/
// Default) plus platform.Current and version.Full. docs/api-contract.md lists
// every endpoint below by ID; this file is the executable form of that table.
//
// Every endpoint pins exit code, which stream receives output, and the stable
// substrings callers are allowed to match. Endpoint IDs are part of the
// contract: keep them in sync with docs/api-contract.md.

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/platform"
	"github.com/medivhc/fwdstack/internal/version"
)

// coreAPIEndpoint is one process-level endpoint of the CLI.
type coreAPIEndpoint struct {
	id   string
	args []string
	code int
	// required substrings in each stream; an empty list requires the stream
	// to be empty.
	wantOut []string
	wantErr []string
	// verify runs endpoint-specific structural assertions after the table
	// invariants above.
	verify func(t *testing.T, stdout, stderr string)
}

func runCoreAPIEndpoint(t *testing.T, valid, invalid, missing, huge, daemon string) []coreAPIEndpoint {
	t.Helper()
	return []coreAPIEndpoint{
		{
			id:      "E01-help-short",
			args:    []string{"-h"},
			code:    0,
			wantErr: []string{"usage: fwdstack -config", "-check-config", "flags:"},
		},
		{
			id:      "E02-help-long",
			args:    []string{"--help"},
			code:    0,
			wantErr: []string{"usage: fwdstack", "platform-info"},
		},
		{
			id:      "E03-version",
			args:    []string{"-version"},
			code:    0,
			wantOut: []string{"fwdstack " + version.Version, "commit", "built"},
			verify: func(t *testing.T, stdout, _ string) {
				line := strings.TrimSpace(stdout)
				if strings.Count(line, "\n") != 0 {
					t.Fatalf("version output is not one line: %q", stdout)
				}
				if line != "fwdstack "+version.Full() {
					t.Fatalf("version line = %q, want %q", line, "fwdstack "+version.Full())
				}
			},
		},
		{
			id:      "E04-platform-info",
			args:    []string{"-platform-info"},
			code:    0,
			wantOut: []string{"goos=", "tun_backend=", "shutdown_signals="},
			verify: func(t *testing.T, stdout, _ string) {
				fields := map[string]string{}
				for _, line := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
					key, value, ok := strings.Cut(line, "=")
					if !ok {
						t.Fatalf("platform-info line %q is not key=value", line)
					}
					if _, dup := fields[key]; dup {
						t.Fatalf("platform-info key %q appears twice", key)
					}
					fields[key] = value
				}
				wantKeys := []string{
					"goos", "goarch", "cgo", "tun_backend", "vnet_hdr",
					"privileges", "config_dir", "state_dir", "shutdown_signals",
				}
				if len(fields) != len(wantKeys) {
					t.Fatalf("platform-info has %d keys, want %d: %v", len(fields), len(wantKeys), fields)
				}
				for _, key := range wantKeys {
					if _, ok := fields[key]; !ok {
						t.Fatalf("platform-info missing key %q", key)
					}
				}
				if fields["goos"] != runtime.GOOS || fields["goarch"] != runtime.GOARCH {
					t.Fatalf("platform-info goos/goarch = %s/%s, want %s/%s",
						fields["goos"], fields["goarch"], runtime.GOOS, runtime.GOARCH)
				}
				if _, err := strconv.ParseBool(fields["cgo"]); err != nil {
					t.Fatalf("cgo = %q: %v", fields["cgo"], err)
				}
				if _, err := strconv.ParseBool(fields["vnet_hdr"]); err != nil {
					t.Fatalf("vnet_hdr = %q: %v", fields["vnet_hdr"], err)
				}
				for _, key := range []string{"tun_backend", "privileges", "shutdown_signals"} {
					if strings.TrimSpace(fields[key]) == "" {
						t.Fatalf("platform-info %s is empty", key)
					}
				}
				for _, key := range []string{"config_dir", "state_dir"} {
					if !filepath.IsAbs(fields[key]) {
						t.Fatalf("platform-info %s = %q, want absolute path", key, fields[key])
					}
				}
			},
		},
		{
			id:      "E05-check-config-valid",
			args:    []string{"-config", valid, "-check-config"},
			code:    0,
			wantOut: []string{"fwdstack: configuration OK (" + valid + ")"},
			verify: func(t *testing.T, stdout, _ string) {
				if strings.Count(stdout, "\n") != 1 {
					t.Fatalf("check-config success must be one line: %q", stdout)
				}
			},
		},
		{
			id:      "E06-check-config-invalid",
			args:    []string{"-config", invalid, "-check-config"},
			code:    1,
			wantErr: []string{"invalid configuration", "log_level", "nat.mode", "tcp.max_conns"},
			verify: func(t *testing.T, _, stderr string) {
				if !strings.HasPrefix(stderr, "fwdstack: ") {
					t.Fatalf("stderr = %q, want fwdstack prefix", stderr)
				}
				for _, problem := range []string{"log_level", "nat.mode", "tcp.max_conns"} {
					if strings.Count(stderr, problem) != 1 {
						t.Fatalf("stderr reports %q %d times, want once:\n%s",
							problem, strings.Count(stderr, problem), stderr)
					}
				}
			},
		},
		{
			id:      "E07-print-config",
			args:    []string{"-config", valid, "-print-config"},
			code:    0,
			wantOut: []string{"log_level: info", "trace_path: ./out/trace.ndjson", "max_conns: 1024"},
			verify: func(t *testing.T, stdout, _ string) {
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
				again, err := runOnce([]string{"-config", valid, "-print-config"})
				if err != nil {
					t.Fatal(err)
				}
				if again != stdout {
					t.Fatalf("print-config is not stable:\nfirst:\n%s\nsecond:\n%s", stdout, again)
				}
			},
		},
		{
			id:      "E08-default-mode-starts-daemon",
			args:    []string{"-config", daemon, "-run-for=1ms"},
			code:    0,
			wantOut: []string{"fwdstack: data plane started", "forwarding=not_assembled", "data plane stopped (run_for_elapsed)"},
		},
		{
			id:      "E09-missing-config-flag",
			args:    []string{"-check-config"},
			code:    2,
			wantErr: []string{"fwdstack: -config is required"},
		},
		{
			id:      "E10-unknown-flag",
			args:    []string{"-nope"},
			code:    2,
			wantErr: []string{"flag provided but not defined"},
		},
		{
			id:      "E11-positional-argument",
			args:    []string{"-version", "extra"},
			code:    2,
			wantErr: []string{"fwdstack: unexpected argument \"extra\"", "usage: fwdstack"},
		},
		{
			id:      "E12-exclusive-modes",
			args:    []string{"-config", valid, "-check-config", "-print-config"},
			code:    2,
			wantErr: []string{"mutually exclusive"},
		},
		{
			id:      "E13-missing-file",
			args:    []string{"-config", missing, "-check-config"},
			code:    1,
			wantErr: []string{"no such file or directory"},
		},
		{
			id:      "E14-oversized-file",
			args:    []string{"-config", huge, "-check-config"},
			code:    1,
			wantErr: []string{"limit is 4194304"},
		},
		{
			id:      "E15-no-arguments",
			args:    nil,
			code:    2,
			wantErr: []string{"usage: fwdstack"},
		},
		{
			id:      "E16-negative-run-for",
			args:    []string{"-config", missing, "-run-for=-1s"},
			code:    2,
			wantErr: []string{"fwdstack: -run-for must be >= 0"},
			verify: func(t *testing.T, _, stderr string) {
				if stderr != "fwdstack: -run-for must be >= 0\n" {
					t.Fatalf("stderr = %q, want single-line range error", stderr)
				}
			},
		},
		{
			id:      "E17-run-for-with-check-config",
			args:    []string{"-config", missing, "-run-for=1s", "-check-config"},
			code:    2,
			wantErr: []string{"fwdstack: -run-for is only valid when starting the data plane"},
			verify: func(t *testing.T, _, stderr string) {
				if stderr != "fwdstack: -run-for is only valid when starting the data plane\n" {
					t.Fatalf("stderr = %q, want single-line mode error", stderr)
				}
			},
		},
		{
			id:      "E18-run-for-with-print-config",
			args:    []string{"-config", missing, "-run-for=1s", "-print-config"},
			code:    2,
			wantErr: []string{"fwdstack: -run-for is only valid when starting the data plane"},
			verify: func(t *testing.T, _, stderr string) {
				if stderr != "fwdstack: -run-for is only valid when starting the data plane\n" {
					t.Fatalf("stderr = %q, want single-line mode error", stderr)
				}
			},
		},
		{
			id:      "E19-print-config-requires-config",
			args:    []string{"-print-config"},
			code:    2,
			wantErr: []string{"fwdstack: -config is required with -check-config or -print-config"},
			verify: func(t *testing.T, _, stderr string) {
				if stderr != "fwdstack: -config is required with -check-config or -print-config\n" {
					t.Fatalf("stderr = %q, want single-line missing-config error", stderr)
				}
			},
		},
	}
}

// runOnce re-runs an invocation and returns stdout, failing on a non-zero exit.
func runOnce(args []string) (string, error) {
	code, stdout, _ := contractRun(args...)
	if code != 0 {
		return "", &apiTestError{args: args, code: code}
	}
	return stdout, nil
}

type apiTestError struct {
	args []string
	code int
}

func (e *apiTestError) Error() string {
	return "invocation " + strings.Join(e.args, " ") + " exited " + strconv.Itoa(e.code)
}

// TestCoreAPIEndpointContract is the executable copy of the CLI endpoint table
// in docs/api-contract.md (§2). Each subtest ID is a stable contract name.
func TestCoreAPIEndpointContract(t *testing.T) {
	valid := contractFile(t, "ifaces:\n  - name: tun0\n")
	invalid := contractFile(t, `
log_level: verbose
nat:
  mode: magic
tcp:
  max_conns: 0
`)
	daemon := contractFile(t, "trace: false\n")
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.yaml")
	huge := filepath.Join(dir, "huge.yaml")
	if err := os.WriteFile(huge, bytes.Repeat([]byte("a"), 4<<20+1), 0o600); err != nil {
		t.Fatal(err)
	}

	endpoints := runCoreAPIEndpoint(t, valid, invalid, missing, huge, daemon)
	if len(endpoints) != 19 {
		t.Fatalf("CLI endpoint inventory = %d, want 19", len(endpoints))
	}

	seen := map[string]bool{}
	for _, ep := range endpoints {
		ep := ep
		if ep.id == "" || seen[ep.id] {
			t.Fatalf("duplicate or empty endpoint ID %q", ep.id)
		}
		seen[ep.id] = true
		t.Run(ep.id, func(t *testing.T) {
			code, stdout, stderr := contractRun(ep.args...)
			if code != ep.code {
				t.Fatalf("exit code = %d, want %d (stdout=%q stderr=%q)", code, ep.code, stdout, stderr)
			}
			if len(ep.wantOut) == 0 && stdout != "" {
				t.Fatalf("stdout = %q, want empty", stdout)
			}
			for _, want := range ep.wantOut {
				if !strings.Contains(stdout, want) {
					t.Fatalf("stdout = %q, want substring %q", stdout, want)
				}
			}
			if len(ep.wantErr) == 0 && stderr != "" {
				t.Fatalf("stderr = %q, want empty", stderr)
			}
			for _, want := range ep.wantErr {
				if !strings.Contains(stderr, want) {
					t.Fatalf("stderr = %q, want substring %q", stderr, want)
				}
			}
			if ep.verify != nil {
				ep.verify(t, stdout, stderr)
			}
		})
	}
}

// TestCoreAPIConfigLibraryContract pins the Go entry points in
// docs/api-contract.md §3 that the CLI is built on: Default, Parse, Load and
// Write. Library callers get the same defaults, strictness and limits as the
// command, so a change here is an API break even if the CLI still works.
func TestCoreAPIConfigLibraryContract(t *testing.T) {
	t.Run("L01-default-invariants", func(t *testing.T) {
		cfg := config.Default()
		if err := cfg.Validate(); err != nil {
			t.Fatalf("Default() does not validate: %v", err)
		}
		if cfg.LogLevel != "info" || cfg.TracePath != "./out/trace.ndjson" || cfg.Trace {
			t.Fatalf("default logging = %q %q trace=%t", cfg.LogLevel, cfg.TracePath, cfg.Trace)
		}
		if cfg.NAT.Mode != "endpoint-dependent" || cfg.NAT.PortMin != 1024 || cfg.NAT.PortMax != 65535 || cfg.NAT.Enabled {
			t.Fatalf("default NAT = %+v", cfg.NAT)
		}
		if cfg.TCP.MaxConns != 1024 || cfg.TCP.RecvBuffer != 1<<20 || cfg.TCP.SendBuffer != 1<<20 ||
			cfg.TCP.Congestion != "cubic" || cfg.TCP.IdleTimeout.String() != "10m0s" ||
			cfg.TCP.ShutdownGrace.String() != "5s" {
			t.Fatalf("default TCP = %+v", cfg.TCP)
		}
		if cfg.ICMP.Rate != 100 || cfg.ICMP.Burst != 100 {
			t.Fatalf("default ICMP = %+v", cfg.ICMP)
		}
		if cfg.Conntrack.MaxEntries != 65536 || !cfg.Conntrack.TCPLoose || cfg.Conntrack.TCPLiberal {
			t.Fatalf("default conntrack = %+v", cfg.Conntrack)
		}
		if config.DefaultMTU != 1500 || config.DefaultQueueLimit != 10240 {
			t.Fatalf("default size constants = %d/%d", config.DefaultMTU, config.DefaultQueueLimit)
		}
	})

	t.Run("L02-parse-empty-document-is-defaults", func(t *testing.T) {
		for _, doc := range []string{"", "# only a comment\n", "---\n", "null\n"} {
			got, err := config.Parse([]byte(doc))
			if err != nil {
				t.Fatalf("Parse(%q): %v", doc, err)
			}
			if !reflect.DeepEqual(got, config.Default()) {
				t.Fatalf("Parse(%q) != Default():\n got %+v\nwant %+v", doc, got, config.Default())
			}
		}
	})

	t.Run("L03-parse-normalizes-and-defaults", func(t *testing.T) {
		got, err := config.Parse([]byte(`
log_level: WARN
nat:
  mode: ENDPOINT-INDEPENDENT
tcp:
  congestion: RENO
ifaces:
  - name: tun0
`))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if got.LogLevel != "warn" || got.NAT.Mode != "endpoint-independent" || got.TCP.Congestion != "reno" {
			t.Fatalf("normalization = log_level %q nat.mode %q congestion %q",
				got.LogLevel, got.NAT.Mode, got.TCP.Congestion)
		}
		if len(got.Ifaces) != 1 || got.Ifaces[0].MTU != config.DefaultMTU {
			t.Fatalf("iface defaults = %+v", got.Ifaces)
		}
		if got.TCP.MaxConns != 1024 {
			t.Fatalf("omitted field did not keep default: max_conns = %d", got.TCP.MaxConns)
		}
	})

	t.Run("L04-parse-json-subset", func(t *testing.T) {
		got, err := config.Parse([]byte(`{"tcp":{"max_conns":64},"log_level":"error"}`))
		if err != nil {
			t.Fatalf("Parse JSON: %v", err)
		}
		if got.TCP.MaxConns != 64 || got.LogLevel != "error" {
			t.Fatalf("JSON parse = %+v", got)
		}
	})

	t.Run("L05-parse-rejects-unknown-and-multi-doc", func(t *testing.T) {
		if _, err := config.Parse([]byte("bogus: 1\n")); err == nil || !strings.Contains(err.Error(), "bogus") {
			t.Fatalf("unknown field error = %v", err)
		}
		if _, err := config.Parse([]byte("log_level: info\n---\nlog_level: warn\n")); err == nil ||
			!strings.Contains(err.Error(), "multiple YAML documents") {
			t.Fatalf("multi-document error = %v", err)
		}
		if _, err := config.Parse([]byte("log_level: [unterminated\n")); err == nil {
			t.Fatal("malformed YAML was accepted")
		}
	})

	t.Run("L06-parse-size-limit", func(t *testing.T) {
		_, err := config.Parse(bytes.Repeat([]byte("a"), 4<<20+1))
		if err == nil || !strings.Contains(err.Error(), "limit") {
			t.Fatalf("oversized Parse error = %v", err)
		}
	})

	t.Run("L07-load-path-contract", func(t *testing.T) {
		if _, err := config.Load("  "); err == nil || !strings.Contains(err.Error(), "must not be empty") {
			t.Fatalf("empty path error = %v", err)
		}
		if _, err := config.Load(t.TempDir()); err == nil || !strings.Contains(err.Error(), "is a directory") {
			t.Fatalf("directory error = %v", err)
		}
		missing := filepath.Join(t.TempDir(), "missing.yaml")
		if _, err := config.Load(missing); err == nil || !strings.Contains(err.Error(), "no such file") {
			t.Fatalf("missing file error = %v", err)
		}
		huge := filepath.Join(t.TempDir(), "huge.yaml")
		if err := os.WriteFile(huge, bytes.Repeat([]byte("a"), 4<<20+1), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Load(huge); err == nil || !strings.Contains(err.Error(), "limit") {
			t.Fatalf("oversized file error = %v", err)
		}
	})

	t.Run("L08-write-round-trip", func(t *testing.T) {
		cfg, err := config.Parse([]byte("ifaces:\n  - name: tun0\n"))
		if err != nil {
			t.Fatal(err)
		}
		var first, second bytes.Buffer
		if err := config.Write(&first, cfg); err != nil {
			t.Fatalf("Write: %v", err)
		}
		if err := config.Write(&second, cfg); err != nil {
			t.Fatalf("Write again: %v", err)
		}
		if first.String() != second.String() {
			t.Fatal("Write is not deterministic")
		}
		got, err := config.Parse(first.Bytes())
		if err != nil {
			t.Fatalf("Parse(Write(cfg)): %v", err)
		}
		if !reflect.DeepEqual(got, cfg) {
			t.Fatalf("round trip changed config:\n got %+v\nwant %+v", got, cfg)
		}
		raw, err := config.Marshal(cfg)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		fromMarshal, err := config.Parse(raw)
		if err != nil {
			t.Fatalf("Parse(Marshal(cfg)): %v", err)
		}
		if !reflect.DeepEqual(fromMarshal, cfg) {
			t.Fatalf("Marshal round trip changed config:\n got %+v\nwant %+v", fromMarshal, cfg)
		}
	})
}

// TestCoreAPIPlatformContract pins platform.Current and version.Full, the two
// library entry points behind E03/E04.
func TestCoreAPIPlatformContract(t *testing.T) {
	t.Run("L09-platform-current", func(t *testing.T) {
		info := platform.Current()
		if info.GOOS != runtime.GOOS || info.GOARCH != runtime.GOARCH {
			t.Fatalf("Current GOOS/GOARCH = %s/%s, want %s/%s",
				info.GOOS, info.GOARCH, runtime.GOOS, runtime.GOARCH)
		}
		if info.TUNBackend == "" || info.Privileges == "" {
			t.Fatalf("backend/privileges = %q/%q, want non-empty", info.TUNBackend, info.Privileges)
		}
		if !filepath.IsAbs(info.ConfigDir) || !filepath.IsAbs(info.StateDir) {
			t.Fatalf("dirs = %q/%q, want absolute", info.ConfigDir, info.StateDir)
		}
		if len(info.ShutdownSignals) == 0 {
			t.Fatal("ShutdownSignals is empty")
		}
		seen := map[string]bool{}
		for _, name := range info.ShutdownSignals {
			if name == "" || seen[name] {
				t.Fatalf("shutdown signal %q is empty or duplicated: %v", name, info.ShutdownSignals)
			}
			seen[name] = true
		}
		if got := platform.ShutdownSignals(); len(got) != len(info.ShutdownSignals) {
			t.Fatalf("ShutdownSignals() = %v, Current reports %v", got, info.ShutdownSignals)
		}
		if runtime.GOOS != "windows" && !seen["terminated"] {
			// os.Signal.String() renders SIGTERM as "terminated" on Unix.
			t.Fatalf("unix shutdown signals = %v, want SIGTERM", info.ShutdownSignals)
		}
	})

	t.Run("L10-version-full", func(t *testing.T) {
		full := version.Full()
		if !strings.Contains(full, version.Version) {
			t.Fatalf("Full() = %q, want version %q", full, version.Version)
		}
		pattern := regexp.MustCompile(`^\S+ \(commit \S+, built \S+\)$`)
		if !pattern.MatchString(full) {
			t.Fatalf("Full() = %q, want `<version> (commit <sha>, built <time>)`", full)
		}
	})
}

// TestCoreAPIEndpointsAreConcurrencySafe proves the endpoint table is
// re-entrant: different endpoints can run in parallel without sharing flag
// state, and each result matches its serial baseline.
func TestCoreAPIEndpointsAreConcurrencySafe(t *testing.T) {
	valid := contractFile(t, "ifaces:\n  - name: tun0\n")
	invalid := contractFile(t, "log_level: verbose\n")
	daemon := contractFile(t, "trace: false\n")

	type baseline struct {
		code           int
		stdout, stderr string
	}
	args := [][]string{
		{"-version"},
		{"-platform-info"},
		{"-h"},
		{"-config", valid, "-check-config"},
		{"-config", valid, "-print-config"},
		{"-config", invalid, "-check-config"},
		{"-config", daemon, "-run-for=1ms"},
		{"-nope"},
	}
	want := make([]baseline, len(args))
	for i, a := range args {
		code, stdout, stderr := contractRun(a...)
		want[i] = baseline{code: code, stdout: stdout, stderr: stderr}
	}

	const rounds = 4
	var wg sync.WaitGroup
	errCh := make(chan string, rounds*len(args))
	for round := 0; round < rounds; round++ {
		for i, a := range args {
			wg.Add(1)
			go func(i int, a []string) {
				defer wg.Done()
				code, stdout, stderr := contractRun(a...)
				if code != want[i].code || stdout != want[i].stdout || stderr != want[i].stderr {
					errCh <- "endpoint " + strings.Join(a, " ") + " diverged under concurrency"
				}
			}(i, a)
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}
