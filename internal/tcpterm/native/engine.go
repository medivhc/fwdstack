// Package native implements the in-tree TCP termination plane: a small but
// complete RFC 793 style state machine with sequence/acknowledgement handling,
// retransmission timers, flow and congestion control, out-of-order reassembly,
// and graceful FIN shutdown. It is a drop-in tcpterm.Stack implementation and
// does not depend on gVisor.
package native

import (
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

// flowKey identifies a connection by its inbound direction (peer -> local).
type flowKey struct {
	src   netip.AddrPort
	dst   netip.AddrPort
	proto uint8
}

// Engine is the native TCP termination stack.
type Engine struct {
	cfg Config

	mu        sync.Mutex
	conns     map[flowKey]*conn
	listeners []*listener
	nextPort  uint16
	closed    bool

	sinkMu sync.RWMutex
	sink   func(*pkt.Buffer) error

	ipID       atomic.Uint32
	isnBase    uint32
	isnCounter atomic.Uint32

	stop chan struct{}
	wg   sync.WaitGroup

	// closing is set while Close drains connections; closed is set once the
	// engine stops accepting any input.
	closing   atomic.Bool
	closeOnce sync.Once
	closeErr  error

	// connChange is closed and replaced whenever the connection map changes,
	// so Close can wait without polling.
	connChange chan struct{}
	bucket     tokenBucket

	stats engineStats
}

type engineStats struct {
	Conns          atomic.Int64
	Accepted       atomic.Int64
	Dialed         atomic.Int64
	Injected       atomic.Int64
	InjectDrops    atomic.Int64
	Outbound       atomic.Int64
	OutboundErrors atomic.Int64
	Retransmits    atomic.Int64
	HandshakeErr   atomic.Int64
	Recovered      atomic.Int64
	Dropped        atomic.Int64
	RateLimited    atomic.Int64
	IdleTimeouts   atomic.Int64
	Resets         atomic.Int64
	GracefulClosed atomic.Int64
}

var _ tcpterm.Stack = (*Engine)(nil)

// New returns a native TCP engine. The engine starts one protocol timer
// goroutine; call Close to stop it.
func New(cfg Config) (*Engine, error) {
	cfg = cfg.normalize()
	e := &Engine{
		cfg:        cfg,
		conns:      make(map[flowKey]*conn),
		nextPort:   32768,
		isnBase:    uint32(time.Now().UnixNano()),
		stop:       make(chan struct{}),
		connChange: make(chan struct{}),
	}
	e.bucket.configure(cfg.ConnRate, cfg.ConnBurst)
	e.wg.Add(1)
	go e.timerLoop()
	return e, nil
}

func (e *Engine) timerLoop() {
	defer e.wg.Done()
	t := time.NewTicker(e.cfg.TickInterval)
	defer t.Stop()
	for {
		select {
		case <-e.stop:
			return
		case <-t.C:
			e.tick(e.cfg.Now())
		}
	}
}

// Tick advances retransmission and TIME_WAIT timers. Production calls it from
// the internal ticker; deterministic tests may call it directly.
func (e *Engine) Tick(now int64) { e.tick(now) }

func (e *Engine) tick(now int64) {
	e.mu.Lock()
	conns := make([]*conn, 0, len(e.conns))
	for _, c := range e.conns {
		conns = append(conns, c)
	}
	e.mu.Unlock()
	for _, c := range conns {
		c.tick(now)
	}
}

// SetSink installs the outbound packet receiver. It should be called before
// packets are injected.
func (e *Engine) SetSink(sink func(*pkt.Buffer) error) {
	e.sinkMu.Lock()
	e.sink = sink
	e.sinkMu.Unlock()
}

func (e *Engine) send(b *pkt.Buffer) error {
	e.sinkMu.RLock()
	sink := e.sink
	e.sinkMu.RUnlock()
	if sink == nil {
		e.stats.OutboundErrors.Add(1)
		return ErrNoSink
	}
	e.stats.Outbound.Add(1)
	if err := sink(b); err != nil {
		e.stats.OutboundErrors.Add(1)
		return err
	}
	return nil
}

func (e *Engine) nextIPID() uint16 { return uint16(e.ipID.Add(1)) }

// drop records one inbound segment rejected before reaching a connection.
func (e *Engine) drop() {
	e.stats.InjectDrops.Add(1)
	e.stats.Dropped.Add(1)
}

// Listen binds a passive-open endpoint.
func (e *Engine) Listen(addr netip.AddrPort) (tcpterm.Listener, error) {
	if !addr.IsValid() || !addr.Addr().IsValid() {
		return nil, ErrMalformed
	}
	addr = netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port())

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.closing.Load() {
		return nil, ErrClosed
	}
	if addr.Port() == 0 {
		var ok bool
		if addr, ok = e.allocPortLocked(addr.Addr()); !ok {
			return nil, ErrAddrInUse
		}
	}
	for _, l := range e.listeners {
		if l.addr == addr {
			return nil, ErrAddrInUse
		}
	}
	l := &listener{
		stack: e,
		addr:  addr,
		ch:    make(chan *conn, e.cfg.Backlog),
		done:  make(chan struct{}),
	}
	e.listeners = append(e.listeners, l)
	e.emit(traceLevelInfo, "tcp.listen",
		traceStr("local", addr.String()),
		traceInt("backlog", int64(e.cfg.Backlog)),
		traceInt("max_conns_per_listener", int64(e.cfg.MaxConnsPerListener)),
	)
	return l, nil
}

// Dial performs an active open. It blocks until the handshake completes or
// ctx is cancelled.
func (e *Engine) Dial(ctx context.Context, local, remote netip.AddrPort) (tcpterm.Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !local.IsValid() || !remote.IsValid() || remote.Port() == 0 {
		return nil, ErrMalformed
	}
	local = netip.AddrPortFrom(local.Addr().Unmap(), local.Port())
	remote = netip.AddrPortFrom(remote.Addr().Unmap(), remote.Port())
	if local.Addr().IsUnspecified() || !sameFamily(local.Addr(), remote.Addr()) {
		return nil, ErrMalformed
	}

	e.mu.Lock()
	if e.closed || e.closing.Load() {
		e.mu.Unlock()
		return nil, ErrClosed
	}
	if len(e.conns) >= e.cfg.MaxConns {
		e.mu.Unlock()
		return nil, ErrMaxConns
	}
	if local.Port() == 0 {
		var ok bool
		if local, ok = e.allocPortLocked(local.Addr()); !ok {
			e.mu.Unlock()
			return nil, ErrAddrInUse
		}
	}
	key := flowKey{src: remote, dst: local, proto: protoTCP}
	if _, ok := e.conns[key]; ok {
		e.mu.Unlock()
		return nil, ErrAddrInUse
	}
	iss := e.nextISNLocked()
	c := newConn(e, key, local, remote, StateSynSent, iss)
	c.sndUna = iss
	c.sndNxt = iss + 1
	e.conns[key] = c
	e.stats.Conns.Add(1)
	e.mu.Unlock()

	now := e.cfg.Now()
	c.mu.Lock()
	c.unacked = append(c.unacked, &outSeg{seq: iss, flags: flagSYN, sentAt: now})
	c.queueSegmentLocked(flagSYN, iss, 0, nil)
	c.mu.Unlock()
	c.flushOut()

	select {
	case <-c.dialDone:
		if c.dialErr != nil {
			return nil, c.dialErr
		}
		return c, nil
	default:
	}
	select {
	case <-c.dialDone:
		if c.dialErr != nil {
			return nil, c.dialErr
		}
		return c, nil
	case <-ctx.Done():
		c.mu.Lock()
		c.abortLocked(ctx.Err(), true)
		c.mu.Unlock()
		c.flushOut()
		return nil, ctx.Err()
	}
}

// Match reports whether an inbound tuple belongs to a listener, an in-flight
// handshake, an established connection or TIME_WAIT.
func (e *Engine) Match(t tcpterm.Tuple) bool {
	if t.Proto != 0 && t.Proto != protoTCP {
		return false
	}
	src := netip.AddrPortFrom(t.Src.Addr().Unmap(), t.Src.Port())
	dst := netip.AddrPortFrom(t.Dst.Addr().Unmap(), t.Dst.Port())
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.conns[flowKey{src: src, dst: dst, proto: protoTCP}] != nil {
		return true
	}
	return e.listenerForLocked(dst) != nil
}

// Inject parses one inbound IPv4/IPv6 TCP packet. The buffer is not retained.
func (e *Engine) Inject(b *pkt.Buffer) error {
	if b == nil {
		e.drop()
		return ErrMalformed
	}
	raw := b.Bytes()
	info, err := ip.Parse(raw)
	if err != nil {
		e.drop()
		return err
	}
	if info.Proto != protoTCP {
		e.drop()
		return ErrNotTCP
	}
	if info.Version == ip.V4 && !ip.ValidateChecksum(raw, info) {
		e.drop()
		return ErrChecksum
	}
	if info.IsFrag {
		e.drop()
		return ErrFragment
	}
	seg, err := parseSegment(raw, info)
	if err != nil {
		e.drop()
		return err
	}
	src := netip.AddrPortFrom(info.Src.Unmap(), seg.srcPort)
	dst := netip.AddrPortFrom(info.Dst.Unmap(), seg.dstPort)
	key := flowKey{src: src, dst: dst, proto: protoTCP}
	now := e.cfg.Now()

	e.mu.Lock()
	c := e.conns[key]
	if c == nil && seg.has(flagSYN) && !seg.has(flagACK) && !e.closed && !e.closing.Load() {
		if l := e.listenerForLocked(dst); l != nil {
			if !e.bucket.allow(now) {
				e.stats.RateLimited.Add(1)
				e.drop()
				e.mu.Unlock()
				e.emit(traceLevelWarn, "tcp.conn.rate_limited",
					traceStr("remote", src.String()),
					traceStr("local", dst.String()),
					traceInt("rate", int64(e.cfg.ConnRate)),
				)
				e.sendReset(dst, src, seg)
				return ErrRateLimited
			}
			if cap := e.cfg.MaxConnsPerListener; cap > 0 && l.active >= cap {
				e.mu.Unlock()
				e.drop()
				e.emit(traceLevelWarn, "tcp.conn.listener_full",
					traceStr("remote", src.String()),
					traceStr("local", dst.String()),
					traceInt("limit", int64(cap)),
				)
				e.sendReset(dst, src, seg)
				return ErrListenerFull
			}
			if len(e.conns) >= e.cfg.MaxConns {
				e.mu.Unlock()
				e.drop()
				e.emit(traceLevelWarn, "tcp.conn.limit_reached",
					traceStr("remote", src.String()),
					traceStr("local", dst.String()),
					traceInt("limit", int64(e.cfg.MaxConns)),
				)
				e.sendReset(dst, src, seg)
				return ErrMaxConns
			}
			iss := e.nextISNLocked()
			nc := newConn(e, key, dst, src, StateSynRecv, iss)
			nc.ln = l
			l.active++
			nc.rcvNxt = seg.seq + 1
			nc.applyPeerOptionsLocked(seg)
			nc.sackOK = seg.sackOK
			nc.sndWnd = uint32(seg.window) << nc.sndWndScale
			nc.sndUna = iss
			nc.sndNxt = iss + 1
			nc.unacked = append(nc.unacked, &outSeg{seq: iss, flags: flagSYN | flagACK, sentAt: now})
			nc.queueSegmentLocked(flagSYN|flagACK, iss, nc.rcvNxt, nil)
			e.conns[key] = nc
			e.stats.Conns.Add(1)
			e.mu.Unlock()
			nc.flushOut()
			e.stats.Injected.Add(1)
			return nil
		}
	}
	closed := e.closed || e.closing.Load()
	reset := c == nil && !closed && !seg.has(flagRST) && e.localInUseLocked(dst)
	e.mu.Unlock()

	if c != nil {
		c.inject(seg, now)
		e.stats.Injected.Add(1)
		return nil
	}
	if reset {
		e.sendReset(dst, src, seg)
	}
	e.drop()
	if closed {
		return ErrClosed
	}
	return ErrNoConn
}

// sendReset answers an inbound segment for which no connection exists. It
// follows RFC 793 section 3.4: when the inbound segment carries an ACK, the
// reset takes its sequence number from that ACK and clears the ACK flag;
// otherwise the reset acknowledges the inbound sequence space.
func (e *Engine) sendReset(local, remote netip.AddrPort, seg tcpSegment) {
	var seq, ack uint32
	flags := uint8(flagRST)
	if seg.has(flagACK) {
		seq = seg.ack
	} else {
		flags |= flagACK
		ack = seg.seq + uint32(len(seg.data))
		if seg.has(flagSYN) {
			ack++
		}
		if seg.has(flagFIN) {
			ack++
		}
	}
	b, err := buildTCPPacket(local, remote, seq, ack, flags, 0, nil, nil, e.nextIPID())
	if err != nil {
		return
	}
	e.stats.Resets.Add(1)
	e.emit(traceLevelInfo, "tcp.conn.reset_sent",
		traceStr("local", local.String()),
		traceStr("remote", remote.String()),
		traceStr("reason", "no_connection"),
	)
	_ = e.send(b)
}

// Stats returns a point-in-time snapshot.
func (e *Engine) Stats() tcpterm.Stats {
	return tcpterm.Stats{
		Conns:          e.stats.Conns.Load(),
		Accepted:       uint64(e.stats.Accepted.Load()),
		Dialed:         uint64(e.stats.Dialed.Load()),
		Injected:       uint64(e.stats.Injected.Load()),
		InjectDrops:    uint64(e.stats.InjectDrops.Load()),
		Outbound:       uint64(e.stats.Outbound.Load()),
		HandshakeErr:   uint64(e.stats.HandshakeErr.Load()),
		Retransmits:    uint64(e.stats.Retransmits.Load()),
		Recovered:      uint64(e.stats.Recovered.Load()),
		Dropped:        uint64(e.stats.Dropped.Load()),
		RateLimited:    uint64(e.stats.RateLimited.Load()),
		IdleTimeouts:   uint64(e.stats.IdleTimeouts.Load()),
		Resets:         uint64(e.stats.Resets.Load()),
		GracefulClosed: uint64(e.stats.GracefulClosed.Load()),
	}
}

// Close gracefully shuts the engine down. It stops accepting new connections,
// closes listeners, sends FIN on established connections and waits up to
// Config.ShutdownGrace (or the context deadline, whichever is first) for peers
// to finish. Remaining connections are then reset and timers stop.
func (e *Engine) Close(ctx context.Context) error {
	e.closeOnce.Do(func() {
		e.closeErr = e.shutdown(ctx)
	})
	return e.closeErr
}

func (e *Engine) shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	started := e.cfg.Now()
	e.closing.Store(true)

	e.mu.Lock()
	listeners := append([]*listener(nil), e.listeners...)
	e.listeners = nil
	conns := make([]*conn, 0, len(e.conns))
	for _, c := range e.conns {
		conns = append(conns, c)
	}
	e.mu.Unlock()

	e.emit(traceLevelInfo, "tcp.shutdown.begin",
		traceInt("conns", int64(len(conns))),
		traceInt("listeners", int64(len(listeners))),
	)
	for _, l := range listeners {
		_ = l.Close()
	}

	initiated := 0
	for _, c := range conns {
		if c.beginShutdown(started) {
			initiated++
		}
	}
	if initiated > 0 {
		e.stats.GracefulClosed.Add(int64(initiated))
	}

	graceTimer := time.NewTimer(e.cfg.ShutdownGrace)
	defer graceTimer.Stop()
	forced := false
	for {
		e.mu.Lock()
		remaining := len(e.conns)
		wait := e.connChange
		e.mu.Unlock()
		if remaining == 0 {
			break
		}
		select {
		case <-wait:
		case <-ctx.Done():
			forced = true
		case <-graceTimer.C:
			forced = true
		}
		if forced {
			break
		}
	}

	e.mu.Lock()
	e.closed = true
	remaining := make([]*conn, 0, len(e.conns))
	for _, c := range e.conns {
		remaining = append(remaining, c)
	}
	e.mu.Unlock()

	if len(remaining) > 0 {
		e.emit(traceLevelWarn, "tcp.shutdown.force",
			traceInt("remaining", int64(len(remaining))),
		)
		for _, c := range remaining {
			c.mu.Lock()
			c.abortLocked(ErrClosed, true)
			c.mu.Unlock()
			c.flushOut()
		}
	}

	close(e.stop)
	e.wg.Wait()
	e.emit(traceLevelInfo, "tcp.shutdown.done",
		traceInt("forced", boolToInt64(forced)),
		traceInt("connections", int64(initiated)),
	)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

func boolToInt64(v bool) int64 {
	if v {
		return 1
	}
	return 0
}

func (e *Engine) nextISNLocked() uint32 {
	if e.cfg.ISN != nil {
		return e.cfg.ISN()
	}
	var b [4]byte
	if _, err := crand.Read(b[:]); err == nil {
		return binary.BigEndian.Uint32(b[:])
	}
	return e.isnBase + e.isnCounter.Add(64000)
}

func (e *Engine) allocPortLocked(addr netip.Addr) (netip.AddrPort, bool) {
	if e.nextPort < 32768 || e.nextPort > 60999 {
		e.nextPort = 32768
	}
	for i := 0; i < 28232; i++ {
		p := e.nextPort
		e.nextPort++
		if e.nextPort > 60999 {
			e.nextPort = 32768
		}
		ap := netip.AddrPortFrom(addr, p)
		if !e.localInUseLocked(ap) {
			return ap, true
		}
	}
	return netip.AddrPort{}, false
}

func (e *Engine) localInUseLocked(ap netip.AddrPort) bool {
	for _, l := range e.listeners {
		if l.addr.Port() != ap.Port() {
			continue
		}
		if l.addr.Addr() == ap.Addr() || l.addr.Addr().IsUnspecified() || ap.Addr().IsUnspecified() {
			return true
		}
	}
	for _, c := range e.conns {
		if c.local.Port() == ap.Port() && c.local.Addr() == ap.Addr() {
			return true
		}
	}
	return false
}

func (e *Engine) listenerForLocked(dst netip.AddrPort) *listener {
	for _, l := range e.listeners {
		if l.addr.Port() != dst.Port() {
			continue
		}
		if l.addr.Addr() == dst.Addr() || l.addr.Addr().IsUnspecified() {
			return l
		}
	}
	return nil
}

func (e *Engine) removeConn(c *conn) {
	e.mu.Lock()
	if cur, ok := e.conns[c.key]; ok && cur == c {
		delete(e.conns, c.key)
		e.stats.Conns.Add(-1)
		if c.ln != nil && c.ln.active > 0 {
			c.ln.active--
		}
		e.notifyLocked()
	}
	e.mu.Unlock()
}

// notifyLocked wakes Close waiters after a connection map change. The channel
// is replaced so the next change has a fresh edge.
func (e *Engine) notifyLocked() {
	if e.connChange != nil {
		close(e.connChange)
		e.connChange = make(chan struct{})
	}
}

func (e *Engine) removeListener(l *listener) {
	e.mu.Lock()
	for i, cur := range e.listeners {
		if cur == l {
			e.listeners = append(e.listeners[:i], e.listeners[i+1:]...)
			break
		}
	}
	e.mu.Unlock()
}
