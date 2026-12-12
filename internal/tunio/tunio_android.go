//go:build android

package tunio

import (
	"errors"
	"fmt"

	"github.com/medivhc/fwdstack/internal/tunio/tundev"
)

const defaultAndroidMTU = 1500

// VpnDevice is an Android VpnService fd-backed device. ReplaceFD swaps the fd
// after the service re-establishes the tunnel while keeping the Device and its
// event channel stable for the forwarding loops.
type VpnDevice struct {
	*tundev.PacketDevice
	fd *tundev.FD
}

// FromVpnService wraps the fd returned by VpnService.establish. The app owns
// routing, DNS, protect() and service lifecycle; fwdstack only reads and writes
// complete IP packets on the fd.
func FromVpnService(fd int, cfg Config) (Device, error) {
	if cfg.MultiQueue {
		return nil, errors.New("tunio: multi-queue VpnService fds are not supported")
	}
	if cfg.VnetHdr {
		return nil, errors.New("tunio: VpnService fds do not carry IFF_VNET_HDR frames")
	}
	if cfg.MTU < 0 {
		return nil, fmt.Errorf("tunio: invalid MTU %d", cfg.MTU)
	}
	mtu := cfg.MTU
	if mtu == 0 {
		mtu = defaultAndroidMTU
	}
	fdDev, err := tundev.NewFD(fd, cfg.Name, mtu)
	if err != nil {
		return nil, err
	}
	return &VpnDevice{
		PacketDevice: tundev.New(fdDev, tundev.Options{EmitUp: true}),
		fd:           fdDev,
	}, nil
}

// ReplaceFD swaps the VpnService descriptor on a device returned by
// FromVpnService.
func (d *VpnDevice) ReplaceFD(fd int) error { return d.fd.ReplaceFD(fd) }

func openDevice(Config) (Device, error) {
	return nil, errors.New("tunio: Android cannot create a TUN interface directly; use FromVpnService with the VpnService fd")
}

func openFromFD(fd int, name string) (Device, error) {
	return FromVpnService(fd, Config{Name: name})
}
