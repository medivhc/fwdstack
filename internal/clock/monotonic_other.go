//go:build !windows

package clock

import "time"

var monotonicEpoch = time.Now()

// monotonicNow uses the monotonic reading embedded in time.Time rather than
// UnixNano, so NTP or manual wall-clock changes do not affect deadlines.
func monotonicNow() int64 {
	return int64(time.Since(monotonicEpoch))
}
