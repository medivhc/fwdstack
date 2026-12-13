package bench

// P43 parallel session benchmarks.
//
// The existing TCP matrix measures one connection per engine pair
// (BenchmarkTCPConcurrentScaling) and many established flows on one pair
// (BenchmarkTCPManyConnections), but not concurrent traffic through the same
// engine pair. A single production engine owns the flow table, so parallel
// sessions contend on engine.mu and the shared packet sink queues. These
// benchmarks quantify that contention and the retained heap per established
// session so the next optimisation step has a baseline instead of a guess.

import (
	"fmt"
	"io"
	"net/netip"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/medivhc/fwdstack/internal/tcpterm"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
)

type benchSession struct {
	cc tcpterm.Conn
	sc tcpterm.Conn
}

// newBenchSessions establishes sessions on one client/server engine pair.
// Sessions are created sequentially so setup cost is not part of the measured
// loop, then the timed body runs them in parallel.
func newBenchSessions(tb testing.TB, cli, srv *tcpStack, sessions int) []benchSession {
	tb.Helper()
	l := listenTCP(tb, srv, serverAddr)
	out := make([]benchSession, sessions)
	for i := range out {
		local := netip.AddrPortFrom(clientAddr.Addr(), clientAddr.Port()+uint16(i))
		out[i].cc, out[i].sc = dialAccept(tb, cli, srv, l, local, serverAddr)
	}
	return out
}

// benchmarkSharedSessionThroughput runs one MSS round trip per session worker
// through a single engine pair. Every worker drains the shared sink queues, so
// packets may be injected by a different worker than the one that produced
// them; the engine routes by flow key exactly as in production.
func benchmarkSharedSessionThroughput(b *testing.B, sessions, size int) {
	tweak := func(c *native.Config) {
		c.Backlog = sessions + 8
		c.MaxConns = sessions + 8
	}
	cli := newTCPStack(b, tweak)
	srv := newTCPStack(b, tweak)
	defer func() {
		b.StopTimer()
		closeTCPStack(b, cli)
		closeTCPStack(b, srv)
	}()
	conns := newBenchSessions(b, cli, srv, sessions)

	payload := make([]byte, size)
	var next int32 = -1

	b.SetBytes(int64(size))
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		idx := int(atomic.AddInt32(&next, 1))
		if idx >= len(conns) {
			b.Errorf("RunParallel started more than %d sessions", len(conns))
			return
		}
		s := &conns[idx]
		got := make([]byte, size)
		for pb.Next() {
			n, err := s.cc.Write(payload)
			if err != nil || n != len(payload) {
				b.Errorf("Write = %d, %v", n, err)
				return
			}
			if err := deliverInto(cli.out, srv.e); err != nil {
				b.Errorf("Inject client: %v", err)
				return
			}
			if _, err := io.ReadFull(s.sc, got); err != nil {
				b.Errorf("ReadFull: %v", err)
				return
			}
			if err := deliverInto(srv.out, cli.e); err != nil {
				b.Errorf("Inject server: %v", err)
				return
			}
		}
	})
	b.StopTimer()
}

// BenchmarkTCPSessionThroughput compares aggregate session throughput when all
// sessions share one engine pair. Per-worker GOMAXPROCS keeps the RunParallel
// worker count equal to the session count, mirroring BenchmarkTCPConcurrentScaling
// (where each worker also owns an independent engine pair).
func BenchmarkTCPSessionThroughput(b *testing.B) {
	maxProcs := runtime.GOMAXPROCS(0)
	for _, sessions := range []int{1, 2, 4, 8, 16, 20} {
		if sessions > maxProcs {
			continue
		}
		sessions := sessions
		b.Run(fmt.Sprintf("sessions=%d", sessions), func(b *testing.B) {
			old := runtime.GOMAXPROCS(sessions)
			defer runtime.GOMAXPROCS(old)
			benchmarkSharedSessionThroughput(b, sessions, 1460)
		})
	}
}

// BenchmarkTCPSessionMemory measures retained heap per established session on
// a shared engine pair. The baseline is taken after both engines and the
// listener exist, so fixed engine cost is excluded. Each session then performs
// one MSS round trip to force the lazily allocated send/receive buffers to
// materialise before a second GC and heap read. Run with -benchtime=1x for a
// single stable sample; repeated -count runs show the spread.
func BenchmarkTCPSessionMemory(b *testing.B) {
	for _, sessions := range []int{1, 16, 64, 256} {
		sessions := sessions
		b.Run(fmt.Sprintf("sessions=%d", sessions), func(b *testing.B) {
			tweak := func(c *native.Config) {
				c.Backlog = sessions + 8
				c.MaxConns = sessions + 8
			}
			cli := newTCPStack(b, tweak)
			srv := newTCPStack(b, tweak)
			defer func() {
				b.StopTimer()
				closeTCPStack(b, cli)
				closeTCPStack(b, srv)
			}()
			l := listenTCP(b, srv, serverAddr)

			conns := make([]benchSession, sessions)
			payload := make([]byte, 1460)
			got := make([]byte, 1460)

			runtime.GC()
			var before runtime.MemStats
			runtime.ReadMemStats(&before)

			for i := range conns {
				local := netip.AddrPortFrom(clientAddr.Addr(), clientAddr.Port()+uint16(i))
				conns[i].cc, conns[i].sc = dialAccept(b, cli, srv, l, local, serverAddr)
			}
			for i := range conns {
				if _, err := conns[i].cc.Write(payload); err != nil {
					b.Fatalf("prime session %d: %v", i, err)
				}
				deliverPackets(b, cli.out, srv.e)
				if _, err := io.ReadFull(conns[i].sc, got); err != nil {
					b.Fatalf("prime read %d: %v", i, err)
				}
				deliverPackets(b, srv.out, cli.e)
			}

			runtime.GC()
			var after runtime.MemStats
			runtime.ReadMemStats(&after)
			retained := int64(after.HeapAlloc) - int64(before.HeapAlloc)

			b.SetBytes(int64(sessions * len(payload)))
			b.ResetTimer()
			// ReportMetric must follow ResetTimer: ResetTimer clears the extra
			// metric map in the Go 1.23 testing package.
			b.ReportMetric(float64(retained)/float64(sessions), "B/session")
			for n := 0; n < b.N; n++ {
				for i := range conns {
					if _, err := conns[i].cc.Write(payload); err != nil {
						b.Fatalf("Write session %d: %v", i, err)
					}
					deliverPackets(b, cli.out, srv.e)
					if _, err := io.ReadFull(conns[i].sc, got); err != nil {
						b.Fatalf("Read session %d: %v", i, err)
					}
					deliverPackets(b, srv.out, cli.e)
				}
			}
			b.StopTimer()
		})
	}
}
