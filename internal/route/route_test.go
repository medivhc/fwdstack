package route

import (
	"errors"
	"fmt"
	"math/rand"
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

// TestLookupIndexGatewayBlocking exercises the indexed path (more than
// smallIndexThreshold routes) with a gateway that is not directly connected.
// The blocked longer prefix must shadow a reachable shorter one exactly like
// the linear reference, and become usable once the gateway's link route
// appears on the same interface.
func TestLookupIndexGatewayBlocking(t *testing.T) {
	for _, tc := range []struct {
		name    string
		filler  []string
		shorter string
		host    string
		gw      string
		link    string
	}{
		{
			name:    "ipv4",
			filler:  []string{"10.0.0.0/8", "10.1.0.0/16", "10.2.0.0/16", "10.3.0.0/16", "10.4.0.0/16"},
			shorter: "10.4.0.0/16",
			host:    "10.4.7.9/32",
			gw:      "10.99.0.1",
			link:    "10.99.0.0/24",
		},
		{
			name:    "ipv6",
			filler:  []string{"2001:db8::/32", "2001:db8:1::/48", "2001:db8:2::/48", "2001:db8:3::/48", "2001:db8:4::/48"},
			shorter: "2001:db8:4::/48",
			host:    "2001:db8:4::9/128",
			gw:      "2001:db8:99::1",
			link:    "2001:db8:99::/48",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tbl := New()
			for _, dst := range tc.filler {
				if err := tbl.Add(r(dst, "", "", 1, 10)); err != nil {
					t.Fatalf("Add(%s): %v", dst, err)
				}
			}
			if err := tbl.Add(r(tc.host, tc.gw, "", 2, 0)); err != nil {
				t.Fatalf("Add(%s): %v", tc.host, err)
			}
			hostAddr := netip.MustParsePrefix(tc.host).Addr()

			if _, ok := tbl.Lookup(hostAddr); ok {
				t.Fatal("indexed host route matched with a gateway that is not direct on if2")
			}
			// A sibling address still uses the reachable shorter prefix.
			sibling := hostAddr.Next()
			if got, ok := tbl.Lookup(sibling); !ok || got.IfIndex != 1 || got.Dst.String() != tc.shorter {
				t.Fatalf("Lookup(%v) = %+v, %v; want %s on if1", sibling, got, ok, tc.shorter)
			}

			if err := tbl.Add(r(tc.link, "", "", 2, 0)); err != nil {
				t.Fatalf("Add(%s): %v", tc.link, err)
			}
			got, ok := tbl.Lookup(hostAddr)
			if !ok || got.IfIndex != 2 || got.Gateway.String() != tc.gw {
				t.Fatalf("Lookup(%v) after link = %+v, %v; want host on if2 via %s", hostAddr, got, ok, tc.gw)
			}
		})
	}
}

// TestLookupIndexTracksUpdates verifies the immutable snapshot is rebuilt after
// every control-plane transition, including removing the current best route and
// replacing a metric that changes the winner.
func TestLookupIndexTracksUpdates(t *testing.T) {
	tbl := New()
	if err := tbl.Add(r("10.0.0.0/8", "", "", 1, 10)); err != nil {
		t.Fatal(err)
	}
	if err := tbl.Add(r("10.0.0.0/8", "", "", 2, 5)); err != nil {
		t.Fatal(err)
	}
	if got, ok := tbl.Lookup(netip.MustParseAddr("10.1.2.3")); !ok || got.IfIndex != 2 {
		t.Fatalf("lookup = if%d, %v; want if2", got.IfIndex, ok)
	}

	if !tbl.Remove(netip.MustParsePrefix("10.0.0.0/8"), 2) {
		t.Fatal("Remove best route failed")
	}
	if got, ok := tbl.Lookup(netip.MustParseAddr("10.1.2.3")); !ok || got.IfIndex != 1 {
		t.Fatalf("lookup after Remove = if%d, %v; want if1", got.IfIndex, ok)
	}

	if err := tbl.Replace(r("10.0.0.0/8", "", "", 1, 99)); err != nil {
		t.Fatalf("Replace metric: %v", err)
	}
	if err := tbl.Add(r("10.1.0.0/16", "", "", 3, 50)); err != nil {
		t.Fatal(err)
	}
	if got, ok := tbl.Lookup(netip.MustParseAddr("10.1.2.3")); !ok || got.IfIndex != 3 {
		t.Fatalf("lookup after longer prefix = if%d, %v; want if3", got.IfIndex, ok)
	}
	if got, ok := tbl.Lookup(netip.MustParseAddr("10.2.2.3")); !ok || got.IfIndex != 1 || got.Metric != 99 {
		t.Fatalf("lookup after Replace = %+v, %v; want if1 metric99", got, ok)
	}
}

// TestGatewayReachabilityIsInterfaceScoped keeps the gateway check tied to the
// best route's interface: a direct route on another interface must not make the
// gateway appear reachable.
func TestGatewayReachabilityIsInterfaceScoped(t *testing.T) {
	tbl := New()
	if err := tbl.Add(r("0.0.0.0/0", "192.0.2.1", "", 1, 10)); err != nil {
		t.Fatal(err)
	}
	if err := tbl.Add(r("192.0.2.0/24", "", "", 2, 0)); err != nil {
		t.Fatal(err)
	}
	if _, ok := tbl.Lookup(netip.MustParseAddr("8.8.8.8")); ok {
		t.Fatal("gateway on another interface was treated as directly connected")
	}
	if err := tbl.Add(r("192.0.2.0/24", "", "", 1, 0)); err != nil {
		t.Fatal(err)
	}
	if got, ok := tbl.Lookup(netip.MustParseAddr("8.8.8.8")); !ok || got.IfIndex != 1 {
		t.Fatalf("lookup = %+v, %v; want default route on if1", got, ok)
	}
}

// TestLookupZeroAllocs guards the packet-path promise: longest-prefix lookup
// must not allocate after the snapshot has been built.
func TestLookupZeroAllocs(t *testing.T) {
	tbl := New()
	for i := 0; i < 1024; i++ {
		addr := netip.AddrFrom4([4]byte{10, byte(i >> 8), byte(i), byte(i)})
		if err := tbl.Add(Route{Dst: netip.PrefixFrom(addr, 32), IfIndex: 1, Metric: 10}); err != nil {
			t.Fatal(err)
		}
	}
	for _, bits := range []int{8, 16, 24} {
		if err := tbl.Add(Route{Dst: netip.PrefixFrom(netip.MustParseAddr("10.0.0.0"), bits), IfIndex: 1, Metric: 10}); err != nil {
			t.Fatal(err)
		}
	}
	dst := netip.MustParseAddr("10.4.2.1")
	allocs := testing.AllocsPerRun(1000, func() {
		if _, ok := tbl.Lookup(dst); !ok {
			t.Fatal("lookup failed")
		}
	})
	if allocs != 0 {
		t.Fatalf("Lookup allocated %.2f objects per call, want 0", allocs)
	}
}

// BenchmarkLookup isolates longest-prefix lookup from packet parsing so the
// index cost can be compared across rule counts.
func BenchmarkLookup(b *testing.B) {
	for _, rules := range []int{1, 16, 128, 1024} {
		rules := rules
		b.Run(fmt.Sprintf("rules=%d", rules), func(b *testing.B) {
			tbl := New()
			var dst netip.Addr
			for i := 0; i < rules; i++ {
				addr := netip.AddrFrom4([4]byte{10, byte(i >> 8), byte(i), 0})
				if err := tbl.Add(Route{Dst: netip.PrefixFrom(addr, 24), IfIndex: 1, Metric: 10}); err != nil {
					b.Fatal(err)
				}
				dst = netip.AddrFrom4([4]byte{10, byte(i >> 8), byte(i), 1})
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, ok := tbl.Lookup(dst); !ok {
					b.Fatal("lookup failed")
				}
			}
		})
	}
}

// TestLookupMatchesLinearReference compares the indexed lookup against a direct
// linear evaluation over the same mixed-family, mixed-length route set.
func TestLookupMatchesLinearReference(t *testing.T) {
	tbl := New()
	rng := rand.New(rand.NewSource(1))
	var routes []Route
	type key struct {
		p   netip.Prefix
		idx int
	}
	seen := make(map[key]bool, 256)
	for len(routes) < 256 {
		var dst netip.Prefix
		if rng.Intn(5) == 0 {
			var raw [16]byte
			rng.Read(raw[:])
			dst = netip.PrefixFrom(netip.AddrFrom16(raw), rng.Intn(129))
		} else {
			var raw [4]byte
			rng.Read(raw[:])
			dst = netip.PrefixFrom(netip.AddrFrom4(raw), rng.Intn(33))
		}
		dst = dst.Masked()
		ifIndex := 1 + rng.Intn(4)
		k := key{p: dst, idx: ifIndex}
		if seen[k] {
			continue
		}
		seen[k] = true
		route := Route{Dst: dst, IfIndex: ifIndex, Metric: rng.Intn(20)}
		if err := tbl.Add(route); err != nil {
			t.Fatalf("Add(%+v): %v", route, err)
		}
		routes = append(routes, route)
	}

	reference := func(dst netip.Addr) (Route, bool) {
		var best Route
		found := false
		for _, r := range routes {
			if !r.Dst.Contains(dst) {
				continue
			}
			if !found || better(r, best) {
				best = r
				found = true
			}
		}
		return best, found
	}

	check := func(dst netip.Addr) {
		t.Helper()
		got, gotOK := tbl.Lookup(dst)
		want, wantOK := reference(dst)
		if gotOK != wantOK || got != want {
			t.Fatalf("Lookup(%v) = %+v, %v; want %+v, %v", dst, got, gotOK, want, wantOK)
		}
	}
	for _, r := range routes {
		check(r.Dst.Addr())
	}
	for i := 0; i < 2000; i++ {
		if i%5 == 0 {
			var raw [16]byte
			rng.Read(raw[:])
			check(netip.AddrFrom16(raw))
			continue
		}
		var raw [4]byte
		rng.Read(raw[:])
		check(netip.AddrFrom4(raw))
	}
}

// TestLookupIndexLengthAndFamilyIsolation locks the compact index invariants:
// the same masked address can exist at multiple prefix lengths, IPv4 and IPv6
// defaults may coexist, and a 4-in-6 prefix never shadows a plain IPv4 route.
func TestLookupIndexLengthAndFamilyIsolation(t *testing.T) {
	tbl := New()
	for _, dst := range []string{
		"0.0.0.0/0",
		"10.0.0.0/8",
		"10.0.0.0/24",
		"10.1.0.0/16",
		"192.0.2.0/24",
		"198.51.100.7/32",
		"::/0",
		"2001:db8::/32",
		"2001:db8:1::/64",
		"::ffff:10.0.0.0/120",
		"2001:db8:1::1/128",
	} {
		if err := tbl.Add(r(dst, "", "", 1, 0)); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		dst  string
		want string
	}{
		{"10.0.0.0", "10.0.0.0/24"},         // same masked key as /8, longer wins
		{"10.0.1.1", "10.0.0.0/8"},          // /24 does not cover 10.0.1.1
		{"10.1.2.3", "10.1.0.0/16"},         // middle length wins
		{"203.0.113.9", "0.0.0.0/0"},        // IPv4 default
		{"198.51.100.7", "198.51.100.7/32"}, // IPv4 host route
		{"2001:db8:1::1", "2001:db8:1::1/128"},
		{"2001:db8:1::2", "2001:db8:1::/64"},
		{"2001:db8:2::1", "2001:db8::/32"},
		{"2001:db9::1", "::/0"}, // IPv6 default does not match IPv4 default
		{"::ffff:10.0.0.9", "::ffff:10.0.0.0/120"},
	}
	for _, tc := range cases {
		got, ok := tbl.Lookup(netip.MustParseAddr(tc.dst))
		if !ok || got.Dst.String() != tc.want {
			t.Errorf("Lookup(%s) = %v, %v; want %s", tc.dst, got.Dst, ok, tc.want)
		}
	}
}

// TestLookupIndexZeroAllocs keeps the packet-path index allocation-free for
// both address families and for mixed prefix lengths.
func TestLookupIndexZeroAllocs(t *testing.T) {
	tbl := New()
	for _, dst := range []string{
		"0.0.0.0/0", "10.0.0.0/8", "10.1.0.0/16", "10.1.2.0/24", "192.0.2.7/32",
		"::/0", "2001:db8::/32", "2001:db8:1::/64", "2001:db8:1::1/128",
	} {
		if err := tbl.Add(r(dst, "", "", 1, 0)); err != nil {
			t.Fatal(err)
		}
	}
	v4 := netip.MustParseAddr("10.1.2.3")
	v6 := netip.MustParseAddr("2001:db8:1::2")
	if got := testing.AllocsPerRun(1000, func() {
		if _, ok := tbl.Lookup(v4); !ok {
			t.Fatal("IPv4 lookup failed")
		}
		if _, ok := tbl.Lookup(v6); !ok {
			t.Fatal("IPv6 lookup failed")
		}
	}); got != 0 {
		t.Fatalf("Lookup allocated %v times per run", got)
	}
}

// TestLookupMappedIPv6IsNotIPv4 preserves the pre-index semantics: an
// IPv4-mapped IPv6 address has a 128-bit BitLen and must not match an IPv4
// prefix, even though a human might expect it to.
func TestLookupMappedIPv6IsNotIPv4(t *testing.T) {
	tbl := New()
	for _, dst := range []string{
		"10.0.0.0/8",
		"10.1.0.0/16",
		"10.1.2.0/24",
		"10.1.3.0/24",
		"192.0.2.0/24",
	} {
		if err := tbl.Add(r(dst, "", "", 1, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if got, ok := tbl.Lookup(netip.MustParseAddr("::ffff:10.1.2.3")); ok {
		t.Fatalf("mapped IPv6 matched IPv4 route %+v", got)
	}
	if got, ok := tbl.Lookup(netip.MustParseAddr("10.1.2.3")); !ok || got.Dst.String() != "10.1.2.0/24" {
		t.Fatalf("plain IPv4 lookup = %+v, %v; want 10.1.2.0/24", got, ok)
	}
}

// TestLookupIPv6HostRoutes locks the maximum-prefix edge case: /128 routes are
// unique keys in the index, the last inserted host route is reachable, and a
// neighbouring address does not borrow a route. It also keeps the lookup
// allocation-free at the maximum prefix length.
func TestLookupIPv6HostRoutes(t *testing.T) {
	tbl := New()
	const rules = 1024
	var dst netip.Addr
	for i := 0; i < rules; i++ {
		addr := netip.AddrFrom16([16]byte{
			0x20, 0x01, 0x0d, 0xb8,
			0, 0, 0, 0,
			0, 0, 0x01, byte(i >> 8), byte(i), 0x01,
		})
		if err := tbl.Add(Route{Dst: netip.PrefixFrom(addr, 128), IfIndex: 1, Metric: 10}); err != nil {
			t.Fatalf("Add(%v): %v", addr, err)
		}
		dst = addr
	}
	got, ok := tbl.Lookup(dst)
	if !ok {
		t.Fatalf("Lookup(%v) failed", dst)
	}
	if got.Dst != netip.PrefixFrom(dst, 128) || got.IfIndex != 1 {
		t.Fatalf("Lookup(%v) = %+v", dst, got)
	}
	neighbour := netip.AddrFrom16(dst.As16())
	neighbour = neighbour.Next()
	if _, ok := tbl.Lookup(neighbour); ok {
		t.Fatalf("Lookup(%v) matched a neighbouring /128", neighbour)
	}
	allocs := testing.AllocsPerRun(1000, func() {
		if _, ok := tbl.Lookup(dst); !ok {
			t.Fatal("lookup failed")
		}
	})
	if allocs != 0 {
		t.Fatalf("Lookup allocated %.2f objects per call, want 0", allocs)
	}
}

// TestLookupIPv6HostRouteEdges covers the /128 cases that are easy to get
// wrong once host routes meet broader prefixes: longest-prefix precedence,
// address boundaries, duplicate host routes, control-plane transitions,
// gateway resolution and the small-table linear path.
func TestLookupIPv6HostRouteEdges(t *testing.T) {
	mustAdd := func(t *testing.T, tbl Table, routes ...Route) {
		t.Helper()
		for _, rt := range routes {
			if err := tbl.Add(rt); err != nil {
				t.Fatalf("Add(%+v): %v", rt, err)
			}
		}
	}
	lookup := func(t *testing.T, tbl Table, addr string, wantIf int, wantBits int) {
		t.Helper()
		got, ok := tbl.Lookup(netip.MustParseAddr(addr))
		if !ok {
			t.Fatalf("Lookup(%s) failed", addr)
		}
		if got.IfIndex != wantIf || got.Dst.Bits() != wantBits {
			t.Fatalf("Lookup(%s) = if%d /%d, want if%d /%d",
				addr, got.IfIndex, got.Dst.Bits(), wantIf, wantBits)
		}
	}

	t.Run("longest-prefix", func(t *testing.T) {
		tbl := New()
		mustAdd(t, tbl,
			r("::/0", "", "", 1, 0),
			r("2001:db8::/32", "", "", 2, 0),
			r("2001:db8:1::/64", "", "", 3, 0),
			r("2001:db8:1::5/128", "", "", 4, 0),
		)
		lookup(t, tbl, "::", 1, 0)
		lookup(t, tbl, "2001:db8:2::1", 2, 32)
		lookup(t, tbl, "2001:db8:1::6", 3, 64)
		lookup(t, tbl, "2001:db8:1::5", 4, 128)
	})

	t.Run("address-boundaries", func(t *testing.T) {
		tbl := New()
		mustAdd(t, tbl,
			r("::/0", "", "", 1, 0),
			r("::/128", "", "", 2, 0),
			r("ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff/128", "", "", 3, 0),
			r("fe80::/10", "", "", 4, 0),
			r("fe80::1/128", "", "", 5, 0),
		)
		lookup(t, tbl, "::", 2, 128)
		lookup(t, tbl, "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", 3, 128)
		lookup(t, tbl, "fe80::1", 5, 128)
		lookup(t, tbl, "fe80::2", 4, 10)
		lookup(t, tbl, "2001:db8::1", 1, 0)
		// A /128 must not act as a /127: the neighbour stays on the /10.
		lookup(t, tbl, "fe80::0", 4, 10)
	})

	t.Run("adjacent-127-and-128", func(t *testing.T) {
		tbl := New()
		mustAdd(t, tbl,
			r("2001:db8:2::/64", "", "", 1, 0),
			r("2001:db8:2::2/127", "", "", 2, 0),
			r("2001:db8:2::3/128", "", "", 3, 0),
		)
		lookup(t, tbl, "2001:db8:2::1", 1, 64)
		lookup(t, tbl, "2001:db8:2::2", 2, 127)
		lookup(t, tbl, "2001:db8:2::3", 3, 128)
	})

	t.Run("duplicate-host-routes", func(t *testing.T) {
		tbl := New()
		host := "2001:db8:3::7/128"
		mustAdd(t, tbl,
			r(host, "", "", 2, 10),
			r(host, "", "", 1, 10),
		)
		// Equal metric: the lower interface index wins.
		lookup(t, tbl, "2001:db8:3::7", 1, 128)
		mustAdd(t, tbl, r(host, "", "", 3, 5))
		lookup(t, tbl, "2001:db8:3::7", 3, 128)
		if err := tbl.Replace(r(host, "", "", 3, 50)); err != nil {
			t.Fatalf("Replace(%s): %v", host, err)
		}
		// The replaced metric loses to the untouched equal-prefix route.
		lookup(t, tbl, "2001:db8:3::7", 1, 128)
	})

	t.Run("transitions", func(t *testing.T) {
		tbl := New()
		mustAdd(t, tbl,
			r("2001:db8:4::/64", "", "", 1, 0),
			r("2001:db8:4::9/128", "", "", 2, 0),
		)
		lookup(t, tbl, "2001:db8:4::9", 2, 128)
		if !tbl.Remove(netip.MustParsePrefix("2001:db8:4::9/128"), 2) {
			t.Fatal("Remove(/128) failed")
		}
		lookup(t, tbl, "2001:db8:4::9", 1, 64)
		mustAdd(t, tbl, r("2001:db8:4::9/128", "2001:db8:4::1", "", 1, 0))
		got, ok := tbl.Lookup(netip.MustParseAddr("2001:db8:4::9"))
		if !ok || got.IfIndex != 1 || !got.Gateway.IsValid() {
			t.Fatalf("re-added /128 = %+v, %v; want if1 via gateway", got, ok)
		}
	})

	t.Run("gateway-resolution", func(t *testing.T) {
		tbl := New()
		mustAdd(t, tbl,
			r("2001:db8:5::/64", "", "", 1, 10),
			r("2001:db8:6::5/128", "2001:db8:5::1", "", 1, 10),
		)
		got, ok := tbl.Lookup(netip.MustParseAddr("2001:db8:6::5"))
		if !ok || got.Gateway.String() != "2001:db8:5::1" {
			t.Fatalf("host route via direct /64 = %+v, %v", got, ok)
		}
		// The lower-metric host route wins but its gateway is not direct on
		// its own interface, so the lookup must miss rather than leak across
		// interfaces.
		mustAdd(t, tbl, r("2001:db8:6::5/128", "2001:db8:5::1", "", 2, 0))
		if _, ok := tbl.Lookup(netip.MustParseAddr("2001:db8:6::5")); ok {
			t.Fatal("host route matched with a gateway that is not direct on its interface")
		}
		// Making the gateway's prefix direct on if2 restores the host route.
		mustAdd(t, tbl, r("2001:db8:5::/64", "", "", 2, 0))
		got, ok = tbl.Lookup(netip.MustParseAddr("2001:db8:6::5"))
		if !ok || got.IfIndex != 2 {
			t.Fatalf("host route after direct if2 = %+v, %v; want if2", got, ok)
		}
	})

	t.Run("small-table-linear-path", func(t *testing.T) {
		tbl := New()
		mustAdd(t, tbl,
			r("2001:db8:7::/64", "", "", 1, 0),
			r("2001:db8:7::1/128", "", "", 2, 0),
		)
		lookup(t, tbl, "2001:db8:7::1", 2, 128)
		lookup(t, tbl, "2001:db8:7::2", 1, 64)
		if _, ok := tbl.Lookup(netip.MustParseAddr("2001:db9::1")); ok {
			t.Fatal("small-table /128 lookup matched an unrelated address")
		}
	})

	t.Run("mixed-zero-allocs", func(t *testing.T) {
		tbl := New()
		for i := 0; i < 1024; i++ {
			addr := netip.AddrFrom16([16]byte{
				0x20, 0x01, 0x0d, 0xb8,
				byte(i >> 8), byte(i), 0, 0,
				0, 0, 0, 0, 0, 0, 0, 0,
			})
			mustAdd(t, tbl, Route{Dst: netip.PrefixFrom(addr, 64), IfIndex: 1, Metric: 10})
		}
		host := netip.MustParseAddr("2001:db8:1::5")
		mustAdd(t, tbl, Route{Dst: netip.PrefixFrom(host, 128), IfIndex: 2, Metric: 0})
		neighbour := netip.MustParseAddr("2001:db8:1::6")
		allocs := testing.AllocsPerRun(1000, func() {
			if _, ok := tbl.Lookup(host); !ok {
				t.Fatal("host lookup failed")
			}
			if _, ok := tbl.Lookup(neighbour); !ok {
				t.Fatal("neighbour lookup failed")
			}
		})
		if allocs != 0 {
			t.Fatalf("mixed /64+/128 Lookup allocated %.2f objects per call, want 0", allocs)
		}
	})
}

// BenchmarkLookupIPv6 isolates the 128-bit longest-prefix lookup so the index
// cost can be compared with BenchmarkLookup and across rule counts. Every rule
// is a /64; the target is the last rule, matching the forwarding benchmark.
func BenchmarkLookupIPv6(b *testing.B) {
	for _, rules := range []int{1, 16, 128, 1024} {
		rules := rules
		b.Run(fmt.Sprintf("rules=%d", rules), func(b *testing.B) {
			tbl := New()
			var dst netip.Addr
			for i := 0; i < rules; i++ {
				addr := netip.AddrFrom16([16]byte{
					0x20, 0x01, 0x0d, 0xb8,
					byte(i >> 8), byte(i), 0, 0,
					0, 0, 0, 0, 0, 0, 0, 0,
				})
				if err := tbl.Add(Route{Dst: netip.PrefixFrom(addr, 64), IfIndex: 1, Metric: 10}); err != nil {
					b.Fatal(err)
				}
				dst = netip.AddrFrom16([16]byte{
					0x20, 0x01, 0x0d, 0xb8,
					byte(i >> 8), byte(i), 0, 0,
					0, 0, 0, 0, 0, 0, 0, 1,
				})
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, ok := tbl.Lookup(dst); !ok {
					b.Fatal("lookup failed")
				}
			}
		})
	}
}
