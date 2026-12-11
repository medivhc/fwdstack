// Package udp implements the minimal local UDP endpoint multiplexer.
package udp

import (
	"net/netip"

	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
)

// Endpoint is a local UDP socket-like endpoint.
type Endpoint interface {
	ReadFrom(p []byte) (n int, addr netip.AddrPort, err error)
	WriteTo(p []byte, addr netip.AddrPort) (int, error)
	LocalAddr() netip.AddrPort
	Close() error
}

// Tx delivers locally generated UDP packets to the egress path.
type Tx interface {
	Send(payload []byte, src, dst netip.AddrPort) error
}

// Mux demultiplexes locally destined UDP packets.
type Mux interface {
	Bind(addr netip.AddrPort) (Endpoint, error)
	// Deliver returns false when no endpoint is bound.
	Deliver(b *pkt.Buffer, info ip.Info) (handled bool, err error)
	Close() error
}

// Config configures the local UDP mux.
type Config struct {
	MaxEndpoints int
}

// mux is the default UDP multiplexer.
type mux struct {
	cfg Config
	tx  Tx
}

// NewMux returns a local UDP multiplexer.
func NewMux(cfg Config, tx Tx) Mux {
	return &mux{cfg: cfg, tx: tx}
}

// Bind registers a local endpoint.
func (m *mux) Bind(addr netip.AddrPort) (Endpoint, error) {
	return nil, errs.ErrNotImplemented
}

// Deliver hands a locally destined packet to its endpoint.
func (m *mux) Deliver(b *pkt.Buffer, info ip.Info) (bool, error) {
	return false, errs.ErrNotImplemented
}

// Close shuts the mux down.
func (m *mux) Close() error { return errs.ErrNotImplemented }
