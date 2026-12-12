package bench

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

// BenchmarkTCPThroughput measures the steady-state send/receive path of one
// established connection with one MSS of payload per iteration. The loop
// covers application write, segment construction, peer injection, peer read,
// ACK construction and ACK injection.
func BenchmarkTCPThroughput(b *testing.B) {
	cli := newTCPStack(b, nil)
	srv := newTCPStack(b, nil)
	defer func() {
		b.StopTimer()
		closeTCPStack(b, cli)
		closeTCPStack(b, srv)
	}()

	cc, sc := establishTCP(b, cli, srv, clientAddr, serverAddr)
	payload := make([]byte, 1460)
	got := make([]byte, len(payload))

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n, err := cc.Write(payload)
		if err != nil || n != len(payload) {
			b.Fatalf("Write = %d, %v", n, err)
		}
		deliverPackets(b, cli.out, srv.e)
		if _, err := io.ReadFull(sc, got); err != nil {
			b.Fatalf("ReadFull: %v", err)
		}
		deliverPackets(b, srv.out, cli.e)
	}
}

// BenchmarkTCPManyConnections keeps many established flows in one engine pair
// and performs one MSS round trip per iteration. It exercises flow-table
// lookup and per-connection state while the table is populated.
func BenchmarkTCPManyConnections(b *testing.B) {
	const conns = 128

	tweak := func(c *native.Config) {
		c.Backlog = conns + 8
		c.MaxConns = conns + 8
		c.SendBuffer = 64 << 10
		c.RecvBuffer = 64 << 10
	}
	cli := newTCPStack(b, tweak)
	srv := newTCPStack(b, tweak)
	defer func() {
		b.StopTimer()
		closeTCPStack(b, cli)
		closeTCPStack(b, srv)
	}()

	l := listenTCP(b, srv, serverAddr)
	pairs := make([]struct {
		cc tcpterm.Conn
		sc tcpterm.Conn
	}, conns)
	for i := range pairs {
		local := netip.AddrPortFrom(clientAddr.Addr(), clientAddr.Port()+uint16(i))
		cc, sc := dialAccept(b, cli, srv, l, local, serverAddr)
		pairs[i].cc = cc
		pairs[i].sc = sc
	}

	payload := make([]byte, 1460)
	got := make([]byte, len(payload))

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p := &pairs[i%len(pairs)]
		n, err := p.cc.Write(payload)
		if err != nil || n != len(payload) {
			b.Fatalf("Write = %d, %v", n, err)
		}
		deliverPackets(b, cli.out, srv.e)
		if _, err := io.ReadFull(p.sc, got); err != nil {
			b.Fatalf("ReadFull: %v", err)
		}
		deliverPackets(b, srv.out, cli.e)
	}
}

// BenchmarkTCPConcurrentThroughput runs one independent stack pair and
// connection per GOMAXPROCS worker, measuring aggregate loopback throughput
// with concurrent connections. Each worker owns its engines, so the benchmark
// shows scaling across cores rather than lock contention on one stack.
func BenchmarkTCPConcurrentThroughput(b *testing.B) {
	benchmarkTCPConcurrentThroughput(b, runtime.GOMAXPROCS(0), 1460)
}

func benchmarkTCPConcurrentThroughput(b *testing.B, workers, size int) {
	type worker struct {
		cli *tcpStack
		srv *tcpStack
		cc  tcpterm.Conn
		sc  tcpterm.Conn
	}

	pairs := make([]worker, workers)
	for i := range pairs {
		pairs[i].cli = newTCPStack(b, nil)
		pairs[i].srv = newTCPStack(b, nil)
		pairs[i].cc, pairs[i].sc = establishTCP(b, pairs[i].cli, pairs[i].srv, clientAddr, serverAddr)
	}
	defer func() {
		b.StopTimer()
		for i := range pairs {
			closeTCPStack(b, pairs[i].cli)
			closeTCPStack(b, pairs[i].srv)
		}
	}()

	payload := make([]byte, size)
	var next int32 = -1

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		idx := int(atomic.AddInt32(&next, 1))
		if idx >= len(pairs) {
			b.Errorf("RunParallel started more than %d workers", len(pairs))
			return
		}
		p := &pairs[idx]
		got := make([]byte, len(payload))
		for pb.Next() {
			n, err := p.cc.Write(payload)
			if err != nil || n != len(payload) {
				b.Errorf("Write = %d, %v", n, err)
				return
			}
			if err := deliverInto(p.cli.out, p.srv.e); err != nil {
				b.Errorf("Inject: %v", err)
				return
			}
			if _, err := io.ReadFull(p.sc, got); err != nil {
				b.Errorf("ReadFull: %v", err)
				return
			}
			if err := deliverInto(p.srv.out, p.cli.e); err != nil {
				b.Errorf("Inject: %v", err)
				return
			}
		}
	})
	b.StopTimer()
}

// BenchmarkTCPConcurrentScaling reports aggregate throughput as the number of
// independent worker connections grows. GOMAXPROCS is scoped to each
// sub-benchmark so the RunParallel worker count matches the label.
func BenchmarkTCPConcurrentScaling(b *testing.B) {
	maxProcs := runtime.GOMAXPROCS(0)
	for _, n := range []int{1, 2, 4, 8, 16, 20} {
		if n > maxProcs {
			continue
		}
		n := n
		b.Run(fmt.Sprintf("workers=%d", n), func(b *testing.B) {
			old := runtime.GOMAXPROCS(n)
			defer runtime.GOMAXPROCS(old)
			benchmarkTCPConcurrentThroughput(b, n, 1460)
		})
	}
}
