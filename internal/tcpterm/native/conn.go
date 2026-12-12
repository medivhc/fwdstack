package native

import (
	"io"
	"net/netip"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

var _ tcpterm.Conn = (*conn)(nil)

// maxRecvReuse bounds the receive buffer capacity retained for reuse after a
// full drain. Larger buffers are released to avoid idle per-connection memory.
const maxRecvReuse = 64 << 10

// maxFreeSegs bounds the per-connection outSeg free list so a large burst does
// not pin an unbounded amount of bookkeeping memory.
const maxFreeSegs = 64

// compactWriteBufAt is the acknowledged prefix size that triggers send-buffer
// compaction. Outgoing segments reference the send buffer directly, so a long
// pipelined stream keeps acknowledged bytes alive until every segment drains.
// Compacting at this watermark bounds per-connection memory without copying on
// every write.
const compactWriteBufAt = 64 << 10

// outSeg is one transmitted segment retained for retransmission.
type outSeg struct {
	seq     uint32
	flags   uint8
	data    []byte
	sentAt  int64
	retries int
}

func (s *outSeg) seqLen() uint32 {
	n := uint32(len(s.data))
	if s.flags&(flagSYN|flagFIN) != 0 {
		n++
	}
	return n
}

type oooChunk struct {
	seq  uint32
	data []byte
}

// conn is one TCP connection or in-flight handshake.
type conn struct {
	stack  *Engine
	key    flowKey
	local  netip.AddrPort
	remote netip.AddrPort
	ln     *listener
	state  State

	mu   sync.Mutex
	cond *sync.Cond

	// Send side.
	iss         uint32
	sndUna      uint32
	sndNxt      uint32
	sndWnd      uint32
	sndWndScale uint8
	sndMSS      int
	cwnd        int
	ssthresh    int
	srtt        int64
	rttvar      int64
	rto         int64
	writeBuf    []byte
	writeOff    int // bytes in writeBuf already handed to unacked segments
	unacked     []*outSeg
	freeSegs    []*outSeg
	sackOK      bool // peer accepts SACK blocks from us
	sacked      []sackBlock
	finQueued   bool
	finSent     bool
	finSeq      uint32
	dupAcks     int
	persistAt   int64

	// Receive side.
	rcvNxt        uint32
	ourWScale     uint8
	recvCap       int
	advMSS        int
	recvBuf       []byte
	recvOff       int
	ooo           []oooChunk
	oooBytes      int
	peerFIN       bool
	peerFINSeq    uint32
	finPending    bool
	finPendingSeq uint32
	lastWin       uint16

	// Lifecycle.
	createdAt     int64
	lastActive    int64
	accepted      bool
	dialSignaled  bool
	dialDone      chan struct{}
	dialErr       error
	err           error
	reset         bool
	readClosed    bool
	writeClosed   bool
	timeWaitUntil int64

	readDeadline  time.Time
	writeDeadline time.Time
	deadlineTimer *time.Timer

	out []*pkt.Buffer
}

func newConn(stack *Engine, key flowKey, local, remote netip.AddrPort, state State, iss uint32) *conn {
	now := stack.cfg.Now()
	c := &conn{
		stack:      stack,
		key:        key,
		local:      local,
		remote:     remote,
		state:      state,
		createdAt:  now,
		lastActive: now,
		iss:        iss,
		sndUna:     iss,
		sndNxt:     iss,
		recvCap:    stack.cfg.RecvBuffer,
		ourWScale:  stack.cfg.WindowScale,
		advMSS:     stack.cfg.MSS,
		sndMSS:     stack.cfg.MSS,
		rto:        int64(stack.cfg.InitialRTO),
		dialDone:   make(chan struct{}),
	}
	if c.local.Addr().Is6() {
		if c.advMSS > 1440 {
			c.advMSS = 1440
		}
	} else if c.advMSS > 1460 {
		c.advMSS = 1460
	}
	if c.advMSS < 64 {
		c.advMSS = 64
	}
	c.sndMSS = c.advMSS
	c.cwnd = initialCwnd(c.sndMSS)
	c.ssthresh = stack.cfg.MaxCwnd
	c.sndWnd = 65535
	c.cond = sync.NewCond(&c.mu)
	return c
}

func initialCwnd(mss int) int {
	cwnd := 10 * mss
	if cwnd < 2*mss {
		cwnd = 2 * mss
	}
	return cwnd
}

func (c *conn) now() int64 { return c.stack.cfg.Now() }

// touchLocked records inbound or application activity for the idle timer.
func (c *conn) touchLocked(now int64) {
	if now > c.lastActive {
		c.lastActive = now
	}
}

// unlockAndFlush releases the connection lock and sends queued packets. The
// sink is never called with the connection lock held so synchronous loopback
// test pipes can re-enter the engine.
func (c *conn) unlockAndFlush() {
	c.mu.Unlock()
	c.flushOut()
}

func (c *conn) flushOut() {
	for {
		// Copy the queued batch out under the lock and reset the slice for
		// reuse. Sending happens unlocked so a sink may re-enter the engine.
		var local [16]*pkt.Buffer
		c.mu.Lock()
		n := len(c.out)
		if n == 0 {
			c.mu.Unlock()
			return
		}
		var batch []*pkt.Buffer
		if n <= len(local) {
			batch = local[:n]
		} else {
			batch = make([]*pkt.Buffer, n)
		}
		copy(batch, c.out)
		for i := range c.out[:n] {
			c.out[i] = nil
		}
		c.out = c.out[:0]
		c.mu.Unlock()
		for _, b := range batch {
			_ = c.stack.send(b)
		}
	}
}

func (c *conn) queueSegmentLocked(flags uint8, seq, ack uint32, payload []byte) {
	var opts []byte
	switch {
	case flags&flagSYN != 0:
		opts = synOptions(c.advMSS, c.ourWScale)
	case flags&flagACK != 0 && c.sackOK && len(c.ooo) > 0:
		opts = sackOptions(c.ooo)
	}
	win := c.advertisedWindowLocked()
	c.lastWin = win
	b, err := buildTCPPacket(c.local, c.remote, seq, ack, flags, win, opts, payload, c.stack.nextIPID())
	if err != nil {
		return
	}
	c.out = append(c.out, b)
}

func (c *conn) queueAckLocked() {
	c.queueSegmentLocked(flagACK, c.sndNxt, c.rcvNxt, nil)
}

func (c *conn) advertisedWindowLocked() uint16 {
	avail := c.recvCap - c.recvBufferedLocked()
	if avail < 0 {
		avail = 0
	}
	w := avail >> c.ourWScale
	if w > 0xffff {
		w = 0xffff
	}
	if avail > 0 && w == 0 {
		w = 1
	}
	return uint16(w)
}

func (c *conn) recvBufferedLocked() int {
	return len(c.recvBuf) - c.recvOff + c.oooBytes
}

func (c *conn) sendBufferedLocked() int {
	n := len(c.writeBuf) - c.writeOff
	if n < 0 {
		n = 0
	}
	for _, seg := range c.unacked {
		n += len(seg.data)
	}
	return n
}

// newOutSegLocked returns a segment descriptor, reusing a freed one when
// possible. Callers must retain the returned data until the segment is
// acknowledged.
func (c *conn) newOutSegLocked(seq uint32, flags uint8, data []byte, now int64) *outSeg {
	var seg *outSeg
	if n := len(c.freeSegs); n > 0 {
		seg = c.freeSegs[n-1]
		c.freeSegs = c.freeSegs[:n-1]
		*seg = outSeg{}
	} else {
		seg = &outSeg{}
	}
	seg.seq = seq
	seg.flags = flags
	seg.data = data
	seg.sentAt = now
	return seg
}

// releaseOutSegLocked clears a segment and returns it to the bounded free
// list.
func (c *conn) releaseOutSegLocked(seg *outSeg) {
	if seg == nil {
		return
	}
	*seg = outSeg{}
	if len(c.freeSegs) < maxFreeSegs {
		c.freeSegs = append(c.freeSegs, seg)
	}
}

// compactWriteBufLocked rebases the outstanding window and pending bytes into a
// fresh send buffer once the acknowledged prefix grows past compactWriteBufAt.
// Outgoing segments reference writeBuf directly, so the old backing array cannot
// be reused until every reference is repointed.
func (c *conn) compactWriteBufLocked() {
	if c.writeOff < compactWriteBufAt {
		return
	}
	pending := c.writeBuf[c.writeOff:]
	total := len(pending)
	for _, seg := range c.unacked {
		total += len(seg.data)
	}
	if total == 0 {
		c.writeBuf = c.writeBuf[:0]
		c.writeOff = 0
		return
	}
	buf := make([]byte, total)
	off := 0
	for _, seg := range c.unacked {
		if len(seg.data) == 0 {
			continue
		}
		copy(buf[off:], seg.data)
		seg.data = buf[off : off+len(seg.data)]
		off += len(seg.data)
	}
	copy(buf[off:], pending)
	c.writeBuf = buf
	c.writeOff = off
}

func (c *conn) sendWindowLocked() int {
	w := int(c.sndWnd)
	if w > c.cwnd {
		w = c.cwnd
	}
	if w < 0 {
		w = 0
	}
	return w
}

func (c *conn) inFlightLocked() int {
	d := seqDiff(c.sndNxt, c.sndUna)
	if d < 0 {
		return 0
	}
	return int(d)
}

func (c *conn) signalDialLocked(err error) {
	if c.dialSignaled {
		return
	}
	c.dialSignaled = true
	if err != nil {
		c.dialErr = err
	}
	close(c.dialDone)
}

func (c *conn) finAckedLocked() bool {
	return c.finSent && seqLEQ(c.finSeq+1, c.sndUna)
}

// flushLocked emits as much queued data as the peer window and cwnd allow.
func (c *conn) flushLocked(now int64) {
	if c.reset || c.state.closed() {
		return
	}
	if c.state == StateSynSent || c.state == StateSynRecv {
		return
	}
	for {
		wnd := c.sendWindowLocked()
		inflight := c.inFlightLocked()
		pending := len(c.writeBuf) - c.writeOff
		if pending > 0 {
			room := wnd - inflight
			if room <= 0 {
				return
			}
			n := minInt(pending, c.sndMSS)
			n = minInt(n, room)
			if n <= 0 {
				return
			}
			// The segment references the buffered bytes directly. The buffer
			// is only reset once no unacked segment can refer to it.
			data := c.writeBuf[c.writeOff : c.writeOff+n]
			c.writeOff += n
			seg := c.newOutSegLocked(c.sndNxt, flagACK|flagPSH, data, now)
			c.unacked = append(c.unacked, seg)
			c.sndNxt += uint32(n)
			c.queueSegmentLocked(seg.flags, seg.seq, c.rcvNxt, data)
			continue
		}
		if c.finQueued && !c.finSent {
			if wnd-inflight < 1 {
				return
			}
			c.finSeq = c.sndNxt
			c.finSent = true
			c.sndNxt++
			seg := c.newOutSegLocked(c.finSeq, flagACK|flagFIN, nil, now)
			c.unacked = append(c.unacked, seg)
			c.queueSegmentLocked(seg.flags, seg.seq, c.rcvNxt, nil)
			continue
		}
		return
	}
}

func (c *conn) retransmitLocked(seg *outSeg, now int64) {
	seg.retries++
	seg.sentAt = now
	c.stack.stats.Retransmits.Add(1)
	c.emit(traceLevelInfo, "tcp.conn.retransmit",
		traceStr("local", c.local.String()),
		traceStr("remote", c.remote.String()),
		traceInt("seq", int64(seg.seq)),
		traceInt("retries", int64(seg.retries)),
	)
	c.queueSegmentLocked(seg.flags, seg.seq, c.rcvNxt, seg.data)
}

func (c *conn) tick(now int64) {
	c.mu.Lock()
	defer c.unlockAndFlush()

	if c.state == StateClosed {
		return
	}
	if c.state == StateTimeWait {
		if now >= c.timeWaitUntil {
			c.finishLocked(nil, false)
		}
		return
	}
	if c.stack.cfg.IdleTimeout > 0 && now-c.lastActive >= int64(c.stack.cfg.IdleTimeout) {
		c.stack.stats.IdleTimeouts.Add(1)
		c.emit(traceLevelWarn, "tcp.conn.idle_timeout",
			traceStr("local", c.local.String()),
			traceStr("remote", c.remote.String()),
			traceStr("state", c.state.String()),
			traceDur("idle", time.Duration(now-c.lastActive)),
		)
		c.abortLocked(ErrIdleTimeout, true)
		return
	}
	if len(c.unacked) > 0 {
		seg := c.unacked[0]
		if now-seg.sentAt >= c.rto {
			if seg.retries >= c.stack.cfg.MaxRetransmits {
				c.abortLocked(ErrTimeout, true)
				return
			}
			if c.cwnd > c.sndMSS {
				c.ssthresh = maxInt(c.cwnd/2, 2*c.sndMSS)
				c.cwnd = c.sndMSS
			}
			// Go back N: resend every outstanding segment the peer has not
			// selectively acknowledged. If the scoreboard covers everything
			// (reneging), fall back to the oldest segment.
			resend := 0
			for _, s := range c.unacked {
				if len(s.data) > 0 && c.sackCoveredLocked(s.seq, uint32(len(s.data))) {
					continue
				}
				s.retries++
				s.sentAt = now
				c.stack.stats.Retransmits.Add(1)
				c.queueSegmentLocked(s.flags, s.seq, c.rcvNxt, s.data)
				resend++
			}
			if resend == 0 {
				s := c.unacked[0]
				s.retries++
				s.sentAt = now
				c.stack.stats.Retransmits.Add(1)
				c.queueSegmentLocked(s.flags, s.seq, c.rcvNxt, s.data)
			}
			c.stack.stats.Recovered.Add(1)
			c.emit(traceLevelInfo, "tcp.conn.recover",
				traceStr("reason", "rto"),
				traceStr("local", c.local.String()),
				traceStr("remote", c.remote.String()),
				traceInt("resend", int64(resend)),
				traceInt("rto_ns", c.rto),
			)
			c.rto = minInt64(c.rto*2, int64(c.stack.cfg.MaxRTO))
		}
		return
	}
	if len(c.writeBuf)-c.writeOff > 0 && c.sendWindowLocked() == 0 {
		if c.persistAt == 0 {
			c.persistAt = now + c.rto
		}
		if now >= c.persistAt {
			// Zero-window probe: send one byte beyond the peer's window
			// without advancing sndNxt so a closed window can reopen.
			c.queueSegmentLocked(flagACK, c.sndNxt, c.rcvNxt, c.writeBuf[c.writeOff:c.writeOff+1])
			c.persistAt = now + c.rto
		}
	}
}

func (c *conn) inject(seg tcpSegment, now int64) {
	c.mu.Lock()
	defer c.unlockAndFlush()

	if c.state == StateClosed {
		return
	}
	c.touchLocked(now)
	if seg.has(flagRST) {
		c.abortLocked(ErrReset, false)
		return
	}
	switch c.state {
	case StateSynSent:
		if !c.handleSynSentLocked(seg, now) {
			return
		}
		if len(seg.data) > 0 {
			c.handleDataLocked(seg.seq+1, seg.data, now)
		}
		if seg.has(flagFIN) {
			c.handleFINLocked(seg.seq+1+uint32(len(seg.data)), now)
		}
		if !c.reset {
			c.flushLocked(now)
		}
		return
	case StateSynRecv:
		if !c.handleSynRecvLocked(seg, now) {
			return
		}
		if len(seg.data) > 0 {
			c.handleDataLocked(seg.seq, seg.data, now)
		}
		if seg.has(flagFIN) {
			c.handleFINLocked(seg.seq+uint32(len(seg.data)), now)
		}
		if !c.reset {
			c.flushLocked(now)
		}
		return
	case StateTimeWait:
		c.handleTimeWaitLocked(seg, now)
		return
	}
	if c.state == StateClosed {
		return
	}
	if seg.has(flagSYN) {
		// A stray SYN on an established connection: re-ACK and ignore it.
		c.queueAckLocked()
		return
	}
	if seg.has(flagACK) {
		c.handleAckLocked(seg, now)
		if c.reset || c.state == StateClosed {
			return
		}
	}
	if len(seg.data) > 0 {
		c.handleDataLocked(seg.seq, seg.data, now)
	}
	if seg.has(flagFIN) {
		c.handleFINLocked(seg.seq+uint32(len(seg.data)), now)
	}
	if !c.reset {
		c.flushLocked(now)
	}
}

// handleSynSentLocked processes a segment while the active opener waits for
// SYN-ACK. It returns true once the handshake completes and the ACK has been
// consumed; the caller then handles any payload or FIN in the same segment.
func (c *conn) handleSynSentLocked(seg tcpSegment, now int64) bool {
	if !seg.has(flagSYN) {
		// A bare ACK or data during SYN_SENT is not valid for a client.
		return false
	}
	if !seg.has(flagACK) || seg.ack != c.sndNxt {
		c.abortLocked(ErrHandshake, true)
		return false
	}
	c.applyPeerOptionsLocked(seg)
	c.sackOK = seg.sackOK
	c.sndUna = seg.ack
	c.trimUnackedLocked(seg.ack)
	c.sndNxt = seg.ack
	c.rcvNxt = seg.seq + 1
	c.state = StateEstablished
	c.cwnd = initialCwnd(c.sndMSS)
	c.sndWnd = uint32(seg.window) << c.sndWndScale
	c.signalDialLocked(nil)
	c.stack.stats.Dialed.Add(1)
	c.queueAckLocked()
	c.emit(traceLevelInfo, "tcp.conn.open",
		traceStr("role", "active"),
		traceStr("local", c.local.String()),
		traceStr("remote", c.remote.String()),
		traceInt("mss", int64(c.sndMSS)),
	)
	return true
}

// handleSynRecvLocked processes a segment while the passive opener waits for
// the third handshake ACK. It returns true only after the connection becomes
// established and the ACK has been consumed.
func (c *conn) handleSynRecvLocked(seg tcpSegment, now int64) bool {
	if seg.has(flagSYN) {
		c.retransmitSynAckLocked(now)
		return false
	}
	if !seg.has(flagACK) || seg.ack != c.sndNxt {
		c.retransmitSynAckLocked(now)
		return false
	}
	c.sndUna = seg.ack
	c.trimUnackedLocked(seg.ack)
	c.sndNxt = seg.ack
	c.sndWnd = uint32(seg.window) << c.sndWndScale
	c.state = StateEstablished
	c.cwnd = initialCwnd(c.sndMSS)
	if !c.acceptLocked() {
		return false
	}
	return true
}

func (c *conn) retransmitSynAckLocked(now int64) {
	if len(c.unacked) > 0 {
		c.retransmitLocked(c.unacked[0], now)
		return
	}
	c.queueSegmentLocked(flagSYN|flagACK, c.iss, c.rcvNxt, nil)
}

func (c *conn) applyPeerOptionsLocked(seg tcpSegment) {
	if seg.mss > 0 {
		c.sndMSS = minInt(seg.mss, c.advMSS)
		if c.sndMSS < 64 {
			c.sndMSS = 64
		}
	}
	if seg.wscale >= 0 {
		c.sndWndScale = uint8(seg.wscale)
	} else {
		c.sndWndScale = 0
	}
}

func (c *conn) acceptLocked() bool {
	if c.accepted {
		return true
	}
	c.accepted = true
	if c.ln != nil && c.ln.enqueue(c) {
		c.stack.stats.Accepted.Add(1)
		c.emit(traceLevelInfo, "tcp.conn.open",
			traceStr("role", "passive"),
			traceStr("local", c.local.String()),
			traceStr("remote", c.remote.String()),
			traceInt("mss", int64(c.sndMSS)),
		)
		return true
	}
	c.abortLocked(ErrBacklogFull, true)
	return false
}

func (c *conn) handleAckLocked(seg tcpSegment, now int64) {
	ack := seg.ack
	if seqAfter(ack, c.sndNxt) || seqLT(ack, c.sndUna) {
		return
	}
	c.recordSACKLocked(seg.sackBlocks)
	oldUna := c.sndUna
	if seqAfter(ack, c.sndUna) {
		if len(c.unacked) > 0 && c.unacked[0].retries == 0 && c.unacked[0].sentAt > 0 {
			c.updateRTOLocked(now - c.unacked[0].sentAt)
		}
		acked := int(ack - oldUna)
		c.sndUna = ack
		c.trimUnackedLocked(ack)
		c.trimSACKLocked(ack)
		if c.cwnd < c.ssthresh {
			c.cwnd += acked // slow start
		} else if c.cwnd > 0 {
			c.cwnd += c.sndMSS * acked / c.cwnd // congestion avoidance
		}
		c.cwnd = minInt(c.cwnd, c.stack.cfg.MaxCwnd)
		c.dupAcks = 0
		c.cond.Broadcast()
	} else if ack == c.sndUna && len(seg.data) == 0 && !seg.has(flagSYN) && !seg.has(flagFIN) {
		c.dupAcks++
		if c.dupAcks == 3 && len(c.unacked) > 0 && c.state == StateEstablished {
			c.ssthresh = maxInt(c.cwnd/2, 2*c.sndMSS)
			c.cwnd = c.ssthresh
			segToSend := c.nextUnackedLocked()
			if segToSend == nil {
				segToSend = c.unacked[0]
			}
			c.stack.stats.Recovered.Add(1)
			c.emit(traceLevelInfo, "tcp.conn.recover",
				traceStr("reason", "fast_retransmit"),
				traceStr("local", c.local.String()),
				traceStr("remote", c.remote.String()),
				traceInt("dup_acks", int64(c.dupAcks)),
			)
			c.retransmitLocked(segToSend, now)
		}
	}
	c.sndWnd = uint32(seg.window) << c.sndWndScale
	c.ackTransitionsLocked(now)
}

func (c *conn) updateRTOLocked(sample int64) {
	if sample <= 0 {
		return
	}
	if c.srtt == 0 {
		c.srtt = sample
		c.rttvar = sample / 2
	} else {
		delta := c.srtt - sample
		if delta < 0 {
			delta = -delta
		}
		c.rttvar = (3*c.rttvar + delta) / 4
		c.srtt = (7*c.srtt + sample) / 8
	}
	rto := c.srtt + 4*c.rttvar
	rto = maxInt64(rto, int64(c.stack.cfg.MinRTO))
	rto = minInt64(rto, int64(c.stack.cfg.MaxRTO))
	c.rto = rto
}

func (c *conn) trimUnackedLocked(ack uint32) {
	out := c.unacked[:0]
	for _, seg := range c.unacked {
		end := seg.seq + seg.seqLen()
		if seqLEQ(end, ack) {
			c.releaseOutSegLocked(seg)
			continue
		}
		if seqLT(seg.seq, ack) && seg.flags&(flagSYN|flagFIN) == 0 {
			skip := int(ack - seg.seq)
			if skip < len(seg.data) {
				seg.data = seg.data[skip:]
				seg.seq = ack
				out = append(out, seg)
			} else {
				c.releaseOutSegLocked(seg)
			}
			continue
		}
		out = append(out, seg)
	}
	c.unacked = out
	// All buffered bytes have been acknowledged and no segment references the
	// buffer any more, so rewind it for reuse instead of allocating.
	if len(c.unacked) == 0 && c.writeOff == len(c.writeBuf) {
		c.writeBuf = c.writeBuf[:0]
		c.writeOff = 0
	}
}

// recordSACKLocked merges newly received selective-ACK ranges into the send
// scoreboard, clipping them to the outstanding sequence space.
func (c *conn) recordSACKLocked(blocks []sackBlock) {
	if len(blocks) == 0 {
		return
	}
	for _, b := range blocks {
		if seqLEQ(b.end, c.sndUna) || seqAfter(b.start, c.sndNxt) {
			continue
		}
		if seqLT(b.start, c.sndUna) {
			b.start = c.sndUna
		}
		if seqAfter(b.end, c.sndNxt) {
			b.end = c.sndNxt
		}
		if !seqLT(b.start, b.end) {
			continue
		}
		c.sacked = append(c.sacked, b)
	}
	if len(c.sacked) < 2 {
		return
	}
	sort.Slice(c.sacked, func(i, j int) bool { return seqLT(c.sacked[i].start, c.sacked[j].start) })
	out := c.sacked[:1]
	for _, b := range c.sacked[1:] {
		last := &out[len(out)-1]
		if seqLEQ(b.start, last.end) {
			if seqAfter(b.end, last.end) {
				last.end = b.end
			}
			continue
		}
		out = append(out, b)
	}
	c.sacked = out
}

// trimSACKLocked drops scoreboard ranges covered by a cumulative ACK.
func (c *conn) trimSACKLocked(ack uint32) {
	out := c.sacked[:0]
	for _, b := range c.sacked {
		if seqLEQ(b.end, ack) {
			continue
		}
		if seqLT(b.start, ack) {
			b.start = ack
		}
		if seqLT(b.start, b.end) {
			out = append(out, b)
		}
	}
	c.sacked = out
}

// sackCoveredLocked reports whether [seq, seq+n) is fully SACKed.
func (c *conn) sackCoveredLocked(seq, n uint32) bool {
	end := seq + n
	for _, b := range c.sacked {
		if seqLEQ(b.start, seq) && seqLEQ(end, b.end) {
			return true
		}
	}
	return false
}

// nextUnackedLocked returns the oldest segment that still needs transmission.
// Segments already covered by SACK are skipped so only the true hole is sent.
func (c *conn) nextUnackedLocked() *outSeg {
	for _, s := range c.unacked {
		if len(s.data) > 0 && c.sackCoveredLocked(s.seq, uint32(len(s.data))) {
			continue
		}
		return s
	}
	return nil
}

func (c *conn) ackTransitionsLocked(now int64) {
	switch c.state {
	case StateFinWait1:
		if c.finAckedLocked() {
			if c.peerFIN {
				c.enterTimeWaitLocked(now)
			} else {
				c.state = StateFinWait2
			}
		}
	case StateClosing:
		if c.finAckedLocked() {
			c.enterTimeWaitLocked(now)
		}
	case StateLastAck:
		if c.finAckedLocked() {
			c.finishLocked(nil, false)
		}
	}
}

func (c *conn) handleDataLocked(seq uint32, data []byte, now int64) {
	if len(data) == 0 {
		return
	}
	if seqLT(seq, c.rcvNxt) {
		skip := int(c.rcvNxt - seq)
		if skip >= len(data) {
			c.queueAckLocked()
			return
		}
		data = data[skip:]
		seq = c.rcvNxt
	}
	avail := c.recvCap - c.recvBufferedLocked()
	if avail < 0 {
		avail = 0
	}
	if seqAfter(seq, c.rcvNxt) {
		if int(seqDiff(seq, c.rcvNxt)) > c.recvCap {
			c.queueAckLocked()
			return
		}
		if len(data) > avail {
			data = data[:avail]
		}
		if len(data) > 0 {
			c.storeOOOLocked(seq, data)
		}
		c.queueAckLocked()
		return
	}
	if len(data) > avail {
		data = data[:avail]
	}
	if len(data) == 0 {
		c.queueAckLocked()
		return
	}
	c.recvBuf = append(c.recvBuf, data...)
	c.rcvNxt += uint32(len(data))
	c.drainOOOLocked(now)
	c.queueAckLocked()
	c.cond.Broadcast()
}

func (c *conn) storeOOOLocked(seq uint32, data []byte) {
	c.ooo = append(c.ooo, oooChunk{seq: seq, data: append([]byte(nil), data...)})
	sort.Slice(c.ooo, func(i, j int) bool { return seqLT(c.ooo[i].seq, c.ooo[j].seq) })
	out := c.ooo[:0]
	for _, ch := range c.ooo {
		if len(out) == 0 {
			out = append(out, ch)
			continue
		}
		last := &out[len(out)-1]
		lastEnd := last.seq + uint32(len(last.data))
		chEnd := ch.seq + uint32(len(ch.data))
		if seqLEQ(ch.seq, lastEnd) {
			if seqAfter(chEnd, lastEnd) {
				skip := int(lastEnd - ch.seq)
				if skip < len(ch.data) {
					last.data = append(last.data, ch.data[skip:]...)
				}
			}
			continue
		}
		out = append(out, ch)
	}
	c.ooo = out
	c.oooBytes = 0
	for _, ch := range c.ooo {
		c.oooBytes += len(ch.data)
	}
}

func (c *conn) drainOOOLocked(now int64) {
	for len(c.ooo) > 0 {
		ch := &c.ooo[0]
		chEnd := ch.seq + uint32(len(ch.data))
		if seqLEQ(chEnd, c.rcvNxt) {
			c.oooBytes -= len(ch.data)
			c.ooo = c.ooo[1:]
			continue
		}
		if seqLEQ(ch.seq, c.rcvNxt) {
			skip := int(c.rcvNxt - ch.seq)
			if skip < len(ch.data) {
				c.recvBuf = append(c.recvBuf, ch.data[skip:]...)
				c.rcvNxt = chEnd
			}
			c.oooBytes -= len(ch.data)
			c.ooo = c.ooo[1:]
			continue
		}
		break
	}
	if c.finPending && c.rcvNxt == c.finPendingSeq {
		c.acceptFINLocked(c.finPendingSeq, now)
	}
}

func (c *conn) handleFINLocked(finSeq uint32, now int64) {
	if seqLT(finSeq, c.rcvNxt) {
		c.queueAckLocked()
		if c.state == StateTimeWait {
			c.timeWaitUntil = now + int64(c.stack.cfg.TimeWait)
		}
		return
	}
	if seqAfter(finSeq, c.rcvNxt) {
		c.finPending = true
		c.finPendingSeq = finSeq
		c.queueAckLocked()
		return
	}
	c.acceptFINLocked(finSeq, now)
}

func (c *conn) acceptFINLocked(finSeq uint32, now int64) {
	if c.peerFIN {
		c.queueAckLocked()
		return
	}
	c.peerFIN = true
	c.peerFINSeq = finSeq
	c.rcvNxt = finSeq + 1
	c.finPending = false
	c.queueAckLocked()
	c.cond.Broadcast()
	switch c.state {
	case StateEstablished:
		c.state = StateCloseWait
	case StateFinWait1:
		if c.finAckedLocked() {
			c.enterTimeWaitLocked(now)
		} else {
			c.state = StateClosing
		}
	case StateFinWait2:
		c.enterTimeWaitLocked(now)
	case StateTimeWait:
		c.timeWaitUntil = now + int64(c.stack.cfg.TimeWait)
	}
}

func (c *conn) enterTimeWaitLocked(now int64) {
	c.state = StateTimeWait
	c.timeWaitUntil = now + int64(c.stack.cfg.TimeWait)
	c.writeBuf = nil
	c.writeOff = 0
	c.cond.Broadcast()
}

func (c *conn) handleTimeWaitLocked(seg tcpSegment, now int64) {
	if seg.has(flagFIN) {
		c.queueAckLocked()
		c.timeWaitUntil = now + int64(c.stack.cfg.TimeWait)
	}
}

func (c *conn) abortLocked(err error, sendRST bool) {
	if c.state == StateClosed {
		return
	}
	handshake := c.state == StateSynSent || c.state == StateSynRecv
	if sendRST {
		c.stack.stats.Resets.Add(1)
		c.queueSegmentLocked(flagRST|flagACK, c.sndNxt, c.rcvNxt, nil)
	}
	c.finishLocked(err, false)
	if handshake {
		c.stack.stats.HandshakeErr.Add(1)
	}
}

func (c *conn) finishLocked(err error, _ bool) {
	if c.state == StateClosed {
		return
	}
	prev := c.state
	c.reset = true
	c.state = StateClosed
	if c.err == nil && err != nil {
		c.err = err
	}
	c.writeBuf = nil
	c.writeOff = 0
	c.unacked = nil
	c.freeSegs = nil
	c.sacked = nil
	c.ooo = nil
	c.oooBytes = 0
	c.recvBuf = nil
	c.recvOff = 0
	c.cond.Broadcast()
	c.signalDialLocked(err)
	c.stack.removeConn(c)
	reason := "normal"
	if err != nil {
		reason = err.Error()
	}
	c.emit(traceLevelInfo, "tcp.conn.close",
		traceStr("local", c.local.String()),
		traceStr("remote", c.remote.String()),
		traceStr("state", prev.String()),
		traceStr("reason", reason),
	)
}

func (c *conn) errLocked() error {
	if c.err != nil {
		return c.err
	}
	if c.reset {
		return ErrReset
	}
	return ErrClosed
}

func (c *conn) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.unlockAndFlush()
	c.touchLocked(c.now())

	if len(p) == 0 {
		return 0, nil
	}
	for {
		if c.reset {
			return 0, c.errLocked()
		}
		if len(c.recvBuf) > c.recvOff {
			n := copy(p, c.recvBuf[c.recvOff:])
			c.recvOff += n
			if c.recvOff == len(c.recvBuf) {
				if cap(c.recvBuf) <= maxRecvReuse {
					c.recvBuf = c.recvBuf[:0]
				} else {
					c.recvBuf = nil
				}
				c.recvOff = 0
			}
			c.windowUpdateLocked()
			return n, nil
		}
		if c.peerFIN {
			return 0, io.EOF
		}
		if c.readClosed {
			return 0, ErrClosed
		}
		if !c.readDeadline.IsZero() && !time.Now().Before(c.readDeadline) {
			return 0, os.ErrDeadlineExceeded
		}
		c.cond.Wait()
	}
}

func (c *conn) windowUpdateLocked() {
	win := c.advertisedWindowLocked()
	if win == c.lastWin {
		return
	}
	grown := (int(win) - int(c.lastWin)) << c.ourWScale
	if c.lastWin == 0 || grown >= c.sndMSS {
		c.queueAckLocked()
	}
}

func (c *conn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.unlockAndFlush()
	c.touchLocked(c.now())

	total := 0
	for len(p) > 0 {
		if c.reset {
			return total, c.errLocked()
		}
		if c.writeClosed {
			return total, ErrClosed
		}
		if !c.writeDeadline.IsZero() && !time.Now().Before(c.writeDeadline) {
			return total, os.ErrDeadlineExceeded
		}
		space := c.stack.cfg.SendBuffer - c.sendBufferedLocked()
		if space <= 0 {
			// Put already-queued segments on the wire before sleeping. The
			// sink is never called with the connection lock held, so release
			// it, flush, then re-check under the lock before waiting. This
			// avoids a self-deadlock when Write itself filled the send buffer
			// and no timer tick happens to flush it.
			c.mu.Unlock()
			c.flushOut()
			c.mu.Lock()
			if c.stack.cfg.SendBuffer-c.sendBufferedLocked() <= 0 {
				c.cond.Wait()
			}
			continue
		}
		n := minInt(space, len(p))
		c.writeBuf = append(c.writeBuf, p[:n]...)
		total += n
		p = p[n:]
		c.flushLocked(c.now())
	}
	c.compactWriteBufLocked()
	return total, nil
}

// beginShutdown starts a graceful close driven by Engine.Close. It returns
// true when the connection was established (or half-closed) and a FIN was
// queued, so the caller can count it as gracefully drained. Handshakes are
// aborted immediately because there is no peer-visible stream to drain.
func (c *conn) beginShutdown(now int64) bool {
	c.mu.Lock()
	defer c.unlockAndFlush()

	switch c.state {
	case StateClosed:
		return false
	case StateTimeWait:
		// TIME_WAIT protects the peer from stale segments; on shutdown there
		// is nothing left to drain, so reap it without a RST.
		c.finishLocked(nil, false)
		return false
	case StateSynSent, StateSynRecv:
		c.abortLocked(ErrClosed, true)
		return false
	case StateFinWait1, StateFinWait2, StateClosing, StateLastAck:
		// A FIN is already outstanding and only a peer ACK/FIN can advance
		// the state machine. Do not delay shutdown for a peer that may be gone.
		c.finishLocked(nil, false)
		return false
	}
	c.readClosed = true
	c.writeClosed = true
	switch c.state {
	case StateEstablished:
		c.finQueued = true
		c.state = StateFinWait1
	case StateCloseWait:
		c.finQueued = true
		c.state = StateLastAck
	default:
		// Already closing; make sure the FIN is on the wire.
		c.finQueued = true
	}
	c.flushLocked(now)
	c.cond.Broadcast()
	return true
}

func (c *conn) Close() error {
	c.mu.Lock()
	defer c.unlockAndFlush()

	if c.state == StateClosed {
		return nil
	}
	c.readClosed = true
	c.writeClosed = true
	now := c.now()
	switch c.state {
	case StateSynSent, StateSynRecv:
		c.abortLocked(ErrClosed, true)
		return nil
	case StateEstablished:
		c.finQueued = true
		c.state = StateFinWait1
	case StateCloseWait:
		c.finQueued = true
		c.state = StateLastAck
	case StateTimeWait:
		return nil
	default:
		c.finQueued = true
	}
	c.flushLocked(now)
	c.cond.Broadcast()
	return nil
}

func (c *conn) CloseRead() error {
	c.mu.Lock()
	c.readClosed = true
	c.cond.Broadcast()
	c.mu.Unlock()
	return nil
}

func (c *conn) CloseWrite() error {
	c.mu.Lock()
	defer c.unlockAndFlush()

	if c.writeClosed {
		return nil
	}
	c.writeClosed = true
	now := c.now()
	switch c.state {
	case StateEstablished:
		c.finQueued = true
		c.state = StateFinWait1
	case StateCloseWait:
		c.finQueued = true
		c.state = StateLastAck
	case StateSynSent, StateSynRecv:
		c.abortLocked(ErrClosed, true)
		return nil
	case StateClosed:
		return nil
	default:
		c.finQueued = true
	}
	c.flushLocked(now)
	c.cond.Broadcast()
	return nil
}

func (c *conn) LocalAddr() netip.AddrPort  { return c.local }
func (c *conn) RemoteAddr() netip.AddrPort { return c.remote }

func (c *conn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readDeadline = t
	c.writeDeadline = t
	if c.deadlineTimer != nil {
		c.deadlineTimer.Stop()
		c.deadlineTimer = nil
	}
	if t.IsZero() {
		c.cond.Broadcast()
		return nil
	}
	d := time.Until(t)
	if d <= 0 {
		c.cond.Broadcast()
		return nil
	}
	c.deadlineTimer = time.AfterFunc(d, func() {
		c.mu.Lock()
		c.cond.Broadcast()
		c.mu.Unlock()
	})
	return nil
}
