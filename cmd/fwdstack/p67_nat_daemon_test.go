package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tunio"
)

func TestRunDataplaneNATSNATForwardAndReply(t *testing.T) {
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
    - iface: tun1
      source: 10.0.0.0/24
      to: 203.0.113.1
`))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	lan := newScriptedDevice("tun0")
	wan := newScriptedDevice("tun1")
	signals := make(chan os.Signal, 1)
	var stdout, stderr bytes.Buffer
	var collector *stats.Collector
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
			OnStats: func(c *stats.Collector) { collector = c },
		})
	}()

	lan.readCh <- testUDPIPv4(t, netip.MustParseAddrPort("10.0.0.2:41000"), netip.MustParseAddrPort("198.51.100.20:53"), []byte("cli-snat"))
	var fwd []byte
	select {
	case fwd = <-wan.writeCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for NAT forward (stdout=%q stderr=%q)", stdout.String(), stderr.String())
	}
	info, err := ip.Parse(fwd)
	if err != nil {
		t.Fatalf("parse forward: %v", err)
	}
	if info.Src.String() != "203.0.113.1" || info.Dst.String() != "198.51.100.20" || info.TTL != 63 {
		t.Fatalf("NAT forward header = %+v", info)
	}
	if !ip.ValidateChecksum(fwd, info) {
		t.Fatal("NAT forward IPv4 checksum invalid")
	}
	l4 := fwd[info.L4Off : info.L4Off+info.L4Len]
	if binary.BigEndian.Uint16(l4[0:2]) != 41000 || binary.BigEndian.Uint16(l4[2:4]) != 53 {
		t.Fatalf("NAT forward ports = %d/%d", binary.BigEndian.Uint16(l4[0:2]), binary.BigEndian.Uint16(l4[2:4]))
	}
	if ip.L4Checksum(info.Src, info.Dst, 17, l4) != 0 || string(l4[8:]) != "cli-snat" {
		t.Fatal("NAT forward UDP checksum/payload invalid")
	}

	wan.readCh <- testUDPIPv4(t, netip.MustParseAddrPort("198.51.100.20:53"), netip.MustParseAddrPort("203.0.113.1:41000"), []byte("cli-reply"))
	var back []byte
	select {
	case back = <-lan.writeCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for NAT reply (stdout=%q stderr=%q)", stdout.String(), stderr.String())
	}
	rinfo, err := ip.Parse(back)
	if err != nil {
		t.Fatalf("parse reply: %v", err)
	}
	if rinfo.Src.String() != "198.51.100.20" || rinfo.Dst.String() != "10.0.0.2" || rinfo.TTL != 63 {
		t.Fatalf("NAT reply header = %+v", rinfo)
	}
	rl4 := back[rinfo.L4Off : rinfo.L4Off+rinfo.L4Len]
	if binary.BigEndian.Uint16(rl4[0:2]) != 53 || binary.BigEndian.Uint16(rl4[2:4]) != 41000 {
		t.Fatalf("NAT reply ports = %d/%d", binary.BigEndian.Uint16(rl4[0:2]), binary.BigEndian.Uint16(rl4[2:4]))
	}
	if ip.L4Checksum(rinfo.Src, rinfo.Dst, 17, rl4) != 0 || string(rl4[8:]) != "cli-reply" {
		t.Fatal("NAT reply UDP checksum/payload invalid")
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
	if collector == nil {
		t.Fatal("OnStats collector was not provided")
	}
	snap := collector.Snapshot()
	if snap.CT.Inserts != 1 || snap.CT.LookupHit != 1 || snap.CT.Entries != 0 {
		t.Fatalf("CT snapshot = %+v, want 1 insert, 1 lookup hit, 0 entries after shutdown", snap.CT)
	}
	if snap.NAT.SNATAllocs != 1 || snap.NAT.Rewrites != 2 || snap.NAT.PortExhausted != 0 {
		t.Fatalf("NAT snapshot = %+v, want 1 SNAT alloc and 2 rewrites", snap.NAT)
	}
}

func TestRunDataplaneNATInvalidConfigFailsBeforeOpen(t *testing.T) {
	cfg := config.Default()
	cfg.Ifaces = []config.IfaceConfig{{Name: "tun0", MTU: config.DefaultMTU, Addrs: []string{"10.0.0.1/24"}, Forward: true}}
	cfg.NAT.Enabled = true
	cfg.NAT.Mode = "magic"
	openCalls := 0
	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
		Signals: make(chan os.Signal, 1),
		OpenDevice: func(tunio.Config) (tunio.Device, error) {
			openCalls++
			return &fakeDevice{name: "tun0"}, nil
		},
	})
	if code != 1 || openCalls != 0 {
		t.Fatalf("code=%d openCalls=%d, want 1/0 (stdout=%q stderr=%q)", code, openCalls, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "nat.mode: unsupported mode") {
		t.Fatalf("stderr = %q, want nat.mode error", stderr.String())
	}
}

func TestNATConfigFromConfigMapsFieldsAndRejectsInvalid(t *testing.T) {
	cfg := config.Default()
	cfg.Ifaces = []config.IfaceConfig{
		{Name: "lan", Addrs: []string{"10.0.0.1/24"}},
		{Name: "wan", Addrs: []string{"203.0.113.1/24"}},
	}
	cfg.NAT.Enabled = true
	cfg.NAT.Mode = "endpoint-independent"
	cfg.NAT.PortMin = 20000
	cfg.NAT.PortMax = 21000
	cfg.NAT.Hairpin = true
	cfg.NAT.SNAT = []config.SNATConfig{
		{Iface: "wan", Source: "10.0.0.0/24"},
		{Iface: "wan", Source: "10.1.0.0/24", To: "203.0.113.9"},
	}
	cfg.NAT.DNAT = []config.DNATConfig{
		{Iface: "wan", Proto: "udp", Dest: "203.0.113.1:5353", To: "10.0.0.2:53", Enable: true},
		{Iface: "wan", Dest: "203.0.113.1:8080", To: "10.0.0.3:80"},
	}
	nc, err := natConfigFromConfig(cfg, map[string]int{"lan": 0, "wan": 1})
	if err != nil {
		t.Fatalf("natConfigFromConfig: %v", err)
	}
	if !nc.Enabled || nc.Mode != nat.MappingEndpointIndependent || nc.PortMin != 20000 ||
		nc.PortMax != 21000 || !nc.Hairpin {
		t.Fatalf("mapped scalar config = %+v", nc)
	}
	if len(nc.SNAT) != 2 || nc.SNAT[0].OutIf != 1 ||
		nc.SNAT[0].Source.String() != "10.0.0.0/24" || nc.SNAT[0].To.IsValid() {
		t.Fatalf("mapped SNAT[0] = %+v", nc.SNAT)
	}
	if nc.SNAT[1].To.String() != "203.0.113.9" {
		t.Fatalf("mapped SNAT[1].To = %v", nc.SNAT[1].To)
	}
	if len(nc.DNAT) != 2 || nc.DNAT[0].InIf != 1 || nc.DNAT[0].Proto != 17 ||
		nc.DNAT[0].Dest.String() != "203.0.113.1:5353" || nc.DNAT[0].To.String() != "10.0.0.2:53" ||
		!nc.DNAT[0].Enabled {
		t.Fatalf("mapped DNAT[0] = %+v", nc.DNAT)
	}
	if nc.DNAT[1].Proto != 6 || nc.DNAT[1].Enabled {
		t.Fatalf("mapped DNAT[1] = %+v, want default tcp proto and disabled", nc.DNAT[1])
	}
	if got := nc.InterfaceAddrs[0].String(); got != "10.0.0.1" {
		t.Fatalf("InterfaceAddrs[0] = %q", got)
	}
	if got := nc.InterfaceAddrs[1].String(); got != "203.0.113.1" {
		t.Fatalf("InterfaceAddrs[1] = %q", got)
	}

	bad := []struct {
		name string
		mut  func(*config.Config)
		want string
	}{
		{"mode", func(c *config.Config) { c.NAT.Mode = "bogus" }, "nat.mode"},
		{"source", func(c *config.Config) { c.NAT.SNAT[0].Source = "bad" }, "nat.snat[0].source"},
		{"snat-to", func(c *config.Config) { c.NAT.SNAT[1].To = "bad" }, "nat.snat[1].to"},
		{"proto", func(c *config.Config) { c.NAT.DNAT[0].Proto = "icmp" }, "nat.dnat[0].proto"},
		{"dest", func(c *config.Config) { c.NAT.DNAT[0].Dest = "bad" }, "nat.dnat[0].dest"},
		{"dnat-to", func(c *config.Config) { c.NAT.DNAT[0].To = "bad" }, "nat.dnat[0].to"},
	}
	for _, tc := range bad {
		c := cfg
		c.NAT.SNAT = append([]config.SNATConfig(nil), cfg.NAT.SNAT...)
		c.NAT.DNAT = append([]config.DNATConfig(nil), cfg.NAT.DNAT...)
		tc.mut(&c)
		if _, err := natConfigFromConfig(c, map[string]int{"lan": 0, "wan": 1}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want substring %q", tc.name, err, tc.want)
		}
	}
}
