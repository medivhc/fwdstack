//go:build !linux && !android && !windows

package tunio

import "errors"

func openDevice(Config) (Device, error) {
	return nil, errors.New("tunio: TUN devices are implemented on Linux, Windows (Wintun) and Android (VpnService fd) only")
}

func openFromFD(int, string) (Device, error) {
	return nil, errors.New("tunio: TUN devices are implemented on Linux, Windows (Wintun) and Android (VpnService fd) only")
}
