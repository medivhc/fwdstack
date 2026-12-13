//go:build !linux && !android && !windows

package tunio

import (
	"strings"
	"testing"
)

// TestContractUnsupportedPlatformDevice pins the macOS/other-platform adapter
// contract: there is no in-tree TUN backend, so Open and FromFD must return a
// descriptive error instead of panicking or silently returning a half-open
// device. It runs natively on macos-latest and is compiled (not executed) on
// Linux by scripts/cross-check.sh.
func TestContractUnsupportedPlatformDevice(t *testing.T) {
	cases := []struct {
		name string
		open func() (Device, error)
	}{
		{"Open", func() (Device, error) { return Open(Config{Name: "fwdst0", MTU: 1500}) }},
		{"FromFD", func() (Device, error) { return FromFD(3, "fwdst0") }},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			dev, err := tc.open()
			if dev != nil {
				t.Fatalf("%s returned a device on an unsupported platform", tc.name)
			}
			if err == nil {
				t.Fatalf("%s returned nil error on an unsupported platform", tc.name)
			}
			if !strings.Contains(err.Error(), "implemented on Linux, Windows") {
				t.Fatalf("%s error = %q, want the documented platform list", tc.name, err)
			}
		})
	}
}
