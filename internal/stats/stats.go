// Package stats aggregates runtime counters into snapshots.
package stats

import (
	"time"

	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

// Counters is a set of generic packet counters.
type Counters struct {
	Packets, Bytes, Drops, ECNMarks uint64
}

// IfaceSnapshot is one interface's counters.
type IfaceSnapshot struct {
	Counters Counters
}

// Snapshot is a consistent read-only view of all subsystems.
type Snapshot struct {
	Global  Counters
	Ifaces  map[int]IfaceSnapshot
	CT      conntrack.Stats
	NAT     nat.Stats
	Queues  map[int]queue.Stats
	TCPTerm tcpterm.Stats
	Uptime  time.Duration
}

// Collector gathers counters from the subsystems.
type Collector struct{}

// NewCollector returns an empty collector.
func NewCollector() *Collector { return &Collector{} }

// Snapshot returns the current snapshot.
func (c *Collector) Snapshot() Snapshot { panic(errs.ErrNotImplemented) }
