// Package testutil provides deterministic packet, device and replay helpers
// for tests.
package testutil

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"sync"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// ErrBadPCAP reports an unsupported or malformed pcap file.
var ErrBadPCAP = errors.New("testutil: bad pcap")

// BuildIPv4UDP builds an IPv4 UDP packet fixture with a valid IPv4 header and
// UDP checksum.
func BuildIPv4UDP(src, dst netip.AddrPort, payload []byte) *pkt.Buffer {
	if !src.Addr().Is4() || !dst.Addr().Is4() {
		panic("testutil: BuildIPv4UDP requires IPv4 addresses")
	}
	total := 20 + 8 + len(payload)
	b := make([]byte, total)
	b[0] = 0x45
	binary.BigEndian.PutUint16(b[2:4], uint16(total))
	b[8] = 64
	b[9] = 17

	s4 := src.Addr().As4()
	d4 := dst.Addr().As4()
	copy(b[12:16], s4[:])
	copy(b[16:20], d4[:])

	binary.BigEndian.PutUint16(b[20:22], src.Port())
	binary.BigEndian.PutUint16(b[22:24], dst.Port())
	binary.BigEndian.PutUint16(b[24:26], uint16(8+len(payload)))
	copy(b[28:], payload)

	udpSum := pseudoHeaderSum(s4, d4, 17, 8+len(payload)) + checksumSum(b[20:])
	udpSum = fold(udpSum)
	udpChecksum := ^uint16(udpSum)
	if udpChecksum == 0 {
		udpChecksum = 0xffff
	}
	binary.BigEndian.PutUint16(b[26:28], udpChecksum)

	binary.BigEndian.PutUint16(b[10:12], ^uint16(fold(checksumSum(b[:20]))))
	return &pkt.Buffer{B: b, Len: total}
}

// Replay replays a pcap file without timing.
type Replay struct {
	f        *os.File
	order    binary.ByteOrder
	linkType uint32
	err      error
	closed   bool
}

// NewReplay opens a pcap file for replay.
func NewReplay(path string) (*Replay, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	var hdr [24]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("%w: global header: %v", ErrBadPCAP, err)
	}
	var order binary.ByteOrder
	switch binary.BigEndian.Uint32(hdr[:4]) {
	case 0xa1b2c3d4, 0xa1b23c4d:
		order = binary.BigEndian
	case 0xd4c3b2a1, 0x4d3cb2a1:
		order = binary.LittleEndian
	default:
		_ = f.Close()
		return nil, fmt.Errorf("%w: unknown magic %#x", ErrBadPCAP, binary.BigEndian.Uint32(hdr[:4]))
	}
	major := order.Uint16(hdr[4:6])
	if major != 2 {
		_ = f.Close()
		return nil, fmt.Errorf("%w: unsupported version %d", ErrBadPCAP, major)
	}
	r := &Replay{
		f:        f,
		order:    order,
		linkType: order.Uint32(hdr[20:24]),
	}
	switch r.linkType {
	case 0, 1, 12, 101, 113, 276:
	default:
		_ = f.Close()
		return nil, fmt.Errorf("%w: unsupported link type %d", ErrBadPCAP, r.linkType)
	}
	return r, nil
}

// Next returns the next network-layer packet. It returns false at EOF.
func (r *Replay) Next() (*pkt.Buffer, bool) {
	if r == nil || r.f == nil || r.closed || r.err != nil {
		return nil, false
	}
	for {
		var rec [16]byte
		_, err := io.ReadFull(r.f, rec[:])
		if err == io.EOF {
			return nil, false
		}
		if err != nil {
			r.err = fmt.Errorf("%w: packet header: %v", ErrBadPCAP, err)
			return nil, false
		}
		incl := r.order.Uint32(rec[8:12])
		if incl > 16<<20 {
			r.err = fmt.Errorf("%w: packet length %d", ErrBadPCAP, incl)
			return nil, false
		}
		frame := make([]byte, incl)
		if _, err := io.ReadFull(r.f, frame); err != nil {
			r.err = fmt.Errorf("%w: packet payload: %v", ErrBadPCAP, err)
			return nil, false
		}
		packet, ok := networkPayload(r.linkType, frame)
		if !ok {
			if packet == nil {
				continue // non-IP frame; skip it
			}
			r.err = fmt.Errorf("%w: unsupported link type %d", ErrBadPCAP, r.linkType)
			return nil, false
		}
		return &pkt.Buffer{B: packet, Len: len(packet)}, true
	}
}

// Err returns the first replay error, if any.
func (r *Replay) Err() error {
	if r == nil {
		return nil
	}
	return r.err
}

// Close closes the underlying pcap file.
func (r *Replay) Close() error {
	if r == nil || r.f == nil || r.closed {
		return nil
	}
	r.closed = true
	return r.f.Close()
}

// FakeDevice is an in-memory tunio.Device for tests.
type FakeDevice struct {
	mtu int

	mu       sync.Mutex
	inbound  [][]byte
	outbound [][]byte
	events   chan tunio.Event
	closed   bool
	once     sync.Once
}

// NewFakeDevice returns an in-memory device.
func NewFakeDevice(mtu int) *FakeDevice {
	return &FakeDevice{
		mtu:    mtu,
		events: make(chan tunio.Event, 8),
	}
}

var _ tunio.Device = (*FakeDevice)(nil)

// Inject queues a frame for the next Read call.
func (d *FakeDevice) Inject(p []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	d.inbound = append(d.inbound, append([]byte(nil), p...))
}

// Sent returns copies of frames written to the device.
func (d *FakeDevice) Sent() [][]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([][]byte, len(d.outbound))
	for i, p := range d.outbound {
		out[i] = append([]byte(nil), p...)
	}
	return out
}

// Read implements tunio.Device. It is non-blocking and returns 0,nil when no
// injected frame is pending.
func (d *FakeDevice) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return 0, os.ErrClosed
	}
	if len(bufs) == 0 {
		return 0, nil
	}
	if len(sizes) < len(bufs) || offset < 0 || offset > len(bufs[0]) {
		return 0, errors.New("testutil: invalid read buffers")
	}
	if len(d.inbound) == 0 {
		return 0, nil
	}
	p := d.inbound[0]
	copy(d.inbound, d.inbound[1:])
	d.inbound[len(d.inbound)-1] = nil
	d.inbound = d.inbound[:len(d.inbound)-1]
	if len(p) > len(bufs[0])-offset {
		return 0, io.ErrShortBuffer
	}
	copy(bufs[0][offset:], p)
	sizes[0] = len(p)
	return 1, nil
}

// Write implements tunio.Device.
func (d *FakeDevice) Write(bufs [][]byte, offset int) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return 0, os.ErrClosed
	}
	for i, b := range bufs {
		if offset < 0 || offset > len(b) {
			return i, errors.New("testutil: invalid write buffer")
		}
		d.outbound = append(d.outbound, append([]byte(nil), b[offset:]...))
	}
	return len(bufs), nil
}

// MTU implements tunio.Device.
func (d *FakeDevice) MTU() (int, error) { return d.mtu, nil }

// Name implements tunio.Device.
func (d *FakeDevice) Name() (string, error) { return "fake0", nil }

// Events implements tunio.Device.
func (d *FakeDevice) Events() <-chan tunio.Event { return d.events }

// BatchSize implements tunio.Device.
func (d *FakeDevice) BatchSize() int { return 1 }

// Close implements tunio.Device.
func (d *FakeDevice) Close() error {
	d.once.Do(func() {
		d.mu.Lock()
		d.closed = true
		d.inbound = nil
		d.mu.Unlock()
		close(d.events)
	})
	return nil
}

func networkPayload(linkType uint32, frame []byte) ([]byte, bool) {
	switch linkType {
	case 12, 101: // DLT_RAW / LINKTYPE_RAW
		if isIP(frame) {
			return frame, true
		}
		return nil, false
	case 1: // Ethernet
		if len(frame) < 14 {
			return nil, false
		}
		off := 14
		etype := binary.BigEndian.Uint16(frame[12:14])
		for etype == 0x8100 || etype == 0x88a8 {
			if len(frame) < off+4 {
				return nil, false
			}
			etype = binary.BigEndian.Uint16(frame[off+2 : off+4])
			off += 4
		}
		if etype != 0x0800 && etype != 0x86dd {
			return nil, false
		}
		return frame[off:], true
	case 0: // BSD loopback/null
		if len(frame) < 4 {
			return nil, false
		}
		return frame[4:], isIP(frame[4:])
	case 113: // Linux cooked capture v1
		if len(frame) < 16 {
			return nil, false
		}
		etype := binary.BigEndian.Uint16(frame[14:16])
		if etype != 0x0800 && etype != 0x86dd {
			return nil, false
		}
		return frame[16:], true
	case 276: // Linux cooked capture v2
		if len(frame) < 20 {
			return nil, false
		}
		etype := binary.BigEndian.Uint16(frame[0:2])
		if etype != 0x0800 && etype != 0x86dd {
			return nil, false
		}
		return frame[20:], true
	default:
		return nil, false
	}
}

func isIP(b []byte) bool {
	if len(b) < 1 {
		return false
	}
	v := b[0] >> 4
	return v == 4 || v == 6
}

func pseudoHeaderSum(src, dst [4]byte, proto uint8, l4len int) uint32 {
	var sum uint32
	sum += uint32(binary.BigEndian.Uint16(src[0:2]))
	sum += uint32(binary.BigEndian.Uint16(src[2:4]))
	sum += uint32(binary.BigEndian.Uint16(dst[0:2]))
	sum += uint32(binary.BigEndian.Uint16(dst[2:4]))
	sum += uint32(proto)
	sum += uint32(l4len)
	return sum
}

func checksumSum(b []byte) uint32 {
	var sum uint32
	for len(b) >= 2 {
		sum += uint32(binary.BigEndian.Uint16(b[:2]))
		b = b[2:]
	}
	if len(b) == 1 {
		sum += uint32(b[0]) << 8
	}
	return sum
}

func fold(sum uint32) uint32 {
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return sum
}
