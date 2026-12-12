package native

// Reliability contract tests.
//
// The forwarding data plane must survive four classes of failure without
// corrupting connection state or leaking resources:
//
//   - disconnect: the peer resets or disappears mid-flight;
//   - timeout: a blocked call, handshake or retransmission deadline expires;
//   - bad packet: malformed input is rejected before it can touch a flow;
//   - retry: lost or rejected output is retransmitted only while it is still
//     outstanding.
//
// Every test below pins one of those externally visible contracts. The tests
// use the deterministic fake clock from native_test.go so retransmission
// timing is exact; the only wall-clock waits are the public Read/Write
// deadline tests, which exist specifically to exercise time.Time semantics.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
)

// validTCPFixture returns a valid IPv4 SYN packet addressed to serverAddr. It
// gives each bad-packet case a known-good starting point so the test only
// mutates the field under examination.
func validTCPFixture(t testing.TB) *pkt.Buffer {
	t.Helper()
	b, err := buildTCPPacket(clientAddr, serverAddr, 1000, 0, flagSYN, 64240,
		synOptions(1460, 0), nil, 1)
	if err != nil {
		t.Fatalf("buildTCPPacket: %v", err)
	}
	return b
}

// recomputeTCPChecksum refreshes the transport checksum after a test mutates
// the TCP header. It mirrors what a real sender does before transmitting.
func recomputeTCPChecksum(t testing.TB, b *pkt.Buffer, info ip.Info) {
	t.Helper()
	tcp := b.B[info.L4Off : info.L4Off+info.L4Len]
	binary.BigEndian.PutUint16(tcp[16:18], 0)
	sum := ip.L4Checksum(info.Src, info.Dst, info.Proto, tcp)
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(tcp[16:18], sum)
}

// TestContractDisconnectPeerResetWakesBlockedRead verifies that a peer RST is
// a terminal, immediately observable disconnect: blocked and future I/O calls
// fail with ErrReset, the flow leaves the connection table, and later segments
// for the dead tuple are treated as unknown flows instead of being delivered.
func TestContractDisconnectPeerResetWakesBlockedRead(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, sc, _ := establish(t, cli, srv)

	// Park a reader so the test proves the disconnect wakes blocked callers,
	// not merely that subsequent calls fail.
	readErr := make(chan error, 1)
	go func() {
		_, err := cc.Read(make([]byte, 1))
		readErr <- err
	}()

	sc.mu.Lock()
	seq, ack := sc.sndNxt, sc.rcvNxt
	sc.mu.Unlock()
	rst, err := buildTCPPacket(serverAddr, clientAddr, seq, ack, flagRST|flagACK, 0, nil, nil, 42)
	if err != nil {
		t.Fatalf("build RST: %v", err)
	}
	if err := cli.e.Inject(rst); err != nil {
		t.Fatalf("Inject RST: %v", err)
	}

	select {
	case err := <-readErr:
		if !errors.Is(err, ErrReset) {
			t.Fatalf("blocked Read after RST = %v, want ErrReset", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked Read was not woken by peer RST")
	}

	if _, err := cc.Write([]byte("after reset")); !errors.Is(err, ErrReset) {
		t.Fatalf("Write after RST = %v, want ErrReset", err)
	}
	if got := stateOf(cc); got != StateClosed {
		t.Fatalf("state after RST = %v, want CLOSED", got)
	}
	if got := cli.e.Stats().Conns; got != 0 {
		t.Fatalf("Conns after RST = %d, want 0", got)
	}

	// A segment that races with the reset must not revive the deleted flow.
	late, err := buildTCPPacket(serverAddr, clientAddr, seq+1, ack, flagACK|flagPSH,
		65535, nil, []byte("late"), 43)
	if err != nil {
		t.Fatalf("build late segment: %v", err)
	}
	if err := cli.e.Inject(late); !errors.Is(err, ErrNoConn) {
		t.Fatalf("Inject after RST = %v, want ErrNoConn", err)
	}
}

// TestContractTimeoutReadDeadlineLeavesConnUsable verifies that a read
// deadline is a recoverable timeout: it interrupts the blocked Read with
// os.ErrDeadlineExceeded but must not reset or close the connection. Clearing
// the deadline must allow normal traffic again.
func TestContractTimeoutReadDeadlineLeavesConnUsable(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, sc, _ := establish(t, cli, srv)

	if err := cc.SetDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatalf("SetDeadline: %v", err)
	}
	if _, err := cc.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("Read after deadline = %v, want os.ErrDeadlineExceeded", err)
	}
	if got := stateOf(cc); got != StateEstablished {
		t.Fatalf("state after read deadline = %v, want ESTABLISHED", got)
	}

	// The timeout is not sticky: clear it and prove the same connection still
	// carries data in both directions.
	if err := cc.SetDeadline(time.Time{}); err != nil {
		t.Fatalf("clear deadline: %v", err)
	}
	payload := []byte("after read deadline")
	if _, err := sc.Write(payload); err != nil {
		t.Fatalf("server Write: %v", err)
	}
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)

	got := make([]byte, len(payload))
	if _, err := io.ReadFull(cc, got); err != nil {
		t.Fatalf("Read after clearing deadline: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("read payload = %q, want %q", got, payload)
	}
}

// TestContractTimeoutDialCancellationCleansUp verifies the active-open timeout
// contract: a cancelled Dial returns the context error, emits a reset for the
// half-open flow, accounts for the failed handshake exactly once, and leaves
// no connection behind.
func TestContractTimeoutDialCancellationCleansUp(t *testing.T) {
	cli := newTestStack(t, func(c *Config) {
		// Keep protocol-level retransmission out of the way; this test is
		// about the caller-visible context deadline.
		c.MaxRetransmits = 16
	})

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := cli.e.Dial(ctx, clientAddr, serverAddr); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Dial error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("cancelled Dial took %v, want prompt return", elapsed)
	}

	stats := cli.e.Stats()
	if stats.Conns != 0 {
		t.Fatalf("Conns after cancelled Dial = %d, want 0", stats.Conns)
	}
	if stats.HandshakeErr != 1 {
		t.Fatalf("HandshakeErr after cancelled Dial = %d, want 1", stats.HandshakeErr)
	}
	if stats.Resets != 1 {
		t.Fatalf("Resets after cancelled Dial = %d, want 1", stats.Resets)
	}

	cli.e.mu.Lock()
	_, exists := cli.e.conns[flowKey{src: serverAddr, dst: clientAddr, proto: protoTCP}]
	remaining := len(cli.e.conns)
	cli.e.mu.Unlock()
	if exists || remaining != 0 {
		t.Fatalf("cancelled Dial left %d connection(s), exists=%v", remaining, exists)
	}

	// The outbound stream must contain the original SYN and exactly one RST
	// so the peer can reclaim its half-open state.
	cli.out.waitPackets(t)
	pkts := cli.out.take()
	var sawSYN, sawRST bool
	for _, b := range pkts {
		seg := parsePacket(t, b)
		sawSYN = sawSYN || seg.has(flagSYN)
		sawRST = sawRST || seg.has(flagRST)
	}
	if !sawSYN || !sawRST {
		t.Fatalf("cancelled Dial packets sawSYN=%v sawRST=%v, want both", sawSYN, sawRST)
	}
}

// TestContractBadPacketRejectionMatrix drives every structural rejection path
// through Inject. Each case must return the documented sentinel, increment the
// drop counters, create no connection and emit no packet (in particular no RST
// for traffic that never belonged to a local flow).
func TestContractBadPacketRejectionMatrix(t *testing.T) {
	cases := []struct {
		name string
		want error
		make func(t *testing.T) *pkt.Buffer
	}{
		{
			name: "nil buffer",
			want: ErrMalformed,
			make: func(t *testing.T) *pkt.Buffer { return nil },
		},
		{
			name: "empty buffer",
			want: ip.ErrMalformed,
			make: func(t *testing.T) *pkt.Buffer { return &pkt.Buffer{} },
		},
		{
			name: "truncated IPv4 header",
			want: ip.ErrMalformed,
			make: func(t *testing.T) *pkt.Buffer {
				return &pkt.Buffer{B: []byte{0x45, 0x00, 0x00}, Len: 3}
			},
		},
		{
			name: "bad IPv4 header checksum",
			want: ErrChecksum,
			make: func(t *testing.T) *pkt.Buffer {
				b := validTCPFixture(t)
				b.B[10] ^= 0xff
				return b
			},
		},
		{
			name: "non-TCP protocol",
			want: ErrNotTCP,
			make: func(t *testing.T) *pkt.Buffer {
				b := validTCPFixture(t)
				b.B[9] = 17 // UDP in the IPv4 protocol field
				return b
			},
		},
		{
			name: "IPv4 fragment",
			want: ErrFragment,
			make: func(t *testing.T) *pkt.Buffer {
				b := validTCPFixture(t)
				info, err := ip.Parse(b.Bytes())
				if err != nil {
					t.Fatalf("ip.Parse: %v", err)
				}
				b.B[6] |= 0x20 // MF: the forwarder must reassemble first
				ip.UpdateChecksum(b.B, info)
				return b
			},
		},
		{
			name: "truncated TCP header",
			want: ErrMalformed,
			make: func(t *testing.T) *pkt.Buffer {
				b := validTCPFixture(t)
				binary.BigEndian.PutUint16(b.B[2:4], 30) // IPv4 total length
				b.Len = 30
				ip.UpdateChecksum(b.B, ip.Info{Version: ip.V4, IHL: 20})
				return b
			},
		},
		{
			name: "invalid TCP data offset",
			want: ErrMalformed,
			make: func(t *testing.T) *pkt.Buffer {
				b := validTCPFixture(t)
				info, err := ip.Parse(b.Bytes())
				if err != nil {
					t.Fatalf("ip.Parse: %v", err)
				}
				b.B[info.L4Off+12] = 0x40 // data offset 4, below the minimum 5
				recomputeTCPChecksum(t, b, info)
				return b
			},
		},
		{
			name: "bad TCP checksum",
			want: ErrChecksum,
			make: func(t *testing.T) *pkt.Buffer {
				b := validTCPFixture(t)
				info, err := ip.Parse(b.Bytes())
				if err != nil {
					t.Fatalf("ip.Parse: %v", err)
				}
				b.B[info.L4Off+16] ^= 0xff
				return b
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestStack(t, nil)
			if err := e.e.Inject(tc.make(t)); !errors.Is(err, tc.want) {
				t.Fatalf("Inject = %v, want %v", err, tc.want)
			}
			stats := e.e.Stats()
			if stats.InjectDrops != 1 || stats.Dropped != 1 {
				t.Fatalf("stats after bad packet = %+v, want InjectDrops=Dropped=1", stats)
			}
			if stats.Conns != 0 {
				t.Fatalf("Conns after bad packet = %d, want 0", stats.Conns)
			}
			if !e.out.empty() {
				t.Fatalf("bad packet emitted %d response packet(s)", len(e.out.take()))
			}
		})
	}
}

// TestContractBadPacketLeavesEstablishedFlowIntact verifies error isolation:
// a corrupted segment for an established flow is dropped without resetting or
// closing the connection, and valid traffic continues afterwards.
func TestContractBadPacketLeavesEstablishedFlowIntact(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, sc, _ := establish(t, cli, srv)

	cc.mu.Lock()
	seq, ack := cc.sndNxt, cc.rcvNxt
	cc.mu.Unlock()
	corrupt, err := buildTCPPacket(clientAddr, serverAddr, seq, ack, flagACK|flagPSH,
		65535, nil, []byte("corrupt payload"), 77)
	if err != nil {
		t.Fatalf("build corrupt segment: %v", err)
	}
	info, err := ip.Parse(corrupt.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	corrupt.B[info.L4Off+16] ^= 0xff // invalidate the TCP checksum

	if err := srv.e.Inject(corrupt); !errors.Is(err, ErrChecksum) {
		t.Fatalf("Inject corrupt data = %v, want ErrChecksum", err)
	}
	if got := stateOf(sc); got != StateEstablished {
		t.Fatalf("state after corrupt data = %v, want ESTABLISHED", got)
	}
	if got := srv.e.Stats().Conns; got != 1 {
		t.Fatalf("Conns after corrupt data = %d, want 1", got)
	}
	if !srv.out.empty() {
		t.Fatalf("corrupt data triggered %d response packet(s)", len(srv.out.take()))
	}

	// The same flow must still carry a clean payload.
	payload := []byte("still alive")
	if _, err := cc.Write(payload); err != nil {
		t.Fatalf("Write after corrupt data: %v", err)
	}
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)

	got := make([]byte, len(payload))
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("Read after corrupt data: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("read payload = %q, want %q", got, payload)
	}
}

// TestContractRetryIsExactAndStopsAfterAcknowledgement verifies the retry
// contract: an RTO retransmits the same sequence range and payload, counts the
// retransmission, and stops as soon as the cumulative ACK arrives. Extra timer
// ticks must not emit duplicate data after the flow is fully acknowledged.
func TestContractRetryIsExactAndStopsAfterAcknowledgement(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, sc, _ := establish(t, cli, srv)

	payload := []byte("retry contract payload")
	if _, err := cc.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	lost := cli.out.take()
	if len(lost) != 1 {
		t.Fatalf("initial transmission produced %d segments, want 1", len(lost))
	}
	orig := parsePacket(t, lost[0])

	// Drop the original segment and let the RTO fire.
	cli.clock.Advance(2 * time.Second)
	cli.e.Tick(cli.clock.Now())
	cli.out.waitPackets(t)
	retry := cli.out.take()
	if len(retry) != 1 {
		t.Fatalf("RTO produced %d segments, want 1", len(retry))
	}
	seg := parsePacket(t, retry[0])
	if seg.seq != orig.seq || !bytes.Equal(seg.data, orig.data) {
		t.Fatalf("retry seq=%d data=%q, want seq=%d data=%q",
			seg.seq, seg.data, orig.seq, orig.data)
	}
	if got := cli.e.Stats().Retransmits; got != 1 {
		t.Fatalf("Retransmits = %d, want 1", got)
	}

	// Deliver the retry and acknowledge it.
	if err := srv.e.Inject(retry[0]); err != nil {
		t.Fatalf("Inject retry: %v", err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload = %q, want %q", got, payload)
	}
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)

	cc.mu.Lock()
	pending := len(cc.unacked)
	cc.mu.Unlock()
	if pending != 0 {
		t.Fatalf("unacked segments after ACK = %d, want 0", pending)
	}

	// Advancing many RTO periods must not retransmit acknowledged data.
	for i := 0; i < 3; i++ {
		cli.clock.Advance(10 * time.Second)
		cli.e.Tick(cli.clock.Now())
		if !cli.out.empty() {
			t.Fatalf("tick %d after ACK emitted %d packet(s)", i, len(cli.out.take()))
		}
	}
	if got := cli.e.Stats().Retransmits; got != 1 {
		t.Fatalf("Retransmits after ACK = %d, want 1", got)
	}
}

// TestContractRetryExhaustionIsTerminal verifies that retries are bounded: an
// unacknowledged segment is retransmitted at most MaxRetransmits times, then
// the connection is reset, both pending and future I/O observe ErrTimeout, and
// the timer stops emitting packets for the dead flow.
func TestContractRetryExhaustionIsTerminal(t *testing.T) {
	cli := newTestStack(t, func(c *Config) {
		c.MaxRetransmits = 2
	})
	srv := newTestStack(t, nil)
	cc, _, _ := establish(t, cli, srv)

	if _, err := cc.Write([]byte("never acknowledged")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	cli.out.take() // drop the original segment

	for i := 0; i < 3; i++ {
		cli.clock.Advance(10 * time.Second)
		cli.e.Tick(cli.clock.Now())
		cli.out.waitPackets(t)
		cli.out.take()
	}

	if got := stateOf(cc); got != StateClosed {
		t.Fatalf("state after retry exhaustion = %v, want CLOSED", got)
	}
	if _, err := cc.Read(make([]byte, 1)); !errors.Is(err, ErrTimeout) {
		t.Fatalf("Read after retry exhaustion = %v, want ErrTimeout", err)
	}
	if _, err := cc.Write([]byte("x")); !errors.Is(err, ErrTimeout) {
		t.Fatalf("Write after retry exhaustion = %v, want ErrTimeout", err)
	}
	stats := cli.e.Stats()
	if stats.Retransmits != 2 {
		t.Fatalf("Retransmits = %d, want 2", stats.Retransmits)
	}
	if stats.Resets != 1 {
		t.Fatalf("Resets = %d, want 1", stats.Resets)
	}
	if stats.Conns != 0 {
		t.Fatalf("Conns = %d, want 0", stats.Conns)
	}

	// A closed flow must not keep retrying on later timer ticks.
	cli.clock.Advance(10 * time.Minute)
	cli.e.Tick(cli.clock.Now())
	if !cli.out.empty() {
		t.Fatalf("closed flow emitted %d packet(s) on a later tick", len(cli.out.take()))
	}
}

// TestContractRetrySurvivesTransientSinkFailure verifies that a failing
// outbound sink is treated as a recoverable send error: the segment stays
// outstanding, the error is accounted for, and a later timer tick retransmits
// it successfully once the link recovers.
func TestContractRetrySurvivesTransientSinkFailure(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, sc, _ := establish(t, cli, srv)

	payload := []byte("survives sink failure")
	if _, err := cc.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	cli.out.take() // lose the original segment too

	failures := 0
	cli.e.SetSink(func(*pkt.Buffer) error {
		failures++
		return io.ErrClosedPipe
	})
	cli.clock.Advance(2 * time.Second)
	cli.e.Tick(cli.clock.Now())
	if failures != 1 {
		t.Fatalf("failing sink calls = %d, want 1", failures)
	}
	stats := cli.e.Stats()
	if got := cli.e.stats.OutboundErrors.Load(); got == 0 {
		t.Fatal("OutboundErrors = 0, want a counted sink failure")
	}
	if stats.Retransmits != 1 {
		t.Fatalf("Retransmits after failed sink = %d, want 1", stats.Retransmits)
	}
	if got := stateOf(cc); got != StateEstablished {
		t.Fatalf("state after sink failure = %v, want ESTABLISHED", got)
	}

	// Restore the link and let the next RTO recover the still-unacked data.
	cli.e.SetSink(cli.out.send)
	cli.clock.Advance(10 * time.Second)
	cli.e.Tick(cli.clock.Now())
	cli.out.waitPackets(t)
	retry := cli.out.take()
	if len(retry) != 1 {
		t.Fatalf("recovery retransmission produced %d segments, want 1", len(retry))
	}
	seg := parsePacket(t, retry[0])
	if !bytes.Equal(seg.data, payload) {
		t.Fatalf("recovered payload = %q, want %q", seg.data, payload)
	}
	if err := srv.e.Inject(retry[0]); err != nil {
		t.Fatalf("Inject recovered retry: %v", err)
	}

	got := make([]byte, len(payload))
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload = %q, want %q", got, payload)
	}
}
