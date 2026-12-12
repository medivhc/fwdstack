package bench

import (
	"context"
	"fmt"
	"net/netip"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/tcpterm"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
)

// benchmarkTCPThroughputSize drives one established connection and reports
// application-payload throughput for the given payload size. Payloads larger
// than the congestion window are drained across multiple deliver/read rounds,
// matching how the native stack exposes window-limited progress to callers.
func benchmarkTCPThroughputSize(b *testing.B, tweak func(*native.Config), size int) {
	b.Helper()
	cli := newTCPStack(b, tweak)
	srv := newTCPStack(b, tweak)
	defer func() {
		b.StopTimer()
		closeTCPStack(b, cli)
		closeTCPStack(b, srv)
	}()

	cc, sc := establishTCP(b, cli, srv, clientAddr, serverAddr)
	payload := make([]byte, size)
	got := make([]byte, size)

	b.SetBytes(int64(size))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n, err := cc.Write(payload)
		if err != nil || n != len(payload) {
			b.Fatalf("Write = %d, %v", n, err)
		}
		read := 0
		for read < len(payload) {
			deliverPackets(b, cli.out, srv.e)
			n, err := sc.Read(got[read:])
			if err != nil {
				b.Fatalf("Read: %v", err)
			}
			if n == 0 {
				b.Fatal("Read returned 0 bytes")
			}
			read += n
			deliverPackets(b, srv.out, cli.e)
		}
	}
}

// BenchmarkTCPPayloadSizes breaks throughput down by application payload size.
// Small payloads expose per-segment overhead; larger payloads exercise window
// growth and multiple segments per iteration.
func BenchmarkTCPPayloadSizes(b *testing.B) {
	for _, size := range []int{64, 256, 512, 1024, 1460, 4096, 8192, 65536} {
		size := size
		b.Run(fmt.Sprintf("bytes=%d", size), func(b *testing.B) {
			benchmarkTCPThroughputSize(b, nil, size)
		})
	}
}

// BenchmarkTCPBufferSizes measures the same 8 KiB workload with different
// per-connection send/receive buffer sizes. It isolates buffer accounting and
// copy costs from the payload-size scenarios above.
func BenchmarkTCPBufferSizes(b *testing.B) {
	for _, size := range []int{16 << 10, 64 << 10, 256 << 10, 1 << 20} {
		size := size
		b.Run(fmt.Sprintf("buf=%d", size), func(b *testing.B) {
			benchmarkTCPThroughputSize(b, func(c *native.Config) {
				c.SendBuffer = size
				c.RecvBuffer = size
			}, 8192)
		})
	}
}

func teardownPair(tb testing.TB, cli, srv *tcpStack, cc, sc tcpterm.Conn) {
	tb.Helper()
	if err := cc.Close(); err != nil {
		tb.Fatalf("client Close: %v", err)
	}
	deliverPackets(tb, cli.out, srv.e)
	deliverPackets(tb, srv.out, cli.e)
	if err := sc.Close(); err != nil {
		tb.Fatalf("server Close: %v", err)
	}
	deliverPackets(tb, srv.out, cli.e)
	deliverPackets(tb, cli.out, srv.e)
	// Reap the client's TIME_WAIT entry so repeated iterations keep the flow
	// table bounded and measure the same steady state.
	cli.clock.Advance(200 * time.Millisecond)
	cli.e.Tick(cli.clock.Now())
}

// BenchmarkTCPConnect breaks connection establishment into cold and warm
// engine scenarios, plus a parallel variant. Each operation includes a full
// three-way handshake, Accept and graceful FIN teardown.
func BenchmarkTCPConnect(b *testing.B) {
	b.Run("ColdStack", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			cli := newTCPStack(b, nil)
			srv := newTCPStack(b, nil)
			l := listenTCP(b, srv, serverAddr)
			local := netip.AddrPortFrom(clientAddr.Addr(), clientAddr.Port()+uint16(i))
			cc, sc := dialAccept(b, cli, srv, l, local, serverAddr)
			teardownPair(b, cli, srv, cc, sc)
			closeTCPStack(b, cli)
			closeTCPStack(b, srv)
		}
	})

	b.Run("WarmStack", func(b *testing.B) {
		cli := newTCPStack(b, func(c *native.Config) { c.Backlog = 64 })
		srv := newTCPStack(b, func(c *native.Config) { c.Backlog = 64 })
		defer func() {
			b.StopTimer()
			closeTCPStack(b, cli)
			closeTCPStack(b, srv)
		}()
		l := listenTCP(b, srv, serverAddr)

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			local := netip.AddrPortFrom(clientAddr.Addr(), clientAddr.Port()+uint16(i))
			cc, sc := dialAccept(b, cli, srv, l, local, serverAddr)
			teardownPair(b, cli, srv, cc, sc)
		}
	})

	b.Run("WarmStackParallel", func(b *testing.B) {
		benchmarkTCPConnectParallel(b)
	})
}

func benchmarkTCPConnectParallel(b *testing.B) {
	type worker struct {
		cli *tcpStack
		srv *tcpStack
		l   tcpterm.Listener
	}

	n := runtime.GOMAXPROCS(0)
	pairs := make([]worker, n)
	for i := range pairs {
		pairs[i].cli = newTCPStack(b, func(c *native.Config) { c.Backlog = 64 })
		pairs[i].srv = newTCPStack(b, func(c *native.Config) { c.Backlog = 64 })
		pairs[i].l = listenTCP(b, pairs[i].srv, serverAddr)
	}
	defer func() {
		b.StopTimer()
		for i := range pairs {
			closeTCPStack(b, pairs[i].cli)
			closeTCPStack(b, pairs[i].srv)
		}
	}()

	var next int32 = -1
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		idx := int(atomic.AddInt32(&next, 1))
		if idx >= len(pairs) {
			b.Errorf("RunParallel started more than %d workers", len(pairs))
			return
		}
		w := &pairs[idx]
		iter := 0
		for pb.Next() {
			local := netip.AddrPortFrom(clientAddr.Addr(), clientAddr.Port()+uint16(iter))
			cc, sc, err := dialAcceptE(w.cli, w.srv, w.l, local, serverAddr)
			if err != nil {
				b.Errorf("dialAccept: %v", err)
				return
			}
			if err := teardownPairE(w.cli, w.srv, cc, sc); err != nil {
				b.Errorf("teardown: %v", err)
				return
			}
			iter++
		}
	})
	b.StopTimer()
}

// dialAcceptE is the error-returning variant of dialAccept for use from
// RunParallel goroutines, where testing.TB.Fatal is not allowed.
func dialAcceptE(cli, srv *tcpStack, l tcpterm.Listener, local, remote netip.AddrPort) (tcpterm.Conn, tcpterm.Conn, error) {
	ch := make(chan dialResult, 1)
	go func() {
		c, err := cli.e.Dial(context.Background(), local, remote)
		ch <- dialResult{conn: c, err: err}
	}()

	if err := waitPacket(cli.out); err != nil {
		return nil, nil, err
	}
	if err := deliverInto(cli.out, srv.e); err != nil {
		return nil, nil, err
	}
	if err := waitPacket(srv.out); err != nil {
		return nil, nil, err
	}
	if err := deliverInto(srv.out, cli.e); err != nil {
		return nil, nil, err
	}
	if err := waitPacket(cli.out); err != nil {
		return nil, nil, err
	}
	if err := deliverInto(cli.out, srv.e); err != nil {
		return nil, nil, err
	}

	var res dialResult
	select {
	case res = <-ch:
	case <-time.After(5 * time.Second):
		return nil, nil, fmt.Errorf("Dial did not complete")
	}
	if res.err != nil {
		return nil, nil, res.err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sc, err := l.Accept(ctx)
	if err != nil {
		return nil, nil, err
	}
	return res.conn, sc, nil
}

func teardownPairE(cli, srv *tcpStack, cc, sc tcpterm.Conn) error {
	if err := cc.Close(); err != nil {
		return err
	}
	if err := deliverInto(cli.out, srv.e); err != nil {
		return err
	}
	if err := deliverInto(srv.out, cli.e); err != nil {
		return err
	}
	if err := sc.Close(); err != nil {
		return err
	}
	if err := deliverInto(srv.out, cli.e); err != nil {
		return err
	}
	if err := deliverInto(cli.out, srv.e); err != nil {
		return err
	}
	cli.clock.Advance(200 * time.Millisecond)
	cli.e.Tick(cli.clock.Now())
	return nil
}

func waitPacket(q *packetQueue) error {
	return q.waitTimeout(5 * time.Second)
}
