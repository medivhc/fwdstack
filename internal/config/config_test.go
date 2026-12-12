package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDefaultIsValid(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Default().Validate() = %v, want nil", err)
	}
	if cfg.NAT.Mode != "endpoint-dependent" {
		t.Fatalf("Default().NAT.Mode = %q", cfg.NAT.Mode)
	}
	if cfg.LogLevel != "info" || cfg.TracePath != "./out/trace.ndjson" {
		t.Fatalf("unexpected defaults: log=%q trace=%q", cfg.LogLevel, cfg.TracePath)
	}
}

func TestParseMinimalAppliesDefaults(t *testing.T) {
	cfg, err := Parse([]byte("ifaces:\n  - name: tun0\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(cfg.Ifaces) != 1 {
		t.Fatalf("ifaces = %d, want 1", len(cfg.Ifaces))
	}
	if cfg.Ifaces[0].MTU != DefaultMTU {
		t.Fatalf("MTU = %d, want %d", cfg.Ifaces[0].MTU, DefaultMTU)
	}
	if cfg.LogLevel != "info" {
		t.Fatalf("LogLevel = %q", cfg.LogLevel)
	}
	if cfg.TCP.MaxConns != 1024 || cfg.TCP.Congestion != "cubic" {
		t.Fatalf("TCP defaults lost: %+v", cfg.TCP)
	}
	if cfg.NAT.Mode != "endpoint-dependent" || cfg.NAT.PortMin != 1024 || cfg.NAT.PortMax != 65535 {
		t.Fatalf("NAT defaults lost: %+v", cfg.NAT)
	}
	if cfg.TracePath != "./out/trace.ndjson" {
		t.Fatalf("TracePath = %q", cfg.TracePath)
	}
}

func TestParseFullConfigurationNormalizes(t *testing.T) {
	const doc = `
log_level: DEBUG
trace: true
trace_path: /tmp/trace.ndjson
ifaces:
  - name: tun0
    mtu: 1400
    addrs: ["10.0.0.1/24", "fd00::1/64"]
    forward: true
    queue: FIFO
  - name: tun1
    addrs: ["203.0.113.1/24"]
routes:
  - dst: 0.0.0.0/0
    gateway: 203.0.113.1
    iface: tun1
    metric: 10
conntrack:
  max_entries: 4096
  gc_interval: 2s
  established_timeout: 1h
nat:
  enabled: true
  mode: endpoint-independent
  port_min: 20000
  port_max: 30000
  hairpin: true
  snat:
    - iface: tun1
      source: 10.0.0.0/24
      to: 203.0.113.1
  dnat:
    - iface: tun1
      proto: TCP
      dest: 203.0.113.1:8080
      to: 10.0.0.2:80
      enabled: true
icmp:
  rate: 50
  burst: 100
tcp:
  max_conns: 2048
  recv_buffer: 262144
  send_buffer: 262144
  congestion: Reno
  idle_timeout: 5m
  shutdown_grace: 2s
  max_conns_per_listener: 512
  conn_rate: 100
  conn_burst: 200
queues:
  - iface: 0
    kind: fifo
    limit: 2048
port_map:
  - id: web
    direction: l
    proto: TCP
    bind: 127.0.0.1:8080
    target: 10.0.0.2:80
    idle_timeout: 30s
    max_conns: 64
    enabled: true
  - id: ssh
    direction: R
    bind: 0.0.0.0:9000
    target: localhost:22
`
	cfg, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.LogLevel != "debug" || !cfg.Trace || cfg.TracePath != "/tmp/trace.ndjson" {
		t.Fatalf("top-level normalization: log=%q trace=%v path=%q", cfg.LogLevel, cfg.Trace, cfg.TracePath)
	}
	if cfg.Ifaces[0].MTU != 1400 || cfg.Ifaces[0].Queue != "fifo" {
		t.Fatalf("iface[0] = %+v", cfg.Ifaces[0])
	}
	if cfg.Conntrack.GCInterval != 2*time.Second || cfg.Conntrack.EstablishedTimeout != time.Hour {
		t.Fatalf("durations not parsed: %+v", cfg.Conntrack)
	}
	if cfg.NAT.Mode != "endpoint-independent" || cfg.NAT.PortMin != 20000 || !cfg.NAT.Hairpin {
		t.Fatalf("nat = %+v", cfg.NAT)
	}
	if cfg.NAT.DNAT[0].Proto != "tcp" || !cfg.NAT.DNAT[0].Enable {
		t.Fatalf("dnat = %+v", cfg.NAT.DNAT[0])
	}
	if cfg.TCP.Congestion != "reno" || cfg.TCP.IdleTimeout != 5*time.Minute {
		t.Fatalf("tcp = %+v", cfg.TCP)
	}
	if cfg.Queues[0].Kind != "fifo" || cfg.Queues[0].Limit != 2048 {
		t.Fatalf("queues = %+v", cfg.Queues)
	}
	if cfg.PortMap[0].Direction != "L" || cfg.PortMap[0].Proto != "tcp" {
		t.Fatalf("port_map[0] = %+v", cfg.PortMap[0])
	}
	if cfg.PortMap[1].Direction != "R" || cfg.PortMap[1].Proto != "tcp" {
		t.Fatalf("port_map[1] = %+v", cfg.PortMap[1])
	}
}

func TestParseDerivedDefaults(t *testing.T) {
	cfg, err := Parse([]byte(`
tcp:
  conn_rate: 10
icmp:
  rate: 5
  burst: 0
nat: {}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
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
}

func TestParseJSONDocument(t *testing.T) {
	cfg, err := Parse([]byte(`{"log_level":"debug","ifaces":[{"name":"tun0"}]}`))
	if err != nil {
		t.Fatalf("Parse JSON: %v", err)
	}
	if cfg.LogLevel != "debug" || len(cfg.Ifaces) != 1 || cfg.Ifaces[0].MTU != DefaultMTU {
		t.Fatalf("JSON config = %+v", cfg)
	}
}

func TestParseRejectsUnknownField(t *testing.T) {
	_, err := Parse([]byte("log_level: info\nunknown_section: true\n"))
	if err == nil {
		t.Fatal("Parse accepted an unknown field")
	}
	if !strings.Contains(err.Error(), "unknown_section") {
		t.Fatalf("error does not name the field: %v", err)
	}
}

func TestParseRejectsMultipleDocuments(t *testing.T) {
	_, err := Parse([]byte("log_level: info\n---\nlog_level: debug\n"))
	if err == nil || !strings.Contains(err.Error(), "multiple YAML documents") {
		t.Fatalf("error = %v, want multiple-document rejection", err)
	}
}

func TestParseEmptyUsesDefaults(t *testing.T) {
	for _, doc := range []string{"", "# only a comment\n"} {
		cfg, err := Parse([]byte(doc))
		if err != nil {
			t.Fatalf("Parse(%q): %v", doc, err)
		}
		if cfg.TCP.MaxConns != 1024 {
			t.Fatalf("Parse(%q) lost defaults: %+v", doc, cfg.TCP)
		}
	}
}

func TestLoadFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fwdstack.yaml")
	if err := os.WriteFile(path, []byte("ifaces:\n  - name: tun0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Ifaces) != 1 || cfg.Ifaces[0].Name != "tun0" {
		t.Fatalf("cfg.Ifaces = %+v", cfg.Ifaces)
	}
}

func TestLoadErrors(t *testing.T) {
	if _, err := Load(""); err == nil {
		t.Fatal("Load(\"\") succeeded")
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("Load(missing) succeeded")
	}
	if _, err := Load(t.TempDir()); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Fatalf("Load(dir) error = %v", err)
	}
}

func TestWriteRoundTrip(t *testing.T) {
	cfg := Default()
	cfg.Ifaces = []IfaceConfig{{
		Name:    "tun0",
		MTU:     1400,
		Addrs:   []string{"10.0.0.1/24"},
		Forward: true,
		Queue:   "fifo",
	}}
	cfg.TCP.ConnRate = 20
	cfg.TCP.ConnBurst = 20
	cfg.PortMap = []PortMapConfig{{
		ID:          "web",
		Direction:   "L",
		Proto:       "tcp",
		Bind:        "127.0.0.1:8080",
		Target:      "10.0.0.2:80",
		IdleTimeout: 30 * time.Second,
		MaxConns:    16,
		Enabled:     true,
	}}

	var buf bytes.Buffer
	if err := Write(&buf, cfg); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := Parse(buf.Bytes())
	if err != nil {
		t.Fatalf("Parse(Write()): %v\n%s", err, buf.String())
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", got, cfg)
	}
	if _, err := Marshal(cfg); err != nil {
		t.Fatalf("Marshal: %v", err)
	}
}

func TestValidateReportsAllProblems(t *testing.T) {
	cfg := Default()
	cfg.LogLevel = "verbose"
	cfg.TCP.MaxConns = 0

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate accepted an invalid config")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error type = %T, want *ValidationError", err)
	}
	if len(ve.Problems) < 2 {
		t.Fatalf("Problems = %v, want at least 2", ve.Problems)
	}
	if !strings.Contains(err.Error(), "invalid configuration") || !strings.Contains(err.Error(), "  - ") {
		t.Fatalf("error format = %q", err.Error())
	}
}

func TestValidateMatrix(t *testing.T) {
	base := func() Config {
		cfg := Default()
		cfg.Ifaces = []IfaceConfig{{
			Name:  "tun0",
			MTU:   DefaultMTU,
			Addrs: []string{"10.0.0.1/24"},
		}}
		return cfg
	}
	validRoute := RouteConfig{Dst: "0.0.0.0/0", Gateway: "10.0.0.254", Iface: "tun0"}
	validSNAT := SNATConfig{Iface: "tun0", Source: "10.0.0.0/24", To: "203.0.113.1"}
	validDNAT := DNATConfig{Iface: "tun0", Proto: "tcp", Dest: "203.0.113.1:8080", To: "10.0.0.2:80", Enable: true}
	validPortMap := PortMapConfig{ID: "web", Direction: "L", Proto: "tcp", Bind: "127.0.0.1:8080", Target: "10.0.0.2:80", Enabled: true}

	tests := []struct {
		name    string
		mutate  func(*Config)
		wantSub string
	}{
		{"log level", func(c *Config) { c.LogLevel = "verbose" }, "log_level"},
		{"empty iface name", func(c *Config) { c.Ifaces[0].Name = "" }, "name"},
		{"long iface name", func(c *Config) { c.Ifaces[0].Name = "0123456789abcdef" }, "longer than 15"},
		{"bad iface name", func(c *Config) { c.Ifaces[0].Name = "tun 0" }, "invalid character"},
		{"duplicate iface", func(c *Config) { c.Ifaces = append(c.Ifaces, c.Ifaces[0]) }, "duplicate interface"},
		{"mtu low", func(c *Config) { c.Ifaces[0].MTU = 100 }, "mtu"},
		{"bad addr", func(c *Config) { c.Ifaces[0].Addrs = []string{"not-a-prefix"} }, "addrs[0]"},
		{"bad iface queue", func(c *Config) { c.Ifaces[0].Queue = "magic" }, "queue"},
		{"route dst", func(c *Config) { c.Routes = []RouteConfig{{Dst: "bad", Iface: "tun0"}} }, "routes[0].dst"},
		{"route gateway", func(c *Config) { c.Routes = []RouteConfig{{Dst: "0.0.0.0/0", Gateway: "bad", Iface: "tun0"}} }, "routes[0].gateway"},
		{"route family", func(c *Config) { c.Routes = []RouteConfig{{Dst: "0.0.0.0/0", Gateway: "fd00::1", Iface: "tun0"}} }, "family"},
		{"route iface", func(c *Config) { c.Routes = []RouteConfig{{Dst: "0.0.0.0/0", Iface: "tun9"}} }, "unknown interface"},
		{"route metric", func(c *Config) { c.Routes = []RouteConfig{{Dst: "0.0.0.0/0", Iface: "tun0", Metric: -1}} }, "metric"},
		{"conntrack max", func(c *Config) { c.Conntrack.MaxEntries = 0 }, "conntrack.max_entries"},
		{"conntrack gc", func(c *Config) { c.Conntrack.GCInterval = 0 }, "conntrack.gc_interval"},
		{"conntrack timeout", func(c *Config) { c.Conntrack.EstablishedTimeout = 0 }, "conntrack.established_timeout"},
		{"nat mode", func(c *Config) { c.NAT.Mode = "magic" }, "nat.mode"},
		{"nat ports", func(c *Config) { c.NAT.PortMin = 40000; c.NAT.PortMax = 30000 }, "nat.port_min"},
		{"snat source", func(c *Config) { c.NAT.SNAT = []SNATConfig{{Source: "bad"}} }, "nat.snat[0].source"},
		{"snat ipv6", func(c *Config) { c.NAT.SNAT = []SNATConfig{{Source: "fd00::/64"}} }, "IPv4"},
		{"snat iface", func(c *Config) { c.NAT.SNAT = []SNATConfig{{Iface: "tun9", Source: "10.0.0.0/24"}} }, "unknown interface"},
		{"dnat proto", func(c *Config) { c.NAT.DNAT = []DNATConfig{{Proto: "icmp", Dest: "203.0.113.1:80", To: "10.0.0.2:80"}} }, "dnat[0].proto"},
		{"dnat dest", func(c *Config) { c.NAT.DNAT = []DNATConfig{{Proto: "tcp", Dest: "bad", To: "10.0.0.2:80"}} }, "dnat[0].dest"},
		{"dnat duplicate", func(c *Config) { c.NAT.DNAT = []DNATConfig{validDNAT, validDNAT} }, "duplicate DNAT"},
		{"icmp rate", func(c *Config) { c.ICMP.Rate = -1 }, "icmp.rate"},
		{"icmp burst", func(c *Config) { c.ICMP.Rate = 0; c.ICMP.Burst = 1 }, "icmp.burst"},
		{"tcp max", func(c *Config) { c.TCP.MaxConns = 0 }, "tcp.max_conns"},
		{"tcp congestion", func(c *Config) { c.TCP.Congestion = "bbr" }, "tcp.congestion"},
		{"tcp idle", func(c *Config) { c.TCP.IdleTimeout = 0 }, "tcp.idle_timeout"},
		{"tcp grace", func(c *Config) { c.TCP.ShutdownGrace = 0 }, "tcp.shutdown_grace"},
		{"tcp listener cap", func(c *Config) { c.TCP.MaxConns = 10; c.TCP.MaxConnsPerListener = 11 }, "max_conns_per_listener"},
		{"tcp burst", func(c *Config) { c.TCP.ConnRate = 0; c.TCP.ConnBurst = 1 }, "tcp.conn_burst"},
		{"queue iface", func(c *Config) { c.Queues = []QueueConfig{{Iface: 2, Kind: "fifo"}} }, "out of range"},
		{"queue kind", func(c *Config) { c.Queues = []QueueConfig{{Iface: 0, Kind: "magic"}} }, "queue kind"},
		{"queue empty kind", func(c *Config) { c.Queues = []QueueConfig{{Iface: 0}} }, "kind"},
		{"queue duplicate", func(c *Config) { c.Queues = []QueueConfig{{Iface: 0, Kind: "fifo"}, {Iface: 0, Kind: "fifo"}} }, "duplicate queue"},
		{"portmap id", func(c *Config) {
			c.PortMap = []PortMapConfig{{Direction: "L", Bind: "127.0.0.1:1", Target: "10.0.0.2:80"}}
		}, "port_map[0].id"},
		{"portmap duplicate id", func(c *Config) { c.PortMap = []PortMapConfig{validPortMap, validPortMap} }, "duplicate mapping id"},
		{"portmap direction", func(c *Config) { pm := validPortMap; pm.Direction = "X"; c.PortMap = []PortMapConfig{pm} }, "direction"},
		{"portmap proto", func(c *Config) { pm := validPortMap; pm.Proto = "udp"; c.PortMap = []PortMapConfig{pm} }, "proto"},
		{"portmap bind", func(c *Config) { pm := validPortMap; pm.Bind = "bad"; c.PortMap = []PortMapConfig{pm} }, "bind"},
		{"portmap bind zero", func(c *Config) { pm := validPortMap; pm.Bind = "127.0.0.1:0"; c.PortMap = []PortMapConfig{pm} }, "port must not be 0"},
		{"portmap target", func(c *Config) { pm := validPortMap; pm.Target = "no-port"; c.PortMap = []PortMapConfig{pm} }, "target"},
		{"portmap duplicate bind", func(c *Config) { pm2 := validPortMap; pm2.ID = "other"; c.PortMap = []PortMapConfig{validPortMap, pm2} }, "duplicate bind"},
		{"portmap max", func(c *Config) { pm := validPortMap; pm.MaxConns = -1; c.PortMap = []PortMapConfig{pm} }, "max_conns"},
		{"portmap idle", func(c *Config) { pm := validPortMap; pm.IdleTimeout = -time.Second; c.PortMap = []PortMapConfig{pm} }, "idle_timeout"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(&cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatal("Validate accepted invalid config")
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Fatalf("error %q does not contain %q", err, tt.wantSub)
			}
		})
	}

	// The same fields are accepted when valid.
	cfg := base()
	cfg.Routes = []RouteConfig{validRoute}
	cfg.NAT.SNAT = []SNATConfig{validSNAT}
	cfg.NAT.DNAT = []DNATConfig{validDNAT}
	cfg.Queues = []QueueConfig{{Iface: 0, Kind: "fifo", Limit: 1}}
	cfg.PortMap = []PortMapConfig{validPortMap}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}
