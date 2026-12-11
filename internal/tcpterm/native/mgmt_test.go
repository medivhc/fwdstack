package native

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/trace"
)

// injectSyn sends a bare SYN from src to dst, optionally with the default MSS
// option, and returns any error from the engine.
func injectSyn(t testing.TB, e *Engine, src, dst netip.AddrPort, seq uint32, ipID uint16) error {
	t.Helper()
	opts := []byte{tcpOptionMSS, 4, 0x05, 0xb4}
	b, err := buildTCPPacket(src, dst, seq, 0, flagSYN, 64240, opts, nil, ipID)
	if err != nil {
		t.Fatalf("build SYN: %v", err)
	}
	return e.Inject(b)
}

func TestIdleTimeoutClosesConnection(t *testing.T) {
	cli := newTestStack(t, func(c *Config) {
		c.IdleTimeout = 2 * time.Second
	})
	srv := newTestStack(t, nil)
	cc, _, _ := establish(t, cli, srv)

	cli.clock.Advance(3 * time.Second)
	cli.e.Tick(cli.clock.Now())

	if got := stateOf(cc); got != StateClosed {
		t.Fatalf("state after idle timeout = %v, want CLOSED", got)
	}
	stats := cli.e.Stats()
	if stats.IdleTimeouts != 1 {
		t.Fatalf("IdleTimeouts = %d, want 1", stats.IdleTimeouts)
	}
	if stats.Resets != 1 {
		t.Fatalf("Resets = %d, want 1", stats.Resets)
	}
	if stats.Conns != 0 {
		t.Fatalf("Conns = %d, want 0", stats.Conns)
	}
	if _, err := cc.Read(make([]byte, 1)); !errors.Is(err, ErrIdleTimeout) {
		t.Fatalf("Read after idle timeout = %v, want ErrIdleTimeout", err)
	}
}

func TestApplicationActivityResetsIdleTimer(t *testing.T) {
	cli := newTestStack(t, func(c *Config) {
		c.IdleTimeout = 2 * time.Second
	})
	srv := newTestStack(t, nil)
	cc, sc, _ := establish(t, cli, srv)

	// Stay one second short of the idle deadline, then do real I/O. The read
	// and write must refresh the timer so the next tick keeps the connection.
	cli.clock.Advance(time.Second)
	srv.clock.Advance(time.Second)
	payload := []byte("keepalive")
	if _, err := cc.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)
	got := make([]byte, len(payload))
	if _, err := sc.Read(got); err != nil {
		t.Fatalf("Read: %v", err)
	}

	cli.clock.Advance(time.Second)
	srv.clock.Advance(time.Second)
	cli.e.Tick(cli.clock.Now())
	if got := stateOf(cc); got != StateEstablished {
		t.Fatalf("state = %v, want ESTABLISHED", got)
	}
}

func TestRateLimiterRejectsExcessConnections(t *testing.T) {
	srv := newTestStack(t, func(c *Config) {
		c.ConnRate = 1
		c.ConnBurst = 1
	})
	if _, err := srv.e.Listen(serverAddr); err != nil {
		t.Fatalf("Listen: %v", err)
	}

	if err := injectSyn(t, srv.e, clientAddr, serverAddr, 1000, 1); err != nil {
		t.Fatalf("first SYN: %v", err)
	}
	srv.out.waitPackets(t)
	srv.out.take() // SYN-ACK

	other := netip.MustParseAddrPort("10.0.0.9:41000")
	if err := injectSyn(t, srv.e, other, serverAddr, 5000, 2); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("second SYN error = %v, want ErrRateLimited", err)
	}
	stats := srv.e.Stats()
	if stats.RateLimited != 1 {
		t.Fatalf("RateLimited = %d, want 1", stats.RateLimited)
	}
	if stats.Dropped < 1 {
		t.Fatalf("Dropped = %d, want >= 1", stats.Dropped)
	}

	srv.out.waitPackets(t)
	pkts := srv.out.take()
	if len(pkts) == 0 || parsePacket(t, pkts[0]).flags&flagRST == 0 {
		t.Fatal("rate-limited SYN did not receive an RST")
	}

	// A new token becomes available after one second.
	srv.clock.Advance(time.Second)
	if err := injectSyn(t, srv.e, other, serverAddr, 5000, 3); err != nil {
		t.Fatalf("SYN after refill: %v", err)
	}
}

func TestGlobalConnLimitRejectsNewSyn(t *testing.T) {
	srv := newTestStack(t, func(c *Config) {
		c.MaxConns = 1
	})
	cli := newTestStack(t, nil)
	establish(t, cli, srv)

	other := netip.MustParseAddrPort("10.0.0.9:41000")
	if err := injectSyn(t, srv.e, other, serverAddr, 9000, 7); !errors.Is(err, ErrMaxConns) {
		t.Fatalf("SYN at connection limit = %v, want ErrMaxConns", err)
	}
	if stats := srv.e.Stats(); stats.Dropped < 1 {
		t.Fatalf("Dropped = %d, want >= 1", stats.Dropped)
	}
}

func TestPerListenerConnLimitRejectsNewSyn(t *testing.T) {
	srv := newTestStack(t, func(c *Config) {
		c.MaxConns = 8
		c.MaxConnsPerListener = 1
	})
	cli := newTestStack(t, nil)
	establish(t, cli, srv)

	other := netip.MustParseAddrPort("10.0.0.9:41000")
	if err := injectSyn(t, srv.e, other, serverAddr, 9000, 8); !errors.Is(err, ErrListenerFull) {
		t.Fatalf("SYN at listener limit = %v, want ErrListenerFull", err)
	}
}

func TestGracefulShutdownFinishesEstablishedConnection(t *testing.T) {
	cli := newTestStack(t, func(c *Config) {
		c.ShutdownGrace = 500 * time.Millisecond
	})
	srv := newTestStack(t, nil)
	_, sc, _ := establish(t, cli, srv)

	done := make(chan error, 1)
	go func() { done <- cli.e.Close(context.Background()) }()

	cli.out.waitPackets(t)
	pkts := cli.out.take()
	if len(pkts) == 0 {
		t.Fatal("graceful shutdown emitted no FIN")
	}
	fin := parsePacket(t, pkts[0])
	if fin.flags&flagFIN == 0 {
		t.Fatalf("shutdown packet flags = %#x, want FIN", fin.flags)
	}
	ackClient := fin.seq + 1

	sc.mu.Lock()
	srvSeq := sc.sndNxt
	sc.mu.Unlock()

	ack, err := buildTCPPacket(serverAddr, clientAddr, srvSeq, ackClient, flagACK, 65535, nil, nil, 10)
	if err != nil {
		t.Fatalf("build ACK: %v", err)
	}
	if err := cli.e.Inject(ack); err != nil {
		t.Fatalf("Inject FIN ACK: %v", err)
	}
	peerFin, err := buildTCPPacket(serverAddr, clientAddr, srvSeq, ackClient, flagFIN|flagACK, 65535, nil, nil, 11)
	if err != nil {
		t.Fatalf("build peer FIN: %v", err)
	}
	if err := cli.e.Inject(peerFin); err != nil {
		t.Fatalf("Inject peer FIN: %v", err)
	}

	// Drain TIME_WAIT with the deterministic clock.
	cli.clock.Advance(time.Second)
	cli.e.Tick(cli.clock.Now())

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not return after graceful FIN exchange")
	}
	stats := cli.e.Stats()
	if stats.GracefulClosed != 1 {
		t.Fatalf("GracefulClosed = %d, want 1", stats.GracefulClosed)
	}
	if stats.Resets != 0 {
		t.Fatalf("Resets = %d, want 0 for a graceful close", stats.Resets)
	}
	if err := cli.e.Close(context.Background()); err != nil {
		t.Fatalf("second Close = %v, want nil", err)
	}
}

func TestRetransmitStatsAreExported(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, _, _ := establish(t, cli, srv)

	if _, err := cc.Write([]byte("lost segment")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	cli.out.take() // drop the data segment

	cli.clock.Advance(2 * time.Second)
	cli.e.Tick(cli.clock.Now())

	stats := cli.e.Stats()
	if stats.Retransmits < 1 {
		t.Fatalf("Retransmits = %d, want >= 1", stats.Retransmits)
	}
	if stats.Recovered < 1 {
		t.Fatalf("Recovered = %d, want >= 1", stats.Recovered)
	}
	if stats.Conns != 1 {
		t.Fatalf("Conns = %d, want 1", stats.Conns)
	}
}

func TestMalformedInputCountsAsDropped(t *testing.T) {
	srv := newTestStack(t, nil)
	b, err := buildTCPPacket(clientAddr, serverAddr, 1, 0, flagACK|flagPSH, 64240, nil, []byte("payload"), 1)
	if err != nil {
		t.Fatalf("build packet: %v", err)
	}
	b.B[len(b.B)-1] ^= 0xff // corrupt the payload so the checksum fails
	if err := srv.e.Inject(b); !errors.Is(err, ErrChecksum) {
		t.Fatalf("Inject corrupt packet = %v, want ErrChecksum", err)
	}
	if stats := srv.e.Stats(); stats.Dropped != 1 || stats.InjectDrops != 1 {
		t.Fatalf("stats = %+v, want Dropped=InjectDrops=1", stats)
	}
}

func TestTraceEmitsLifecycleEvents(t *testing.T) {
	tr, err := trace.New(trace.Config{
		Path:     "-",
		Capacity: 256,
		MinLevel: trace.LevelDebug,
	})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })

	srv := newTestStack(t, func(c *Config) {
		c.Trace = tr
		c.IdleTimeout = time.Second
	})
	cli := newTestStack(t, nil)
	establish(t, cli, srv)

	srv.clock.Advance(2 * time.Second)
	srv.e.Tick(srv.clock.Now())

	names := make(map[string]bool)
	for _, ev := range tr.Snapshot() {
		names[ev.Name] = true
	}
	for _, want := range []string{
		"tcp.listen",
		"tcp.conn.open",
		"tcp.conn.idle_timeout",
		"tcp.conn.close",
	} {
		if !names[want] {
			t.Fatalf("missing trace event %q in %v", want, names)
		}
	}
}
