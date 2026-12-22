package config

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestP73PortMapUnixTargetParseWriteAndValidate(t *testing.T) {
	doc := []byte(`
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
port_map:
  - id: local-sock
    direction: L
    proto: tcp
    bind: 10.0.0.1:8080
    target: unix:/run/fwdstack/local.sock
    idle_timeout: 30s
    max_conns: 16
    enabled: true
  - id: upper-sock
    direction: L
    bind: 10.0.0.1:8081
    target: "  UNIX:/run/fwdstack/upper.sock  "
    enabled: false
`)
	cfg, err := Parse(doc)
	if err != nil {
		t.Fatalf("Parse(unix targets): %v", err)
	}
	if len(cfg.PortMap) != 2 ||
		cfg.PortMap[0].Target != "unix:/run/fwdstack/local.sock" ||
		cfg.PortMap[1].Target != "UNIX:/run/fwdstack/upper.sock" ||
		cfg.PortMap[1].Proto != "tcp" {
		t.Fatalf("normalized PortMap = %+v", cfg.PortMap)
	}
	var buf bytes.Buffer
	if err := Write(&buf, cfg); err != nil {
		t.Fatalf("Write: %v", err)
	}
	round, err := Parse(buf.Bytes())
	if err != nil {
		t.Fatalf("Parse(Write()): %v\n%s", err, buf.String())
	}
	if !reflect.DeepEqual(round, cfg) {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", round, cfg)
	}
}

func TestP73PortMapInvalidUnixTargetsAggregate(t *testing.T) {
	base := Default()
	base.Ifaces = []IfaceConfig{{Name: "tun0", MTU: DefaultMTU}}
	base.PortMap = []PortMapConfig{
		{ID: "empty", Direction: "L", Bind: "10.0.0.1:1", Target: "unix:"},
		{ID: "relative", Direction: "L", Bind: "10.0.0.1:2", Target: "unix:relative.sock"},
		{ID: "nul", Direction: "L", Bind: "10.0.0.1:3", Target: "unix:/tmp/a\x00b"},
		{ID: "control", Direction: "L", Bind: "10.0.0.1:4", Target: "unix:/tmp/a\nb"},
		{ID: "long", Direction: "L", Bind: "10.0.0.1:5", Target: "unix:/" + strings.Repeat("x", 107)},
		{ID: "host-space", Direction: "L", Bind: "10.0.0.1:6", Target: "bad host:80"},
	}
	err := base.Validate()
	if err == nil {
		t.Fatal("Validate accepted invalid unix/host targets")
	}
	msg := err.Error()
	for _, want := range []string{
		"port_map[0].target: unix socket path must not be empty",
		"port_map[1].target: unix socket path \"relative.sock\" must be absolute",
		"port_map[2].target: unix socket path must not contain NUL",
		"port_map[3].target: unix socket path must not contain control characters",
		"port_map[4].target: unix socket path is 108 bytes (max 107)",
		"port_map[5].target: host \"bad host\" contains whitespace",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing %q", msg, want)
		}
	}
	// A valid unix target passes validation alongside the defaults.
	valid := Default()
	valid.Ifaces = []IfaceConfig{{Name: "tun0", MTU: DefaultMTU}}
	valid.PortMap = []PortMapConfig{{ID: "ok", Direction: "L", Bind: "10.0.0.1:8080", Target: "unix:/run/fwdstack/a.sock", IdleTimeout: 5 * time.Second, Enabled: true}}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate(valid unix target): %v", err)
	}
}
