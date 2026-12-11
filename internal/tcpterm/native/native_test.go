package native

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

// fakeClock is a deterministic monotonic nanosecond clock.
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

func (c *fakeClock) Advance(d time.Duration) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now += int64(d)
	return c.now
}

// packetQueue captures packets emitted by an engine.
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
	defer q.mu.Unlock()
	out := q.pkts
	q.pkts = nil
	return out
}

func (q *packetQueue) empty() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.pkts) == 0
}

func (q *packetQueue) waitPackets(t testing.TB) {
	t.Helper()
	select {
	case <-q.notif:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for outbound packet")
	}
}

// testStack bundles an engine with its deterministic clock and sink.
type testStack struct {
	e     *Engine
	clock *fakeClock
	out   *packetQueue
}

func newTestStack(t testing.TB, tweak func(*Config)) *testStack {
	t.Helper()
	clk := newFakeClock()
	cfg := DefaultConfig()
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
	e, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	q := newPacketQueue()
	e.SetSink(q.send)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = e.Close(ctx)
	})
	return &testStack{e: e, clock: clk, out: q}
}

// deliver injects every packet queued by from into dst. Unknown flows are
// ignored because a closing peer may legitimately emit a final RST.
func deliver(t testing.TB, from *packetQueue, dst *Engine) int {
	t.Helper()
	pkts := from.take()
	for _, b := range pkts {
		err := dst.Inject(b)
		if err == nil || errors.Is(err, ErrNoConn) || errors.Is(err, ErrClosed) {
			continue
		}
		t.Fatalf("Inject: %v", err)
	}
	return len(pkts)
}

func parsePacket(t testing.TB, b *pkt.Buffer) tcpSegment {
	t.Helper()
	info, err := ip.Parse(b.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	seg, err := parseSegment(b.Bytes(), info)
	if err != nil {
		t.Fatalf("parseSegment: %v", err)
	}
	return seg
}

func findConn(t testing.TB, e *Engine, src, dst netip.AddrPort) *conn {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.conns[flowKey{src: src, dst: dst, proto: protoTCP}]
	if c == nil {
		t.Fatalf("no connection %v -> %v", src, dst)
	}
	return c
}

func stateOf(c *conn) State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

type dialResult struct {
	conn *conn
	err  error
}

var (
	clientAddr = netip.MustParseAddrPort("10.0.0.1:40000")
	serverAddr = netip.MustParseAddrPort("10.0.0.2:8080")
)

// establish performs a full handshake on the default IPv4 addresses.
func establish(t testing.TB, cli, srv *testStack) (*conn, *conn, *listener) {
	t.Helper()
	return establishAt(t, cli, srv, clientAddr, serverAddr)
}

// establishAt performs a full handshake and returns both endpoint connections.
func establishAt(t testing.TB, cli, srv *testStack, local, remote netip.AddrPort) (*conn, *conn, *listener) {
	t.Helper()
	l, err := srv.e.Listen(remote)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	dialCh := make(chan dialResult, 1)
	go func() {
		tc, err := cli.e.Dial(context.Background(), local, remote)
		c, _ := tc.(*conn)
		dialCh <- dialResult{conn: c, err: err}
	}()

	cli.out.waitPackets(t) // SYN
	deliver(t, cli.out, srv.e)
	srv.out.waitPackets(t) // SYN-ACK
	deliver(t, srv.out, cli.e)
	cli.out.waitPackets(t) // ACK
	deliver(t, cli.out, srv.e)

	var res dialResult
	select {
	case res = <-dialCh:
	case <-time.After(2 * time.Second):
		t.Fatal("dial did not complete")
	}
	if res.err != nil {
		t.Fatalf("Dial: %v", res.err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	sconn, err := l.Accept(ctx)
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	sc, ok := sconn.(*conn)
	if !ok {
		t.Fatalf("Accept returned %T", sconn)
	}
	return res.conn, sc, l.(*listener)
}

func TestHandshakeEstablishesBothSides(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, sc, l := establish(t, cli, srv)

	if got := stateOf(cc); got != StateEstablished {
		t.Fatalf("client state = %v, want ESTABLISHED", got)
	}
	if got := stateOf(sc); got != StateEstablished {
		t.Fatalf("server state = %v, want ESTABLISHED", got)
	}
	if cc.LocalAddr() != clientAddr || cc.RemoteAddr() != serverAddr {
		t.Fatalf("client addrs = %v/%v", cc.LocalAddr(), cc.RemoteAddr())
	}
	if sc.LocalAddr() != serverAddr || sc.RemoteAddr() != clientAddr {
		t.Fatalf("server addrs = %v/%v", sc.LocalAddr(), sc.RemoteAddr())
	}
	if l.Addr() != serverAddr {
		t.Fatalf("listener addr = %v", l.Addr())
	}
	if stats := cli.e.Stats(); stats.Dialed != 1 || stats.Conns != 1 {
		t.Fatalf("client stats = %+v", stats)
	}
	if stats := srv.e.Stats(); stats.Accepted != 1 || stats.Conns != 1 {
		t.Fatalf("server stats = %+v", stats)
	}

	if !srv.e.Match(tcptermTuple(clientAddr, serverAddr)) {
		t.Fatal("server Match rejected established flow")
	}
	if !cli.e.Match(tcptermTuple(serverAddr, clientAddr)) {
		t.Fatal("client Match rejected established flow")
	}
	if srv.e.Match(tcptermTuple(netip.MustParseAddrPort("10.9.9.9:1"), netip.MustParseAddrPort("10.0.0.2:9999"))) {
		t.Fatal("server Match accepted foreign flow")
	}
}

func tcptermTuple(src, dst netip.AddrPort) tcpterm.Tuple {
	return tcpterm.Tuple{Src: src, Dst: dst, Proto: protoTCP}
}

func TestBidirectionalDataTransfer(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, sc, _ := establish(t, cli, srv)

	payload := []byte("hello over the tunnel")
	n, err := cc.Write(payload)
	if err != nil || n != len(payload) {
		t.Fatalf("client Write = %d, %v", n, err)
	}
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)

	got := make([]byte, len(payload))
	readDone := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(sc, got)
		readDone <- err
	}()
	select {
	case err := <-readDone:
		if err != nil {
			t.Fatalf("server ReadFull: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server read timed out")
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("server read %q, want %q", got, payload)
	}

	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)

	reply := []byte("acknowledged")
	if n, err := sc.Write(reply); err != nil || n != len(reply) {
		t.Fatalf("server Write = %d, %v", n, err)
	}
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)

	back := make([]byte, len(reply))
	if _, err := io.ReadFull(cc, back); err != nil {
		t.Fatalf("client ReadFull: %v", err)
	}
	if !bytes.Equal(back, reply) {
		t.Fatalf("client read %q, want %q", back, reply)
	}
}

func TestStateMachineTransitions(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	l, err := srv.e.Listen(serverAddr)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	_ = l
	if len(srv.e.listeners) != 1 {
		t.Fatal("listener not registered")
	}

	dialCh := make(chan dialResult, 1)
	go func() {
		tc, err := cli.e.Dial(context.Background(), clientAddr, serverAddr)
		c, _ := tc.(*conn)
		dialCh <- dialResult{conn: c, err: err}
	}()

	cli.out.waitPackets(t)
	cc := findConn(t, cli.e, serverAddr, clientAddr)
	if got := stateOf(cc); got != StateSynSent {
		t.Fatalf("client state after SYN = %v, want SYN_SENT", got)
	}
	deliver(t, cli.out, srv.e)
	sc := findConn(t, srv.e, clientAddr, serverAddr)
	if got := stateOf(sc); got != StateSynRecv {
		t.Fatalf("server state after SYN = %v, want SYN_RCVD", got)
	}

	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)
	if got := stateOf(cc); got != StateEstablished {
		t.Fatalf("client state after SYN-ACK = %v, want ESTABLISHED", got)
	}

	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)
	if got := stateOf(sc); got != StateEstablished {
		t.Fatalf("server state after ACK = %v, want ESTABLISHED", got)
	}

	if err := cc.CloseWrite(); err != nil {
		t.Fatalf("CloseWrite: %v", err)
	}
	if got := stateOf(cc); got != StateFinWait1 {
		t.Fatalf("client state after FIN = %v, want FIN_WAIT_1", got)
	}
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)
	if got := stateOf(sc); got != StateCloseWait {
		t.Fatalf("server state after FIN = %v, want CLOSE_WAIT", got)
	}

	srv.out.waitPackets(t) // ACK of client FIN
	deliver(t, srv.out, cli.e)
	if got := stateOf(cc); got != StateFinWait2 {
		t.Fatalf("client state after FIN ACK = %v, want FIN_WAIT_2", got)
	}

	if err := sc.CloseWrite(); err != nil {
		t.Fatalf("server CloseWrite: %v", err)
	}
	if got := stateOf(sc); got != StateLastAck {
		t.Fatalf("server state after FIN = %v, want LAST_ACK", got)
	}
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)
	if got := stateOf(cc); got != StateTimeWait {
		t.Fatalf("client state after peer FIN = %v, want TIME_WAIT", got)
	}

	cli.out.waitPackets(t) // ACK of server FIN
	deliver(t, cli.out, srv.e)
	if got := stateOf(sc); got != StateClosed {
		t.Fatalf("server state after final ACK = %v, want CLOSED", got)
	}

	cli.clock.Advance(500 * time.Millisecond)
	cli.e.Tick(cli.clock.Now())
	cli.e.mu.Lock()
	_, still := cli.e.conns[flowKey{src: serverAddr, dst: clientAddr, proto: protoTCP}]
	cli.e.mu.Unlock()
	if still {
		t.Fatal("client TIME_WAIT connection was not reaped")
	}
}

func TestCloseDeliversFINAndEOF(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, sc, _ := establish(t, cli, srv)

	if err := cc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)
	if got := stateOf(sc); got != StateCloseWait {
		t.Fatalf("server state = %v, want CLOSE_WAIT", got)
	}
	buf := make([]byte, 4)
	if _, err := sc.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("server Read after FIN = %v, want EOF", err)
	}

	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)
	if got := stateOf(cc); got != StateFinWait2 {
		t.Fatalf("client state = %v, want FIN_WAIT_2", got)
	}

	if err := sc.Close(); err != nil {
		t.Fatalf("server Close: %v", err)
	}
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)
	if got := stateOf(cc); got != StateTimeWait {
		t.Fatalf("client state = %v, want TIME_WAIT", got)
	}
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)
	if got := stateOf(sc); got != StateClosed {
		t.Fatalf("server state = %v, want CLOSED", got)
	}
}

func TestSYNRetransmissionAndTimeout(t *testing.T) {
	cli := newTestStack(t, func(c *Config) {
		c.MaxRetransmits = 2
	})
	srv := newTestStack(t, nil)
	if _, err := srv.e.Listen(serverAddr); err != nil {
		t.Fatalf("Listen: %v", err)
	}

	dialCh := make(chan dialResult, 1)
	go func() {
		tc, err := cli.e.Dial(context.Background(), clientAddr, serverAddr)
		c, _ := tc.(*conn)
		dialCh <- dialResult{conn: c, err: err}
	}()

	cli.out.waitPackets(t)
	first := cli.out.take()
	if len(first) != 1 {
		t.Fatalf("first transmission produced %d packets", len(first))
	}
	orig := parsePacket(t, first[0])
	if !orig.has(flagSYN) || orig.has(flagACK) {
		t.Fatalf("first segment flags = %#x", orig.flags)
	}

	cli.clock.Advance(2 * time.Second)
	cli.e.Tick(cli.clock.Now())
	cli.out.waitPackets(t)
	retry := cli.out.take()
	if len(retry) != 1 {
		t.Fatalf("retransmission produced %d packets", len(retry))
	}
	seg := parsePacket(t, retry[0])
	if !seg.has(flagSYN) || seg.seq != orig.seq {
		t.Fatalf("retransmit = flags %#x seq %d, want SYN seq %d", seg.flags, seg.seq, orig.seq)
	}
	if got := cli.e.stats.Retransmits.Load(); got != 1 {
		t.Fatalf("retransmits = %d, want 1", got)
	}

	cli.clock.Advance(10 * time.Second)
	cli.e.Tick(cli.clock.Now())
	cli.out.waitPackets(t)
	cli.out.take()

	cli.clock.Advance(30 * time.Second)
	cli.e.Tick(cli.clock.Now())

	select {
	case res := <-dialCh:
		if !errors.Is(res.err, ErrTimeout) {
			t.Fatalf("Dial error = %v, want ErrTimeout", res.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dial timeout was not reported")
	}
	if got := cli.e.stats.HandshakeErr.Load(); got != 1 {
		t.Fatalf("handshake errors = %d, want 1", got)
	}
}

func TestOutOfOrderAndDuplicateDelivery(t *testing.T) {
	cli := newTestStack(t, func(c *Config) { c.MSS = 64 })
	srv := newTestStack(t, func(c *Config) { c.MSS = 64 })
	cc, sc, _ := establish(t, cli, srv)

	payload := bytes.Repeat([]byte("0123456789abcdef"), 12) // 192 bytes = 3 x 64
	if _, err := cc.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	pkts := cli.out.take()
	if len(pkts) != 3 {
		t.Fatalf("client emitted %d segments, want 3", len(pkts))
	}

	// Deliver the second and third segments before the first.
	for _, idx := range []int{1, 2} {
		if err := srv.e.Inject(pkts[idx]); err != nil {
			t.Fatalf("Inject segment %d: %v", idx, err)
		}
	}
	sc.mu.Lock()
	if got := len(sc.recvBuf); got != 0 {
		sc.mu.Unlock()
		t.Fatalf("out-of-order data entered the read buffer: %d bytes", got)
	}
	if sc.oooBytes != 128 {
		sc.mu.Unlock()
		t.Fatalf("out-of-order bytes = %d, want 128", sc.oooBytes)
	}
	sc.mu.Unlock()

	if err := srv.e.Inject(pkts[0]); err != nil {
		t.Fatalf("Inject first segment: %v", err)
	}
	if err := srv.e.Inject(pkts[0]); err != nil {
		t.Fatalf("Inject duplicate first segment: %v", err)
	}

	got := make([]byte, len(payload))
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("reassembled payload mismatch")
	}
	sc.mu.Lock()
	if sc.recvOff != 0 || len(sc.recvBuf) != 0 {
		sc.mu.Unlock()
		t.Fatalf("duplicate data left in receive buffer: off=%d len=%d", sc.recvOff, len(sc.recvBuf))
	}
	sc.mu.Unlock()
}

func TestInjectRejectsMalformedPackets(t *testing.T) {
	srv := newTestStack(t, nil)
	if _, err := srv.e.Listen(serverAddr); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	b, err := buildTCPPacket(clientAddr, serverAddr, 42, 0, flagSYN, 64240, synOptions(1460, 0), nil, 1)
	if err != nil {
		t.Fatalf("buildTCPPacket: %v", err)
	}
	b.B[len(b.B)-1] ^= 0xff // corrupt the TCP checksum field
	if err := srv.e.Inject(b); !errors.Is(err, ErrChecksum) {
		t.Fatalf("Inject corrupted = %v, want ErrChecksum", err)
	}

	udp, err := buildTCPPacket(clientAddr, serverAddr, 42, 0, flagSYN, 64240, nil, nil, 2)
	if err != nil {
		t.Fatalf("buildTCPPacket: %v", err)
	}
	udp.B[9] = 17 // protocol byte in the IPv4 header
	if err := srv.e.Inject(udp); !errors.Is(err, ErrNotTCP) {
		t.Fatalf("Inject non-TCP = %v, want ErrNotTCP", err)
	}

	valid, err := buildTCPPacket(clientAddr, serverAddr, 43, 0, flagACK, 64240, nil, nil, 3)
	if err != nil {
		t.Fatalf("buildTCPPacket: %v", err)
	}
	if err := srv.e.Inject(valid); !errors.Is(err, ErrNoConn) {
		t.Fatalf("Inject unknown ACK = %v, want ErrNoConn", err)
	}
	if got := srv.e.Stats().InjectDrops; got != 3 {
		t.Fatalf("inject drops = %d, want 3", got)
	}
}

func TestListenAndDialValidation(t *testing.T) {
	e := newTestStack(t, nil)
	if _, err := e.e.Listen(serverAddr); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	if _, err := e.e.Listen(serverAddr); !errors.Is(err, ErrAddrInUse) {
		t.Fatalf("duplicate Listen = %v, want ErrAddrInUse", err)
	}
	if _, err := e.e.Dial(context.Background(), netip.MustParseAddrPort("0.0.0.0:0"), serverAddr); !errors.Is(err, ErrMalformed) {
		t.Fatalf("Dial with unspecified local = %v, want ErrMalformed", err)
	}
	if _, err := e.e.Dial(context.Background(), clientAddr, netip.MustParseAddrPort("[::1]:8080")); !errors.Is(err, ErrMalformed) {
		t.Fatalf("Dial with mixed families = %v, want ErrMalformed", err)
	}
}

func TestDataRetransmission(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, sc, _ := establish(t, cli, srv)

	payload := []byte("retransmit me")
	if _, err := cc.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	lost := cli.out.take() // drop the original data segment
	if len(lost) != 1 {
		t.Fatalf("Write emitted %d packets, want 1", len(lost))
	}
	orig := parsePacket(t, lost[0])
	if !bytes.Equal(orig.data, payload) {
		t.Fatalf("original payload = %q", orig.data)
	}

	cli.clock.Advance(2 * time.Second)
	cli.e.Tick(cli.clock.Now())
	cli.out.waitPackets(t)
	retry := cli.out.take()
	if len(retry) != 1 {
		t.Fatalf("retransmission emitted %d packets, want 1", len(retry))
	}
	seg := parsePacket(t, retry[0])
	if seg.seq != orig.seq || !bytes.Equal(seg.data, payload) {
		t.Fatalf("retransmit seq=%d data=%q, want seq=%d data=%q", seg.seq, seg.data, orig.seq, payload)
	}
	if got := cli.e.stats.Retransmits.Load(); got != 1 {
		t.Fatalf("retransmits = %d, want 1", got)
	}

	if err := srv.e.Inject(retry[0]); err != nil {
		t.Fatalf("Inject retransmission: %v", err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload = %q, want %q", got, payload)
	}

	// The ACK advances sndUna and removes the segment from the retransmit set.
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)
	cc.mu.Lock()
	pending := len(cc.unacked)
	cc.mu.Unlock()
	if pending != 0 {
		t.Fatalf("unacked segments after ACK = %d, want 0", pending)
	}
}

func TestSACKRecoveryRetransmitsOnlyHole(t *testing.T) {
	cli := newTestStack(t, func(c *Config) { c.MSS = 64 })
	srv := newTestStack(t, func(c *Config) { c.MSS = 64 })
	cc, sc, _ := establish(t, cli, srv)

	payload := bytes.Repeat([]byte("abcdefgh"), 32) // 256 bytes = 4 x 64
	if _, err := cc.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	pkts := cli.out.take()
	if len(pkts) != 4 {
		t.Fatalf("client emitted %d segments, want 4", len(pkts))
	}

	// Lose the first segment and deliver the rest, which produces SACK ACKs.
	for _, idx := range []int{1, 2, 3} {
		if err := srv.e.Inject(pkts[idx]); err != nil {
			t.Fatalf("Inject segment %d: %v", idx, err)
		}
	}
	srv.out.waitPackets(t)
	acks := srv.out.take()
	sawSACK := false
	for _, b := range acks {
		if len(parsePacket(t, b).sackBlocks) > 0 {
			sawSACK = true
		}
	}
	if !sawSACK {
		t.Fatal("receiver did not emit any SACK blocks")
	}

	for _, b := range acks {
		if err := cli.e.Inject(b); err != nil {
			t.Fatalf("Inject SACK ACK: %v", err)
		}
	}
	cli.out.waitPackets(t)
	retries := cli.out.take()
	if len(retries) != 1 {
		t.Fatalf("SACK recovery emitted %d segments, want only the hole", len(retries))
	}
	seg := parsePacket(t, retries[0])
	if !bytes.Equal(seg.data, payload[:64]) {
		t.Fatalf("retransmitted %q, want the first 64 bytes", seg.data)
	}

	if err := srv.e.Inject(retries[0]); err != nil {
		t.Fatalf("Inject hole: %v", err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("SACK recovery reassembled the wrong payload")
	}
}

func TestNoSACKWithoutPeerNegotiation(t *testing.T) {
	srv := newTestStack(t, nil)
	l, err := srv.e.Listen(serverAddr)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}

	// A peer that advertises MSS only and no SACK-permitted option.
	mssOpt := []byte{tcpOptionMSS, 4, 0x05, 0xb4}
	syn, err := buildTCPPacket(clientAddr, serverAddr, 1000, 0, flagSYN, 64240, mssOpt, nil, 1)
	if err != nil {
		t.Fatalf("build SYN: %v", err)
	}
	if err := srv.e.Inject(syn); err != nil {
		t.Fatalf("Inject SYN: %v", err)
	}
	srv.out.waitPackets(t)
	synAck := parsePacket(t, srv.out.take()[0])

	ack, err := buildTCPPacket(clientAddr, serverAddr, 1001, synAck.seq+1, flagACK, 64240, nil, nil, 2)
	if err != nil {
		t.Fatalf("build ACK: %v", err)
	}
	if err := srv.e.Inject(ack); err != nil {
		t.Fatalf("Inject ACK: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	accepted, err := l.Accept(ctx)
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	sc := accepted.(*conn)
	if stateOf(sc) != StateEstablished {
		t.Fatalf("server state = %v", stateOf(sc))
	}

	holeData := bytes.Repeat([]byte("a"), 64)
	laterData := bytes.Repeat([]byte("b"), 64)
	later, err := buildTCPPacket(clientAddr, serverAddr, 1065, 1001, flagACK, 64240, nil, laterData, 3)
	if err != nil {
		t.Fatalf("build out-of-order data: %v", err)
	}
	if err := srv.e.Inject(later); err != nil {
		t.Fatalf("Inject out-of-order data: %v", err)
	}
	srv.out.waitPackets(t)
	for _, b := range srv.out.take() {
		if blocks := parsePacket(t, b).sackBlocks; len(blocks) != 0 {
			t.Fatalf("unnegotiated SACK blocks = %v", blocks)
		}
	}

	hole, err := buildTCPPacket(clientAddr, serverAddr, 1001, 1001, flagACK, 64240, nil, holeData, 4)
	if err != nil {
		t.Fatalf("build hole data: %v", err)
	}
	if err := srv.e.Inject(hole); err != nil {
		t.Fatalf("Inject hole data: %v", err)
	}
	got := make([]byte, 128)
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if !bytes.Equal(got, append(holeData, laterData...)) {
		t.Fatal("unexpected reassembled payload")
	}
}

func TestFastRetransmitAfterThreeDuplicateACKs(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, _, _ := establish(t, cli, srv)

	payload := []byte("fast retransmit")
	if _, err := cc.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	cli.out.take() // pretend the data segment was lost

	cc.mu.Lock()
	dupAck := cc.sndUna
	cc.mu.Unlock()
	for i := 0; i < 3; i++ {
		b, err := buildTCPPacket(serverAddr, clientAddr, 1, dupAck, flagACK, 65535, nil, nil, uint16(i+1))
		if err != nil {
			t.Fatalf("build duplicate ACK: %v", err)
		}
		if err := cli.e.Inject(b); err != nil {
			t.Fatalf("Inject duplicate ACK: %v", err)
		}
	}
	cli.out.waitPackets(t)
	pkts := cli.out.take()
	if len(pkts) != 1 {
		t.Fatalf("fast retransmit emitted %d packets, want 1", len(pkts))
	}
	seg := parsePacket(t, pkts[0])
	if !bytes.Equal(seg.data, payload) {
		t.Fatalf("fast retransmit data = %q, want %q", seg.data, payload)
	}
	if got := cli.e.stats.Retransmits.Load(); got != 1 {
		t.Fatalf("retransmits = %d, want 1", got)
	}
}

func TestIPv6HandshakeAndData(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	local := netip.MustParseAddrPort("[fd00::1]:40000")
	remote := netip.MustParseAddrPort("[fd00::2]:8080")
	cc, sc, _ := establishAt(t, cli, srv, local, remote)

	payload := []byte("ipv6 payload")
	if _, err := cc.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)

	got := make([]byte, len(payload))
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload = %q, want %q", got, payload)
	}
}

func TestDialRejectedByReset(t *testing.T) {
	cli := newTestStack(t, nil)
	dialCh := make(chan dialResult, 1)
	go func() {
		tc, err := cli.e.Dial(context.Background(), clientAddr, serverAddr)
		c, _ := tc.(*conn)
		dialCh <- dialResult{conn: c, err: err}
	}()
	cli.out.waitPackets(t)
	cli.out.take() // SYN

	rst, err := buildTCPPacket(serverAddr, clientAddr, 0, 0, flagRST|flagACK, 0, nil, nil, 1)
	if err != nil {
		t.Fatalf("build RST: %v", err)
	}
	if err := cli.e.Inject(rst); err != nil {
		t.Fatalf("Inject RST: %v", err)
	}
	select {
	case res := <-dialCh:
		if !errors.Is(res.err, ErrReset) {
			t.Fatalf("Dial error = %v, want ErrReset", res.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dial did not observe RST")
	}
}

func TestConnectionLimitSendsReset(t *testing.T) {
	srv := newTestStack(t, func(c *Config) { c.MaxConns = 1 })
	if _, err := srv.e.Listen(serverAddr); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	first, err := buildTCPPacket(clientAddr, serverAddr, 100, 0, flagSYN, 64240, synOptions(1460, 0), nil, 1)
	if err != nil {
		t.Fatalf("build first SYN: %v", err)
	}
	if err := srv.e.Inject(first); err != nil {
		t.Fatalf("Inject first SYN: %v", err)
	}
	srv.out.waitPackets(t)
	srv.out.take() // SYN-ACK

	secondAddr := netip.MustParseAddrPort("10.0.0.1:40001")
	second, err := buildTCPPacket(secondAddr, serverAddr, 200, 0, flagSYN, 64240, synOptions(1460, 0), nil, 2)
	if err != nil {
		t.Fatalf("build second SYN: %v", err)
	}
	if err := srv.e.Inject(second); !errors.Is(err, ErrMaxConns) {
		t.Fatalf("Inject second SYN = %v, want ErrMaxConns", err)
	}
	srv.out.waitPackets(t)
	pkts := srv.out.take()
	if len(pkts) != 1 {
		t.Fatalf("reset emission = %d packets, want 1", len(pkts))
	}
	rst := parsePacket(t, pkts[0])
	if !rst.has(flagRST) || !rst.has(flagACK) {
		t.Fatalf("reset flags = %#x, want RST|ACK", rst.flags)
	}
	if rst.ack != 201 {
		t.Fatalf("reset ack = %d, want 201", rst.ack)
	}
}

func TestStateNames(t *testing.T) {
	cases := map[State]string{
		StateClosed:      "CLOSED",
		StateListen:      "LISTEN",
		StateSynSent:     "SYN_SENT",
		StateSynRecv:     "SYN_RCVD",
		StateEstablished: "ESTABLISHED",
		StateFinWait1:    "FIN_WAIT_1",
		StateFinWait2:    "FIN_WAIT_2",
		StateCloseWait:   "CLOSE_WAIT",
		StateClosing:     "CLOSING",
		StateLastAck:     "LAST_ACK",
		StateTimeWait:    "TIME_WAIT",
	}
	for s, want := range cases {
		if got := s.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", s, got, want)
		}
	}
	if got := State(200).String(); got != "UNKNOWN" {
		t.Fatalf("State(200) = %q", got)
	}
}
