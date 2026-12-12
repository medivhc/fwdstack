// Package chaos provides deterministic fault injection for the fwdstack
// data-plane boundaries.
//
// The drills are intentionally library-level and clock-driven: a test can cut
// a link, replay a jitter schedule and simulate ENOSPC without root, network
// namespaces, packet loss randomness or real-time sleeps. They complement the
// real-TUN acceptance script and are the fast gate that runs on every commit.
package chaos

import (
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"github.com/medivhc/fwdstack/internal/tunio"
)

// ErrLinkDown is returned by Link.Write while the injected node is
// disconnected.
var ErrLinkDown = errors.New("chaos: link down")

// Clock is a manually advanced monotonic clock.
type Clock struct {
	mu sync.Mutex
	ns int64
}

// NewClock returns a clock at ns.
func NewClock(ns int64) *Clock { return &Clock{ns: ns} }

// Now returns the current nanosecond timestamp.
func (c *Clock) Now() int64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ns
}

// Advance moves the clock forward. Negative durations are ignored.
func (c *Clock) Advance(d time.Duration) {
	if c == nil || d <= 0 {
		return
	}
	c.mu.Lock()
	c.ns += int64(d)
	c.mu.Unlock()
}

type packet struct {
	data []byte
	sent int64
	due  int64
	seq  uint64
}

// Link is an in-memory tunio.Device with injectable disconnects and jitter.
// Read returns io.EOF while disconnected, matching the link-boundary contract.
type Link struct {
	name string
	mtu  int
	now  func() int64

	mu           sync.Mutex
	disconnected bool
	closed       bool
	pending      []packet
	nextSeq      uint64
	lastSeq      uint64
	haveLast     bool
	jitter       func(seq uint64) time.Duration
	delivered    uint64
	dropped      uint64
	reordered    uint64
	maxDelay     time.Duration

	events    chan tunio.Event
	closeOnce sync.Once
}

var _ tunio.Device = (*Link)(nil)

// NewLink returns a link named name. now is an injectable nanosecond clock;
// nil uses the real clock.
func NewLink(name string, mtu int, now func() int64) *Link {
	if now == nil {
		now = func() int64 { return time.Now().UnixNano() }
	}
	return &Link{
		name:   name,
		mtu:    mtu,
		now:    now,
		events: make(chan tunio.Event, 16),
	}
}

// Disconnect injects a node/link loss. In-flight packets are dropped and Reads
// return io.EOF until Reconnect.
func (l *Link) Disconnect() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if l.closed || l.disconnected {
		l.mu.Unlock()
		return
	}
	l.disconnected = true
	l.dropped += uint64(len(l.pending))
	l.pending = nil
	l.mu.Unlock()
	l.signal(tunio.EventDown)
}

// Reconnect restores the link.
func (l *Link) Reconnect() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if l.closed || !l.disconnected {
		l.mu.Unlock()
		return
	}
	l.disconnected = false
	l.mu.Unlock()
	l.signal(tunio.EventUp)
}

// SetJitter installs a deterministic per-packet delay function. nil removes
// jitter. The next sequence number is passed to fn.
func (l *Link) SetJitter(fn func(seq uint64) time.Duration) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.jitter = fn
	l.mu.Unlock()
}

// Down reports whether the link is disconnected.
func (l *Link) Down() bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.disconnected
}

// Pending returns the number of packets waiting for their delivery time.
func (l *Link) Pending() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.pending)
}

// Delivered returns the number of packets handed to Read.
func (l *Link) Delivered() uint64 {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.delivered
}

// Dropped returns the number of packets lost to disconnect or close.
func (l *Link) Dropped() uint64 {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.dropped
}

// Reordered returns the number of packets delivered out of sequence.
func (l *Link) Reordered() uint64 {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reordered
}

// MaxDelay returns the largest observed send-to-delivery delay.
func (l *Link) MaxDelay() time.Duration {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.maxDelay
}

// Write queues packets for delivery. While disconnected it returns
// ErrLinkDown without consuming the buffers. It never blocks.
func (l *Link) Write(bufs [][]byte, offset int) (int, error) {
	if l == nil {
		return 0, ErrLinkDown
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, os.ErrClosed
	}
	if l.disconnected {
		return 0, ErrLinkDown
	}
	for i, b := range bufs {
		if offset < 0 || offset > len(b) {
			return i, errors.New("chaos: invalid write offset")
		}
		now := l.now()
		delay := time.Duration(0)
		if l.jitter != nil {
			delay = l.jitter(l.nextSeq)
			if delay < 0 {
				delay = 0
			}
		}
		l.pending = append(l.pending, packet{
			data: append([]byte(nil), b[offset:]...),
			sent: now,
			due:  now + int64(delay),
			seq:  l.nextSeq,
		})
		l.nextSeq++
	}
	return len(bufs), nil
}

// Read delivers the earliest packet whose due time has arrived. It returns
// 0,nil when no packet is ready and io.EOF while disconnected.
func (l *Link) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	if l == nil {
		return 0, io.EOF
	}
	if len(bufs) == 0 {
		return 0, nil
	}
	if len(sizes) < len(bufs) || offset < 0 || offset > len(bufs[0]) {
		return 0, errors.New("chaos: invalid read buffers")
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, os.ErrClosed
	}
	if l.disconnected {
		return 0, io.EOF
	}
	now := l.now()
	best := -1
	for i := range l.pending {
		p := &l.pending[i]
		if p.due > now {
			continue
		}
		if best < 0 || p.due < l.pending[best].due {
			best = i
		}
	}
	if best < 0 {
		return 0, nil
	}
	p := l.pending[best]
	l.pending = append(l.pending[:best], l.pending[best+1:]...)
	if len(p.data) > len(bufs[0])-offset {
		l.pending = append(l.pending, p) // keep the packet pending
		return 0, io.ErrShortBuffer
	}
	copy(bufs[0][offset:], p.data)
	sizes[0] = len(p.data)
	l.delivered++
	if l.haveLast && p.seq < l.lastSeq {
		l.reordered++
	}
	l.lastSeq = p.seq
	l.haveLast = true
	if delay := time.Duration(now - p.sent); delay > l.maxDelay {
		l.maxDelay = delay
	}
	return 1, nil
}

// MTU implements tunio.Device.
func (l *Link) MTU() (int, error) { return l.mtu, nil }

// Name implements tunio.Device.
func (l *Link) Name() (string, error) { return l.name, nil }

// Events implements tunio.Device.
func (l *Link) Events() <-chan tunio.Event { return l.events }

// BatchSize implements tunio.Device.
func (l *Link) BatchSize() int { return 1 }

// Close implements tunio.Device.
func (l *Link) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	l.dropped += uint64(len(l.pending))
	l.pending = nil
	l.mu.Unlock()
	l.closeOnce.Do(func() { close(l.events) })
	return nil
}

func (l *Link) signal(ev tunio.Event) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	select {
	case l.events <- ev:
	default:
	}
}
