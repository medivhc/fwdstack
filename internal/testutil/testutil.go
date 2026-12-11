// Package testutil provides deterministic packet, device and replay helpers
// for tests.
package testutil

import (
	"net/netip"

	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// BuildIPv4UDP builds an IPv4 UDP packet fixture.
func BuildIPv4UDP(src, dst netip.AddrPort, payload []byte) *pkt.Buffer {
	panic(errs.ErrNotImplemented)
}

// Replay replays a pcap file without timing.
type Replay struct {
	path string
}

// NewReplay opens a pcap file for replay.
func NewReplay(path string) (*Replay, error) {
	return nil, errs.ErrNotImplemented
}

// Next returns the next packet.
func (r *Replay) Next() (*pkt.Buffer, bool) { panic(errs.ErrNotImplemented) }

// FakeDevice is an in-memory tunio.Device for tests.
type FakeDevice struct {
	mtu int
}

// NewFakeDevice returns an in-memory device.
func NewFakeDevice(mtu int) *FakeDevice { return &FakeDevice{mtu: mtu} }

var _ tunio.Device = (*FakeDevice)(nil)

// Read implements tunio.Device.
func (d *FakeDevice) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	return 0, errs.ErrNotImplemented
}

// Write implements tunio.Device.
func (d *FakeDevice) Write(bufs [][]byte, offset int) (int, error) {
	return 0, errs.ErrNotImplemented
}

// MTU implements tunio.Device.
func (d *FakeDevice) MTU() (int, error) { return d.mtu, nil }

// Name implements tunio.Device.
func (d *FakeDevice) Name() (string, error) { return "fake0", nil }

// Events implements tunio.Device.
func (d *FakeDevice) Events() <-chan tunio.Event { return nil }

// BatchSize implements tunio.Device.
func (d *FakeDevice) BatchSize() int { return 1 }

// Close implements tunio.Device.
func (d *FakeDevice) Close() error { return nil }
