//go:build !linux

package tunio

import "errors"

func openDevice(Config) (Device, error) {
	return nil, errors.New("tunio: TUN devices are only implemented on linux")
}

func openFromFD(int, string) (Device, error) {
	return nil, errors.New("tunio: TUN devices are only implemented on linux")
}
