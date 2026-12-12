//go:build windows

package platform

import "os"

// Windows has no SIGTERM/SIGHUP delivered to console programs; Ctrl+C and
// service stop both surface as os.Interrupt.
func shutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}
