// Package gvisor adapts the gVisor netstack to the tcpterm Stack interface.
// All gVisor imports must stay inside this package.
package gvisor

import (
	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

// Config configures the gVisor TCP termination plane.
type Config struct {
	MaxConns   int
	RecvBuffer int
	SendBuffer int
	Congestion string // "cubic" | "reno"
}

// New returns a gVisor-backed TCP termination stack.
func New(cfg Config) (tcpterm.Stack, error) {
	return nil, errs.ErrNotImplemented
}
