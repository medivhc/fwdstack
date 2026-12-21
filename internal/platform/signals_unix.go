//go:build !windows

package platform

import (
	"os"
	"syscall"
)

func shutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}

// reloadSignals returns the signals that request a configuration reload on
// this platform. Unix/Android deliver SIGHUP; Windows has no reload signal.
func reloadSignals() []os.Signal {
	return []os.Signal{syscall.SIGHUP}
}
