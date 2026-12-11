// Package route implements longest-prefix-match routing.
package route

import (
	"net/netip"

	"github.com/medivhc/fwdstack/internal/errs"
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

// Table is a read-mostly routing table.
type Table interface {
	Lookup(dst netip.Addr) (Route, bool)
	Add(r Route) error
	Remove(dst netip.Prefix, ifIndex int) bool
	Replace(r Route) error
	Routes() []Route
}

// table is the default in-memory routing table.
type table struct{}

// New returns an empty routing table.
func New() Table { return &table{} }

// Lookup returns the best route for dst.
func (t *table) Lookup(dst netip.Addr) (Route, bool) { panic(errs.ErrNotImplemented) }

// Add inserts a route.
func (t *table) Add(r Route) error { return errs.ErrNotImplemented }

// Remove deletes a route.
func (t *table) Remove(dst netip.Prefix, ifIndex int) bool { panic(errs.ErrNotImplemented) }

// Replace replaces an existing route.
func (t *table) Replace(r Route) error { return errs.ErrNotImplemented }

// Routes returns a snapshot of the table.
func (t *table) Routes() []Route { panic(errs.ErrNotImplemented) }
