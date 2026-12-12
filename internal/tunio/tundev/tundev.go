// Package tundev provides the shared packet-oriented device wrapper used by
// platform-specific TUN backends.
//
// The backend contract is deliberately narrow: a backend reads exactly one
// link-layer-free IP packet per ReadPacket call and writes exactly one full IP
// packet per WritePacket call. The wrapper adds the batch-oriented
// tunio.Device shape (offsets, size slices, link events and idempotent Close)
// once, so the Linux TUN fd, Android VpnService fd and Windows Wintun adapters
// cannot drift apart in packet-boundary or lifecycle semantics.
package tundev

import (
	"errors"
	"io"
	"sync"
)

// Event reports link state changes.
type Event int

const (
	EventUp Event = 1 << iota
	EventDown
	EventMTUUpdate
)

// DefaultMaxPacket is the largest IPv4/IPv6 packet the wrapper will read. It
// includes the IPv4 maximum of 65535 bytes.
const DefaultMaxPacket = 65535

// ErrBadBuffer reports invalid batch arguments (sizes slice, offset or empty
// buffer list). It intentionally mirrors the Linux tunio contract.
var ErrBadBuffer = errors.New("tunio: invalid buffer arguments")

// Device is a batch-oriented L3 link device.
type Device interface {
	// Read reads a batch of packets. len(sizes) must be >= len(bufs).
	Read(bufs [][]byte, sizes []int, offset int) (n int, err error)
	// Write writes a batch of packets. bufs[i][offset:] is a full IP packet.
	Write(bufs [][]byte, offset int) (n int, err error)
	MTU() (int, error)
	Name() (string, error)
	Events() <-chan Event
	BatchSize() int
	Close() error
}

// Backend is the platform-specific single-packet device underneath a
// PacketDevice. Implementations must return exactly one complete IP packet
// from ReadPacket and accept exactly one complete IP packet in WritePacket.
// They must not expose Ethernet headers, virtio-net headers or Wintun ring
// framing to the caller.
type Backend interface {
	ReadPacket(dst []byte) (n int, err error)
	WritePacket(pkt []byte) error
	MTU() (int, error)
	Name() (string, error)
	Close() error
}

// Options controls the shared wrapper.
type Options struct {
	// MaxPacket bounds the internal read scratch buffer. Zero uses
	// DefaultMaxPacket.
	MaxPacket int
	// EventBuffer is the link event channel capacity. Zero uses 8.
	EventBuffer int
	// EmitUp emits EventUp when the device is created. fd-backed devices have
	// no kernel link event source, so callers normally want this true.
	EmitUp bool
}

// PacketDevice adapts a single-packet Backend to tunio.Device.
type PacketDevice struct {
	backend Backend
	events  chan Event
	done    chan struct{}

	readMu  sync.Mutex
	readBuf []byte

	eventMu   sync.RWMutex
	closeOnce sync.Once
	closeErr  error
}

// New wraps backend. It panics only when backend is nil, which is a programmer
// error rather than a recoverable runtime condition.
func New(backend Backend, opts Options) *PacketDevice {
	if backend == nil {
		panic("tundev: nil backend")
	}
	maxPacket := opts.MaxPacket
	if maxPacket <= 0 {
		maxPacket = DefaultMaxPacket
	}
	eventBuffer := opts.EventBuffer
	if eventBuffer <= 0 {
		eventBuffer = 8
	}
	d := &PacketDevice{
		backend: backend,
		events:  make(chan Event, eventBuffer),
		done:    make(chan struct{}),
		readBuf: make([]byte, maxPacket),
	}
	if opts.EmitUp {
		d.Emit(EventUp)
	}
	return d
}

// Read implements Device. One backend packet is returned per call; the
// wrapper enforces the offset, sizes and short-buffer contract before the
// packet can be mistaken for a truncated IP frame.
func (d *PacketDevice) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	if len(bufs) == 0 {
		return 0, nil
	}
	if len(sizes) < len(bufs) || offset < 0 || offset > len(bufs[0]) {
		return 0, ErrBadBuffer
	}

	d.readMu.Lock()
	defer d.readMu.Unlock()

	n, err := d.backend.ReadPacket(d.readBuf)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, io.ErrNoProgress
	}
	if n > len(bufs[0])-offset {
		return 0, io.ErrShortBuffer
	}
	copy(bufs[0][offset:], d.readBuf[:n])
	sizes[0] = n
	return 1, nil
}

// Write implements Device. Each non-empty buffer is one complete IP packet.
func (d *PacketDevice) Write(bufs [][]byte, offset int) (int, error) {
	for i, buf := range bufs {
		if offset < 0 || offset > len(buf) {
			return i, ErrBadBuffer
		}
		packet := buf[offset:]
		if len(packet) == 0 {
			continue
		}
		if err := d.backend.WritePacket(packet); err != nil {
			return i, err
		}
	}
	return len(bufs), nil
}

// MTU implements Device.
func (d *PacketDevice) MTU() (int, error) { return d.backend.MTU() }

// Name implements Device.
func (d *PacketDevice) Name() (string, error) { return d.backend.Name() }

// Events implements Device.
func (d *PacketDevice) Events() <-chan Event { return d.events }

// BatchSize implements Device. The shared wrapper is single-packet because all
// current backends are single-packet; a future batching backend can wrap it
// separately without changing this contract.
func (d *PacketDevice) BatchSize() int { return 1 }

// Emit publishes a link event without blocking the packet path.
func (d *PacketDevice) Emit(ev Event) {
	d.eventMu.RLock()
	defer d.eventMu.RUnlock()
	select {
	case <-d.done:
		return
	default:
	}
	select {
	case d.events <- ev:
	default:
	}
}

// Close closes the backend, emits EventDown and closes the event channel. It is
// safe to call more than once and from multiple goroutines.
func (d *PacketDevice) Close() error {
	d.closeOnce.Do(func() {
		d.eventMu.Lock()
		close(d.done)
		d.emitLocked(EventDown)
		d.closeErr = d.backend.Close()
		close(d.events)
		d.eventMu.Unlock()
	})
	return d.closeErr
}

func (d *PacketDevice) emitLocked(ev Event) {
	select {
	case d.events <- ev:
	default:
	}
}
