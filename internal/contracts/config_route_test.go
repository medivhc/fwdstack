package contracts_test

import (
	"errors"
	"net/netip"
	"strings"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/route"
)

// testIfIndex maps a configured interface name to the synthetic index the data
// plane would assign. The config format never carries an index, so this adapter
// is exactly the seam the daemon has to implement.
func testIfIndex(cfg config.Config) map[string]int {
	out := make(map[string]int, len(cfg.Ifaces))
	for i, iface := range cfg.Ifaces {
		out[iface.Name] = i + 1
	}
	return out
}

// TestContractConfigRoutesFeedRouteTable fixes the config -> route boundary:
// every route that config.Parse accepts must be installable in route.Table and
// support the documented longest-prefix, connected and gateway semantics.
func TestContractConfigRoutesFeedRouteTable(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
  - name: tun1
    addrs: [203.0.113.1/24]
routes:
  - dst: 10.0.0.0/24
    iface: tun0
  - dst: 10.1.0.0/16
    iface: tun0
    metric: 50
  - dst: 0.0.0.0/0
    gateway: 203.0.113.254
    iface: tun1
    metric: 100
`
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	idx := testIfIndex(cfg)

	table := route.New()
	// Interfaces contribute their connected routes before config routes, just
	// as the daemon would after bringing the links up.
	for _, iface := range cfg.Ifaces {
		for _, addr := range iface.Addrs {
			p, err := netip.ParsePrefix(addr)
			if err != nil {
				t.Fatalf("iface %s addr %q: %v", iface.Name, addr, err)
			}
			if err := table.Add(route.Route{Dst: p.Masked(), IfIndex: idx[iface.Name]}); err != nil {
				t.Fatalf("add connected route %s: %v", p, err)
			}
		}
	}
	for i, rc := range cfg.Routes {
		r := route.Route{IfIndex: idx[rc.Iface], Metric: rc.Metric}
		if r.Dst, err = netip.ParsePrefix(rc.Dst); err != nil {
			t.Fatalf("routes[%d] dst %q passed config validation but not netip: %v", i, rc.Dst, err)
		}
		if rc.Gateway != "" {
			if r.Gateway, err = netip.ParseAddr(rc.Gateway); err != nil {
				t.Fatalf("routes[%d] gateway %q passed config validation but not netip: %v", i, rc.Gateway, err)
			}
		}
		// A config route may duplicate the connected route of the same
		// interface (common for "the subnet I just configured"). The daemon
		// adapter must treat that as already installed, not as a fatal error.
		if err := table.Add(r); err != nil {
			if errors.Is(err, route.ErrRouteExists) {
				continue
			}
			t.Fatalf("routes[%d] %+v rejected by route.Table: %v", i, r, err)
		}
	}

	cases := []struct {
		dst      string
		wantOK   bool
		wantDst  string
		wantGW   string
		wantIfix int
	}{
		// Longest prefix wins over the more general /16 and default.
		{dst: "10.0.0.7", wantOK: true, wantDst: "10.0.0.0/24", wantIfix: 1},
		{dst: "10.1.200.1", wantOK: true, wantDst: "10.1.0.0/16", wantIfix: 1},
		// Default route needs the gateway, which is reachable through the
		// connected 203.0.113.0/24 route on the same interface.
		{dst: "198.51.100.1", wantOK: true, wantDst: "0.0.0.0/0", wantGW: "203.0.113.254", wantIfix: 2},
		// Connected traffic resolves without a gateway.
		{dst: "203.0.113.5", wantOK: true, wantDst: "203.0.113.0/24", wantIfix: 2},
		// IPv4 routes never capture IPv6 destinations.
		{dst: "2001:db8::1"},
	}
	for _, tc := range cases {
		got, ok := table.Lookup(netip.MustParseAddr(tc.dst))
		if ok != tc.wantOK {
			t.Fatalf("Lookup(%s) ok = %v, want %v (route %+v)", tc.dst, ok, tc.wantOK, got)
		}
		if !ok {
			continue
		}
		if got.Dst.String() != tc.wantDst || got.IfIndex != tc.wantIfix {
			t.Fatalf("Lookup(%s) = %s dev %d, want %s dev %d", tc.dst, got.Dst, got.IfIndex, tc.wantDst, tc.wantIfix)
		}
		if tc.wantGW == "" {
			if got.Gateway.IsValid() {
				t.Fatalf("Lookup(%s) gateway = %v, want directly connected", tc.dst, got.Gateway)
			}
		} else if got.Gateway.String() != tc.wantGW {
			t.Fatalf("Lookup(%s) gateway = %v, want %s", tc.dst, got.Gateway, tc.wantGW)
		}
	}
}

// TestContractConfigGatewayReachabilityIsRuntime pins the division of labour:
// config validates syntax and family, route.Table decides whether a gateway is
// actually reachable. A config-valid gateway with no covering connected route
// is a lookup miss, never an install error or a panic.
func TestContractConfigGatewayReachabilityIsRuntime(t *testing.T) {
	const doc = `
ifaces:
  - name: tun1
    addrs: [203.0.113.1/24]
routes:
  - dst: 0.0.0.0/0
    gateway: 198.51.100.1
    iface: tun1
`
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse rejected a same-family gateway: %v", err)
	}
	table := route.New()
	if err := table.Add(route.Route{
		Dst:     netip.MustParsePrefix(cfg.Routes[0].Dst),
		Gateway: netip.MustParseAddr(cfg.Routes[0].Gateway),
		IfIndex: 1,
	}); err != nil {
		t.Fatalf("route.Table rejected a config-valid route: %v", err)
	}
	// The connected route covers 203.0.113.0/24, not 198.51.100.1.
	if err := table.Add(route.Route{Dst: netip.MustParsePrefix("203.0.113.0/24"), IfIndex: 1}); err != nil {
		t.Fatalf("add connected route: %v", err)
	}
	if got, ok := table.Lookup(netip.MustParseAddr("192.0.2.9")); ok {
		t.Fatalf("Lookup through unreachable gateway = %+v, want miss", got)
	}
}

// TestContractConfigAndRouteAgreeOnFamilyMismatch keeps the two layers from
// drifting: an IPv6 gateway on an IPv4 prefix must be rejected by config
// validation and, if it ever bypasses config, by route.Table as well.
func TestContractConfigAndRouteAgreeOnFamilyMismatch(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
routes:
  - dst: 0.0.0.0/0
    gateway: fd00::1
    iface: tun0
`
	_, err := config.Parse([]byte(doc))
	if err == nil {
		t.Fatal("config.Parse accepted an IPv6 gateway for an IPv4 prefix")
	}
	if !strings.Contains(err.Error(), "family") {
		t.Fatalf("config error = %v, want a family mismatch", err)
	}

	tbl := route.New()
	err = tbl.Add(route.Route{
		Dst:     netip.MustParsePrefix("0.0.0.0/0"),
		Gateway: netip.MustParseAddr("fd00::1"),
		IfIndex: 1,
	})
	if !errors.Is(err, route.ErrInvalidRoute) {
		t.Fatalf("route.Table error = %v, want ErrInvalidRoute", err)
	}
}
