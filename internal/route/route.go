// Package route implements longest-prefix-match routing.
package route

import (
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/medivhc/fwdstack/internal/trace"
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
	mu    sync.Mutex
	snap  atomic.Pointer[snapshot]
	trace *trace.Tracer
}

// snapshot is an immutable view of the routing table. Besides the sorted route
// slice used by Routes, it carries a longest-prefix index so Lookup does not
// scan every entry on the packet path.
type snapshot struct {
	routes []Route
	index  lookupIndex
	direct map[int]lookupIndex // directly connected routes per interface
}

// lookupIndex maps a masked prefix to the best route for that exact prefix.
// lengths holds the distinct prefix lengths in descending order; a lookup walks
// only those lengths instead of every route.
type lookupIndex struct {
	lengths []int
	entries map[netip.Prefix]Route
}

// smallIndexThreshold keeps tiny tables on the original linear scan: the index
// setup and map probes cost more than a couple of Contains checks.
const smallIndexThreshold = 4

// New returns an empty routing table.
func New() Table {
	return NewWithTrace(nil)
}

// NewWithTrace returns an empty routing table that emits control-plane events.
func NewWithTrace(t *trace.Tracer) Table {
	tbl := &table{trace: t}
	tbl.snap.Store(newSnapshot(nil))
	return tbl
}

// Lookup returns the best route for dst.
func (t *table) Lookup(dst netip.Addr) (Route, bool) {
	if !dst.IsValid() {
		t.lookupMiss(dst, "invalid_dst")
		return Route{}, false
	}
	snap := t.load()
	var best Route
	var found bool
	if len(snap.routes) <= smallIndexThreshold {
		// Keep the single-default-route case on the original linear path.
		for _, r := range snap.routes {
			if !r.Dst.Contains(dst) {
				continue
			}
			if !found || better(r, best) {
				best = r
				found = true
			}
		}
	} else {
		best, found = snap.index.lookup(dst)
	}
	if !found {
		t.lookupMiss(dst, "no_route")
		return Route{}, false
	}
	// A gateway is usable only when a directly connected route on the same
	// interface covers it. We deliberately do not recurse through other
	// gateways (MVP boundary from the design).
	if best.Gateway.IsValid() {
		direct, ok := snap.direct[best.IfIndex]
		if !ok {
			t.lookupMiss(dst, "gateway_unreachable")
			return Route{}, false
		}
		if _, ok := direct.lookup(best.Gateway); !ok {
			t.lookupMiss(dst, "gateway_unreachable")
			return Route{}, false
		}
	}
	return best, true
}

func (t *table) lookupMiss(dst netip.Addr, reason string) {
	if t.trace == nil {
		return
	}
	t.trace.EmitRoot(trace.LevelDebug, "route.lookup_miss",
		trace.Str("dst", dst.String()),
		trace.Str("reason", reason),
	)
}

// Add inserts a route. A duplicate prefix/interface pair is rejected.
func (t *table) Add(r Route) error {
	span := t.startSpan("route.add")
	defer t.endSpan(span)

	orig := r
	r, err := normalize(r)
	if err != nil {
		t.emit(span, trace.LevelWarn, "route.invalid",
			append(routeFields(orig), trace.Str("op", "add"), trace.Str("err", err.Error()))...)
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	cur := t.load()
	for _, existing := range cur.routes {
		if sameKey(existing.Dst, existing.IfIndex, r.Dst, r.IfIndex) {
			err := fmt.Errorf("%w: %s dev %d", ErrRouteExists, r.Dst, r.IfIndex)
			t.emit(span, trace.LevelWarn, "route.add.conflict",
				append(routeFields(r), trace.Str("err", err.Error()))...)
			return err
		}
	}
	next := cloneRoutes(cur.routes)
	next = append(next, r)
	sortRoutes(next)
	t.store(next)
	t.emit(span, trace.LevelInfo, "route.add", routeFields(r)...)
	return nil
}

// Remove deletes a route by prefix and interface index.
func (t *table) Remove(dst netip.Prefix, ifIndex int) bool {
	span := t.startSpan("route.remove")
	defer t.endSpan(span)

	if !dst.IsValid() {
		t.emit(span, trace.LevelWarn, "route.invalid",
			trace.Str("dst", dst.String()),
			trace.Int("ifindex", int64(ifIndex)),
			trace.Str("op", "remove"),
			trace.Str("reason", "invalid_dst"),
		)
		return false
	}
	dst = dst.Masked()
	t.mu.Lock()
	defer t.mu.Unlock()

	cur := t.load()
	next := make([]Route, 0, len(cur.routes))
	removed := false
	for _, r := range cur.routes {
		if sameKey(r.Dst, r.IfIndex, dst, ifIndex) {
			removed = true
			continue
		}
		next = append(next, r)
	}
	if !removed {
		t.emit(span, trace.LevelDebug, "route.remove.miss",
			trace.Str("dst", dst.String()),
			trace.Int("ifindex", int64(ifIndex)),
		)
		return false
	}
	sortRoutes(next)
	t.store(next)
	t.emit(span, trace.LevelInfo, "route.remove",
		trace.Str("dst", dst.String()),
		trace.Int("ifindex", int64(ifIndex)),
	)
	return true
}

// Replace replaces an existing route with the same prefix/interface key.
func (t *table) Replace(r Route) error {
	span := t.startSpan("route.replace")
	defer t.endSpan(span)

	orig := r
	r, err := normalize(r)
	if err != nil {
		t.emit(span, trace.LevelWarn, "route.invalid",
			append(routeFields(orig), trace.Str("op", "replace"), trace.Str("err", err.Error()))...)
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	cur := t.load()
	next := make([]Route, 0, len(cur.routes))
	found := false
	for _, existing := range cur.routes {
		if sameKey(existing.Dst, existing.IfIndex, r.Dst, r.IfIndex) {
			next = append(next, r)
			found = true
			continue
		}
		next = append(next, existing)
	}
	if !found {
		err := fmt.Errorf("%w: %s dev %d", ErrRouteNotFound, r.Dst, r.IfIndex)
		t.emit(span, trace.LevelWarn, "route.replace.miss",
			append(routeFields(r), trace.Str("err", err.Error()))...)
		return err
	}
	sortRoutes(next)
	t.store(next)
	t.emit(span, trace.LevelInfo, "route.replace", routeFields(r)...)
	return nil
}

// Routes returns a copy of the routing table snapshot.
func (t *table) Routes() []Route {
	cur := t.load()
	out := make([]Route, len(cur.routes))
	copy(out, cur.routes)
	return out
}

func (t *table) load() *snapshot {
	p := t.snap.Load()
	if p == nil {
		return newSnapshot(nil)
	}
	return p
}

func (t *table) store(routes []Route) {
	t.snap.Store(newSnapshot(routes))
}

func (t *table) startSpan(name string) trace.Span {
	if t.trace == nil {
		return trace.Span{}
	}
	return t.trace.Child(t.trace.Root(), name)
}

func (t *table) endSpan(span trace.Span) {
	if t.trace == nil {
		return
	}
	t.trace.End(span)
}

func (t *table) emit(span trace.Span, level trace.Level, event string, kv ...trace.Field) {
	if t.trace == nil {
		return
	}
	t.trace.Emit(span, level, event, kv...)
}

func routeFields(r Route) []trace.Field {
	out := make([]trace.Field, 0, 6)
	out = append(out,
		trace.Str("dst", r.Dst.String()),
		trace.Int("ifindex", int64(r.IfIndex)),
		trace.Int("metric", int64(r.Metric)),
	)
	if r.Gateway.IsValid() {
		out = append(out, trace.Str("gateway", r.Gateway.String()))
	}
	if r.Src.IsValid() {
		out = append(out, trace.Str("src", r.Src.String()))
	}
	if r.MTU > 0 {
		out = append(out, trace.Int("mtu", int64(r.MTU)))
	}
	return out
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

func newSnapshot(routes []Route) *snapshot {
	direct := make(map[int][]Route)
	for _, r := range routes {
		if !r.Gateway.IsValid() {
			direct[r.IfIndex] = append(direct[r.IfIndex], r)
		}
	}
	snap := &snapshot{
		routes: routes,
		index:  buildLookupIndex(routes),
		direct: make(map[int]lookupIndex, len(direct)),
	}
	for ifIndex, rs := range direct {
		snap.direct[ifIndex] = buildLookupIndex(rs)
	}
	return snap
}

// buildLookupIndex keeps the best route per exact prefix and records the
// distinct prefix lengths. Updates are control-plane work, so paying O(n log
// n) here keeps packet-path lookups at one map probe per present length.
func buildLookupIndex(routes []Route) lookupIndex {
	idx := lookupIndex{entries: make(map[netip.Prefix]Route, len(routes))}
	seen := make(map[int]struct{}, 4)
	for _, r := range routes {
		if prev, ok := idx.entries[r.Dst]; !ok || better(r, prev) {
			idx.entries[r.Dst] = r
		}
		if _, ok := seen[r.Dst.Bits()]; !ok {
			seen[r.Dst.Bits()] = struct{}{}
			idx.lengths = append(idx.lengths, r.Dst.Bits())
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(idx.lengths)))
	return idx
}

func (idx *lookupIndex) lookup(dst netip.Addr) (Route, bool) {
	maxBits := 32
	if dst.Is6() {
		maxBits = 128
	}
	for _, bits := range idx.lengths {
		if bits > maxBits {
			continue
		}
		if r, ok := idx.entries[netip.PrefixFrom(dst, bits).Masked()]; ok {
			return r, true
		}
	}
	return Route{}, false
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
