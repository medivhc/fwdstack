package config

// Contract tests for configuration loading, normalization, aggregate
// validation and error reporting.
//
// These tests pin the operator-visible contract rather than individual helper
// functions: a bad document must fail, every independent problem must be
// reported in one pass, the same input must always produce the same message,
// and concurrent readers must never observe shared mutable state.

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// validContractDoc is the smallest document that exercises one of every
// section. It is the known-good baseline for the invalid-config matrix.
const validContractDoc = `
log_level: info
trace: true
trace_path: /tmp/trace.ndjson
ifaces:
  - name: tun0
    mtu: 1500
    addrs: ["10.0.0.1/24"]
    queue: fifo
routes:
  - dst: 0.0.0.0/0
    gateway: 10.0.0.254
    iface: tun0
conntrack:
  max_entries: 1024
  gc_interval: 1s
  established_timeout: 1h
nat:
  enabled: true
  mode: endpoint-dependent
  port_min: 1024
  port_max: 65535
  snat:
    - iface: tun0
      source: 10.0.0.0/24
      to: 203.0.113.1
  dnat:
    - iface: tun0
      proto: tcp
      dest: 203.0.113.1:8080
      to: 10.0.0.2:80
      enabled: true
icmp:
  rate: 100
  burst: 100
tcp:
  max_conns: 1024
  recv_buffer: 262144
  send_buffer: 262144
  congestion: cubic
  idle_timeout: 10m
  shutdown_grace: 5s
  max_conns_per_listener: 256
  conn_rate: 100
  conn_burst: 200
queues:
  - iface: 0
    kind: fifo
    limit: 1024
port_map:
  - id: web
    direction: L
    proto: tcp
    bind: 127.0.0.1:8080
    target: 10.0.0.2:80
    idle_timeout: 30s
    max_conns: 64
    enabled: true
`

func contractWriteFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fwdstack.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestContractInvalidConfigMatrix drives malformed documents through the same
// Parse entry point operators use via Load. Each case must fail and must name
// the field or reason so the message is actionable.
func TestContractInvalidConfigMatrix(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{"unknown top-level field", "log_level: info\nunknown_section: true\n", "unknown_section"},
		{"multiple documents", "log_level: info\n---\nlog_level: debug\n", "multiple YAML documents"},
		{"invalid log level", "log_level: verbose\n", "log_level: unsupported level"},
		{"empty interface name", "ifaces:\n  - name: \"\"\n", "ifaces[0].name"},
		{"long interface name", "ifaces:\n  - name: 0123456789abcdef\n", "longer than 15"},
		{"interface name with space", "ifaces:\n  - name: \"tun 0\"\n", "invalid character"},
		{"duplicate interface", "ifaces:\n  - name: tun0\n  - name: tun0\n", "duplicate interface"},
		{"mtu below minimum", "ifaces:\n  - name: tun0\n    mtu: 100\n", "ifaces[0].mtu"},
		{"mtu above maximum", "ifaces:\n  - name: tun0\n    mtu: 70000\n", "ifaces[0].mtu"},
		{"invalid interface address", "ifaces:\n  - name: tun0\n    addrs: [\"not-a-prefix\"]\n", "ifaces[0].addrs[0]"},
		{"unknown interface queue", "ifaces:\n  - name: tun0\n    queue: magic\n", "ifaces[0].queue"},
		{"invalid route dst", "routes:\n  - dst: bad\n    iface: tun0\n", "routes[0].dst"},
		{"invalid route gateway", "routes:\n  - dst: 0.0.0.0/0\n    gateway: bad\n    iface: tun0\n", "routes[0].gateway"},
		{"route family mismatch", "routes:\n  - dst: 0.0.0.0/0\n    gateway: fd00::1\n    iface: tun0\n", "address family"},
		{"unknown route interface", "ifaces:\n  - name: tun0\nroutes:\n  - dst: 0.0.0.0/0\n    iface: tun9\n", "unknown interface"},
		{"negative route metric", "routes:\n  - dst: 0.0.0.0/0\n    iface: tun0\n    metric: -1\n", "routes[0].metric"},
		{"zero conntrack entries", "conntrack:\n  max_entries: 0\n", "conntrack.max_entries"},
		{"zero conntrack gc", "conntrack:\n  gc_interval: 0s\n", "conntrack.gc_interval"},
		{"zero established timeout", "conntrack:\n  established_timeout: 0s\n", "conntrack.established_timeout"},
		{"invalid nat mode", "nat:\n  mode: magic\n", "nat.mode"},
		{"nat port order", "nat:\n  port_min: 40000\n  port_max: 30000\n", "nat.port_min"},
		{"ipv6 snat source", "nat:\n  snat:\n    - source: fd00::/64\n", "IPv4"},
		{"invalid dnat proto", "nat:\n  dnat:\n    - proto: icmp\n      dest: 203.0.113.1:80\n      to: 10.0.0.2:80\n", "dnat[0].proto"},
		{"duplicate dnat", "nat:\n  dnat:\n    - proto: tcp\n      dest: 203.0.113.1:80\n      to: 10.0.0.2:80\n    - proto: tcp\n      dest: 203.0.113.1:80\n      to: 10.0.0.3:80\n", "duplicate DNAT"},
		{"negative icmp rate", "icmp:\n  rate: -1\n", "icmp.rate"},
		{"icmp burst without rate", "icmp:\n  rate: 0\n  burst: 1\n", "icmp.burst"},
		{"zero tcp max conns", "tcp:\n  max_conns: 0\n", "tcp.max_conns"},
		{"invalid congestion", "tcp:\n  congestion: bbr\n", "tcp.congestion"},
		{"zero idle timeout", "tcp:\n  idle_timeout: 0s\n", "tcp.idle_timeout"},
		{"zero shutdown grace", "tcp:\n  shutdown_grace: 0s\n", "tcp.shutdown_grace"},
		{"listener cap exceeds global", "tcp:\n  max_conns: 10\n  max_conns_per_listener: 11\n", "max_conns_per_listener"},
		{"conn burst without rate", "tcp:\n  conn_rate: 0\n  conn_burst: 1\n", "tcp.conn_burst"},
		{"queue interface out of range", "ifaces:\n  - name: tun0\nqueues:\n  - iface: 2\n    kind: fifo\n", "out of range"},
		{"unknown queue kind", "queues:\n  - iface: 0\n    kind: magic\n", "unsupported queue kind"},
		{"empty queue kind", "queues:\n  - iface: 0\n", "queues[0].kind"},
		{"duplicate queue", "queues:\n  - iface: 0\n    kind: fifo\n  - iface: 0\n    kind: fifo\n", "duplicate queue"},
		{"empty port_map id", "port_map:\n  - direction: L\n    bind: 127.0.0.1:8080\n    target: 10.0.0.2:80\n", "port_map[0].id"},
		{"duplicate port_map id", "port_map:\n  - id: web\n    direction: L\n    bind: 127.0.0.1:8080\n    target: 10.0.0.2:80\n  - id: web\n    direction: L\n    bind: 127.0.0.1:8081\n    target: 10.0.0.2:81\n", "duplicate mapping id"},
		{"invalid port_map direction", "port_map:\n  - id: web\n    direction: X\n    bind: 127.0.0.1:8080\n    target: 10.0.0.2:80\n", "port_map[0].direction"},
		{"udp port_map proto", "port_map:\n  - id: web\n    direction: L\n    proto: udp\n    bind: 127.0.0.1:8080\n    target: 10.0.0.2:80\n", "only tcp is supported"},
		{"invalid port_map bind", "port_map:\n  - id: web\n    direction: L\n    bind: bad\n    target: 10.0.0.2:80\n", "port_map[0].bind"},
		{"zero port_map bind port", "port_map:\n  - id: web\n    direction: L\n    bind: 127.0.0.1:0\n    target: 10.0.0.2:80\n", "port must not be 0"},
		{"duplicate port_map bind", "port_map:\n  - id: one\n    direction: L\n    bind: 127.0.0.1:8080\n    target: 10.0.0.2:80\n  - id: two\n    direction: L\n    bind: 127.0.0.1:8080\n    target: 10.0.0.3:80\n", "duplicate bind"},
		{"invalid port_map target", "port_map:\n  - id: web\n    direction: L\n    bind: 127.0.0.1:8080\n    target: no-port\n", "port_map[0].target"},
		{"negative port_map max conns", "port_map:\n  - id: web\n    direction: L\n    bind: 127.0.0.1:8080\n    target: 10.0.0.2:80\n    max_conns: -1\n", "port_map[0].max_conns"},
		{"negative port_map idle timeout", "port_map:\n  - id: web\n    direction: L\n    bind: 127.0.0.1:8080\n    target: 10.0.0.2:80\n    idle_timeout: -1s\n", "port_map[0].idle_timeout"},
	}

	if _, err := Parse([]byte(validContractDoc)); err != nil {
		t.Fatalf("baseline document is not valid: %v", err)
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.doc))
			if err == nil {
				t.Fatalf("Parse accepted invalid document:\n%s", tt.doc)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error %q does not contain %q", err, tt.want)
			}
			// Structural failures (unknown fields, multi-doc) are parse
			// errors; semantic failures must all be ValidationError values.
			if strings.HasSuffix(tt.name, "field") || tt.name == "multiple documents" {
				var ve *ValidationError
				if errors.As(err, &ve) {
					t.Fatalf("structural error unexpectedly typed as ValidationError: %v", err)
				}
				return
			}
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("error type = %T, want *ValidationError: %v", err, err)
			}
			if len(ve.Problems) == 0 {
				t.Fatal("ValidationError has no Problems")
			}
		})
	}
}

// TestContractAggregateValidation checks that independent problems are
// reported together instead of one at a time.
func TestContractAggregateValidation(t *testing.T) {
	doc := `
log_level: verbose
nat:
  mode: magic
  port_min: 40000
  port_max: 30000
tcp:
  max_conns: 0
  congestion: bbr
  idle_timeout: 0s
`
	_, err := Parse([]byte(doc))
	if err == nil {
		t.Fatal("Parse accepted invalid document")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error type = %T, want *ValidationError", err)
	}
	want := []string{
		"log_level",
		"nat.mode",
		"nat.port_min",
		"tcp.max_conns",
		"tcp.congestion",
		"tcp.idle_timeout",
	}
	for _, field := range want {
		found := false
		for _, p := range ve.Problems {
			if strings.Contains(p, field) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Problems %v missing %q", ve.Problems, field)
		}
	}
	if len(ve.Problems) < len(want) {
		t.Fatalf("Problems = %d, want >= %d: %v", len(ve.Problems), len(want), ve.Problems)
	}

	// The rendered message must expose every problem on its own bullet.
	msg := err.Error()
	if !strings.HasPrefix(msg, "invalid configuration:") {
		t.Fatalf("message = %q, want invalid-configuration header", msg)
	}
	if got := strings.Count(msg, "\n  - "); got != len(ve.Problems) {
		t.Fatalf("bullet count = %d, want %d:\n%s", got, len(ve.Problems), msg)
	}
}

// TestContractValidationIsPureAndStable verifies that repeated validation of
// the same value is deterministic, does not mutate the value, and produces
// unique problems.
func TestContractValidationIsPureAndStable(t *testing.T) {
	cfg := Default()
	cfg.LogLevel = "verbose"
	cfg.TCP.MaxConns = 0
	cfg.TCP.IdleTimeout = 0
	cfg.NAT.Mode = "magic"
	before := cfg

	first := cfg.Validate()
	second := cfg.Validate()
	if first == nil || second == nil {
		t.Fatal("Validate accepted an invalid config")
	}
	if first.Error() != second.Error() {
		t.Fatalf("non-deterministic error:\n first: %s\nsecond: %s", first, second)
	}
	if !reflect.DeepEqual(cfg, before) {
		t.Fatalf("Validate mutated the config:\n got %+v\nwant %+v", cfg, before)
	}

	var ve *ValidationError
	if !errors.As(first, &ve) {
		t.Fatalf("error type = %T, want *ValidationError", first)
	}
	seen := make(map[string]bool, len(ve.Problems))
	for _, p := range ve.Problems {
		if seen[p] {
			t.Fatalf("duplicate problem %q in %v", p, ve.Problems)
		}
		seen[p] = true
	}
}

// TestContractLoadWrapsParseError verifies that Load adds the path exactly once
// while preserving the underlying parse/validation message.
func TestContractLoadWrapsParseError(t *testing.T) {
	body := "log_level: verbose\ntcp:\n  max_conns: 0\n"
	path := contractWriteFile(t, body)

	_, loadErr := Load(path)
	if loadErr == nil {
		t.Fatal("Load accepted an invalid file")
	}
	if !strings.HasPrefix(loadErr.Error(), "config "+path+": ") {
		t.Fatalf("Load error = %q, want path prefix", loadErr)
	}

	_, parseErr := Parse([]byte(body))
	if parseErr == nil {
		t.Fatal("Parse accepted the same invalid document")
	}
	if !strings.HasSuffix(loadErr.Error(), parseErr.Error()) {
		t.Fatalf("Load error does not end with Parse error:\n load: %s\nparse: %s", loadErr, parseErr)
	}

	again, err := Load(path)
	if err == nil {
		t.Fatal("second Load accepted the invalid file")
	}
	if !reflect.DeepEqual(again, Config{}) {
		t.Fatalf("Load returned a partial config on error: %+v", again)
	}
	if err.Error() != loadErr.Error() {
		t.Fatalf("Load error is not stable:\n first: %s\nsecond: %s", loadErr, err)
	}
}

// TestContractLoadBoundaries covers empty, missing, directory and oversized
// inputs. Oversized input must be rejected before it can exhaust memory.
func TestContractLoadBoundaries(t *testing.T) {
	// Empty and comment-only files mean "all defaults".
	for _, body := range []string{"", "# only a comment\n", "\n\n", "---\n"} {
		path := contractWriteFile(t, body)
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load(%q): %v", body, err)
		}
		if !reflect.DeepEqual(cfg, Default()) {
			t.Fatalf("Load(%q) = %+v, want defaults", body, cfg)
		}
	}

	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "path must not be empty") {
		t.Fatalf("Load(empty path) = %v", err)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("Load(missing) succeeded")
	}
	if _, err := Load(t.TempDir()); err == nil || !strings.Contains(err.Error(), "is a directory") {
		t.Fatalf("Load(directory) = %v", err)
	}

	// A file just over the documented 4 MiB limit is rejected by size.
	over := filepath.Join(t.TempDir(), "huge.yaml")
	if err := os.WriteFile(over, bytes.Repeat([]byte("a"), maxConfigBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(over); err == nil || !strings.Contains(err.Error(), "limit is") {
		t.Fatalf("Load(oversized) = %v, want size-limit error", err)
	}

	// Parse enforces the same limit for in-memory callers.
	if _, err := Parse(make([]byte, maxConfigBytes+1)); err == nil || !strings.Contains(err.Error(), "limit is") {
		t.Fatalf("Parse(oversized) = %v, want size-limit error", err)
	}
}

// TestContractNormalizationIsIdempotent verifies that defaulting and enum
// normalization reach a fixed point, so Write -> Parse round trips are stable.
func TestContractNormalizationIsIdempotent(t *testing.T) {
	doc := `
log_level: WARNING
trace_path: "  /tmp/trace.ndjson  "
ifaces:
  - name: " tun0 "
    mtu: 0
    queue: FIFO
nat:
  mode: ENDPOINT-INDEPENDENT
  dnat:
    - proto: ""
      dest: 203.0.113.1:80
      to: 10.0.0.2:80
tcp:
  congestion: RENO
  conn_rate: 7
  conn_burst: 0
port_map:
  - id: " web "
    direction: l
    proto: ""
    bind: 127.0.0.1:8080
    target: 10.0.0.2:80
`
	first, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if first.LogLevel != "warn" {
		t.Fatalf("LogLevel = %q, want warn", first.LogLevel)
	}
	if first.Ifaces[0].Name != "tun0" || first.Ifaces[0].MTU != DefaultMTU || first.Ifaces[0].Queue != "fifo" {
		t.Fatalf("iface normalisation = %+v", first.Ifaces[0])
	}
	if first.TCP.ConnBurst != first.TCP.ConnRate {
		t.Fatalf("ConnBurst = %d, want %d", first.TCP.ConnBurst, first.TCP.ConnRate)
	}
	if first.PortMap[0].ID != "web" || first.PortMap[0].Direction != "L" || first.PortMap[0].Proto != "tcp" {
		t.Fatalf("port_map normalisation = %+v", first.PortMap[0])
	}

	var buf bytes.Buffer
	if err := Write(&buf, first); err != nil {
		t.Fatalf("Write: %v", err)
	}
	second, err := Parse(buf.Bytes())
	if err != nil {
		t.Fatalf("Parse(Write()): %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("normalisation is not idempotent:\nfirst: %+v\nsecond: %+v", first, second)
	}

	// Loading the file written by a previous generation must agree too.
	path := contractWriteFile(t, buf.String())
	third, err := Load(path)
	if err != nil {
		t.Fatalf("Load(Write()): %v", err)
	}
	if !reflect.DeepEqual(first, third) {
		t.Fatalf("Load(Write()) differs:\nfirst: %+v\nthird: %+v", first, third)
	}
}

// TestContractConcurrentLoadParseValidate shares one valid file, one invalid
// file and one Config value across many goroutines. Run with -race to make the
// test meaningful.
func TestContractConcurrentLoadParseValidate(t *testing.T) {
	validPath := contractWriteFile(t, validContractDoc)
	invalidPath := contractWriteFile(t, "log_level: verbose\ntcp:\n  max_conns: 0\n")

	wantValid, err := Load(validPath)
	if err != nil {
		t.Fatalf("baseline Load: %v", err)
	}
	_, err = Load(invalidPath)
	if err == nil {
		t.Fatal("baseline invalid Load succeeded")
	}
	wantInvalid := err.Error()

	shared := Default()
	shared.LogLevel = "verbose"
	shared.TCP.MaxConns = 0
	wantValidated := shared.Validate()
	if wantValidated == nil {
		t.Fatal("baseline Validate accepted invalid config")
	}

	const workers = 16
	const rounds = 25
	var wg sync.WaitGroup
	errCh := make(chan error, workers)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				cfg, err := Load(validPath)
				if err != nil {
					errCh <- err
					return
				}
				if !reflect.DeepEqual(cfg, wantValid) {
					errCh <- errors.New("valid Load returned a different config")
					return
				}

				if _, err := Load(invalidPath); err == nil {
					errCh <- errors.New("invalid Load succeeded")
					return
				} else if err.Error() != wantInvalid {
					errCh <- errors.New("invalid Load error changed: " + err.Error())
					return
				}

				if _, err := Parse([]byte(validContractDoc)); err != nil {
					errCh <- err
					return
				}
				if err := shared.Validate(); err == nil || err.Error() != wantValidated.Error() {
					errCh <- errors.New("concurrent Validate result changed")
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

// TestContractDerivedDefaults pins the values operators rely on when a section
// is omitted.
func TestContractDerivedDefaults(t *testing.T) {
	// Omitting burst keeps the built-in default; an explicit zero derives the
	// burst from the configured rate.
	cfg, err := Parse([]byte("tcp:\n  conn_rate: 10\nicmp:\n  rate: 5\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.ICMP.Burst != 100 {
		t.Fatalf("ICMP.Burst with omitted burst = %d, want built-in 100", cfg.ICMP.Burst)
	}

	cfg, err = Parse([]byte("tcp:\n  conn_rate: 10\nicmp:\n  rate: 5\n  burst: 0\n"))
	if err != nil {
		t.Fatalf("Parse with explicit burst: %v", err)
	}
	if cfg.TCP.ConnBurst != 10 {
		t.Fatalf("TCP.ConnBurst = %d, want 10", cfg.TCP.ConnBurst)
	}
	if cfg.ICMP.Burst != 5 {
		t.Fatalf("ICMP.Burst = %d, want 5", cfg.ICMP.Burst)
	}
	if cfg.NAT.Mode != "endpoint-dependent" || cfg.NAT.PortMin != 1024 || cfg.NAT.PortMax != 65535 {
		t.Fatalf("NAT defaults = %+v", cfg.NAT)
	}
	if cfg.TCP.IdleTimeout != 10*time.Minute || cfg.TCP.ShutdownGrace != 5*time.Second {
		t.Fatalf("TCP timeouts = %+v", cfg.TCP)
	}
}
