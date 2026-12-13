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
