//go:build windows

package platform

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestPlatformSmokeWindows pins the Windows fields reported by
// `fwdstack -platform-info`: Wintun is packet-oriented (no virtio-net header),
// adapter creation usually needs Administrator, and only os.Interrupt is
// delivered as a graceful shutdown request. It does not load wintun.dll.
func TestPlatformSmokeWindows(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvConfigDir, filepath.Join(dir, "config"))
	t.Setenv(EnvStateDir, filepath.Join(dir, "state"))

	info := Current()
	if info.GOOS != "windows" {
		t.Fatalf("GOOS = %q, want windows", info.GOOS)
	}
	if info.TUNBackend != "Wintun (wintun.dll)" {
		t.Fatalf("TUNBackend = %q", info.TUNBackend)
	}
	if info.VnetHdr {
		t.Fatal("Wintun must not advertise IFF_VNET_HDR")
	}
	if !strings.Contains(info.Privileges, "Administrator") {
		t.Fatalf("Privileges = %q, want Administrator hint", info.Privileges)
	}
	names := signalNames(shutdownSignals())
	if len(names) != 1 || names[0] != "interrupt" {
		t.Fatalf("shutdown signals = %v, want [interrupt]", names)
	}
	if info.ConfigDir == "" || info.StateDir == "" {
		t.Fatalf("missing directories: %+v", info)
	}
}
