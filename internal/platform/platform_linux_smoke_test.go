//go:build linux && !android

package platform

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestPlatformSmokeLinux pins the identity fields operators see from
// `fwdstack -platform-info` on Linux. It is a smoke test, not a substitute for
// opening /dev/net/tun, so it runs in every CI job without root.
func TestPlatformSmokeLinux(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvConfigDir, filepath.Join(dir, "config"))
	t.Setenv(EnvStateDir, filepath.Join(dir, "state"))

	info := Current()
	if info.GOOS != "linux" {
		t.Fatalf("GOOS = %q, want linux", info.GOOS)
	}
	if info.TUNBackend != "Linux TUN (/dev/net/tun)" {
		t.Fatalf("TUNBackend = %q", info.TUNBackend)
	}
	if !info.VnetHdr {
		t.Fatal("Linux TUN must advertise optional IFF_VNET_HDR support")
	}
	if !strings.Contains(info.Privileges, "CAP_NET_ADMIN") {
		t.Fatalf("Privileges = %q, want CAP_NET_ADMIN hint", info.Privileges)
	}
	names := signalNames(shutdownSignals())
	for _, want := range []string{"interrupt", "terminated"} {
		if !containsSignal(names, want) {
			t.Fatalf("shutdown signals %v do not include %q", names, want)
		}
	}
	if info.ConfigDir == "" || info.StateDir == "" {
		t.Fatalf("missing directories: %+v", info)
	}
}

func containsSignal(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}
