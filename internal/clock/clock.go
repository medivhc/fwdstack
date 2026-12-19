// Package clock provides the injectable monotonic time source used by the
// forwarding data path and by deterministic tests.
package clock

import (
	"context"
	"math"
	"sort"
	"sync"
	"time"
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

const maxTimerDelay = time.Duration(math.MaxInt64)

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

func delayUntil(now, deadline Timestamp) time.Duration {
	if deadline <= now {
		return 0
	}
	diff := deadline - now
	if diff <= 0 {
		// deadline-now overflowed int64; wait in the largest legal step and
		// re-check afterwards.
		return maxTimerDelay
	}
	return time.Duration(diff)
}

// WaitUntil blocks until deadline or ctx is done. Deadlines in the past
// return immediately.
func (c *SystemClock) WaitUntil(ctx context.Context, deadline Timestamp) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		now := c.Now()
		if now >= deadline {
			return nil
		}
		wait := delayUntil(now, deadline)
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
			if c.Now() >= deadline {
				return nil
			}
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return ctx.Err()
		}
	}
}

// NewTimer returns a timer that fires at the absolute monotonic deadline.
func (c *SystemClock) NewTimer(deadline Timestamp) Timer {
	t := &systemTimer{ch: make(chan struct{}, 1)}
	t.mu.Lock()
	t.armLocked(deadline)
	t.mu.Unlock()
	return t
}

type systemArm struct {
	raw    *time.Timer
	cancel chan struct{}
}

type systemTimer struct {
	mu  sync.Mutex
	ch  chan struct{}
	arm *systemArm
}

func (t *systemTimer) C() <-chan struct{} { return t.ch }

func (t *systemTimer) armLocked(deadline Timestamp) {
	raw := time.NewTimer(delayUntil(monotonicNow(), deadline))
	arm := &systemArm{raw: raw, cancel: make(chan struct{})}
	t.arm = arm
	go func() {
		select {
		case <-raw.C:
			t.mu.Lock()
			if t.arm == arm {
				select {
				case t.ch <- struct{}{}:
				default:
				}
			}
			t.mu.Unlock()
		case <-arm.cancel:
		}
	}()
}

func (t *systemTimer) disarmLocked(drain bool) bool {
	arm := t.arm
	if arm == nil {
		if drain {
			select {
			case <-t.ch:
			default:
			}
		}
		return false
	}
	active := arm.raw.Stop()
	close(arm.cancel)
	t.arm = nil
	if !active && drain {
		select {
		case <-t.ch:
		default:
		}
	}
	return active
}

func (t *systemTimer) Stop() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.disarmLocked(true)
}

func (t *systemTimer) Reset(deadline Timestamp) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	wasActive := t.disarmLocked(true)
	t.armLocked(deadline)
	return wasActive
}

// VirtualClock is a manually advanced clock for deterministic tests.
type VirtualClock struct {
	mu     sync.Mutex
	now    Timestamp
	seq    uint64
	timers map[*virtualTimer]struct{}
}

// NewVirtualClock returns a virtual clock starting at start.
func NewVirtualClock(start Timestamp) *VirtualClock {
	return &VirtualClock{
		now:    start,
		timers: make(map[*virtualTimer]struct{}),
	}
}

// Now returns the current virtual time.
func (c *VirtualClock) Now() Timestamp {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// WaitUntil blocks until the virtual clock reaches deadline or ctx is done.
func (c *VirtualClock) WaitUntil(ctx context.Context, deadline Timestamp) error {
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	if c.now >= deadline {
		c.mu.Unlock()
		return nil
	}
	timer := c.newTimerLocked(deadline)
	c.mu.Unlock()

	select {
	case <-timer.ch:
		return nil
	case <-ctx.Done():
		timer.Stop()
		return ctx.Err()
	}
}

// NewTimer returns a timer that fires when the virtual clock reaches deadline.
// A deadline at or before the current time fires immediately.
func (c *VirtualClock) NewTimer(deadline Timestamp) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.newTimerLocked(deadline)
}

func (c *VirtualClock) newTimerLocked(deadline Timestamp) *virtualTimer {
	timer := &virtualTimer{clock: c, ch: make(chan struct{}, 1), deadline: deadline}
	if deadline <= c.now {
		timer.fireLocked()
		return timer
	}
	if c.timers == nil {
		c.timers = make(map[*virtualTimer]struct{})
	}
	c.seq++
	timer.seq = c.seq
	timer.active = true
	c.timers[timer] = struct{}{}
	return timer
}

// Advance moves the virtual clock forward by d and fires all timers whose
// deadlines are reached. Non-positive durations are ignored so the clock
// remains monotonic.
func (c *VirtualClock) Advance(d time.Duration) {
	if d <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	step := int64(d)
	if c.now > math.MaxInt64-step {
		c.now = math.MaxInt64
	} else {
		c.now += step
	}
	if len(c.timers) == 0 {
		return
	}
	due := make([]*virtualTimer, 0)
	for timer := range c.timers {
		if timer.deadline <= c.now {
			due = append(due, timer)
			delete(c.timers, timer)
		}
	}
	if len(due) == 0 {
		return
	}
	sort.Slice(due, func(i, j int) bool {
		if due[i].deadline != due[j].deadline {
			return due[i].deadline < due[j].deadline
		}
		return due[i].seq < due[j].seq
	})
	for _, timer := range due {
		timer.fireLocked()
	}
}

type virtualTimer struct {
	clock    *VirtualClock
	ch       chan struct{}
	deadline Timestamp
	seq      uint64
	active   bool
	fired    bool
}

func (t *virtualTimer) C() <-chan struct{} { return t.ch }

func (t *virtualTimer) fireLocked() {
	t.active = false
	t.fired = true
	select {
	case t.ch <- struct{}{}:
	default:
	}
}

func (t *virtualTimer) Stop() bool {
	c := t.clock
	c.mu.Lock()
	defer c.mu.Unlock()
	if !t.active {
		return false
	}
	t.active = false
	delete(c.timers, t)
	return true
}

func (t *virtualTimer) Reset(deadline Timestamp) bool {
	c := t.clock
	c.mu.Lock()
	defer c.mu.Unlock()
	wasActive := t.active
	if t.active {
		delete(c.timers, t)
		t.active = false
	}
	if t.fired {
		select {
		case <-t.ch:
		default:
		}
	}
	t.deadline = deadline
	t.fired = false
	if deadline <= c.now {
		t.fireLocked()
		return wasActive
	}
	if c.timers == nil {
		c.timers = make(map[*virtualTimer]struct{})
	}
	c.seq++
	t.seq = c.seq
	t.active = true
	c.timers[t] = struct{}{}
	return wasActive
}
