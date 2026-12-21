package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/tunio"
)

func TestP71NATConfigFromConfigWildcardAndUnknownInterface(t *testing.T) {
	cfg := config.Default()
	cfg.Ifaces = []config.IfaceConfig{
		{Name: "lan", Addrs: []string{"10.0.0.1/24"}},
		{Name: "wan", Addrs: []string{"203.0.113.1/24"}},
	}
	cfg.NAT.Enabled = true
	cfg.NAT.SNAT = []config.SNATConfig{
		{Source: "10.0.0.0/24", To: "203.0.113.1"},
		{Iface: "wan", Source: "10.1.0.0/24", To: "203.0.113.9"},
	}
	cfg.NAT.DNAT = []config.DNATConfig{
		{Proto: "udp", Dest: "203.0.113.1:5353", To: "10.0.0.2:53", Enable: true},
		{Iface: "wan", Proto: "tcp", Dest: "203.0.113.1:8080", To: "10.0.0.3:80", Enable: true},
	}
	nc, err := natConfigFromConfig(cfg, map[string]int{"lan": 0, "wan": 1})
	if err != nil {
		t.Fatalf("natConfigFromConfig: %v", err)
	}
	if len(nc.SNAT) != 2 || nc.SNAT[0].OutIf != nat.AnyInterface || nc.SNAT[1].OutIf != 1 {
		t.Fatalf("mapped SNAT ifaces = %+v, want AnyInterface then 1", nc.SNAT)
	}
	if len(nc.DNAT) != 2 || nc.DNAT[0].InIf != nat.AnyInterface || nc.DNAT[1].InIf != 1 {
		t.Fatalf("mapped DNAT ifaces = %+v, want AnyInterface then 1", nc.DNAT)
	}

	bad := cfg
	bad.NAT = cfg.NAT
	bad.NAT.SNAT = []config.SNATConfig{{Iface: "ghost", Source: "10.0.0.0/24"}}
	if _, err := natConfigFromConfig(bad, map[string]int{"lan": 0, "wan": 1}); err == nil ||
		!strings.Contains(err.Error(), "nat.snat[0].iface: unknown interface") {
		t.Fatalf("unknown SNAT interface error = %v", err)
	}
	bad.NAT.SNAT = nil
	bad.NAT.DNAT = []config.DNATConfig{{Iface: "ghost", Dest: "203.0.113.1:80", To: "10.0.0.2:80", Enable: true}}
	if _, err := natConfigFromConfig(bad, map[string]int{"lan": 0, "wan": 1}); err == nil ||
		!strings.Contains(err.Error(), "nat.dnat[0].iface: unknown interface") {
		t.Fatalf("unknown DNAT interface error = %v", err)
	}
}

func TestP71RunDataplaneWildcardSNATForwardAndReply(t *testing.T) {
	cfg, err := config.Parse([]byte(`
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
    forward: true
  - name: tun1
    addrs: [203.0.113.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
  - dst: 0.0.0.0/0
    iface: tun1
conntrack:
  max_entries: 64
  gc_interval: 1s
nat:
  enabled: true
  mode: endpoint-dependent
  port_min: 40000
  port_max: 41000
  snat:
    - source: 10.0.0.0/24
      to: 203.0.113.1
`))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	lan := newScriptedDevice("tun0")
	wan := newScriptedDevice("tun1")
	signals := make(chan os.Signal, 1)
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
			Signals: signals,
			OpenDevice: func(c tunio.Config) (tunio.Device, error) {
				switch c.Name {
				case "tun0":
					return lan, nil
				case "tun1":
					return wan, nil
				default:
					return nil, os.ErrNotExist
				}
			},
		})
	}()

	lan.readCh <- testUDPIPv4(t, netip.MustParseAddrPort("10.0.0.2:41000"), netip.MustParseAddrPort("198.51.100.20:53"), []byte("wild-snat"))
	var fwd []byte
	select {
	case fwd = <-wan.writeCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for wildcard SNAT forward (stdout=%q stderr=%q)", stdout.String(), stderr.String())
	}
	info, err := ip.Parse(fwd)
	if err != nil {
		t.Fatalf("parse forward: %v", err)
	}
	if info.Src.String() != "203.0.113.1" || info.Dst.String() != "198.51.100.20" {
		t.Fatalf("NAT forward header = %+v, want wildcard SNAT on tun1", info)
	}
	l4 := fwd[info.L4Off : info.L4Off+info.L4Len]
	if ip.L4Checksum(info.Src, info.Dst, 17, l4) != 0 || string(l4[8:]) != "wild-snat" {
		t.Fatal("NAT forward UDP checksum/payload invalid")
	}

	wan.readCh <- testUDPIPv4(t, netip.MustParseAddrPort("198.51.100.20:53"), netip.MustParseAddrPort(fmt.Sprintf("203.0.113.1:%d", binary.BigEndian.Uint16(l4[0:2]))), []byte("wild-reply"))
	var back []byte
	select {
	case back = <-lan.writeCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for wildcard SNAT reply (stdout=%q stderr=%q)", stdout.String(), stderr.String())
	}
	rinfo, err := ip.Parse(back)
	if err != nil {
		t.Fatalf("parse reply: %v", err)
	}
	if rinfo.Src.String() != "198.51.100.20" || rinfo.Dst.String() != "10.0.0.2" {
		t.Fatalf("NAT reply header = %+v, want reverse translation", rinfo)
	}

	signals <- syscall.SIGTERM
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit code = %d (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runDataplane did not stop after signal")
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestP71CheckConfigRuntimePreflight(t *testing.T) {
	valid := contractFile(t, `
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
queues:
  - iface: 0
    kind: fifo
    limit: 16
    raw:
      ecn_threshold: 4
      drop_threshold: 8
      drop_interval: 2
port_map:
  - id: web
    direction: L
    bind: 10.0.0.1:8080
    target: 10.0.0.2:80
    enabled: true
  - id: reverse
    direction: R
    bind: 0.0.0.0:9000
    target: 127.0.0.1:22
    enabled: false
`)
	if code, stdout, stderr := contractRun("-config", valid, "-check-config"); code != 0 ||
		!strings.Contains(stdout, "configuration OK") || stderr != "" {
		t.Fatalf("valid preflight: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	tests := []struct {
		name string
		doc  string
		want []string
	}{
		{
			name: "enabled remote mapping",
			doc: `
port_map:
  - id: reverse
    direction: R
    bind: 0.0.0.0:9000
    target: 127.0.0.1:22
    enabled: true
`,
			want: []string{"runtime preflight failed", "port_map[0]", "direction R", "RemoteTransport"},
		},
		{
			name: "queue raw semantics aggregated",
			doc: `
queues:
  - iface: 0
    kind: fifo
    limit: 8
    raw:
      typo_key: "1"
  - iface: 1
    kind: fifo
    limit: 8
    raw:
      ecn_threshold: "99"
`,
			want: []string{"runtime preflight failed", "queues[0]", "unknown raw parameter", "queues[1]", "ecn_threshold", "out of range"},
		},
		{
			name: "shaper missing rate",
			doc: `
queues:
  - iface: 0
    kind: shaper
    limit: 8
`,
			want: []string{"runtime preflight failed", "queues[0]", "shaper requires raw rate"},
		},
		{
			name: "iface queue fallback invalid",
			doc: `
ifaces:
  - name: tun0
    queue: fair
`,
			want: []string{"runtime preflight failed", "ifaces[0] (tun0).queue", "fair requires raw rate"},
		},
		{
			name: "tuncake unavailable in this build",
			doc: `
queues:
  - iface: 0
    kind: tuncake
`,
			want: []string{"runtime preflight failed", "queues[0]", "tuncake", "unknown kind"},
		},
		{
			name: "dnat zero port",
			doc: `
nat:
  enabled: true
  dnat:
    - proto: tcp
      dest: 203.0.113.1:0
      to: 10.0.0.2:0
      enabled: true
`,
			want: []string{"invalid configuration", "nat.dnat[0].dest: port must not be 0", "nat.dnat[0].to: port must not be 0"},
		},
		{
			name: "v4 mapped duplicate bind",
			doc: `
port_map:
  - id: one
    direction: L
    bind: 10.0.0.1:8080
    target: 10.0.0.2:80
  - id: two
    direction: L
    bind: "[::ffff:10.0.0.1]:8080"
    target: 10.0.0.3:80
`,
			want: []string{"invalid configuration", "duplicate bind 10.0.0.1:8080"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := contractFile(t, tc.doc)
			code, stdout, stderr := contractRun("-config", path, "-check-config")
			if code != 1 || stdout != "" {
				t.Fatalf("code=%d stdout=%q stderr=%q, want 1/empty", code, stdout, stderr)
			}
			for _, want := range tc.want {
				if !strings.Contains(stderr, want) {
					t.Fatalf("stderr %q does not contain %q", stderr, want)
				}
			}
		})
	}
}
