// Package tunio hides the concrete TUN device implementation behind a small
// batch-oriented interface.
package tunio

import "github.com/medivhc/fwdstack/internal/errs"

// Event reports link state changes.
type Event int

const (
	EventUp Event = 1 << iota
	EventDown
	EventMTUUpdate
)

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

// Config describes how to open a TUN device.
type Config struct {
	Name       string
	MTU        int
	MultiQueue bool // MVP false
	VnetHdr    bool // request IFF_VNET_HDR when supported
}

// Open opens a TUN device with the given configuration.
func Open(cfg Config) (Device, error) {
	return nil, errs.ErrNotImplemented
}

// FromFD wraps an existing TUN file descriptor (Android VpnService or tests).
func FromFD(fd int, name string) (Device, error) {
	return nil, errs.ErrNotImplemented
}
