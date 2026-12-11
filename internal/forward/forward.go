// Package forward assembles the packet pipeline, interface lifecycle and
// egress scheduling.
package forward

import (
	"context"
	"net/netip"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/hostpath"
	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tcpterm"
	"github.com/medivhc/fwdstack/internal/tunio"
	"github.com/medivhc/fwdstack/internal/udp"
)

// Verdict describes who owns the buffer when Ingest returns.
type Verdict uint8

const (
	VerdictDrop       Verdict = iota // buffer returned to the pool
	VerdictLocal                     // handed to a local handler
	VerdictForward                   // handed to the egress path
	VerdictTerminated                // handed to tcpterm
)

// DropReason classifies packet drops.
type DropReason uint8

const (
	DropMalformed DropReason = iota
	DropChecksum
	DropNoRoute
	DropTTL
	DropFragTimeout
	DropCTInvalid
	DropCTLimit
	DropNATExhausted
	DropQueueFull
	DropAQM
	DropHostpathFull
	DropTCPTermFull
	DropPolicy
)

// Interface is one configured link.
type Interface struct {
	ID      int
	Name    string
	Device  tunio.Device
	MTU     int
	Addrs   []netip.Prefix
	Queue   queue.Discipline // nil means direct write
	Forward bool

	// egressCh is created by forward. All egress producers post here; only
	// the egress owner consumes it and calls Queue.
	egressCh chan *pkt.Buffer
}

// Dependencies are the collaborators injected into the engine.
type Dependencies struct {
	Clock     clock.Clock
	Pool      *pkt.Pool
	Conntrack conntrack.Table
	NAT       *nat.NAT
	Routes    route.Table
	HostPath  hostpath.Table
	ICMP      icmp.Handler
	UDP       udp.Mux
	TCPTerm   tcpterm.Stack
	Queues    queue.Registry
	Stats     *stats.Collector
}

// Engine is the assembled forwarding data plane.
type Engine struct {
	cfg  config.Config
	deps Dependencies
}

// New assembles an engine from configuration and dependencies.
func New(cfg config.Config, deps Dependencies) (*Engine, error) {
	return &Engine{cfg: cfg, deps: deps}, nil
}

// Run starts the per-interface readers, workers and egress owners.
func (e *Engine) Run(ctx context.Context) error { return errs.ErrNotImplemented }

// Ingest is the single data-plane entry point.
func (e *Engine) Ingest(ifIndex int, b *pkt.Buffer, now int64) Verdict {
	panic(errs.ErrNotImplemented)
}

// AddInterface registers a link.
func (e *Engine) AddInterface(iface Interface) error { return errs.ErrNotImplemented }

// RemoveInterface unregisters a link.
func (e *Engine) RemoveInterface(id int) error { return errs.ErrNotImplemented }

// Snapshot returns the current statistics.
func (e *Engine) Snapshot() stats.Snapshot { panic(errs.ErrNotImplemented) }

// Close shuts the engine down.
func (e *Engine) Close(ctx context.Context) error { return errs.ErrNotImplemented }
