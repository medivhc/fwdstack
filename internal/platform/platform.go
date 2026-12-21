// Package platform isolates operating-system differences that are outside the
// packet pipeline: base directories, shutdown signals, TUN backend identity and
// privilege expectations.
package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Environment overrides. They are useful for containers, tests and Android
// embeddings where the platform has no useful default home directory.
const (
	EnvConfigDir = "FWDSTACK_CONFIG_DIR"
	EnvStateDir  = "FWDSTACK_STATE_DIR"
)

// Info describes the platform as seen by fwdstack.
type Info struct {
	GOOS            string
	GOARCH          string
	CGOEnabled      bool
	TUNBackend      string
	VnetHdr         bool
	Privileges      string
	ConfigDir       string
	StateDir        string
	ShutdownSignals []string
}

// Current returns the runtime platform description. Directory lookup failures
// leave the corresponding field empty rather than hiding the rest of the
// platform information.
func Current() Info {
	configDir, _ := ConfigDir("fwdstack")
	stateDir, _ := StateDir("fwdstack")
	return Info{
		GOOS:            runtime.GOOS,
		GOARCH:          runtime.GOARCH,
		CGOEnabled:      CGOEnabled,
		TUNBackend:      tunBackend(),
		VnetHdr:         supportsVnetHdr(),
		Privileges:      privilegeHint(),
		ConfigDir:       configDir,
		StateDir:        stateDir,
		ShutdownSignals: signalNames(shutdownSignals()),
	}
}

// ShutdownSignals returns the signals a service should treat as a graceful
// shutdown request on this platform. Windows delivers only os.Interrupt;
// Unix/Android add SIGTERM.
func ShutdownSignals() []os.Signal { return shutdownSignals() }

// ReloadSignals returns the signals a service should treat as a configuration
// reload request on this platform. Unix/Android deliver SIGHUP; Windows returns
// an empty slice.
func ReloadSignals() []os.Signal { return reloadSignals() }

// ConfigDir returns the per-user configuration directory for app. An explicit
// FWDSTACK_CONFIG_DIR override wins on every platform.
func ConfigDir(app string) (string, error) {
	if dir := strings.TrimSpace(os.Getenv(EnvConfigDir)); dir != "" {
		return cleanDir(dir)
	}
	base, err := configBase()
	if err != nil {
		return "", err
	}
	return cleanDir(filepath.Join(base, app))
}

// StateDir returns the per-user state/cache directory for app. An explicit
// FWDSTACK_STATE_DIR override wins on every platform.
func StateDir(app string) (string, error) {
	if dir := strings.TrimSpace(os.Getenv(EnvStateDir)); dir != "" {
		return cleanDir(dir)
	}
	base, err := stateBase()
	if err != nil {
		return "", err
	}
	return cleanDir(filepath.Join(base, app))
}

func cleanDir(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("platform: empty directory")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("platform: resolve %s: %w", dir, err)
	}
	return filepath.Clean(abs), nil
}

func signalNames(signals []os.Signal) []string {
	names := make([]string, 0, len(signals))
	for _, sig := range signals {
		names = append(names, sig.String())
	}
	return names
}
