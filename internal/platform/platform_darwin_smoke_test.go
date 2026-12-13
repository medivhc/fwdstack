//go:build darwin

package platform

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestPlatformSmokeDarwin pins the macOS fields reported by
// `fwdstack -platform-info`: there is no in-tree TUN backend, so the data path
// must advertise "unsupported (build-only)" and no virtio-net header. It also
// fixes the graceful-shutdown signals and the directory overrides that the
// services rely on. The test runs natively on macos-latest; Linux only
// cross-compiles it (see scripts/cross-check.sh).
func TestPlatformSmokeDarwin(t *testing.T) {
	dir := t.TempDir()
	configDir := filepath.Join(dir, "config")
	stateDir := filepath.Join(dir, "state")
	t.Setenv(EnvConfigDir, configDir)
	t.Setenv(EnvStateDir, stateDir)

	info := Current()
	if info.GOOS != "darwin" {
		t.Fatalf("GOOS = %q, want darwin", info.GOOS)
	}
	if info.TUNBackend != "unsupported (build-only)" {
		t.Fatalf("TUNBackend = %q, want the build-only placeholder", info.TUNBackend)
	}
	if info.VnetHdr {
		t.Fatal("macOS has no in-tree TUN backend and must not advertise IFF_VNET_HDR")
	}
	if !strings.Contains(info.Privileges, "no TUN backend") {
		t.Fatalf("Privileges = %q, want a no-TUN-backend hint", info.Privileges)
	}
	names := signalNames(shutdownSignals())
	for _, want := range []string{"interrupt", "terminated"} {
		if !hasDarwinSignal(names, want) {
			t.Fatalf("shutdown signals %v do not include %q", names, want)
		}
	}
	if info.ConfigDir != configDir || info.StateDir != stateDir {
		t.Fatalf("directories = %q, %q; want %q, %q",
			info.ConfigDir, info.StateDir, configDir, stateDir)
	}
}

func hasDarwinSignal(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}
