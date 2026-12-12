//go:build windows

package clock

import (
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32                      = syscall.NewLazyDLL("kernel32.dll")
	procQueryPerformanceCounter   = kernel32.NewProc("QueryPerformanceCounter")
	procQueryPerformanceFrequency = kernel32.NewProc("QueryPerformanceFrequency")

	qpcOnce sync.Once
	qpcFreq uint64
)

// initQPC reads the QueryPerformanceCounter frequency once. QPC is the Windows
// monotonic clock and is unaffected by wall-clock changes.
func initQPC() {
	qpcOnce.Do(func() {
		var freq uint64
		ok, _, _ := procQueryPerformanceFrequency.Call(uintptr(unsafe.Pointer(&freq)))
		if ok == 0 || freq == 0 {
			// TimeSince is heavily optimized on Windows and also uses QPC;
			// keep a valid divisor so Now never panics if the call fails.
			freq = 10_000_000 // 100 ns ticks, QPC's documented default.
		}
		qpcFreq = freq
	})
}

// monotonicNow returns QPC ticks converted to nanoseconds.
func monotonicNow() int64 {
	initQPC()
	var counter int64
	if ok, _, _ := procQueryPerformanceCounter.Call(uintptr(unsafe.Pointer(&counter))); ok == 0 {
		return int64(time.Since(monotonicEpoch))
	}
	freq := int64(qpcFreq)
	seconds := counter / freq
	remainder := counter % freq
	return seconds*int64(time.Second) + remainder*int64(time.Second)/freq
}

var monotonicEpoch = time.Now()
