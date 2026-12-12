//go:build !windows

package platform

import (
	"fmt"
	"os"
	"path/filepath"
)

func configBase() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return dir, nil
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("platform: locate config directory: %w", err)
	}
	return filepath.Join(home, ".config"), nil
}

func stateBase() (string, error) {
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("platform: locate state directory: %w", err)
	}
	return filepath.Join(home, ".local", "state"), nil
}
