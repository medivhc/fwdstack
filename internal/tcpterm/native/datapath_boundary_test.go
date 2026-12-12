package native

// Data-path boundary regression tests for the W-15 zero-copy changes.
//
// The send buffer now hands slices directly to outstanding segments, compacts
// after the acknowledged prefix reaches a watermark, reuses segment descriptors
// from a bounded free list and reuses small receive buffers. These tests pin the
// externally visible consequences: byte-exact delivery across compaction,
// bounded per-connection memory, correct send-buffer accounting when a write
// blocks, and safe re-entry from a synchronous sink.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/pkt"
)

// waitNotEmpty waits until the queue has at least one packet, ignoring stale
// wake-up tokens left behind by earlier take calls.
func waitNotEmpty(t testing.TB, q *packetQueue) {
	t.Helper()
	for q.empty() {
		select {
		case <-q.notif:
		case <-time.After(2 * time.Second):
			buf := make([]byte, 1<<20)
			n := runtime.Stack(buf, true)
			t.Fatalf("timed out waiting for queued packets\n%s", buf[:n])
		}
	}
}

// injectCountingData injects every queued packet and returns the number of TCP
// payload bytes carried by the batch.
func injectCountingData(t testing.TB, from *packetQueue, dst *Engine) int {
	t.Helper()
	pkts := from.take()
	total := 0
	for _, b := range pkts {
		seg := parsePacket(t, b)
		total += len(seg.data)
		if err := dst.Inject(b); err != nil && !errors.Is(err, ErrNoConn) && !errors.Is(err, ErrClosed) {
			t.Fatalf("Inject: %v", err)
		}
	}
	return total
}

// TestDataPathCompactionStreamBoundary sends a stream longer than the write
// buffer watermark while deliberately keeping one segment outstanding. That
// forces repeated compaction, so the acknowledged prefix is rebased and every
// outstanding segment is repointed. The receiver still has to see exactly the
// original byte stream.
func TestDataPathCompactionStreamBoundary(t *testing.T) {
	const mss = 64
	const rounds = 1100 // 70.4 KiB, enough to compact at least once.
	cli := newTestStack(t, func(c *Config) { c.MSS = mss })
	srv := newTestStack(t, func(c *Config) { c.MSS = mss; c.RecvBuffer = 1 << 20 })
	cc, sc, _ := establish(t, cli, srv)

	want := make([]byte, 0, rounds*mss)
	got := make([]byte, 0, rounds*mss)
	var pending *pkt.Buffer
	pendingLen := 0
	peakFree := 0
	compactions := 0
	prevWriteOff := 0

	for i := 0; i < rounds; i++ {
		chunk := bytes.Repeat([]byte{byte('a' + i%26)}, mss)
		want = append(want, chunk...)
		if _, err := cc.Write(chunk); err != nil {
			t.Fatalf("round %d Write: %v", i, err)
		}
		waitNotEmpty(t, cli.out)
		pkts := cli.out.take()
		var data *pkt.Buffer
		dataLen := 0
		for _, b := range pkts {
			seg := parsePacket(t, b)
			if len(seg.data) > 0 {
				if data != nil {
					t.Fatalf("round %d emitted more than one data segment", i)
				}
				data = b
				dataLen = len(seg.data)
			}
		}
		if data == nil || dataLen != mss {
			t.Fatalf("round %d data segment len = %d, want %d", i, dataLen, mss)
		}

		// Deliver the previous segment now, but never the newest one. The
		// newest keeps the unacked queue non-empty so writeOff grows instead
		// of being rewound by a full drain.
		if pending != nil {
			if err := srv.e.Inject(pending); err != nil {
				t.Fatalf("round %d inject pending: %v", i, err)
			}
			read := make([]byte, pendingLen)
			if _, err := io.ReadFull(sc, read); err != nil {
				t.Fatalf("round %d ReadFull: %v", i, err)
			}
			got = append(got, read...)
			waitNotEmpty(t, srv.out)
			deliver(t, srv.out, cli.e)
		}
		pending = data
		pendingLen = dataLen

		cc.mu.Lock()
		bufLen := len(cc.writeBuf)
		freeLen := len(cc.freeSegs)
		unacked := len(cc.unacked)
		writeOff := cc.writeOff
		cc.mu.Unlock()

		if writeOff < prevWriteOff {
			compactions++
		}
		prevWriteOff = writeOff
		if freeLen > maxFreeSegs {
			t.Fatalf("round %d freeSegs = %d, limit %d", i, freeLen, maxFreeSegs)
		}
		if freeLen > peakFree {
			peakFree = freeLen
		}
		if bufLen > compactWriteBufAt+2*mss {
			t.Fatalf("round %d send buffer = %d, limit %d", i, bufLen, compactWriteBufAt+2*mss)
		}
		if unacked > 2 {
			t.Fatalf("round %d unacked = %d, want <= 2", i, unacked)
		}
	}

	if pending != nil {
		if err := srv.e.Inject(pending); err != nil {
			t.Fatalf("final inject: %v", err)
		}
		read := make([]byte, pendingLen)
		if _, err := io.ReadFull(sc, read); err != nil {
			t.Fatalf("final ReadFull: %v", err)
		}
		got = append(got, read...)
		waitNotEmpty(t, srv.out)
		deliver(t, srv.out, cli.e)
	}

	if !bytes.Equal(got, want) {
		for i := range want {
			if i >= len(got) || got[i] != want[i] {
				t.Fatalf("stream diverged at byte %d: got %v want %v", i, got[i], want[i])
			}
		}
		t.Fatalf("stream length = %d, want %d", len(got), len(want))
	}
	if compactions == 0 {
		t.Fatal("test did not observe a send-buffer compaction")
	}

	cc.mu.Lock()
	defer cc.mu.Unlock()
	if len(cc.writeBuf) != 0 || cc.writeOff != 0 || len(cc.unacked) != 0 {
		t.Fatalf("fully acknowledged stream left state: buf=%d off=%d unacked=%d",
			len(cc.writeBuf), cc.writeOff, len(cc.unacked))
	}
}

// TestDataPathSendBufferBlockingBoundary writes more than SendBuffer can hold,
// so Write must block and resume as ACKs release space. The accounting must
// never exceed SendBuffer and every byte must arrive exactly once.
func TestDataPathSendBufferBlockingBoundary(t *testing.T) {
	const mss = 64
	const sendBuffer = 3*mss + 17
	const total = 200*mss + 3

	cli := newTestStack(t, func(c *Config) { c.MSS = mss; c.SendBuffer = sendBuffer })
	srv := newTestStack(t, func(c *Config) { c.MSS = mss; c.RecvBuffer = 1 << 20 })
	cc, sc, _ := establish(t, cli, srv)

	want := make([]byte, total)
	for i := range want {
		want[i] = byte((i*7 + 3) % 251)
	}
	got := make([]byte, 0, total)

	writeCh := make(chan error, 1)
	writeN := 0
	go func() {
		n, err := cc.Write(want)
		writeN = n
		writeCh <- err
	}()

	for len(got) < total {
		// Deliver whatever the writer has produced. If it is currently
		// blocked on a full send buffer, the queue is empty and we wait for
		// the ACK we are about to send to wake it.
		n := injectCountingData(t, cli.out, srv.e)
		if n == 0 {
			waitNotEmpty(t, cli.out)
			n = injectCountingData(t, cli.out, srv.e)
		}
		if n == 0 {
			t.Fatalf("no data available with %d/%d bytes received", len(got), total)
		}
		chunk := make([]byte, n)
		if _, err := io.ReadFull(sc, chunk); err != nil {
			t.Fatalf("ReadFull %d bytes: %v", n, err)
		}
		got = append(got, chunk...)

		waitNotEmpty(t, srv.out)
		deliver(t, srv.out, cli.e)

		cc.mu.Lock()
		buffered := cc.sendBufferedLocked()
		cc.mu.Unlock()
		if buffered > sendBuffer {
			t.Fatalf("sendBuffered = %d, SendBuffer = %d", buffered, sendBuffer)
		}
	}

	select {
	case err := <-writeCh:
		if err != nil {
			t.Fatalf("Write: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked Write did not resume after ACKs")
	}
	if writeN != len(want) {
		t.Fatalf("Write returned %d, want %d", writeN, len(want))
	}
	if !bytes.Equal(got, want) {
		for i := range want {
			if i >= len(got) || got[i] != want[i] {
				t.Fatalf("payload diverged at byte %d", i)
			}
		}
		t.Fatalf("payload length = %d, want %d", len(got), len(want))
	}

	cc.mu.Lock()
	if buffered := cc.sendBufferedLocked(); buffered != 0 {
		cc.mu.Unlock()
		t.Fatalf("sendBuffered after full ACK = %d, want 0", buffered)
	}
	cc.mu.Unlock()
}

// TestDataPathOutSegFreeListBound fills the segment free list with one burst
// and then drains it in a second burst. The list must cap at maxFreeSegs and
// reused descriptors must still carry the right sequence and payload.
func TestDataPathOutSegFreeListBound(t *testing.T) {
	const mss = 64
	const warmup = 220 // grows cwnd past the burst size below
	const burstSegs = 128
	cli := newTestStack(t, func(c *Config) { c.MSS = mss })
	srv := newTestStack(t, func(c *Config) { c.MSS = mss; c.RecvBuffer = 1 << 20 })
	cc, sc, _ := establish(t, cli, srv)

	// Warm up cwnd with fully acknowledged one-segment rounds.
	for i := 0; i < warmup; i++ {
		payload := bytes.Repeat([]byte{byte('a' + i%26)}, mss)
		if _, err := cc.Write(payload); err != nil {
			t.Fatalf("warmup %d Write: %v", i, err)
		}
		if n := injectCountingData(t, cli.out, srv.e); n != mss {
			t.Fatalf("warmup %d delivered %d bytes, want %d", i, n, mss)
		}
		read := make([]byte, mss)
		if _, err := io.ReadFull(sc, read); err != nil {
			t.Fatalf("warmup %d ReadFull: %v", i, err)
		}
		waitNotEmpty(t, srv.out)
		deliver(t, srv.out, cli.e)
	}

	burst := make([]byte, burstSegs*mss)
	for i := range burst {
		burst[i] = byte('a' + i%26)
	}
	if _, err := cc.Write(burst); err != nil {
		t.Fatalf("burst Write: %v", err)
	}
	if n := injectCountingData(t, cli.out, srv.e); n != len(burst) {
		t.Fatalf("burst delivered %d bytes, want %d", n, len(burst))
	}
	read := make([]byte, len(burst))
	if _, err := io.ReadFull(sc, read); err != nil {
		t.Fatalf("burst ReadFull: %v", err)
	}
	if !bytes.Equal(read, burst) {
		t.Fatal("burst payload mismatch")
	}
	waitNotEmpty(t, srv.out)
	deliver(t, srv.out, cli.e)

	cc.mu.Lock()
	freeLen := len(cc.freeSegs)
	freeCap := cap(cc.freeSegs)
	cc.mu.Unlock()
	if freeLen > maxFreeSegs {
		t.Fatalf("freeSegs = %d, limit %d", freeLen, maxFreeSegs)
	}
	if freeLen != maxFreeSegs {
		t.Fatalf("freeSegs = %d, want filled to %d", freeLen, maxFreeSegs)
	}
	if freeCap > maxFreeSegs {
		t.Fatalf("freeSegs capacity = %d, limit %d", freeCap, maxFreeSegs)
	}

	// Reuse the descriptors for another burst to catch stale seq/data fields.
	second := make([]byte, burstSegs*mss)
	for i := range second {
		second[i] = byte('A' + i%26)
	}
	if _, err := cc.Write(second); err != nil {
		t.Fatalf("second burst Write: %v", err)
	}
	if n := injectCountingData(t, cli.out, srv.e); n != len(second) {
		t.Fatalf("second burst delivered %d bytes, want %d", n, len(second))
	}
	read = make([]byte, len(second))
	if _, err := io.ReadFull(sc, read); err != nil {
		t.Fatalf("second burst ReadFull: %v", err)
	}
	if !bytes.Equal(read, second) {
		t.Fatal("reused segment descriptors corrupted the payload")
	}
	waitNotEmpty(t, srv.out)
	deliver(t, srv.out, cli.e)

	cc.mu.Lock()
	freeLen = len(cc.freeSegs)
	cc.mu.Unlock()
	if freeLen != maxFreeSegs {
		t.Fatalf("freeSegs after reuse = %d, want %d", freeLen, maxFreeSegs)
	}
}

// TestDataPathRecvBufferReuseBoundary pins the maxRecvReuse threshold: a fully
// drained small receive buffer is retained for reuse, a large one is released.
func TestDataPathRecvBufferReuseBoundary(t *testing.T) {
	for _, size := range []int{maxRecvReuse, maxRecvReuse + 1} {
		t.Run(fmt.Sprintf("size=%d", size), func(t *testing.T) {
			cli := newTestStack(t, nil)
			srv := newTestStack(t, nil)
			_, sc, _ := establish(t, cli, srv)

			payload := bytes.Repeat([]byte("r"), size)
			sc.mu.Lock()
			sc.recvBuf = payload
			sc.recvOff = 0
			sc.rcvNxt += uint32(size)
			sc.mu.Unlock()

			// A zero-length read is a no-op and must not drain the buffer.
			if n, err := sc.Read(nil); n != 0 || err != nil {
				t.Fatalf("Read(nil) = %d, %v", n, err)
			}

			got := make([]byte, size)
			if _, err := io.ReadFull(sc, got); err != nil {
				t.Fatalf("ReadFull: %v", err)
			}
			if !bytes.Equal(got, payload) {
				t.Fatal("receive payload mismatch")
			}

			sc.mu.Lock()
			buf := sc.recvBuf
			sc.mu.Unlock()
			if size <= maxRecvReuse {
				if buf == nil {
					t.Fatal("small receive buffer was released, want reuse")
				}
				if len(buf) != 0 {
					t.Fatalf("reused receive buffer len = %d, want 0", len(buf))
				}
			} else if buf != nil {
				t.Fatalf("large receive buffer was retained (len=%d cap=%d), want release", len(buf), cap(buf))
			}
		})
	}
}

// TestDataPathSynchronousSinkReentry connects two engines directly through
// their sinks so every send re-enters the peer while flushOut is iterating.
// This is the zero-copy batching path's most demanding caller.
func TestDataPathSynchronousSinkReentry(t *testing.T) {
	cli := newTestStack(t, nil)
	srv := newTestStack(t, nil)

	l, err := srv.e.Listen(serverAddr)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer l.Close()

	cli.e.SetSink(func(b *pkt.Buffer) error { return srv.e.Inject(b) })
	srv.e.SetSink(func(b *pkt.Buffer) error { return cli.e.Inject(b) })

	type dialResult struct {
		conn *conn
		err  error
	}
	dialCh := make(chan dialResult, 1)
	go func() {
		c, err := cli.e.Dial(context.Background(), clientAddr, serverAddr)
		cc, _ := c.(*conn)
		dialCh <- dialResult{conn: cc, err: err}
	}()

	var res dialResult
	select {
	case res = <-dialCh:
	case <-time.After(2 * time.Second):
		t.Fatal("synchronous Dial did not complete")
	}
	if res.err != nil {
		t.Fatalf("Dial: %v", res.err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	accepted, err := l.Accept(ctx)
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	sc := accepted.(*conn)
	defer sc.Close()

	payload := bytes.Repeat([]byte("reentry"), 128)
	if n, err := res.conn.Write(payload); err != nil || n != len(payload) {
		t.Fatalf("Write = %d, %v", n, err)
	}

	// The sink chain has already delivered and acknowledged the data.
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(sc, got); err != nil {
		t.Fatalf("peer ReadFull: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("payload mismatch through synchronous sink chain")
	}
	if got := res.conn.LocalAddr(); got != clientAddr {
		t.Fatalf("LocalAddr = %v, want %v", got, clientAddr)
	}
	if got := res.conn.RemoteAddr(); got != serverAddr {
		t.Fatalf("RemoteAddr = %v, want %v", got, serverAddr)
	}
}
