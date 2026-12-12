package bench

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tcpterm"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
)

var (
	clientAddr = netip.MustParseAddrPort("10.0.0.1:40000")
	serverAddr = netip.MustParseAddrPort("10.0.0.2:8080")
)

// fakeClock is a deterministic monotonic nanosecond clock shared by a pair of
// benchmark stacks and their sinks.
type fakeClock struct {
	mu  sync.Mutex
	now int64
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: int64(time.Second)}
}

func (c *fakeClock) Now() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now += int64(d)
	c.mu.Unlock()
}

// packetQueue captures packets emitted by an engine without doing any I/O.
// The benchmark loop drains it explicitly, so the sink itself stays out of the
// measured path.
type packetQueue struct {
	mu    sync.Mutex
	pkts  []*pkt.Buffer
	notif chan struct{}
}

func newPacketQueue() *packetQueue {
	return &packetQueue{notif: make(chan struct{}, 1)}
}

func (q *packetQueue) send(b *pkt.Buffer) error {
	q.mu.Lock()
	q.pkts = append(q.pkts, b)
	q.mu.Unlock()
	select {
	case q.notif <- struct{}{}:
	default:
	}
	return nil
}

func (q *packetQueue) take() []*pkt.Buffer {
	q.mu.Lock()
	out := q.pkts
	q.pkts = nil
	q.mu.Unlock()
	// Drop one wakeup token for the batch we just removed. The check in
	// waitTimeout tolerates any remaining stale token.
	select {
	case <-q.notif:
	default:
	}
	return out
}

func (q *packetQueue) wait(tb testing.TB) {
	tb.Helper()
	if err := q.waitTimeout(5 * time.Second); err != nil {
		tb.Fatal(err)
	}
}

// waitTimeout waits until at least one packet is queued. It verifies the queue
// length rather than trusting the notification channel alone, so a stale
// wakeup token left by a previous handshake cannot be mistaken for a packet.
func (q *packetQueue) waitTimeout(d time.Duration) error {
	deadline := time.Now().Add(d)
	for {
		q.mu.Lock()
		n := len(q.pkts)
		q.mu.Unlock()
		if n > 0 {
			return nil
		}
		remain := time.Until(deadline)
		if remain <= 0 {
			return fmt.Errorf("timed out waiting for an outbound packet")
		}
		wait := 10 * time.Millisecond
		if remain < wait {
			wait = remain
		}
		select {
		case <-q.notif:
		case <-time.After(wait):
		}
	}
}

// tcpStack bundles an engine with its fake clock and packet sink.
type tcpStack struct {
	e     *native.Engine
	clock *fakeClock
	out   *packetQueue
}

func newTCPStack(tb testing.TB, tweak func(*native.Config)) *tcpStack {
	tb.Helper()
	clk := newFakeClock()
	cfg := native.DefaultConfig()
	cfg.TickInterval = time.Hour
	cfg.Now = clk.Now
	cfg.InitialRTO = time.Second
	cfg.MinRTO = 10 * time.Millisecond
	cfg.MaxRTO = 10 * time.Second
	cfg.TimeWait = 100 * time.Millisecond
	cfg.ShutdownGrace = 10 * time.Millisecond
	cfg.WindowScale = 0
	cfg.Backlog = 8
	cfg.MSS = 1460
	var isn uint32
	var isnMu sync.Mutex
	cfg.ISN = func() uint32 {
		isnMu.Lock()
		defer isnMu.Unlock()
		isn += 1000
		return isn
	}
	if tweak != nil {
		tweak(&cfg)
	}
	e, err := native.New(cfg)
	if err != nil {
		tb.Fatalf("native.New: %v", err)
	}
	q := newPacketQueue()
	e.SetSink(q.send)
	return &tcpStack{e: e, clock: clk, out: q}
}

func closeTCPStack(tb testing.TB, s *tcpStack) {
	tb.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.e.Close(ctx); err != nil {
		tb.Errorf("engine.Close: %v", err)
	}
}

// deliverInto injects every queued packet into dst. It returns an error
// instead of failing the benchmark so it can be used from parallel bodies.
func deliverInto(from *packetQueue, dst *native.Engine) error {
	for _, b := range from.take() {
		if err := dst.Inject(b); err != nil &&
			!errors.Is(err, native.ErrNoConn) &&
			!errors.Is(err, native.ErrClosed) {
			return err
		}
	}
	return nil
}

func deliverPackets(tb testing.TB, from *packetQueue, dst *native.Engine) {
	tb.Helper()
	if err := deliverInto(from, dst); err != nil {
		tb.Fatalf("Inject: %v", err)
	}
}

func listenTCP(tb testing.TB, srv *tcpStack, addr netip.AddrPort) tcpterm.Listener {
	tb.Helper()
	l, err := srv.e.Listen(addr)
	if err != nil {
		tb.Fatalf("Listen(%v): %v", addr, err)
	}
	return l
}

type dialResult struct {
	conn tcpterm.Conn
	err  error
}

// dialAccept runs a full three-way handshake against an existing listener and
// returns both endpoint connections.
func dialAccept(tb testing.TB, cli, srv *tcpStack, l tcpterm.Listener, local, remote netip.AddrPort) (tcpterm.Conn, tcpterm.Conn) {
	tb.Helper()
	ch := make(chan dialResult, 1)
	go func() {
		c, err := cli.e.Dial(context.Background(), local, remote)
		ch <- dialResult{conn: c, err: err}
	}()

	cli.out.wait(tb) // SYN
	deliverPackets(tb, cli.out, srv.e)
	srv.out.wait(tb) // SYN-ACK
	deliverPackets(tb, srv.out, cli.e)
	cli.out.wait(tb) // ACK
	deliverPackets(tb, cli.out, srv.e)

	var res dialResult
	select {
	case res = <-ch:
	case <-time.After(5 * time.Second):
		tb.Fatal("Dial did not complete")
	}
	if res.err != nil {
		tb.Fatalf("Dial(%v -> %v): %v", local, remote, res.err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sc, err := l.Accept(ctx)
	if err != nil {
		tb.Fatalf("Accept: %v", err)
	}
	return res.conn, sc
}

// establishTCP creates a listener and completes one handshake.
func establishTCP(tb testing.TB, cli, srv *tcpStack, local, remote netip.AddrPort) (tcpterm.Conn, tcpterm.Conn) {
	tb.Helper()
	l := listenTCP(tb, srv, remote)
	return dialAccept(tb, cli, srv, l, local, remote)
}

// buildIPv4 serializes an IPv4 packet with a 20-byte header and refreshes the
// header checksum. The returned buffer is reusable across benchmark
// iterations when the consumer does not retain or mutate it.
func buildIPv4(src, dst netip.Addr, proto uint8, l4 []byte) *pkt.Buffer {
	raw := make([]byte, 20+len(l4))
	raw[0] = 0x45
	binary.BigEndian.PutUint16(raw[2:4], uint16(len(raw)))
	raw[8] = 64
	raw[9] = proto
	s, d := src.Unmap().As4(), dst.Unmap().As4()
	copy(raw[12:16], s[:])
	copy(raw[16:20], d[:])
	copy(raw[20:], l4)
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	return &pkt.Buffer{B: raw, Len: len(raw)}
}

// buildIPv4Fragment serializes one IPv4 fragment. fragOff is a byte offset and
// must be a multiple of eight.
func buildIPv4Fragment(src, dst netip.Addr, id uint16, proto uint8, fragOff int, more bool, payload []byte) *pkt.Buffer {
	raw := make([]byte, 20+len(payload))
	raw[0] = 0x45
	binary.BigEndian.PutUint16(raw[2:4], uint16(len(raw)))
	binary.BigEndian.PutUint16(raw[4:6], id)
	frag := uint16(fragOff / 8)
	if more {
		frag |= 0x2000
	}
	binary.BigEndian.PutUint16(raw[6:8], frag)
	raw[8] = 64
	raw[9] = proto
	s, d := src.Unmap().As4(), dst.Unmap().As4()
	copy(raw[12:16], s[:])
	copy(raw[16:20], d[:])
	copy(raw[20:], payload)
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	return &pkt.Buffer{B: raw, Len: len(raw)}
}
