package native

import (
	"context"
	"net/netip"
	"sync"

	"github.com/medivhc/fwdstack/internal/tcpterm"
)

// listener is one passive-open endpoint.
type listener struct {
	stack  *Engine
	addr   netip.AddrPort
	ch     chan *conn
	done   chan struct{}
	once   sync.Once
	active int // live connections created by this listener; guarded by stack.mu
}

var _ tcpterm.Listener = (*listener)(nil)

// Accept waits for a completed handshake.
func (l *listener) Accept(ctx context.Context) (tcpterm.Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case c := <-l.ch:
		return c, nil
	default:
	}
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Close stops accepting new connections. Established connections stay open.
func (l *listener) Close() error {
	l.once.Do(func() {
		close(l.done)
		l.stack.removeListener(l)
		l.stack.emit(traceLevelInfo, "tcp.listener.close",
			traceStr("local", l.addr.String()),
		)
	})
	return nil
}

// Addr returns the bound local address.
func (l *listener) Addr() netip.AddrPort { return l.addr }

func (l *listener) enqueue(c *conn) bool {
	select {
	case l.ch <- c:
		return true
	default:
		return false
	}
}
