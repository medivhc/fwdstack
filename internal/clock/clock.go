// Package clock provides the injectable monotonic time source used by the
// forwarding data path and by deterministic tests.
package clock

import (
	"context"
	"time"

	"github.com/medivhc/fwdstack/internal/errs"
)

// Timestamp is a monotonic nanosecond value. It is used both as an absolute
// instant and as a duration.
type Timestamp = int64

// Timer is a single-shot deadline timer.
type Timer interface {
	C() <-chan struct{}
	Stop() bool
	Reset(deadline Timestamp) bool
}

// Clock is the time source shared by all runtime components.
type Clock interface {
	Now() Timestamp
	WaitUntil(ctx context.Context, deadline Timestamp) error
	NewTimer(deadline Timestamp) Timer
}

// SystemClock reads the real monotonic clock.
type SystemClock struct{}

// NewSystemClock returns the production clock.
func NewSystemClock() Clock { return &SystemClock{} }

// Now returns the current monotonic time in nanoseconds. The platform layer
// uses Go's monotonic runtime clock and QueryPerformanceCounter on Windows, so
// wall-clock adjustments cannot move forwarding deadlines backwards.
func (c *SystemClock) Now() Timestamp {
	return monotonicNow()
}

// WaitUntil blocks until deadline or ctx is done.
func (c *SystemClock) WaitUntil(ctx context.Context, deadline Timestamp) error {
	return errs.ErrNotImplemented
}

// NewTimer returns a timer that fires at deadline.
func (c *SystemClock) NewTimer(deadline Timestamp) Timer {
	panic(errs.ErrNotImplemented)
}

// VirtualClock is a manually advanced clock for deterministic tests.
type VirtualClock struct {
	now Timestamp
}

// NewVirtualClock returns a virtual clock starting at start.
func NewVirtualClock(start Timestamp) *VirtualClock {
	return &VirtualClock{now: start}
}

// Now returns the current virtual time.
func (c *VirtualClock) Now() Timestamp { return c.now }

// WaitUntil blocks until the virtual clock reaches deadline.
func (c *VirtualClock) WaitUntil(ctx context.Context, deadline Timestamp) error {
	return errs.ErrNotImplemented
}

// NewTimer returns a timer that fires when the virtual clock reaches deadline.
func (c *VirtualClock) NewTimer(deadline Timestamp) Timer {
	panic(errs.ErrNotImplemented)
}

// Advance moves the virtual clock forward by d.
func (c *VirtualClock) Advance(d time.Duration) {
	c.now += int64(d)
}
