//go:build windows

package platform

import (
	"fmt"
	"os"
	"path/filepath"
)

// configBase uses %AppData% (os.UserConfigDir) so a non-elevated process can
// read its configuration. Wintun's driver/adapter creation may still require
// Administrator privileges.
func configBase() (string, error) {
	if dir, err := os.UserConfigDir(); err == nil {
		return dir, nil
	}
	if dir := os.Getenv("APPDATA"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("platform: locate config directory: %w", err)
	}
	return filepath.Join(home, "AppData", "Roaming"), nil
}

// stateBase uses %LocalAppData% because trace files and runtime state do not
// roam between machines.
func stateBase() (string, error) {
	if dir, err := os.UserCacheDir(); err == nil {
		return filepath.Join(dir, "state"), nil
	}
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		return filepath.Join(dir, "state"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("platform: locate state directory: %w", err)
	}
	return filepath.Join(home, "AppData", "Local", "state"), nil
}
