// Package udp implements the minimal local UDP endpoint multiplexer.
package udp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sync"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/trace"
)

const (
	defaultMaxEndpoints = 1024
	maxQueuedDatagrams  = 256
	protoUDP            = 17
)

var (
	// ErrClosed reports use of a closed mux or endpoint.
	ErrClosed = errors.New("udp: closed")
	// ErrAlreadyBound reports a duplicate local address binding.
	ErrAlreadyBound = errors.New("udp: address already bound")
	// ErrMaxEndpoints reports that the configured endpoint limit is reached.
	ErrMaxEndpoints = errors.New("udp: endpoint limit reached")
	// ErrInvalidAddr reports an invalid bind or destination address.
	ErrInvalidAddr = errors.New("udp: invalid address")
	// ErrChecksum reports a local UDP checksum mismatch.
	ErrChecksum = errors.New("udp: bad checksum")
	// ErrMalformed reports a truncated or structurally invalid UDP packet.
	ErrMalformed = fmt.Errorf("udp: %w", ip.ErrMalformed)
	// ErrNoTx reports that the mux has no egress path.
	ErrNoTx = errors.New("udp: no tx")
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
	// Trace is optional; nil disables event emission.
	Trace *trace.Tracer
}

// mux is the default UDP multiplexer.
type mux struct {
	cfg   Config
	tx    Tx
	trace *trace.Tracer

	mu     sync.RWMutex
	byAddr map[netip.AddrPort]*endpoint
	closed bool
}

// NewMux returns a local UDP multiplexer.
func NewMux(cfg Config, tx Tx) Mux {
	m := &mux{cfg: cfg, tx: tx, trace: cfg.Trace, byAddr: make(map[netip.AddrPort]*endpoint)}
	if m.trace != nil {
		m.trace.EmitRoot(trace.LevelInfo, "udp.mux.open",
			trace.Int("max_endpoints", int64(cfg.MaxEndpoints)))
	}
	return m
}

type datagram struct {
	payload []byte
	src     netip.AddrPort
}

type endpoint struct {
	mux  *mux
	addr netip.AddrPort
	span trace.Span

	mu         sync.Mutex
	cond       *sync.Cond
	queue      []datagram
	closed     bool
	traceEnded bool
}

// Bind registers a local endpoint. Matching is exact on (address, port).
func (m *mux) Bind(addr netip.AddrPort) (Endpoint, error) {
	addr = netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port())
	if !addr.IsValid() || addr.Port() == 0 {
		return nil, ErrInvalidAddr
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	limit := m.cfg.MaxEndpoints
	if limit <= 0 {
		limit = defaultMaxEndpoints
	}
	if _, ok := m.byAddr[addr]; ok {
		return nil, ErrAlreadyBound
	}
	if len(m.byAddr) >= limit {
		return nil, ErrMaxEndpoints
	}
	ep := &endpoint{mux: m, addr: addr}
	ep.cond = sync.NewCond(&ep.mu)
	if m.trace != nil {
		ep.span = m.trace.Child(m.trace.Root(), "udp.endpoint")
		m.trace.Emit(ep.span, trace.LevelInfo, "udp.endpoint.bind",
			trace.Str("addr", addr.String()),
			trace.Int("max_endpoints", int64(limit)),
		)
	}
	m.byAddr[addr] = ep
	return ep, nil
}

// Deliver hands a locally destined packet to its endpoint.
//
// Trace fields are built only when a tracer is configured so the untraced hot
// path stays allocation-free; tracekit's Emit itself never blocks.
func (m *mux) Deliver(b *pkt.Buffer, info ip.Info) (bool, error) {
	if info.Proto != protoUDP {
		return false, nil
	}
	if info.IsFrag {
		// Fragments are delivered only after IPv4/IPv6 reassembly.
		return false, nil
	}
	if b == nil {
		if m.trace != nil {
			m.trace.Emit(trace.Span{}, trace.LevelWarn, "udp.deliver.error",
				trace.Str("reason", "nil_buffer"))
		}
		return true, ErrMalformed
	}

	msg, ok := l4(b, info)
	if !ok || len(msg) < 8 {
		if m.trace != nil {
			m.trace.Emit(trace.Span{}, trace.LevelWarn, "udp.deliver.error",
				trace.Str("reason", "truncated"),
				trace.Str("src", info.Src.String()),
				trace.Str("dst", info.Dst.String()),
			)
		}
		return true, ErrMalformed
	}
	udpLen := int(binary.BigEndian.Uint16(msg[4:6]))
	if udpLen < 8 || udpLen > len(msg) {
		if m.trace != nil {
			m.trace.Emit(trace.Span{}, trace.LevelWarn, "udp.deliver.error",
				trace.Str("reason", "bad_length"),
				trace.Int("udp_len", int64(udpLen)),
				trace.Int("ip_payload", int64(len(msg))),
				trace.Str("src", info.Src.String()),
				trace.Str("dst", info.Dst.String()),
			)
		}
		return true, ErrMalformed
	}
	msg = msg[:udpLen]

	dst := netip.AddrPortFrom(info.Dst.Unmap(), binary.BigEndian.Uint16(msg[2:4]))
	m.mu.RLock()
	closed := m.closed
	ep := m.byAddr[dst]
	m.mu.RUnlock()
	if closed {
		if m.trace != nil {
			m.trace.Emit(trace.Span{}, trace.LevelWarn, "udp.deliver.error",
				trace.Str("reason", "mux_closed"),
				trace.Str("dst", dst.String()),
			)
		}
		return false, ErrClosed
	}
	if ep == nil {
		if m.trace != nil {
			m.trace.Emit(trace.Span{}, trace.LevelDebug, "udp.unbound",
				trace.Str("dst", dst.String()),
			)
		}
		return false, nil
	}

	// A zero checksum means "not computed" in IPv4 only; IPv6 requires it.
	if binary.BigEndian.Uint16(msg[6:8]) != 0 || info.Version == ip.V6 {
		if ip.L4Checksum(info.Src, info.Dst, protoUDP, msg) != 0 {
			if m.trace != nil {
				m.trace.Emit(ep.span, trace.LevelWarn, "udp.deliver.error",
					trace.Str("reason", "checksum"),
					trace.Str("src", info.Src.String()),
					trace.Str("dst", dst.String()),
				)
			}
			return true, ErrChecksum
		}
	}

	src := netip.AddrPortFrom(info.Src.Unmap(), binary.BigEndian.Uint16(msg[0:2]))
	if err := ep.deliver(msg[8:], src); err != nil {
		if m.trace != nil {
			m.trace.Emit(ep.span, trace.LevelWarn, "udp.deliver.error",
				trace.Str("reason", "endpoint_closed"),
				trace.Str("src", src.String()),
				trace.Str("dst", dst.String()),
			)
		}
		return true, err
	}
	if m.trace != nil {
		m.trace.Emit(ep.span, trace.LevelInfo, "udp.deliver",
			trace.Str("src", src.String()),
			trace.Str("dst", dst.String()),
			trace.Int("bytes", int64(len(msg)-8)),
		)
	}
	return true, nil
}

// Close shuts the mux down.
func (m *mux) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	endpoints := make([]*endpoint, 0, len(m.byAddr))
	for _, ep := range m.byAddr {
		endpoints = append(endpoints, ep)
	}
	m.byAddr = make(map[netip.AddrPort]*endpoint)
	m.mu.Unlock()

	for _, ep := range endpoints {
		ep.close()
		ep.traceClose()
	}
	m.trace.EmitRoot(trace.LevelInfo, "udp.mux.close",
		trace.Int("endpoints", int64(len(endpoints))))
	return nil
}

func (e *endpoint) LocalAddr() netip.AddrPort { return e.addr }

func (e *endpoint) ReadFrom(p []byte) (int, netip.AddrPort, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for len(e.queue) == 0 && !e.closed {
		e.cond.Wait()
	}
	if len(e.queue) == 0 {
		return 0, netip.AddrPort{}, ErrClosed
	}
	d := e.queue[0]
	e.queue[0] = datagram{}
	e.queue = e.queue[1:]
	if len(e.queue) == 0 {
		e.queue = nil
	}
	n := copy(p, d.payload)
	return n, d.src, nil
}

func (e *endpoint) WriteTo(p []byte, addr netip.AddrPort) (int, error) {
	rawDst := addr
	addr = netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port())
	if !addr.IsValid() || addr.Port() == 0 {
		if e.mux.trace != nil {
			e.mux.trace.Emit(e.span, trace.LevelWarn, "udp.write.error",
				trace.Str("reason", "invalid_addr"),
				trace.Str("dst", rawDst.String()),
			)
		}
		return 0, ErrInvalidAddr
	}
	if e.mux.tx == nil {
		if e.mux.trace != nil {
			e.mux.trace.Emit(e.span, trace.LevelWarn, "udp.write.error",
				trace.Str("reason", "no_tx"),
				trace.Str("dst", addr.String()),
			)
		}
		return 0, ErrNoTx
	}

	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		if e.mux.trace != nil {
			e.mux.trace.Emit(e.span, trace.LevelWarn, "udp.write.error",
				trace.Str("reason", "endpoint_closed"),
				trace.Str("dst", addr.String()),
			)
		}
		return 0, ErrClosed
	}

	payload := append([]byte(nil), p...)
	if err := e.mux.tx.Send(payload, e.addr, addr); err != nil {
		if e.mux.trace != nil {
			e.mux.trace.Emit(e.span, trace.LevelError, "udp.write.error",
				trace.Str("reason", "tx_error"),
				trace.Str("dst", addr.String()),
				trace.Str("err", err.Error()),
			)
		}
		return 0, err
	}
	if e.mux.trace != nil {
		e.mux.trace.Emit(e.span, trace.LevelInfo, "udp.write",
			trace.Str("src", e.addr.String()),
			trace.Str("dst", addr.String()),
			trace.Int("bytes", int64(len(p))),
		)
	}
	return len(p), nil
}

func (e *endpoint) Close() error {
	e.close()
	e.traceClose()
	e.mux.unbind(e.addr, e)
	return nil
}

// traceClose emits the endpoint session end once, even when both the endpoint
// and its mux are closed.
func (e *endpoint) traceClose() {
	if e.mux.trace == nil {
		return
	}
	e.mu.Lock()
	if e.traceEnded {
		e.mu.Unlock()
		return
	}
	e.traceEnded = true
	span := e.span
	e.mu.Unlock()

	e.mux.trace.Emit(span, trace.LevelInfo, "udp.endpoint.close",
		trace.Str("addr", e.addr.String()))
	e.mux.trace.End(span)
}

// close marks the endpoint closed and wakes blocked readers. It does not
// touch the mux map.
func (e *endpoint) close() {
	e.mu.Lock()
	if !e.closed {
		e.closed = true
		e.queue = nil
		e.cond.Broadcast()
	}
	e.mu.Unlock()
}

func (e *endpoint) deliver(payload []byte, src netip.AddrPort) error {
	cp := append([]byte(nil), payload...)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	if len(e.queue) >= maxQueuedDatagrams {
		// Drop the oldest datagram, matching a bounded socket receive queue.
		e.queue[0] = datagram{}
		e.queue = e.queue[1:]
	}
	e.queue = append(e.queue, datagram{payload: cp, src: src})
	e.cond.Signal()
	return nil
}

func (m *mux) unbind(addr netip.AddrPort, ep *endpoint) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur, ok := m.byAddr[addr]; ok && cur == ep {
		delete(m.byAddr, addr)
	}
}

func l4(b *pkt.Buffer, info ip.Info) ([]byte, bool) {
	if info.L4Off < 0 || info.L4Len < 0 {
		return nil, false
	}
	raw := b.Bytes()
	if info.L4Off > len(raw) || info.L4Len > len(raw)-info.L4Off {
		return nil, false
	}
	return raw[info.L4Off : info.L4Off+info.L4Len], true
}
