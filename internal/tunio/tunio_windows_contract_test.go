//go:build windows

package tunio

import (
	"strings"
	"testing"
)

// TestContractWindowsRejectsUnsupportedOptionsBeforeDLLLoad fixes the Windows
// adapter contract for options that are valid on other platforms but have no
// meaning for Wintun. These checks must fail before wintun.dll is loaded so a
// misconfigured deployment gets a deterministic config error even when the DLL
// is missing and the process is not elevated.
func TestContractWindowsRejectsUnsupportedOptionsBeforeDLLLoad(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
	}{
		{name: "multi-queue", cfg: Config{MultiQueue: true}},
		{name: "vnet-hdr", cfg: Config{VnetHdr: true}},
		{name: "negative-mtu", cfg: Config{MTU: -1}},
		{name: "mtu-below-wintun-minimum", cfg: Config{MTU: 100}},
		{name: "adapter-name-too-long", cfg: Config{Name: strings.Repeat("x", 129)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Open(tc.cfg); err == nil {
				t.Fatalf("Open(%+v) = nil error, want configuration rejection", tc.cfg)
			}
		})
	}
}

// TestContractWindowsFromFDIsExplicitlyUnsupported ensures Windows never
// accepts an Android/Linux fd path. The error must name the Wintun requirement
// so callers do not retry with another descriptor.
func TestContractWindowsFromFDIsExplicitlyUnsupported(t *testing.T) {
	_, err := FromFD(0, "fwdst0")
	if err == nil {
		t.Fatal("FromFD on Windows = nil, want explicit unsupported error")
	}
	if !strings.Contains(err.Error(), "Wintun") || !strings.Contains(err.Error(), "FromFD") {
		t.Fatalf("FromFD error = %q, want it to mention Wintun and FromFD", err)
	}
}
