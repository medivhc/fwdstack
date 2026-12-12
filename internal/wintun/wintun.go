// Package wintun is a small cgo-free wrapper around the Wintun userspace TUN
// driver on Windows.
//
// Wintun exposes a packet ring rather than a byte-stream fd: every receive
// returns exactly one IP packet and every send must allocate and fill exactly
// one packet. The wrapper keeps that boundary explicit and shares the
// lifecycle/packet shape with the Android VpnService backend through
// internal/tunio/tundev.
package wintun

import (
	"errors"
	"fmt"

	"github.com/medivhc/fwdstack/internal/tunio/tundev"
)

// Adapter implements the shared packet backend contract used by tunio.
var _ tundev.Backend = (*Adapter)(nil)

const (
	// DefaultRingCapacity matches Wintun's recommended 4 MiB session ring.
	DefaultRingCapacity uint32 = 0x400000
	// MinRingCapacity and MaxRingCapacity are the Wintun API limits.
	MinRingCapacity uint32 = 0x20000
	MaxRingCapacity uint32 = 0x4000000

	// DefaultTunnelType is the adapter tunnel type reported to Windows.
	DefaultTunnelType = "fwdstack"
	// DefaultMTU is used when Config.MTU is zero.
	DefaultMTU = 1500

	// MinMTU and MaxMTU bound the configured adapter MTU.
	MinMTU = 576
	MaxMTU = 65535

	// MaxPacketSize is the largest IPv4/IPv6 packet Wintun can carry.
	MaxPacketSize = 0xFFFF
)

var (
	// ErrUnsupported is returned by the non-Windows stub.
	ErrUnsupported = errors.New("wintun: Wintun is only available on Windows")
	// ErrClosed is returned after the adapter has been closed.
	ErrClosed = errors.New("wintun: adapter is closed")
	// ErrEmptyPacket is returned when a zero-length packet is written.
	ErrEmptyPacket = errors.New("wintun: empty packet")
	// ErrPacketTooLarge is returned for packets larger than 65535 bytes.
	ErrPacketTooLarge = errors.New("wintun: packet exceeds 65535 bytes")
)

// Config describes a Wintun adapter/session.
type Config struct {
	// Name is the adapter name shown by Windows (for example "fwdst0").
	Name string
	// TunnelType is reported to Windows; it does not affect packet handling.
	TunnelType string
	// DLLPath overrides the wintun.dll search path. An empty value loads
	// "wintun.dll" from the normal DLL search path (normally the directory
	// containing the executable).
	DLLPath string
	// RingCapacity is the session ring size in bytes. Zero uses 4 MiB.
	RingCapacity uint32
	// MTU is the stack MTU advertised through Device.MTU. Zero uses 1500.
	MTU int
}

// WithDefaults returns a copy with zero fields populated.
func (c Config) WithDefaults() Config {
	if c.Name == "" {
		c.Name = "fwdst0"
	}
	if c.TunnelType == "" {
		c.TunnelType = DefaultTunnelType
	}
	if c.RingCapacity == 0 {
		c.RingCapacity = DefaultRingCapacity
	}
	if c.MTU == 0 {
		c.MTU = DefaultMTU
	}
	return c
}

// Validate checks a configuration after defaults are applied.
func (c Config) Validate() error {
	c = c.WithDefaults()
	if len(c.Name) > 128 {
		return fmt.Errorf("wintun: adapter name is too long (%d bytes, limit 128)", len(c.Name))
	}
	if c.MTU < MinMTU || c.MTU > MaxMTU {
		return fmt.Errorf("wintun: invalid MTU %d (want %d..%d)", c.MTU, MinMTU, MaxMTU)
	}
	if err := ValidateRingCapacity(c.RingCapacity); err != nil {
		return err
	}
	return nil
}

// ValidateRingCapacity checks Wintun's power-of-two and size limits.
func ValidateRingCapacity(capacity uint32) error {
	if capacity < MinRingCapacity || capacity > MaxRingCapacity {
		return fmt.Errorf("wintun: ring capacity %#x outside %#x..%#x", capacity, MinRingCapacity, MaxRingCapacity)
	}
	if capacity&(capacity-1) != 0 {
		return fmt.Errorf("wintun: ring capacity %#x is not a power of two", capacity)
	}
	return nil
}

// PacketSize validates the single-packet send contract.
func PacketSize(pkt []byte) (uint32, error) {
	if len(pkt) == 0 {
		return 0, ErrEmptyPacket
	}
	if len(pkt) > MaxPacketSize {
		return 0, ErrPacketTooLarge
	}
	return uint32(len(pkt)), nil
}
