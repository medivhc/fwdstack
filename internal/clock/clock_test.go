package clock

import (
	"testing"
	"time"
)

func TestSystemClockIsMonotonic(t *testing.T) {
	c := NewSystemClock()
	prev := c.Now()
	for i := 0; i < 100; i++ {
		now := c.Now()
		if now < prev {
			t.Fatalf("clock moved backwards: %d -> %d", prev, now)
		}
		prev = now
	}
	start := c.Now()
	time.Sleep(2 * time.Millisecond)
	if elapsed := c.Now() - start; elapsed <= 0 {
		t.Fatalf("clock did not advance: %d", elapsed)
	}
}
