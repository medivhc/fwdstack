// Package portmap implements -L/-R TCP port mappings and their lifecycle.
package portmap

import (
	"context"
	"net"
	"net/netip"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

// Direction selects local (-L) or remote (-R) forwarding.
type Direction uint8

const (
	LocalForward  Direction = iota // -L
	RemoteForward                  // -R
)

// Spec is one declarative port mapping.
type Spec struct {
	ID          string
	Direction   Direction
	Proto       string // "tcp"
	Bind        netip.AddrPort
	Target      string
	IdleTimeout time.Duration
	MaxConns    int
	Enabled     bool
}

// Status reports the runtime state of a Spec.
type Status struct {
	Spec      Spec
	Listening bool
	Active    int
	LastError string
}

// Manager reconciles the desired set of port mappings.
type Manager interface {
	Apply(ctx context.Context, specs []Spec) error
	Status() []Status
	Close(ctx context.Context) error
}

// Dialer opens outbound connections to mapping targets.
type Dialer interface {
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}

// Publisher publishes mappings to the nexus network.
type Publisher interface {
	Publish(ctx context.Context, spec Spec) error
	Unpublish(ctx context.Context, spec Spec) error
}

// RemoteTransport is implemented by the nexus adapter for -R mappings.
type RemoteTransport interface {
	Listen(ctx context.Context, spec Spec) (net.Listener, error)
	Dial(ctx context.Context, spec Spec) (net.Conn, error)
}

// manager is the default port mapping manager.
type manager struct {
	cfg config.Config
	st  tcpterm.Stack
	d   Dialer
	pub Publisher
}

// NewManager returns a port mapping manager.
func NewManager(cfg config.Config, st tcpterm.Stack, d Dialer, pub Publisher) Manager {
	return &manager{cfg: cfg, st: st, d: d, pub: pub}
}

// Apply reconciles active listeners with specs.
func (m *manager) Apply(ctx context.Context, specs []Spec) error {
	return errs.ErrNotImplemented
}

// Status returns the current mapping status.
func (m *manager) Status() []Status { panic(errs.ErrNotImplemented) }

// Close stops all listeners and drains active connections.
func (m *manager) Close(ctx context.Context) error {
	return errs.ErrNotImplemented
}
