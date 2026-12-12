package native

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"time"
)

// TestRecoveryAfterPartialACK covers multi-segment RTO recovery where a
// cumulative ACK advances part of the window. The next RTO must retransmit
// only the segments that are still outstanding.
func TestRecoveryAfterPartialACK(t *testing.T) {
	cli := newTestStack(t, func(c *Config) { c.MSS = 64 })
	srv := newTestStack(t, func(c *Config) { c.MSS = 64 })
	cc, sc, _ := establish(t, cli, srv)

	payload := bytes.Repeat([]byte("0123456789abcdef"), 16) // 256 bytes = 4 x 64
	if _, err := cc.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	first := cli.out.take()
	if len(first) != 4 {
		t.Fatalf("initial transmission produced %d segments, want 4", len(first))
	}

	// Drop the whole window and force one RTO round.
	cli.clock.Advance(2 * time.Second)
	cli.e.Tick(cli.clock.Now())
	cli.out.waitPackets(t)
	retries := cli.out.take()
	if len(retries) != 4 {
		t.Fatalf("RTO round produced %d segments, want 4", len(retries))
	}

	// Deliver and ACK the first half only.
	for _, b := range retries[:2] {
		if err := srv.e.Inject(b); err != nil {
			t.Fatalf("Inject retry: %v", err)
		}
	}
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)

	cc.mu.Lock()
	una, nxt, pending := cc.sndUna, cc.sndNxt, len(cc.unacked)
	cc.mu.Unlock()
	if got := seqDiff(nxt, una); got != 128 {
		t.Fatalf("outstanding bytes after partial ACK = %d, want 128", got)
	}
	if pending != 2 {
		t.Fatalf("unacked segments after partial ACK = %d, want 2", pending)
	}

	// The next RTO must resend only bytes 128..255.
	cli.clock.Advance(10 * time.Second)
	cli.e.Tick(cli.clock.Now())
	cli.out.waitPackets(t)
	rest := cli.out.take()
	if len(rest) != 2 {
		t.Fatalf("second RTO round produced %d segments, want 2", len(rest))
	}
	for i, b := range rest {
		seg := parsePacket(t, b)
		want := payload[128+i*64 : 128+(i+1)*64]
		if !bytes.Equal(seg.data, want) {
			t.Fatalf("segment %d data = %q, want %q", i, seg.data, want)
		}
		if err := srv.e.Inject(b); err != nil {
			t.Fatalf("Inject remaining retry %d: %v", i, err)
		}
	}

	got := make([]byte, len(payload))
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("payload mismatch after partial-ACK recovery")
	}
	stats := cli.e.Stats()
	if stats.Retransmits != 6 {
		t.Fatalf("Retransmits = %d, want 6", stats.Retransmits)
	}
	if stats.Recovered != 2 {
		t.Fatalf("Recovered = %d, want 2", stats.Recovered)
	}
}

// TestDataTimeoutAbortsConnection verifies that repeated RTOs eventually
// abort a data connection and surface ErrTimeout to both Read and Write.
func TestDataTimeoutAbortsConnection(t *testing.T) {
	cli := newTestStack(t, func(c *Config) {
		c.MaxRetransmits = 2
	})
	srv := newTestStack(t, nil)
	cc, _, _ := establish(t, cli, srv)

	if _, err := cc.Write([]byte("never delivered")); err != nil {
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
		t.Fatalf("state after retransmit exhaustion = %v, want CLOSED", got)
	}
	if _, err := cc.Read(make([]byte, 1)); !errors.Is(err, ErrTimeout) {
		t.Fatalf("Read after timeout = %v, want ErrTimeout", err)
	}
	if _, err := cc.Write([]byte("x")); !errors.Is(err, ErrTimeout) {
		t.Fatalf("Write after timeout = %v, want ErrTimeout", err)
	}
	stats := cli.e.Stats()
	if stats.Retransmits != 2 {
		t.Fatalf("Retransmits = %d, want 2 before abort", stats.Retransmits)
	}
	if stats.Resets != 1 {
		t.Fatalf("Resets = %d, want 1", stats.Resets)
	}
	if stats.Conns != 0 {
		t.Fatalf("Conns = %d, want 0", stats.Conns)
	}
}

// TestHandshakeRecoversAfterRetransmittedSYN covers the happy path after an
// initial SYN loss: the retransmitted SYN still completes the handshake.
func TestHandshakeRecoversAfterRetransmittedSYN(t *testing.T) {
	cli := newTestStack(t, func(c *Config) {
		c.MaxRetransmits = 3
	})
	srv := newTestStack(t, nil)
	l, err := srv.e.Listen(serverAddr)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}

	dialCh := make(chan dialResult, 1)
	go func() {
		tc, err := cli.e.Dial(context.Background(), clientAddr, serverAddr)
		c, _ := tc.(*conn)
		dialCh <- dialResult{conn: c, err: err}
	}()

	cli.out.waitPackets(t)
	cli.out.take() // drop the first SYN

	cli.clock.Advance(2 * time.Second)
	cli.e.Tick(cli.clock.Now())
	cli.out.waitPackets(t)
	syn := cli.out.take()
	if len(syn) != 1 {
		t.Fatalf("SYN retransmission produced %d packets, want 1", len(syn))
	}

	if err := srv.e.Inject(syn[0]); err != nil {
		t.Fatalf("Inject retransmitted SYN: %v", err)
	}
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)

	var res dialResult
	select {
	case res = <-dialCh:
	case <-time.After(2 * time.Second):
		t.Fatal("Dial did not recover after SYN retransmission")
	}
	if res.err != nil {
		t.Fatalf("Dial: %v", res.err)
	}
	if got := stateOf(res.conn); got != StateEstablished {
		t.Fatalf("client state = %v, want ESTABLISHED", got)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	accepted, err := l.Accept(ctx)
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	_ = accepted.Close()

	stats := cli.e.Stats()
	if stats.Retransmits != 1 || stats.Dialed != 1 {
		t.Fatalf("stats = %+v, want Retransmits=1 Dialed=1", stats)
	}
}

// TestFastRetransmitRequiresThreeDuplicateACKs pins the duplicate-ACK
// threshold: two duplicates must not retransmit, the third must.
func TestFastRetransmitRequiresThreeDuplicateACKs(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, _, _ := establish(t, cli, srv)

	payload := []byte("needs three duplicates")
	if _, err := cc.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	cli.out.take() // drop the data segment

	cc.mu.Lock()
	dupAck := cc.sndUna
	cc.mu.Unlock()

	for i := 0; i < 2; i++ {
		b, err := buildTCPPacket(serverAddr, clientAddr, 1, dupAck, flagACK, 65535, nil, nil, uint16(i+1))
		if err != nil {
			t.Fatalf("build duplicate ACK: %v", err)
		}
		if err := cli.e.Inject(b); err != nil {
			t.Fatalf("Inject duplicate ACK: %v", err)
		}
	}
	if !cli.out.empty() {
		t.Fatalf("two duplicate ACKs emitted %d packets, want 0", len(cli.out.take()))
	}

	b, err := buildTCPPacket(serverAddr, clientAddr, 1, dupAck, flagACK, 65535, nil, nil, 3)
	if err != nil {
		t.Fatalf("build third duplicate ACK: %v", err)
	}
	if err := cli.e.Inject(b); err != nil {
		t.Fatalf("Inject third duplicate ACK: %v", err)
	}
	cli.out.waitPackets(t)
	pkts := cli.out.take()
	if len(pkts) != 1 {
		t.Fatalf("third duplicate ACK emitted %d packets, want 1", len(pkts))
	}
	if seg := parsePacket(t, pkts[0]); !bytes.Equal(seg.data, payload) {
		t.Fatalf("fast retransmit data = %q, want %q", seg.data, payload)
	}
	if got := cli.e.Stats().Retransmits; got != 1 {
		t.Fatalf("Retransmits = %d, want 1", got)
	}
}

// TestSACKRenegingFallsBackToOldestSegment covers a receiver that SACKs data
// it never delivered. When the scoreboard covers the whole window the sender
// must fall back to the oldest segment instead of stalling.
func TestSACKRenegingFallsBackToOldestSegment(t *testing.T) {
	cli := newTestStack(t, func(c *Config) { c.MSS = 64 })
	srv := newTestStack(t, func(c *Config) { c.MSS = 64 })
	cc, _, _ := establish(t, cli, srv)

	payload := bytes.Repeat([]byte("reneging"), 16) // 128 bytes = 2 x 64
	if _, err := cc.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	cli.out.take() // drop both segments

	cc.mu.Lock()
	base := cc.sndUna
	cc.mu.Unlock()

	opts := make([]byte, 12)
	opts[0] = tcpOptionSACK
	opts[1] = 10
	binary.BigEndian.PutUint32(opts[2:6], base)
	binary.BigEndian.PutUint32(opts[6:10], base+uint32(len(payload)))
	opts[10] = tcpOptionNOP
	opts[11] = tcpOptionNOP

	ack, err := buildTCPPacket(serverAddr, clientAddr, 1, base, flagACK, 65535, opts, nil, 1)
	if err != nil {
		t.Fatalf("build SACK ACK: %v", err)
	}
	if err := cli.e.Inject(ack); err != nil {
		t.Fatalf("Inject SACK ACK: %v", err)
	}

	cli.clock.Advance(2 * time.Second)
	cli.e.Tick(cli.clock.Now())
	cli.out.waitPackets(t)
	pkts := cli.out.take()
	if len(pkts) != 1 {
		t.Fatalf("reneging fallback emitted %d packets, want 1", len(pkts))
	}
	seg := parsePacket(t, pkts[0])
	if !bytes.Equal(seg.data, payload[:64]) {
		t.Fatalf("fallback retransmitted %q, want the oldest 64 bytes", seg.data)
	}
	stats := cli.e.Stats()
	if stats.Retransmits != 1 || stats.Recovered != 1 {
		t.Fatalf("stats = %+v, want Retransmits=1 Recovered=1", stats)
	}
}

// TestZeroWindowProbeAndWindowReopen forces a zero receive window, verifies
// the persist probe, then frees space and checks that queued data drains.
func TestZeroWindowProbeAndWindowReopen(t *testing.T) {
	cli := newTestStack(t, func(c *Config) { c.MSS = 64 })
	srv := newTestStack(t, func(c *Config) {
		c.MSS = 64
		c.RecvBuffer = 64
	})
	cc, sc, _ := establish(t, cli, srv)

	payload := bytes.Repeat([]byte("z"), 128)
	if _, err := cc.Write(payload); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	segs := cli.out.take()
	if len(segs) != 1 {
		t.Fatalf("zero-window setup emitted %d segments, want 1", len(segs))
	}
	if err := srv.e.Inject(segs[0]); err != nil {
		t.Fatalf("Inject first segment: %v", err)
	}
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)

	cc.mu.Lock()
	win, buffered, nxt := cc.sendWindowLocked(), len(cc.writeBuf)-cc.writeOff, cc.sndNxt
	cc.mu.Unlock()
	if win != 0 {
		t.Fatalf("send window = %d, want 0", win)
	}
	if buffered != 64 {
		t.Fatalf("buffered bytes = %d, want 64", buffered)
	}

	// First tick arms the persist timer; the second sends the probe.
	cli.clock.Advance(2 * time.Second)
	cli.e.Tick(cli.clock.Now())
	if !cli.out.empty() {
		t.Fatalf("persist arming emitted %d packets, want 0", len(cli.out.take()))
	}
	cli.clock.Advance(2 * time.Second)
	cli.e.Tick(cli.clock.Now())
	cli.out.waitPackets(t)
	probes := cli.out.take()
	if len(probes) != 1 {
		t.Fatalf("persist emitted %d packets, want 1", len(probes))
	}
	probe := parsePacket(t, probes[0])
	if len(probe.data) != 1 || probe.seq != nxt {
		t.Fatalf("probe = seq %d len %d, want seq %d len 1", probe.seq, len(probe.data), nxt)
	}

	// Reading frees one MSS; the receiver advertises a new window and the
	// sender must immediately flush the rest.
	got := make([]byte, 64)
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("Read first MSS: %v", err)
	}
	if !bytes.Equal(got, payload[:64]) {
		t.Fatalf("first read = %q", got)
	}
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)

	cli.out.waitPackets(t)
	rest := cli.out.take()
	if len(rest) != 1 {
		t.Fatalf("window reopen emitted %d segments, want 1", len(rest))
	}
	if seg := parsePacket(t, rest[0]); !bytes.Equal(seg.data, payload[64:]) {
		t.Fatalf("drained data = %q, want %q", seg.data, payload[64:])
	}
	if err := srv.e.Inject(rest[0]); err != nil {
		t.Fatalf("Inject drained segment: %v", err)
	}
	got = make([]byte, 64)
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("Read second MSS: %v", err)
	}
	if !bytes.Equal(got, payload[64:]) {
		t.Fatalf("second read = %q", got)
	}
}

// TestRSTMidStreamTransitionsToReset checks that an RST after data transfer
// closes the connection and wakes blocked callers with ErrReset.
func TestRSTMidStreamTransitionsToReset(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, sc, _ := establish(t, cli, srv)

	if _, err := cc.Write([]byte("before reset")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)
	got := make([]byte, len("before reset"))
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}

	sc.mu.Lock()
	seq, ack := sc.sndNxt, sc.rcvNxt
	sc.mu.Unlock()
	rst, err := buildTCPPacket(serverAddr, clientAddr, seq, ack, flagRST|flagACK, 0, nil, nil, 9)
	if err != nil {
		t.Fatalf("build RST: %v", err)
	}
	if err := cli.e.Inject(rst); err != nil {
		t.Fatalf("Inject RST: %v", err)
	}

	if got := stateOf(cc); got != StateClosed {
		t.Fatalf("state after RST = %v, want CLOSED", got)
	}
	if _, err := cc.Read(make([]byte, 1)); !errors.Is(err, ErrReset) {
		t.Fatalf("Read after RST = %v, want ErrReset", err)
	}
	if _, err := cc.Write([]byte("x")); !errors.Is(err, ErrReset) {
		t.Fatalf("Write after RST = %v, want ErrReset", err)
	}
	if got := cli.e.Stats().Conns; got != 0 {
		t.Fatalf("Conns after RST = %d, want 0", got)
	}
}

// TestSegmentBoundarySizes checks empty, exactly-MSS and MSS+1 writes.
func TestSegmentBoundarySizes(t *testing.T) {
	cli := newTestStack(t, func(c *Config) { c.MSS = 64 })
	srv := newTestStack(t, func(c *Config) { c.MSS = 64 })
	cc, sc, _ := establish(t, cli, srv)

	if n, err := cc.Write(nil); n != 0 || err != nil {
		t.Fatalf("Write(nil) = %d, %v", n, err)
	}
	if !cli.out.empty() {
		t.Fatalf("Write(nil) emitted %d packets", len(cli.out.take()))
	}

	exact := bytes.Repeat([]byte("e"), 64)
	if _, err := cc.Write(exact); err != nil {
		t.Fatalf("Write exact MSS: %v", err)
	}
	cli.out.waitPackets(t)
	one := cli.out.take()
	if len(one) != 1 {
		t.Fatalf("exact MSS produced %d segments, want 1", len(one))
	}
	if seg := parsePacket(t, one[0]); len(seg.data) != 64 {
		t.Fatalf("exact MSS segment length = %d, want 64", len(seg.data))
	}
	if err := srv.e.Inject(one[0]); err != nil {
		t.Fatalf("Inject exact MSS: %v", err)
	}
	buf := make([]byte, 64)
	if _, err := io.ReadFull(sc, buf); err != nil {
		t.Fatalf("Read exact MSS: %v", err)
	}
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)

	over := bytes.Repeat([]byte("o"), 65)
	if _, err := cc.Write(over); err != nil {
		t.Fatalf("Write MSS+1: %v", err)
	}
	cli.out.waitPackets(t)
	two := cli.out.take()
	if len(two) != 2 {
		t.Fatalf("MSS+1 produced %d segments, want 2", len(two))
	}
	sizes := []int{len(parsePacket(t, two[0]).data), len(parsePacket(t, two[1]).data)}
	if sizes[0] != 64 || sizes[1] != 1 {
		t.Fatalf("MSS+1 segment sizes = %v, want [64 1]", sizes)
	}
}

// TestFINRetransmissionCompletesClose drops the first FIN and verifies that
// the RTO path retransmits the control segment and advances to FIN_WAIT_2.
func TestFINRetransmissionCompletesClose(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, sc, _ := establish(t, cli, srv)

	if err := cc.CloseWrite(); err != nil {
		t.Fatalf("CloseWrite: %v", err)
	}
	cli.out.waitPackets(t)
	lost := cli.out.take()
	if len(lost) == 0 || parsePacket(t, lost[0]).flags&flagFIN == 0 {
		t.Fatal("CloseWrite did not emit a FIN")
	}

	cli.clock.Advance(2 * time.Second)
	cli.e.Tick(cli.clock.Now())
	cli.out.waitPackets(t)
	retry := cli.out.take()
	if len(retry) != 1 {
		t.Fatalf("FIN retransmission produced %d packets, want 1", len(retry))
	}
	fin := parsePacket(t, retry[0])
	if fin.flags&flagFIN == 0 {
		t.Fatalf("retransmitted flags = %#x, want FIN", fin.flags)
	}

	if err := srv.e.Inject(retry[0]); err != nil {
		t.Fatalf("Inject retransmitted FIN: %v", err)
	}
	if got := stateOf(sc); got != StateCloseWait {
		t.Fatalf("server state = %v, want CLOSE_WAIT", got)
	}
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)
	if got := stateOf(cc); got != StateFinWait2 {
		t.Fatalf("client state = %v, want FIN_WAIT_2", got)
	}
	if got := cli.e.Stats().Retransmits; got < 1 {
		t.Fatalf("Retransmits = %d, want >= 1", got)
	}
}

// TestSimultaneousCloseReachesTimeWait exercises the CLOSING path where both
// peers send FIN before acknowledging the other's.
func TestSimultaneousCloseReachesTimeWait(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)
	cc, sc, _ := establish(t, cli, srv)

	if err := cc.CloseWrite(); err != nil {
		t.Fatalf("client CloseWrite: %v", err)
	}
	if err := sc.CloseWrite(); err != nil {
		t.Fatalf("server CloseWrite: %v", err)
	}
	cli.out.waitPackets(t)
	clientFin := cli.out.take()
	srv.out.waitPackets(t)
	serverFin := srv.out.take()

	// Cross the FINs before either side sees the ACK.
	for _, b := range clientFin {
		if err := srv.e.Inject(b); err != nil {
			t.Fatalf("Inject client FIN: %v", err)
		}
	}
	for _, b := range serverFin {
		if err := cli.e.Inject(b); err != nil {
			t.Fatalf("Inject server FIN: %v", err)
		}
	}
	if got := stateOf(cc); got != StateClosing {
		t.Fatalf("client state = %v, want CLOSING", got)
	}
	if got := stateOf(sc); got != StateClosing {
		t.Fatalf("server state = %v, want CLOSING", got)
	}

	// Exchange the resulting ACKs; both sides enter TIME_WAIT.
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)
	if got := stateOf(cc); got != StateTimeWait {
		t.Fatalf("client state = %v, want TIME_WAIT", got)
	}
	if got := stateOf(sc); got != StateTimeWait {
		t.Fatalf("server state = %v, want TIME_WAIT", got)
	}

	cli.clock.Advance(time.Second)
	cli.e.Tick(cli.clock.Now())
	if got := cli.e.Stats().Conns; got != 0 {
		t.Fatalf("client Conns after TIME_WAIT reap = %d, want 0", got)
	}
}

// TestSequenceWraparoundDataTransfer exercises sequence-number wraparound on
// both directions with an ISN just below 2^32.
func TestSequenceWraparoundDataTransfer(t *testing.T) {
	nearWrap := func(c *Config) {
		c.MSS = 64
		c.ISN = func() uint32 { return 0xfffffff0 }
	}
	cli := newTestStack(t, nearWrap)
	srv := newTestStack(t, nearWrap)
	cc, sc, _ := establish(t, cli, srv)

	up := bytes.Repeat([]byte("u"), 200)
	if _, err := cc.Write(up); err != nil {
		t.Fatalf("client Write: %v", err)
	}
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)
	got := make([]byte, len(up))
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("server ReadFull: %v", err)
	}
	if !bytes.Equal(got, up) {
		t.Fatal("uplink payload mismatch across wraparound")
	}

	down := bytes.Repeat([]byte("d"), 200)
	if _, err := sc.Write(down); err != nil {
		t.Fatalf("server Write: %v", err)
	}
	srv.out.waitPackets(t)
	deliver(t, srv.out, cli.e)
	got = make([]byte, len(down))
	if _, err := io.ReadFull(cc, got); err != nil {
		t.Fatalf("client ReadFull: %v", err)
	}
	if !bytes.Equal(got, down) {
		t.Fatal("downlink payload mismatch across wraparound")
	}

	// A second round proves both sides kept consistent wrapped state.
	again := []byte("after-wrap")
	if _, err := cc.Write(again); err != nil {
		t.Fatalf("second client Write: %v", err)
	}
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)
	got = make([]byte, len(again))
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("second server ReadFull: %v", err)
	}
	if !bytes.Equal(got, again) {
		t.Fatal("post-wrap payload mismatch")
	}
}

// TestBufferReuseAcrossWrites drives many sequential write/read/ACK rounds so
// the receive-buffer, send-buffer and outSeg free lists are reused repeatedly.
func TestBufferReuseAcrossWrites(t *testing.T) {
	cli := newTestStack(t, func(c *Config) { c.MSS = 64 })
	srv := newTestStack(t, func(c *Config) { c.MSS = 64 })
	cc, sc, _ := establish(t, cli, srv)

	for i := 0; i < 64; i++ {
		payload := bytes.Repeat([]byte{byte('a' + i%26)}, 17+i%40)
		if _, err := cc.Write(payload); err != nil {
			t.Fatalf("round %d Write: %v", i, err)
		}
		cli.out.waitPackets(t)
		deliver(t, cli.out, srv.e)

		got := make([]byte, len(payload))
		if _, err := io.ReadFull(sc, got); err != nil {
			t.Fatalf("round %d ReadFull: %v", i, err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("round %d payload mismatch", i)
		}

		srv.out.waitPackets(t)
		deliver(t, srv.out, cli.e)
	}
}

// TestPartialReadThenAppend leaves unread bytes in the receive buffer while a
// new segment arrives, exercising append-after-partial-read reuse.
func TestPartialReadThenAppend(t *testing.T) {
	cli := newTestStack(t, func(c *Config) { c.MSS = 64 })
	srv := newTestStack(t, func(c *Config) { c.MSS = 64 })
	cc, sc, _ := establish(t, cli, srv)

	first := bytes.Repeat([]byte("a"), 64)
	if _, err := cc.Write(first); err != nil {
		t.Fatalf("Write first: %v", err)
	}
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)

	head := make([]byte, 32)
	if _, err := io.ReadFull(sc, head); err != nil {
		t.Fatalf("Read head: %v", err)
	}
	if !bytes.Equal(head, first[:32]) {
		t.Fatalf("head = %q", head)
	}

	second := bytes.Repeat([]byte("b"), 64)
	if _, err := cc.Write(second); err != nil {
		t.Fatalf("Write second: %v", err)
	}
	cli.out.waitPackets(t)
	deliver(t, cli.out, srv.e)

	got := make([]byte, 96)
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("Read tail+second: %v", err)
	}
	want := append(append([]byte(nil), first[32:]...), second...)
	if !bytes.Equal(got, want) {
		t.Fatalf("tail+second = %q, want %q", got, want)
	}
}

// TestRetransmitAfterAdditionalWrite appends a second write while the first is
// unacknowledged, then partially ACKs and retransmits. This guards the
// zero-copy segment view against send-buffer aliasing.
func TestRetransmitAfterAdditionalWrite(t *testing.T) {
	cli := newTestStack(t, func(c *Config) { c.MSS = 64 })
	srv := newTestStack(t, func(c *Config) { c.MSS = 64 })
	cc, sc, _ := establish(t, cli, srv)

	first := bytes.Repeat([]byte("1"), 128)
	if _, err := cc.Write(first); err != nil {
		t.Fatalf("Write first: %v", err)
	}
	cli.out.waitPackets(t)
	firstPkts := cli.out.take()
	if len(firstPkts) != 2 {
		t.Fatalf("first write produced %d segments, want 2", len(firstPkts))
	}

	second := bytes.Repeat([]byte("2"), 64)
	if _, err := cc.Write(second); err != nil {
		t.Fatalf("Write second: %v", err)
	}
	cli.out.waitPackets(t)
	secondPkts := cli.out.take()
	if len(secondPkts) != 1 {
		t.Fatalf("second write produced %d segments, want 1", len(secondPkts))
	}

	cc.mu.Lock()
	base := cc.sndUna
	cc.mu.Unlock()
	part, err := buildTCPPacket(serverAddr, clientAddr, 1, base+64, flagACK, 65535, nil, nil, 1)
	if err != nil {
		t.Fatalf("build partial ACK: %v", err)
	}
	if err := cli.e.Inject(part); err != nil {
		t.Fatalf("Inject partial ACK: %v", err)
	}

	cli.clock.Advance(2 * time.Second)
	cli.e.Tick(cli.clock.Now())
	cli.out.waitPackets(t)
	retries := cli.out.take()
	if len(retries) != 2 {
		t.Fatalf("retransmit produced %d segments, want 2", len(retries))
	}

	if err := srv.e.Inject(firstPkts[0]); err != nil {
		t.Fatalf("Inject first segment: %v", err)
	}
	for _, b := range retries {
		if err := srv.e.Inject(b); err != nil {
			t.Fatalf("Inject retry: %v", err)
		}
	}

	want := append(append([]byte(nil), first...), second...)
	got := make([]byte, len(want))
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("payload after append+retransmit mismatch: got %d bytes", len(got))
	}
}

// TestSendBufferCompactionKeepsMemoryBounded keeps one segment outstanding
// while acknowledging the rest, so the unacked queue never drains. The send
// buffer must compact instead of retaining every acknowledged byte.
func TestSendBufferCompactionKeepsMemoryBounded(t *testing.T) {
	cli := newTestStack(t, func(c *Config) { c.MSS = 64 })
	srv := newTestStack(t, func(c *Config) { c.MSS = 64 })
	cc, _, _ := establish(t, cli, srv)

	var last []byte
	var peak int
	for i := 0; i < 2000; i++ {
		last = bytes.Repeat([]byte{byte('a' + i%26)}, 64)
		if _, err := cc.Write(last); err != nil {
			t.Fatalf("round %d Write: %v", i, err)
		}
		cli.out.waitPackets(t)
		// The data is deliberately not delivered; cumulative ACKs drive the
		// window forward and leave only the newest segment outstanding.
		cli.out.take()

		cc.mu.Lock()
		ack := cc.sndNxt - 64
		if n := len(cc.writeBuf); n > peak {
			peak = n
		}
		cc.mu.Unlock()

		b, err := buildTCPPacket(serverAddr, clientAddr, 1, ack, flagACK, 65535, nil, nil, uint16(i+1))
		if err != nil {
			t.Fatalf("round %d build ACK: %v", i, err)
		}
		if err := cli.e.Inject(b); err != nil {
			t.Fatalf("round %d Inject ACK: %v", i, err)
		}
	}
	if limit := compactWriteBufAt + 4*64; peak > limit {
		t.Fatalf("send buffer peaked at %d bytes, want <= %d", peak, limit)
	}

	// Compaction repoints outstanding segment data. Force an RTO and check the
	// retransmission still carries the last payload intact.
	cli.clock.Advance(2 * time.Second)
	cli.e.Tick(cli.clock.Now())
	cli.out.waitPackets(t)
	retries := cli.out.take()
	if len(retries) != 1 {
		t.Fatalf("RTO after compaction emitted %d packets, want 1", len(retries))
	}
	if seg := parsePacket(t, retries[0]); !bytes.Equal(seg.data, last) {
		t.Fatalf("retransmitted data = %q, want %q", seg.data, last)
	}
}
