package clock

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestSystemClockWaitUntilDeadlineAndPast(t *testing.T) {
	c := NewSystemClock()
	now := c.Now()
	if err := c.WaitUntil(context.Background(), now); err != nil {
		t.Fatalf("WaitUntil(past) = %v", err)
	}
	deadline := c.Now() + int64(5*time.Millisecond)
	if err := c.WaitUntil(context.Background(), deadline); err != nil {
		t.Fatalf("WaitUntil(deadline) = %v", err)
	}
	if got := c.Now(); got < deadline {
		t.Fatalf("WaitUntil returned early: now=%d deadline=%d", got, deadline)
	}
}

func TestSystemClockWaitUntilContextCancel(t *testing.T) {
	c := NewSystemClock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	err := c.WaitUntil(ctx, c.Now()+int64(time.Hour))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("WaitUntil canceled = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("canceled WaitUntil took %v", elapsed)
	}
}

func TestSystemClockTimerLifecycle(t *testing.T) {
	c := NewSystemClock()
	far := c.NewTimer(c.Now() + int64(time.Hour))
	if !far.Stop() {
		t.Fatal("Stop on active timer returned false")
	}
	select {
	case <-far.C():
		t.Fatal("stopped timer fired")
	case <-time.After(10 * time.Millisecond):
	}

	far.Reset(c.Now() + int64(10*time.Millisecond))
	select {
	case <-far.C():
	case <-time.After(time.Second):
		t.Fatal("reset timer did not fire")
	}

	past := c.NewTimer(c.Now() - 1)
	select {
	case <-past.C():
	case <-time.After(time.Second):
		t.Fatal("past-deadline timer did not fire immediately")
	}
}

func TestVirtualClockAdvanceAndTimers(t *testing.T) {
	c := NewVirtualClock(1_000)
	timer := c.NewTimer(2_000)
	c.Advance(500)
	if got := c.Now(); got != 1_500 {
		t.Fatalf("Now = %d, want 1500", got)
	}
	select {
	case <-timer.C():
		t.Fatal("timer fired before deadline")
	default:
	}
	c.Advance(499)
	select {
	case <-timer.C():
		t.Fatal("timer fired one tick early")
	default:
	}
	c.Advance(1)
	select {
	case <-timer.C():
	default:
		t.Fatal("timer did not fire at deadline")
	}
	if timer.Stop() {
		t.Fatal("Stop on fired timer returned true")
	}

	c.Advance(-100)
	if got := c.Now(); got != 2_000 {
		t.Fatalf("negative Advance moved clock to %d", got)
	}

	immediate := c.NewTimer(c.Now())
	select {
	case <-immediate.C():
	default:
		t.Fatal("past/now timer did not fire immediately")
	}
}

func TestVirtualClockResetAndStop(t *testing.T) {
	c := NewVirtualClock(0)
	timer := c.NewTimer(10_000)
	c.Advance(2_000)
	if !timer.Reset(3_000) {
		t.Fatal("Reset of active timer returned false")
	}
	c.Advance(999)
	select {
	case <-timer.C():
		t.Fatal("reset timer fired early")
	default:
	}
	c.Advance(1)
	select {
	case <-timer.C():
	default:
		t.Fatal("reset timer did not fire")
	}
	if timer.Reset(5_000) {
		t.Fatal("Reset of fired timer returned true")
	}
	c.Advance(2_000)
	select {
	case <-timer.C():
	default:
		t.Fatal("re-armed fired timer did not fire")
	}

	// Resetting to a later deadline must discard the earlier deadline.
	start := c.Now()
	extended := c.NewTimer(start + 1_000)
	c.Advance(500)
	if !extended.Reset(start + 3_000) {
		t.Fatal("Reset of active extended timer returned false")
	}
	c.Advance(1_000)
	select {
	case <-extended.C():
		t.Fatal("reset timer fired at its old deadline")
	default:
	}
	c.Advance(1_500)
	select {
	case <-extended.C():
	default:
		t.Fatal("extended timer did not fire at new deadline")
	}

	stopped := c.NewTimer(9_000)
	if !stopped.Stop() {
		t.Fatal("Stop on active virtual timer returned false")
	}
	if stopped.Stop() {
		t.Fatal("second Stop returned true")
	}
	c.Advance(4_000)
	select {
	case <-stopped.C():
		t.Fatal("stopped virtual timer fired")
	default:
	}
}

func TestVirtualClockMultipleTimersAndZeroValue(t *testing.T) {
	var c VirtualClock
	if got := c.Now(); got != 0 {
		t.Fatalf("zero clock Now = %d", got)
	}
	first := c.NewTimer(10)
	second := c.NewTimer(10)
	third := c.NewTimer(5)
	c.Advance(5)
	select {
	case <-third.C():
	default:
		t.Fatal("earlier timer did not fire")
	}
	select {
	case <-first.C():
		t.Fatal("later timer fired early")
	default:
	}
	c.Advance(5)
	select {
	case <-first.C():
	default:
		t.Fatal("first timer did not fire")
	}
	select {
	case <-second.C():
	default:
		t.Fatal("second timer did not fire")
	}
}

func TestVirtualClockWaitUntil(t *testing.T) {
	c := NewVirtualClock(100)
	done := make(chan error, 1)
	go func() {
		done <- c.WaitUntil(context.Background(), 200)
	}()
	c.Advance(50)
	select {
	case err := <-done:
		t.Fatalf("WaitUntil returned early: %v", err)
	case <-time.After(10 * time.Millisecond):
	}
	c.Advance(50)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("WaitUntil = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("WaitUntil did not return after deadline")
	}

	// Past deadline returns immediately.
	if err := c.WaitUntil(context.Background(), 200); err != nil {
		t.Fatalf("WaitUntil(past) = %v", err)
	}

	// A canceled wait must unregister its timer.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.WaitUntil(ctx, 1_000); !errors.Is(err, context.Canceled) {
		t.Fatalf("WaitUntil(canceled) = %v, want context.Canceled", err)
	}
	c.mu.Lock()
	pending := len(c.timers)
	c.mu.Unlock()
	if pending != 0 {
		t.Fatalf("canceled WaitUntil left %d timer(s) registered", pending)
	}
}

func TestVirtualClockConcurrentAdvanceAndTimers(t *testing.T) {
	c := NewVirtualClock(0)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = c.Now()
				c.Advance(time.Nanosecond)
			}
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				timer := c.NewTimer(c.Now() + 10)
				if j%2 == 0 {
					timer.Stop()
				} else {
					timer.Reset(c.Now() + 20)
					timer.Stop()
				}
			}
		}()
	}
	wg.Wait()
}
