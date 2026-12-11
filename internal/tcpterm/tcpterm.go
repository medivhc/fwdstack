// Package tcpterm defines the TCP termination plane abstraction so the
// forwarder depends only on this interface. The in-tree state machine in
// internal/tcpterm/native implements it; alternative adapters may coexist.
package tcpterm

import (
	"context"
	"net/netip"
	"time"

	"github.com/medivhc/fwdstack/internal/pkt"
)

// Tuple identifies a TCP flow.
type Tuple struct {
	Src, Dst netip.AddrPort
	Proto    uint8
}

// Conn is a terminated TCP connection.
type Conn interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Close() error
	CloseRead() error
	CloseWrite() error
	LocalAddr() netip.AddrPort
	RemoteAddr() netip.AddrPort
	SetDeadline(t time.Time) error
}

// Listener is a terminated TCP listener.
type Listener interface {
	Accept(ctx context.Context) (Conn, error)
	Close() error
	Addr() netip.AddrPort
}

// Stats is a TCP termination snapshot.
type Stats struct {
	Conns        int64
	Accepted     uint64
	Dialed       uint64
	Injected     uint64
	InjectDrops  uint64
	Outbound     uint64
	HandshakeErr uint64
}

// Stack is the TCP termination engine.
type Stack interface {
	// Listen listens for TCP on a local address; used by -L.
	Listen(addr netip.AddrPort) (Listener, error)
	// Dial originates TCP from a local address; used by -R/egress proxying.
	Dial(ctx context.Context, local, remote netip.AddrPort) (Conn, error)
	// Match reports whether a TCP packet belongs to the termination plane.
	Match(t Tuple) bool
	// Inject injects an inbound packet; the caller may Put b after return.
	Inject(b *pkt.Buffer) error
	// SetSink sets the outbound packet receiver and must be called before Run.
	SetSink(sink func(*pkt.Buffer) error)
	Stats() Stats
	Close(ctx context.Context) error
}
