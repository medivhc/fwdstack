package platform

import (
	"path/filepath"
	"testing"
)

func TestDirectoryOverrides(t *testing.T) {
	dir := t.TempDir()
	configDir := filepath.Join(dir, "config")
	stateDir := filepath.Join(dir, "state")
	t.Setenv(EnvConfigDir, configDir)
	t.Setenv(EnvStateDir, stateDir)

	gotConfig, err := ConfigDir("fwdstack")
	if err != nil {
		t.Fatalf("ConfigDir: %v", err)
	}
	gotState, err := StateDir("fwdstack")
	if err != nil {
		t.Fatalf("StateDir: %v", err)
	}
	if gotConfig != configDir {
		t.Fatalf("ConfigDir = %q, want %q", gotConfig, configDir)
	}
	if gotState != stateDir {
		t.Fatalf("StateDir = %q, want %q", gotState, stateDir)
	}
}

func TestCurrentReportsPlatformContract(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvConfigDir, filepath.Join(dir, "c"))
	t.Setenv(EnvStateDir, filepath.Join(dir, "s"))

	info := Current()
	if info.GOOS == "" || info.GOARCH == "" {
		t.Fatalf("missing GOOS/GOARCH: %+v", info)
	}
	if info.TUNBackend == "" {
		t.Fatal("missing TUN backend description")
	}
	if info.Privileges == "" {
		t.Fatal("missing privilege hint")
	}
	if len(info.ShutdownSignals) == 0 {
		t.Fatal("missing shutdown signals")
	}
	if info.ConfigDir == "" || info.StateDir == "" {
		t.Fatalf("missing directories: %+v", info)
	}
}

func TestSignalNamesAreStable(t *testing.T) {
	names := signalNames(shutdownSignals())
	if len(names) == 0 {
		t.Fatal("no shutdown signals")
	}
	foundInterrupt := false
	for _, name := range names {
		if name == "interrupt" {
			foundInterrupt = true
		}
		if name == "" {
			t.Fatalf("empty signal name in %v", names)
		}
	}
	if !foundInterrupt {
		t.Fatalf("shutdown signals %v do not include interrupt", names)
	}
}
