// Package tunio hides the concrete TUN device implementation behind a small
// batch-oriented interface.
//
// Linux uses /dev/net/tun, Windows uses the Wintun DLL and Android accepts the
// fd returned by android.net.VpnService. All backends share the packet-boundary
// and lifecycle semantics in internal/tunio/tundev.
package tunio

import "github.com/medivhc/fwdstack/internal/tunio/tundev"

// Event reports link state changes.
type Event = tundev.Event

const (
	EventUp        = tundev.EventUp
	EventDown      = tundev.EventDown
	EventMTUUpdate = tundev.EventMTUUpdate
)

// Device is a batch-oriented L3 link device.
type Device = tundev.Device

// Config describes how to open a TUN device.
type Config struct {
	Name       string
	MTU        int
	MultiQueue bool // MVP false
	VnetHdr    bool // request IFF_VNET_HDR when supported (Linux only)

	// Windows/Wintun options. They are ignored on other platforms.
	TunnelType   string // adapter tunnel type, default "fwdstack"
	DLLPath      string // wintun.dll path; empty uses the DLL search path
	RingCapacity uint32 // packet ring size; zero uses 4 MiB

	// Android options. FromVpnService uses MTU and Name; Name defaults to
	// "vpnfd<fd>" and MTU defaults to 1500 when zero.
}

// Open opens a TUN device with the given configuration.
func Open(cfg Config) (Device, error) {
	return openDevice(cfg)
}

// FromFD wraps an existing TUN file descriptor (Android VpnService or tests).
// On Android prefer FromVpnService, which exposes lifecycle replacement.
func FromFD(fd int, name string) (Device, error) {
	return openFromFD(fd, name)
}
