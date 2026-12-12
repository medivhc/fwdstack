//go:build windows

package tunio

import (
	"errors"
	"fmt"
	"os"

	"github.com/medivhc/fwdstack/internal/tunio/tundev"
	"github.com/medivhc/fwdstack/internal/wintun"
)

func openDevice(cfg Config) (Device, error) {
	if cfg.MultiQueue {
		return nil, errors.New("tunio: multi-queue Wintun sessions are not supported in the MVP")
	}
	if cfg.VnetHdr {
		return nil, errors.New("tunio: Wintun is packet-oriented and does not expose IFF_VNET_HDR")
	}
	if cfg.MTU < 0 {
		return nil, fmt.Errorf("tunio: invalid MTU %d", cfg.MTU)
	}
	dllPath := cfg.DLLPath
	if dllPath == "" {
		dllPath = os.Getenv("FWDSTACK_WINTUN_DLL")
	}
	adapter, err := wintun.Open(wintun.Config{
		Name:         cfg.Name,
		TunnelType:   cfg.TunnelType,
		DLLPath:      dllPath,
		RingCapacity: cfg.RingCapacity,
		MTU:          cfg.MTU,
	})
	if err != nil {
		return nil, fmt.Errorf("tunio: open wintun adapter: %w", err)
	}
	return tundev.New(adapter, tundev.Options{EmitUp: true}), nil
}

func openFromFD(int, string) (Device, error) {
	return nil, errors.New("tunio: Windows uses Wintun; FromFD is not supported")
}
