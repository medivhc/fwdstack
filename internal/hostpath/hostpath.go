// Package hostpath tracks local addresses and TCP terminations so the
// forwarder can route locally terminated traffic to the tcpterm plane.
package hostpath

import (
	"net/netip"

	"github.com/medivhc/fwdstack/internal/errs"
)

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

// table is the default host-path index.
type table struct{}

// New returns an empty host-path table.
func New() Table { return &table{} }

// AddAddr registers a local address prefix.
func (t *table) AddAddr(p netip.Prefix) { panic(errs.ErrNotImplemented) }

// RemoveAddr removes a local address prefix.
func (t *table) RemoveAddr(p netip.Prefix) { panic(errs.ErrNotImplemented) }

// AddListener registers a local TCP listener.
func (t *table) AddListener(a netip.AddrPort) { panic(errs.ErrNotImplemented) }

// RemoveListener removes a local TCP listener.
func (t *table) RemoveListener(a netip.AddrPort) { panic(errs.ErrNotImplemented) }

// AddConn registers an established terminated TCP flow.
func (t *table) AddConn(tp Tuple) { panic(errs.ErrNotImplemented) }

// RemoveConn removes an established terminated TCP flow.
func (t *table) RemoveConn(tp Tuple) { panic(errs.ErrNotImplemented) }

// MatchTCP reports whether tp belongs to the local TCP termination plane.
func (t *table) MatchTCP(tp Tuple) bool { panic(errs.ErrNotImplemented) }
