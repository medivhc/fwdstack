package bench

import (
	"errors"
	"testing"

	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/tcpterm/gvisor"
)

// BenchmarkTCPStackComparison is the native-vs-gVisor entry point. The gVisor
// adapter in internal/tcpterm/gvisor is still a stub that returns
// ErrNotImplemented, so the gVisor sub-benchmark is reported as skipped rather
// than fabricating numbers. Once the adapter is implemented, its throughput
// loop can be wired here through the tcpterm.Stack interface.
func BenchmarkTCPStackComparison(b *testing.B) {
	b.Run("native", func(b *testing.B) {
		benchmarkTCPThroughputSize(b, nil, 1460)
	})

	b.Run("gvisor", func(b *testing.B) {
		stack, err := gvisor.New(gvisor.Config{})
		if err != nil {
			if errors.Is(err, errs.ErrNotImplemented) {
				b.Skip("gVisor adapter is a stub (ErrNotImplemented); no comparison numbers")
			}
			b.Fatalf("gvisor.New: %v", err)
		}
		if stack == nil {
			b.Skip("gVisor adapter returned a nil stack")
		}
		b.Skip("gVisor adapter is available; wire it to benchmarkTCPThroughputSize")
	})
}
