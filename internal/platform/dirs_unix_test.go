//go:build !windows

package platform

import (
	"path/filepath"
	"testing"
)

func TestXDGDirectoryDefaults(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config")
	state := filepath.Join(root, "state")
	t.Setenv(EnvConfigDir, "")
	t.Setenv(EnvStateDir, "")
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("XDG_STATE_HOME", state)

	gotConfig, err := ConfigDir("fwdstack")
	if err != nil {
		t.Fatalf("ConfigDir: %v", err)
	}
	if want := filepath.Join(config, "fwdstack"); gotConfig != want {
		t.Fatalf("ConfigDir = %q, want %q", gotConfig, want)
	}
	gotState, err := StateDir("fwdstack")
	if err != nil {
		t.Fatalf("StateDir: %v", err)
	}
	if want := filepath.Join(state, "fwdstack"); gotState != want {
		t.Fatalf("StateDir = %q, want %q", gotState, want)
	}
}
