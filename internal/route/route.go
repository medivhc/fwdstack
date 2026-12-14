// Package route implements longest-prefix-match routing.
package route

import (
	"encoding/binary"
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
// Prefixes are grouped by length and keyed by their raw 32-bit or 128-bit
// network order value. Using integer keys keeps the packet path free of
// netip.Prefix construction and hashing a 24-byte struct key.
//
// byLen is sorted by descending prefix length, so a lookup walks only the
// lengths that are present instead of every route.
type lookupIndex struct {
	byLen  []lengthIndex
	routes []Route // deduplicated best route per prefix
}

type lengthIndex struct {
	bits   int
	mask4  uint32
	maskHi uint64
	maskLo uint64
	v4     map[uint32]*Route
	v6     map[[2]uint64]*Route
}

// blockedRoute is the sentinel a prefix maps to when its best route has a
// gateway that is not directly connected on its interface. Folding the check
// into the index keeps the packet path at one map probe and one pointer
// compare: the winning pointer is either a real route or this sentinel.
var blockedRoute = Route{}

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
	if len(snap.routes) <= smallIndexThreshold {
		// Keep the single-default-route case on the original linear path.
		var best Route
		var found bool
		for i := range snap.routes {
			r := &snap.routes[i]
			if !r.Dst.Contains(dst) {
				continue
			}
			if !found || better(*r, best) {
				best = *r
				found = true
			}
		}
		if !found {
			t.lookupMiss(dst, "no_route")
			return Route{}, false
		}
		if !gatewayReachable(snap, &best) {
			t.lookupMiss(dst, "gateway_unreachable")
			return Route{}, false
		}
		return best, true
	}

	best, found := snap.index.lookup(dst)
	if !found {
		t.lookupMiss(dst, "no_route")
		return Route{}, false
	}
	// A gateway is usable only when a directly connected route on the same
	// interface covers it. We deliberately do not recurse through other
	// gateways (MVP boundary from the design). The snapshot encodes this in the
	// index entry, so the packet path does not walk a second index.
	if best == &blockedRoute {
		t.lookupMiss(dst, "gateway_unreachable")
		return Route{}, false
	}
	return *best, true
}

func gatewayReachable(snap *snapshot, best *Route) bool {
	if !best.Gateway.IsValid() {
		return true
	}
	direct, ok := snap.direct[best.IfIndex]
	if !ok {
		return false
	}
	_, ok = direct.lookup(best.Gateway)
	return ok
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
		direct: make(map[int]lookupIndex, len(direct)),
	}
	for ifIndex, rs := range direct {
		snap.direct[ifIndex] = buildLookupIndex(rs, nil)
	}
	// Resolve gateway reachability once per snapshot and fold the result into
	// the index slot. Every control-plane transition rebuilds the snapshot, so
	// the packet path never re-checks the directly connected tables.
	snap.index = buildLookupIndex(routes, func(r Route) bool {
		if !r.Gateway.IsValid() {
			return false
		}
		d, ok := snap.direct[r.IfIndex]
		if !ok {
			return true
		}
		_, ok = d.lookup(r.Gateway)
		return !ok
	})
	return snap
}

// buildLookupIndex keeps the best route per exact prefix, then groups those
// prefixes by length and address family. Updates are control-plane work, so
// paying O(n log n) here keeps packet-path lookups at one map probe per
// present length. blocked, when non-nil, marks prefixes whose best route must
// be reported as unreachable instead of matched.
func buildLookupIndex(routes []Route, blocked func(Route) bool) lookupIndex {
	idx := lookupIndex{routes: make([]Route, 0, len(routes))}
	pos := make(map[netip.Prefix]int32, len(routes))
	for _, r := range routes {
		if i, ok := pos[r.Dst]; ok {
			if better(r, idx.routes[i]) {
				idx.routes[i] = r
			}
			continue
		}
		pos[r.Dst] = int32(len(idx.routes))
		idx.routes = append(idx.routes, r)
	}

	byBits := make(map[int]*lengthIndex, 4)
	for i := range idx.routes {
		p := idx.routes[i].Dst
		bits := p.Bits()
		li := byBits[bits]
		if li == nil {
			li = &lengthIndex{bits: bits}
			li.mask4, li.maskHi, li.maskLo = masksForBits(bits)
			byBits[bits] = li
		}
		ptr := &idx.routes[i]
		if blocked != nil && blocked(idx.routes[i]) {
			ptr = &blockedRoute
		}
		addr := p.Addr()
		if addr.Is4() {
			if li.v4 == nil {
				li.v4 = make(map[uint32]*Route)
			}
			a := addr.As4()
			li.v4[binary.BigEndian.Uint32(a[:])] = ptr
			continue
		}
		if li.v6 == nil {
			li.v6 = make(map[[2]uint64]*Route)
		}
		a := addr.As16()
		li.v6[[2]uint64{
			binary.BigEndian.Uint64(a[:8]),
			binary.BigEndian.Uint64(a[8:]),
		}] = ptr
	}

	idx.byLen = make([]lengthIndex, 0, len(byBits))
	for _, li := range byBits {
		idx.byLen = append(idx.byLen, *li)
	}
	sort.Slice(idx.byLen, func(i, j int) bool {
		return idx.byLen[i].bits > idx.byLen[j].bits
	})
	return idx
}

// lookup returns a pointer into the immutable snapshot so the packet path can
// avoid copying the whole Route out of the index.
func (idx *lookupIndex) lookup(dst netip.Addr) (*Route, bool) {
	if dst.Is4() {
		a := dst.As4()
		key := binary.BigEndian.Uint32(a[:])
		for i := range idx.byLen {
			li := &idx.byLen[i]
			if li.v4 == nil {
				continue
			}
			if r, ok := li.v4[key&li.mask4]; ok {
				return r, true
			}
		}
		return nil, false
	}
	a := dst.As16()
	hi := binary.BigEndian.Uint64(a[:8])
	lo := binary.BigEndian.Uint64(a[8:])
	for i := range idx.byLen {
		li := &idx.byLen[i]
		if li.v6 == nil {
			continue
		}
		h, l := hi&li.maskHi, lo&li.maskLo
		if r, ok := li.v6[[2]uint64{h, l}]; ok {
			return r, true
		}
	}
	return nil, false
}

// masksForBits precomputes the 32-bit and 128-bit masks for a prefix length.
// Building them once per present length keeps the packet path to a load, an
// AND and a map probe instead of recomputing shifts and branches per lookup.
func masksForBits(bits int) (m4 uint32, hi, lo uint64) {
	if bits <= 0 {
		return 0, 0, 0
	}
	if bits >= 32 {
		m4 = ^uint32(0)
	} else {
		m4 = ^uint32(0) << (32 - bits)
	}
	if bits >= 64 {
		hi = ^uint64(0)
	} else {
		hi = ^uint64(0) << (64 - bits)
	}
	switch {
	case bits <= 64:
		lo = 0
	case bits >= 128:
		lo = ^uint64(0)
	default:
		lo = ^uint64(0) << (128 - bits)
	}
	return m4, hi, lo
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
