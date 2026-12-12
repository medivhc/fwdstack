//go:build !windows

package wintun

import (
	"errors"
	"testing"
)

func TestNonWindowsStubIsExplicit(t *testing.T) {
	if _, err := Open(Config{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Open on this platform = %v, want ErrUnsupported", err)
	}
}
