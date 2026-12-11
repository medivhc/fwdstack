package route

import (
	"errors"
	"net/netip"
	"testing"
)

func r(dst, gw, src string, ifIndex, metric int) Route {
	route := Route{IfIndex: ifIndex, Metric: metric}
	if dst != "" {
		route.Dst = netip.MustParsePrefix(dst)
	}
	if gw != "" {
		route.Gateway = netip.MustParseAddr(gw)
	}
	if src != "" {
		route.Src = netip.MustParseAddr(src)
	}
	return route
}

func TestLookupLongestPrefix(t *testing.T) {
	tbl := New()
	for _, route := range []Route{
		r("0.0.0.0/0", "203.0.113.1", "", 1, 100),
		r("203.0.113.0/24", "", "", 1, 0),
		r("10.0.0.0/8", "", "", 2, 50),
		r("10.1.0.0/16", "", "", 3, 20),
		r("10.1.2.0/24", "", "", 4, 10),
		r("10.1.2.3/32", "", "", 5, 1),
	} {
		if err := tbl.Add(route); err != nil {
			t.Fatalf("Add(%v): %v", route, err)
		}
	}

	cases := []struct {
		addr string
		ifID int
		bits int
	}{
		{"10.1.2.3", 5, 32},
		{"10.1.2.4", 4, 24},
		{"10.1.9.9", 3, 16},
		{"10.9.9.9", 2, 8},
		{"192.0.2.1", 1, 0},
	}
	for _, tc := range cases {
		got, ok := tbl.Lookup(netip.MustParseAddr(tc.addr))
		if !ok {
			t.Fatalf("Lookup(%s) failed", tc.addr)
		}
		if got.IfIndex != tc.ifID || got.Dst.Bits() != tc.bits {
			t.Fatalf("Lookup(%s) = if%d /%d, want if%d /%d", tc.addr, got.IfIndex, got.Dst.Bits(), tc.ifID, tc.bits)
		}
	}
	if _, ok := New().Lookup(netip.MustParseAddr("192.0.2.1")); ok {
		t.Fatal("empty table returned a route")
	}
	if _, ok := tbl.Lookup(netip.Addr{}); ok {
		t.Fatal("invalid address returned a route")
	}
}

func TestMetricAndInterfaceTieBreak(t *testing.T) {
	tbl := New()
	if err := tbl.Add(r("192.0.2.0/24", "", "", 10, 10)); err != nil {
		t.Fatal(err)
	}
	if err := tbl.Add(r("192.0.2.0/24", "", "", 5, 10)); err != nil {
		t.Fatal(err)
	}
	got, ok := tbl.Lookup(netip.MustParseAddr("192.0.2.9"))
	if !ok || got.IfIndex != 5 {
		t.Fatalf("tie-break = if%d, want if5", got.IfIndex)
	}
	if err := tbl.Add(r("192.0.2.0/24", "", "", 7, 1)); err != nil {
		t.Fatal(err)
	}
	got, _ = tbl.Lookup(netip.MustParseAddr("192.0.2.9"))
	if got.IfIndex != 7 {
		t.Fatalf("metric tie-break = if%d, want if7", got.IfIndex)
	}
}

func TestIPv6AndDefault(t *testing.T) {
	tbl := New()
	if err := tbl.Add(r("2001:db8::/32", "", "", 1, 10)); err != nil {
		t.Fatal(err)
	}
	if err := tbl.Add(r("2001:db8::/64", "", "", 2, 0)); err != nil {
		t.Fatal(err)
	}
	if err := tbl.Add(r("::/0", "2001:db8::1", "2001:db8::2", 2, 100)); err != nil {
		t.Fatal(err)
	}
	got, ok := tbl.Lookup(netip.MustParseAddr("2001:db8:1::1"))
	if !ok || got.IfIndex != 1 || got.Dst.Bits() != 32 {
		t.Fatalf("IPv6 lookup = %+v, %v", got, ok)
	}
	got, ok = tbl.Lookup(netip.MustParseAddr("2001:db9::1"))
	if !ok || got.IfIndex != 2 || got.Dst.Bits() != 0 {
		t.Fatalf("IPv6 default = %+v, %v", got, ok)
	}
	if _, ok := tbl.Lookup(netip.MustParseAddr("192.0.2.1")); ok {
		t.Fatal("IPv6 default route matched IPv4")
	}
}

func TestAddMasksPrefixAndValidates(t *testing.T) {
	tbl := New()
	if err := tbl.Add(r("192.0.2.123/24", "", "", 1, 0)); err != nil {
		t.Fatal(err)
	}
	routes := tbl.Routes()
	if len(routes) != 1 || routes[0].Dst.String() != "192.0.2.0/24" {
		t.Fatalf("stored prefix = %v", routes)
	}
	if _, ok := tbl.Lookup(netip.MustParseAddr("192.0.2.200")); !ok {
		t.Fatal("masked route did not match")
	}

	if err := tbl.Add(Route{IfIndex: 1}); !errors.Is(err, ErrInvalidRoute) {
		t.Fatalf("invalid dst error = %v", err)
	}
	if err := tbl.Add(r("192.0.2.0/24", "", "", 2, -1)); !errors.Is(err, ErrInvalidRoute) {
		t.Fatalf("negative metric error = %v", err)
	}
	if err := tbl.Add(r("192.0.2.0/24", "", "", 2, 0)); err != nil {
		t.Fatal(err)
	}
	if err := tbl.Add(r("192.0.2.0/24", "", "", 2, 99)); !errors.Is(err, ErrRouteExists) {
		t.Fatalf("duplicate error = %v", err)
	}
	if err := tbl.Add(r("192.0.2.0/24", "2001:db8::1", "", 3, 0)); !errors.Is(err, ErrInvalidRoute) {
		t.Fatalf("family mismatch error = %v", err)
	}
	if err := tbl.Add(r("192.0.2.0/24", "", "2001:db8::1", 3, 0)); !errors.Is(err, ErrInvalidRoute) {
		t.Fatalf("source family mismatch error = %v", err)
	}
	if err := tbl.Add(r("192.0.2.0/24", "", "", 3, 0)); err != nil {
		t.Fatal(err)
	}
	if err := tbl.Add(r("192.0.2.0/24", "", "", 3, 0)); !errors.Is(err, ErrRouteExists) {
		t.Fatalf("placeholder duplicate error = %v", err)
	}
}

func TestReplaceAndRemove(t *testing.T) {
	tbl := New()
	base := r("10.0.0.0/8", "", "", 1, 10)
	if err := tbl.Add(base); err != nil {
		t.Fatal(err)
	}
	if err := tbl.Add(r("192.0.2.0/24", "", "", 1, 0)); err != nil {
		t.Fatal(err)
	}
	replacement := r("10.0.0.0/8", "192.0.2.1", "192.0.2.2", 1, 5)
	if err := tbl.Replace(replacement); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	got, _ := tbl.Lookup(netip.MustParseAddr("10.1.2.3"))
	if got.Gateway != replacement.Gateway || got.Metric != 5 || got.Src != replacement.Src {
		t.Fatalf("replacement = %+v", got)
	}
	if err := tbl.Replace(r("10.1.0.0/16", "", "", 2, 0)); !errors.Is(err, ErrRouteNotFound) {
		t.Fatalf("missing Replace error = %v", err)
	}
	if !tbl.Remove(netip.MustParsePrefix("10.0.0.123/8"), 1) {
		t.Fatal("Remove masked prefix failed")
	}
	if _, ok := tbl.Lookup(netip.MustParseAddr("10.1.2.3")); ok {
		t.Fatal("removed route still matched")
	}
	if tbl.Remove(netip.MustParsePrefix("10.0.0.0/8"), 1) {
		t.Fatal("Remove removed twice")
	}
	if tbl.Remove(netip.Prefix{}, 1) {
		t.Fatal("Remove accepted invalid prefix")
	}
}

func TestRoutesReturnsCopy(t *testing.T) {
	tbl := New()
	if err := tbl.Add(r("10.0.0.0/8", "", "", 1, 0)); err != nil {
		t.Fatal(err)
	}
	routes := tbl.Routes()
	routes[0].IfIndex = 99
	again := tbl.Routes()
	if again[0].IfIndex != 1 {
		t.Fatalf("snapshot mutated: %+v", again)
	}
}

func TestGatewayMustBeDirectlyConnected(t *testing.T) {
	tbl := New()
	if err := tbl.Add(r("0.0.0.0/0", "192.0.2.1", "", 1, 10)); err != nil {
		t.Fatal(err)
	}
	if _, ok := tbl.Lookup(netip.MustParseAddr("8.8.8.8")); ok {
		t.Fatal("route via an unreachable gateway matched")
	}
	if err := tbl.Add(r("192.0.2.0/24", "", "", 1, 0)); err != nil {
		t.Fatal(err)
	}
	if got, ok := tbl.Lookup(netip.MustParseAddr("8.8.8.8")); !ok || got.Gateway.String() != "192.0.2.1" {
		t.Fatalf("route via directly connected gateway = %+v, %v", got, ok)
	}
}
