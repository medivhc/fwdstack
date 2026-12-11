// Package route implements longest-prefix-match routing.
package route

import (
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"sync"
	"sync/atomic"
)

// Route is one routing table entry.
type Route struct {
	Dst     netip.Prefix
	Gateway netip.Addr // invalid means directly connected
	IfIndex int
	Src     netip.Addr // source hint; invalid means chosen by the interface
	MTU     int        // 0 means use the interface MTU
	Metric  int
}

var (
	// ErrInvalidRoute reports a malformed route key or value.
	ErrInvalidRoute = errors.New("route: invalid route")
	// ErrRouteExists reports a duplicate prefix/interface pair.
	ErrRouteExists = errors.New("route: already exists")
	// ErrRouteNotFound reports a Replace target that is not present.
	ErrRouteNotFound = errors.New("route: not found")
)

// Table is a read-mostly routing table.
type Table interface {
	Lookup(dst netip.Addr) (Route, bool)
	Add(r Route) error
	Remove(dst netip.Prefix, ifIndex int) bool
	Replace(r Route) error
	Routes() []Route
}

// table uses an immutable snapshot for lock-free lookups and a mutex for
// control-plane updates.
type table struct {
	mu   sync.Mutex
	snap atomic.Pointer[[]Route]
}

// New returns an empty routing table.
func New() Table {
	t := &table{}
	empty := []Route{}
	t.snap.Store(&empty)
	return t
}

// Lookup returns the best route for dst.
func (t *table) Lookup(dst netip.Addr) (Route, bool) {
	if !dst.IsValid() {
		return Route{}, false
	}
	snap := t.load()
	var best Route
	found := false
	for _, r := range snap {
		if !r.Dst.Contains(dst) {
			continue
		}
		if !found || better(r, best) {
			best = r
			found = true
		}
	}
	if !found {
		return Route{}, false
	}
	// A gateway is usable only when a directly connected route on the same
	// interface covers it. We deliberately do not recurse through other
	// gateways (MVP boundary from the design).
	if best.Gateway.IsValid() && !gatewayReachable(snap, best.Gateway, best.IfIndex) {
		return Route{}, false
	}
	return best, true
}

// Add inserts a route. A duplicate prefix/interface pair is rejected.
func (t *table) Add(r Route) error {
	r, err := normalize(r)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	cur := t.load()
	for _, existing := range cur {
		if sameKey(existing.Dst, existing.IfIndex, r.Dst, r.IfIndex) {
			return fmt.Errorf("%w: %s dev %d", ErrRouteExists, r.Dst, r.IfIndex)
		}
	}
	next := cloneRoutes(cur)
	next = append(next, r)
	sortRoutes(next)
	t.store(next)
	return nil
}

// Remove deletes a route by prefix and interface index.
func (t *table) Remove(dst netip.Prefix, ifIndex int) bool {
	if !dst.IsValid() {
		return false
	}
	dst = dst.Masked()
	t.mu.Lock()
	defer t.mu.Unlock()

	cur := t.load()
	next := make([]Route, 0, len(cur))
	removed := false
	for _, r := range cur {
		if sameKey(r.Dst, r.IfIndex, dst, ifIndex) {
			removed = true
			continue
		}
		next = append(next, r)
	}
	if !removed {
		return false
	}
	sortRoutes(next)
	t.store(next)
	return true
}

// Replace replaces an existing route with the same prefix/interface key.
func (t *table) Replace(r Route) error {
	r, err := normalize(r)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	cur := t.load()
	next := make([]Route, 0, len(cur))
	found := false
	for _, existing := range cur {
		if sameKey(existing.Dst, existing.IfIndex, r.Dst, r.IfIndex) {
			next = append(next, r)
			found = true
			continue
		}
		next = append(next, existing)
	}
	if !found {
		return fmt.Errorf("%w: %s dev %d", ErrRouteNotFound, r.Dst, r.IfIndex)
	}
	sortRoutes(next)
	t.store(next)
	return nil
}

// Routes returns a copy of the routing table snapshot.
func (t *table) Routes() []Route {
	cur := t.load()
	out := make([]Route, len(cur))
	copy(out, cur)
	return out
}

func (t *table) load() []Route {
	p := t.snap.Load()
	if p == nil {
		return nil
	}
	return *p
}

func (t *table) store(routes []Route) {
	t.snap.Store(&routes)
}

func normalize(r Route) (Route, error) {
	if !r.Dst.IsValid() {
		return Route{}, fmt.Errorf("%w: invalid destination", ErrInvalidRoute)
	}
	r.Dst = r.Dst.Masked()
	if r.Metric < 0 {
		return Route{}, fmt.Errorf("%w: negative metric", ErrInvalidRoute)
	}
	if r.MTU < 0 {
		return Route{}, fmt.Errorf("%w: negative MTU", ErrInvalidRoute)
	}
	family := r.Dst.Addr().Is4()
	if r.Gateway.IsValid() && r.Gateway.Is4() != family {
		return Route{}, fmt.Errorf("%w: gateway address family mismatch", ErrInvalidRoute)
	}
	if r.Src.IsValid() && r.Src.Is4() != family {
		return Route{}, fmt.Errorf("%w: source address family mismatch", ErrInvalidRoute)
	}
	return r, nil
}

// better reports whether a wins over b. Longest prefix first, then lowest
// metric, then lowest interface index.
func better(a, b Route) bool {
	ab, bb := a.Dst.Bits(), b.Dst.Bits()
	if ab != bb {
		return ab > bb
	}
	if a.Metric != b.Metric {
		return a.Metric < b.Metric
	}
	return a.IfIndex < b.IfIndex
}

func gatewayReachable(routes []Route, gateway netip.Addr, ifIndex int) bool {
	for _, r := range routes {
		if r.Gateway.IsValid() || r.IfIndex != ifIndex {
			continue
		}
		if r.Dst.Contains(gateway) {
			return true
		}
	}
	return false
}

func sameKey(a netip.Prefix, ai int, b netip.Prefix, bi int) bool {
	return ai == bi && a == b
}

func cloneRoutes(in []Route) []Route {
	out := make([]Route, len(in), len(in)+1)
	copy(out, in)
	return out
}

func sortRoutes(routes []Route) {
	sort.Slice(routes, func(i, j int) bool {
		a, b := routes[i], routes[j]
		if c := a.Dst.Addr().Compare(b.Dst.Addr()); c != 0 {
			return c < 0
		}
		if a.Dst.Bits() != b.Dst.Bits() {
			return a.Dst.Bits() > b.Dst.Bits()
		}
		if a.Metric != b.Metric {
			return a.Metric < b.Metric
		}
		return a.IfIndex < b.IfIndex
	})
}
