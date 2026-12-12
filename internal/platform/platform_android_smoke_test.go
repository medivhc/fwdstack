//go:build android

package platform

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestPlatformSmokeAndroid pins the Android fields reported by
// `fwdstack -platform-info`: the TUN backend is the VpnService fd owned by the
// app, there is no virtio-net header, root is not required, and the process can
// receive SIGTERM in addition to os.Interrupt. Android tests are compiled but
// not executed on the Linux CI host.
func TestPlatformSmokeAndroid(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvConfigDir, filepath.Join(dir, "config"))
	t.Setenv(EnvStateDir, filepath.Join(dir, "state"))

	info := Current()
	if info.GOOS != "android" {
		t.Fatalf("GOOS = %q, want android", info.GOOS)
	}
	if info.TUNBackend != "Android VpnService fd" {
		t.Fatalf("TUNBackend = %q", info.TUNBackend)
	}
	if info.VnetHdr {
		t.Fatal("Android VpnService fd must not advertise IFF_VNET_HDR")
	}
	if !strings.Contains(info.Privileges, "VpnService") {
		t.Fatalf("Privileges = %q, want VpnService consent hint", info.Privileges)
	}
	names := signalNames(shutdownSignals())
	for _, want := range []string{"interrupt", "terminated"} {
		if !containsAndroidSignal(names, want) {
			t.Fatalf("shutdown signals %v do not include %q", names, want)
		}
	}
	if info.ConfigDir == "" || info.StateDir == "" {
		t.Fatalf("missing directories: %+v", info)
	}
}

func containsAndroidSignal(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}
