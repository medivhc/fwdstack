package platform

import (
	"runtime"
	"syscall"
	"testing"
)

func TestReloadSignalsMatchPlatform(t *testing.T) {
	signals := ReloadSignals()
	if runtime.GOOS == "windows" {
		if len(signals) != 0 {
			t.Fatalf("ReloadSignals on windows = %v, want empty", signals)
		}
		return
	}
	if len(signals) != 1 || signals[0] != syscall.SIGHUP {
		t.Fatalf("ReloadSignals = %v, want [%v]", signals, syscall.SIGHUP)
	}
}
