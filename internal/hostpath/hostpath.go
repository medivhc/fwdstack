// Package hostpath tracks local addresses and TCP terminations so the
// forwarder can route locally terminated traffic to the tcpterm plane.
package hostpath

import (
	"net/netip"
	"sync"
)

const protoTCP = 6

// Tuple identifies a TCP flow.
type Tuple struct {
	Src, Dst netip.AddrPort
	Proto    uint8
}

// Table tracks local addresses, listeners and established TCP flows.
type Table interface {
	AddAddr(p netip.Prefix)
	RemoveAddr(p netip.Prefix)
	AddListener(a netip.AddrPort)
	RemoveListener(a netip.AddrPort)
	AddConn(t Tuple)
	RemoveConn(t Tuple)
	MatchTCP(t Tuple) bool
}

type connKey struct {
	a, b  netip.AddrPort
	proto uint8
}

// table is the default host-path index. Established connections are stored in
// a canonical bidirectional form so either direction matches. Reads take a
// shared lock; the forwarding fast path does not allocate.
type table struct {
	mu        sync.RWMutex
	addrs     map[netip.Prefix]struct{}
	listeners map[netip.AddrPort]struct{}
	conns     map[connKey]struct{}
}

// New returns an empty host-path table.
func New() Table {
	return &table{
		addrs:     make(map[netip.Prefix]struct{}),
		listeners: make(map[netip.AddrPort]struct{}),
		conns:     make(map[connKey]struct{}),
	}
}

func normalizeAddrPort(ap netip.AddrPort) (netip.AddrPort, bool) {
	if !ap.IsValid() || ap.Port() == 0 {
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()), true
}

func normalizePrefix(p netip.Prefix) (netip.Prefix, bool) {
	if !p.IsValid() {
		return netip.Prefix{}, false
	}
	if p.Addr().Is4In6() && p.Bits() >= 96 {
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
	}
	return p.Masked(), true
}

func makeConnKey(src, dst netip.AddrPort, proto uint8) connKey {
	if compareAddrPort(src, dst) > 0 {
		src, dst = dst, src
	}
	return connKey{a: src, b: dst, proto: proto}
}

func canonicalConn(tp Tuple) (connKey, bool) {
	if tp.Proto != protoTCP {
		return connKey{}, false
	}
	src, ok := normalizeAddrPort(tp.Src)
	if !ok {
		return connKey{}, false
	}
	dst, ok := normalizeAddrPort(tp.Dst)
	if !ok {
		return connKey{}, false
	}
	return makeConnKey(src, dst, tp.Proto), true
}

func compareAddrPort(a, b netip.AddrPort) int {
	if c := a.Addr().Compare(b.Addr()); c != 0 {
		return c
	}
	switch {
	case a.Port() < b.Port():
		return -1
	case a.Port() > b.Port():
		return 1
	default:
		return 0
	}
}

// AddAddr registers a local address prefix. Invalid prefixes are ignored.
func (t *table) AddAddr(p netip.Prefix) {
	p, ok := normalizePrefix(p)
	if !ok {
		return
	}
	t.mu.Lock()
	if t.addrs == nil {
		t.addrs = make(map[netip.Prefix]struct{})
	}
	t.addrs[p] = struct{}{}
	t.mu.Unlock()
}

// RemoveAddr removes a local address prefix. Invalid prefixes are ignored.
func (t *table) RemoveAddr(p netip.Prefix) {
	p, ok := normalizePrefix(p)
	if !ok {
		return
	}
	t.mu.Lock()
	delete(t.addrs, p)
	t.mu.Unlock()
}

// AddListener registers a local TCP listener. Invalid addresses are ignored.
func (t *table) AddListener(a netip.AddrPort) {
	a, ok := normalizeAddrPort(a)
	if !ok {
		return
	}
	t.mu.Lock()
	if t.listeners == nil {
		t.listeners = make(map[netip.AddrPort]struct{})
	}
	t.listeners[a] = struct{}{}
	t.mu.Unlock()
}

// RemoveListener removes a local TCP listener. Invalid addresses are ignored.
func (t *table) RemoveListener(a netip.AddrPort) {
	a, ok := normalizeAddrPort(a)
	if !ok {
		return
	}
	t.mu.Lock()
	delete(t.listeners, a)
	t.mu.Unlock()
}

// AddConn registers an established terminated TCP flow.
func (t *table) AddConn(tp Tuple) {
	key, ok := canonicalConn(tp)
	if !ok {
		return
	}
	t.mu.Lock()
	if t.conns == nil {
		t.conns = make(map[connKey]struct{})
	}
	t.conns[key] = struct{}{}
	t.mu.Unlock()
}

// RemoveConn removes an established terminated TCP flow.
func (t *table) RemoveConn(tp Tuple) {
	key, ok := canonicalConn(tp)
	if !ok {
		return
	}
	t.mu.Lock()
	delete(t.conns, key)
	t.mu.Unlock()
}

// MatchTCP reports whether tp belongs to the local TCP termination plane.
// A TCP tuple matches when its destination is a registered local prefix, an
// exact local listener, or either direction of an established connection.
func (t *table) MatchTCP(tp Tuple) bool {
	if tp.Proto != protoTCP {
		return false
	}
	src, ok := normalizeAddrPort(tp.Src)
	if !ok {
		return false
	}
	dst, ok := normalizeAddrPort(tp.Dst)
	if !ok {
		return false
	}
	key := makeConnKey(src, dst, tp.Proto)

	t.mu.RLock()
	defer t.mu.RUnlock()
	if _, found := t.conns[key]; found {
		return true
	}
	if _, found := t.listeners[dst]; found {
		return true
	}
	for prefix := range t.addrs {
		if prefix.Contains(dst.Addr()) {
			return true
		}
	}
	return false
}
