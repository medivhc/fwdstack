package config

import (
	"strings"
	"testing"
)

func TestP71NATRuleAddressPortAndUnspecifiedValidation(t *testing.T) {
	base := func() Config {
		cfg := Default()
		cfg.Ifaces = []IfaceConfig{{Name: "tun0", MTU: DefaultMTU, Addrs: []string{"10.0.0.1/24"}}}
		return cfg
	}
	cases := []struct {
		name string
		mut  func(*Config)
		want string
	}{
		{"dnat dest port zero", func(c *Config) {
			c.NAT.DNAT = []DNATConfig{{Iface: "tun0", Proto: "tcp", Dest: "203.0.113.1:0", To: "10.0.0.2:80"}}
		}, "nat.dnat[0].dest: port must not be 0"},
		{"dnat to port zero", func(c *Config) {
			c.NAT.DNAT = []DNATConfig{{Iface: "tun0", Proto: "udp", Dest: "203.0.113.1:8080", To: "10.0.0.2:0"}}
		}, "nat.dnat[0].to: port must not be 0"},
		{"dnat dest unspecified", func(c *Config) {
			c.NAT.DNAT = []DNATConfig{{Iface: "tun0", Proto: "tcp", Dest: "0.0.0.0:80", To: "10.0.0.2:80"}}
		}, "nat.dnat[0].dest: must not be the unspecified address"},
		{"dnat to unspecified", func(c *Config) {
			c.NAT.DNAT = []DNATConfig{{Iface: "tun0", Proto: "tcp", Dest: "203.0.113.1:80", To: "0.0.0.0:8080"}}
		}, "nat.dnat[0].to: must not be the unspecified address"},
		{"snat to unspecified", func(c *Config) {
			c.NAT.SNAT = []SNATConfig{{Iface: "tun0", Source: "10.0.0.0/24", To: "0.0.0.0"}}
		}, "nat.snat[0].to: must not be the unspecified address"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base()
			tc.mut(&cfg)
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate error = %v, want substring %q", err, tc.want)
			}
		})
	}

	// Omitted SNAT iface remains valid: it means the AnyInterface wildcard.
	cfg := base()
	cfg.NAT.SNAT = []SNATConfig{{Source: "10.0.0.0/24", To: "203.0.113.1"}}
	cfg.NAT.DNAT = []DNATConfig{{Proto: "tcp", Dest: "203.0.113.1:8080", To: "10.0.0.2:80", Enable: true}}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("omitted NAT iface rejected: %v", err)
	}
}

func TestP71PortMapV4MappedDuplicateBindRejected(t *testing.T) {
	doc := `
port_map:
  - id: one
    direction: L
    proto: tcp
    bind: 10.0.0.1:8080
    target: 10.0.0.2:80
    enabled: true
  - id: two
    direction: L
    proto: tcp
    bind: "[::ffff:10.0.0.1]:8080"
    target: 10.0.0.3:80
    enabled: true
`
	_, err := Parse([]byte(doc))
	if err == nil {
		t.Fatal("Parse accepted v4-mapped duplicate bind")
	}
	if !strings.Contains(err.Error(), "duplicate bind 10.0.0.1:8080") {
		t.Fatalf("error = %v, want normalized duplicate bind detail", err)
	}
}
