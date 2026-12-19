package contracts_test

// Cross-platform TCP/UDP forwarding contract tests.
//
// The forwarding data path (ip.Parse -> udp.Mux / tcpterm/native) is pure Go and
// must behave identically on linux, darwin, android and windows. The table
// below models the four supported target profiles with the platform difference
// that actually reaches the data path: Linux TUN can prepend a 10-byte
// virtio-net header when IFF_VNET_HDR is enabled, while darwin, Android
// VpnService fds and Windows Wintun sessions carry whole IP packets with no
// header. Every case runs once per target and asserts the same packet/stream
// semantics, so an accidental dependency on the host GOOS or on buffer headroom
// is caught.
//
// Darwin execution is provided by the native macOS CI runner, Windows by the
// windows-latest CI runner and Linux by the main CI job. Android only compiles
// its test binary on Linux CI, so its profile runs on the host alongside the
// other simulated targets. `scripts/cross-check.sh` additionally compiles the
// suite for every non-host target so build-tag drift is caught even without a
// device.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tcpterm"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/testutil"
	"github.com/medivhc/fwdstack/internal/udp"
)

// xplatTarget mirrors the part of the platform contract that can change the
// forwarding buffers. The forwarding semantics themselves must not vary.
type xplatTarget struct {
	name     string
	headroom int // bytes before the IP packet; Linux virtio-net header is 10 B
}

var xplatTargets = []xplatTarget{
	{name: "linux", headroom: 10},
	{name: "darwin", headroom: 0},
	{name: "android", headroom: 0},
	{name: "windows", headroom: 0},
}

// xplatCompareSignatures requires every target signature to be identical and
// logs the parity in the form smoke-xplat.sh can grep.
func xplatCompareSignatures(t *testing.T, targets []xplatTarget, sigs map[string]string) {
	t.Helper()
	names := make([]string, len(targets))
	for i, target := range targets {
		names[i] = target.name
	}
	base := names[0]
	want, ok := sigs[base]
	if !ok {
		t.Fatalf("%s signature missing", base)
	}
	for _, name := range names[1:] {
		if got := sigs[name]; got != want {
			t.Fatalf("platform outcomes differ:\n%s: %s\n%s: %s", base, want, name, got)
		}
	}
	t.Logf("%s: %s", strings.Join(names, " == "), want)
}

func xplatBuffer(raw []byte, headroom int) *pkt.Buffer {
	b := &pkt.Buffer{
		B:   make([]byte, headroom+len(raw)),
		Off: headroom,
		Len: len(raw),
	}
	copy(b.B[headroom:], raw)
	return b
}

// xplatUDPTx is a concurrency-safe udp.Tx recorder.
type xplatUDPTx struct {
	mu   sync.Mutex
	sent []xplatUDPDatagram
}

type xplatUDPDatagram struct {
	payload []byte
	src     netip.AddrPort
	dst     netip.AddrPort
}

func (t *xplatUDPTx) Send(payload []byte, src, dst netip.AddrPort) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sent = append(t.sent, xplatUDPDatagram{
		payload: append([]byte(nil), payload...),
		src:     src,
		dst:     dst,
	})
	return nil
}

func (t *xplatUDPTx) packets() []xplatUDPDatagram {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]xplatUDPDatagram(nil), t.sent...)
}

// TestXplatUDPForwardingContract pins local UDP delivery and egress for both
// target profiles, including the two wire-size extremes.
func TestXplatUDPForwardingContract(t *testing.T) {
	cases := []struct {
		name    string
		payload []byte
	}{
		{name: "zero-length", payload: nil},
		{name: "one-byte", payload: []byte("x")},
		{name: "max-ipv4-datagram", payload: bytes.Repeat([]byte{0xa5}, 65507)},
	}

	for _, target := range xplatTargets {
		target := target
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range cases {
				tc := tc
				t.Run(tc.name, func(t *testing.T) {
					tx := &xplatUDPTx{}
					mux := udp.NewMux(udp.Config{}, tx)
					defer mux.Close()

					local := mustAddrPort(t, "192.0.2.1:5353")
					remote := mustAddrPort(t, "198.51.100.10:12345")
					ep, err := mux.Bind(local)
					if err != nil {
						t.Fatalf("Bind: %v", err)
					}

					in := xplatBuffer(
						testutil.BuildIPv4UDP(remote, local, tc.payload).Bytes(),
						target.headroom,
					)
					info, err := ip.Parse(in.Bytes())
					if err != nil {
						t.Fatalf("ip.Parse: %v", err)
					}
					handled, err := mux.Deliver(in, info)
					if !handled || err != nil {
						t.Fatalf("Deliver = %v, %v; want true, nil", handled, err)
					}

					// ReadFrom must preserve a zero-length datagram as a
					// datagram (n=0, nil error), not turn it into EOF.
					rbuf := make([]byte, len(tc.payload)+16)
					n, src, err := ep.ReadFrom(rbuf)
					if err != nil {
						t.Fatalf("ReadFrom: %v", err)
					}
					if n != len(tc.payload) || !bytes.Equal(rbuf[:n], tc.payload) {
						t.Fatalf("ReadFrom = %d bytes %x, want %d bytes", n, rbuf[:n], len(tc.payload))
					}
					if src != remote {
						t.Fatalf("ReadFrom source = %v, want %v", src, remote)
					}

					// Egress must not truncate or coalesce payloads at either
					// extreme; the bound source address is part of the contract.
					n, err = ep.WriteTo(tc.payload, remote)
					if err != nil || n != len(tc.payload) {
						t.Fatalf("WriteTo = %d, %v; want %d, nil", n, err, len(tc.payload))
					}
					sent := tx.packets()
					if len(sent) != 1 {
						t.Fatalf("tx recorded %d datagrams, want 1", len(sent))
					}
					if !bytes.Equal(sent[0].payload, tc.payload) || sent[0].src != local || sent[0].dst != remote {
						t.Fatalf("sent datagram = %d bytes src=%v dst=%v, want %d bytes %v -> %v",
							len(sent[0].payload), sent[0].src, sent[0].dst, len(tc.payload), local, remote)
					}
				})
			}
		})
	}
}

// TestXplatUDPOversizedPackets covers malformed oversized lengths and read
// buffer truncation, which are the two ways an "oversized" UDP packet can
// reach the local mux.
func TestXplatUDPOversizedPackets(t *testing.T) {
	for _, target := range xplatTargets {
		target := target
		t.Run(target.name, func(t *testing.T) {
			t.Run("udp-length-beyond-ip-payload", func(t *testing.T) {
				mux := udp.NewMux(udp.Config{}, &xplatUDPTx{})
				defer mux.Close()
				local := mustAddrPort(t, "192.0.2.1:53")
				if _, err := mux.Bind(local); err != nil {
					t.Fatal(err)
				}
				in := xplatBuffer(testutil.BuildIPv4UDP(
					mustAddrPort(t, "198.51.100.10:1234"),
					local,
					[]byte("short"),
				).Bytes(), target.headroom)
				// UDP length is 16-bit; claim the largest value while the
				// enclosing IP packet stays small.
				in.B[in.Off+24], in.B[in.Off+25] = 0xff, 0xff
				info, err := ip.Parse(in.Bytes())
				if err != nil {
					t.Fatalf("ip.Parse: %v", err)
				}
				handled, err := mux.Deliver(in, info)
				if !handled || !errors.Is(err, udp.ErrMalformed) {
					t.Fatalf("Deliver = %v, %v; want true, ErrMalformed", handled, err)
				}
			})

			t.Run("ip-total-length-beyond-buffer", func(t *testing.T) {
				in := xplatBuffer(testutil.BuildIPv4UDP(
					mustAddrPort(t, "198.51.100.10:1234"),
					mustAddrPort(t, "192.0.2.1:53"),
					bytes.Repeat([]byte{0x5a}, 64),
				).Bytes(), target.headroom)
				// Keep the declared IP total length, drop one byte of the
				// backing packet: the parser, not the mux, must reject it.
				in.Len--
				if _, err := ip.Parse(in.Bytes()); !errors.Is(err, ip.ErrMalformed) {
					t.Fatalf("ip.Parse error = %v, want ErrMalformed", err)
				}
			})

			t.Run("short-read-buffer-truncates-datagram", func(t *testing.T) {
				mux := udp.NewMux(udp.Config{}, &xplatUDPTx{})
				defer mux.Close()
				local := mustAddrPort(t, "192.0.2.1:53")
				ep, err := mux.Bind(local)
				if err != nil {
					t.Fatal(err)
				}
				payload := bytes.Repeat([]byte{0x42}, 64)
				in := xplatBuffer(testutil.BuildIPv4UDP(
					mustAddrPort(t, "198.51.100.10:1234"),
					local,
					payload,
				).Bytes(), target.headroom)
				info, err := ip.Parse(in.Bytes())
				if err != nil {
					t.Fatal(err)
				}
				if handled, err := mux.Deliver(in, info); !handled || err != nil {
					t.Fatalf("Deliver = %v, %v", handled, err)
				}
				buf := make([]byte, 8)
				n, _, err := ep.ReadFrom(buf)
				if err != nil || n != len(buf) || !bytes.Equal(buf, payload[:len(buf)]) {
					t.Fatalf("ReadFrom = %d bytes %x, %v; want %d-byte prefix", n, buf, err, len(buf))
				}
			})
		})
	}
}

// TestXplatUDPConcurrentSameSourcePort runs many datagrams from one remote
// tuple and many egress writes from one bound local tuple. The mux must keep
// datagram boundaries and source addresses stable under concurrency.
func TestXplatUDPConcurrentSameSourcePort(t *testing.T) {
	const writers = 64
	for _, target := range xplatTargets {
		target := target
		t.Run(target.name, func(t *testing.T) {
			tx := &xplatUDPTx{}
			mux := udp.NewMux(udp.Config{}, tx)
			defer mux.Close()

			local := mustAddrPort(t, "192.0.2.1:5353")
			remote := mustAddrPort(t, "198.51.100.10:12345")
			ep, err := mux.Bind(local)
			if err != nil {
				t.Fatalf("Bind: %v", err)
			}

			var wg sync.WaitGroup
			errCh := make(chan error, writers)
			for i := 0; i < writers; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					payload := []byte(fmt.Sprintf("inbound-%03d", i))
					in := xplatBuffer(
						testutil.BuildIPv4UDP(remote, local, payload).Bytes(),
						target.headroom,
					)
					info, err := ip.Parse(in.Bytes())
					if err != nil {
						errCh <- fmt.Errorf("ip.Parse %d: %w", i, err)
						return
					}
					handled, err := mux.Deliver(in, info)
					if err != nil || !handled {
						errCh <- fmt.Errorf("Deliver %d = %v, %v", i, handled, err)
					}
				}(i)
			}
			wg.Wait()
			close(errCh)
			for err := range errCh {
				t.Error(err)
			}

			seen := make(map[string]bool, writers)
			buf := make([]byte, 64)
			for i := 0; i < writers; i++ {
				n, src, err := ep.ReadFrom(buf)
				if err != nil {
					t.Fatalf("ReadFrom %d: %v", i, err)
				}
				if src != remote {
					t.Fatalf("ReadFrom %d source = %v, want %v", i, src, remote)
				}
				seen[string(buf[:n])] = true
			}
			if len(seen) != writers {
				t.Fatalf("received %d distinct datagrams, want %d", len(seen), writers)
			}

			// Egress from the same bound source port must stay attributable to
			// that port even when many goroutines write concurrently.
			errCh = make(chan error, writers)
			for i := 0; i < writers; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					payload := []byte(fmt.Sprintf("outbound-%03d", i))
					n, err := ep.WriteTo(payload, remote)
					if err != nil || n != len(payload) {
						errCh <- fmt.Errorf("WriteTo %d = %d, %v", i, n, err)
					}
				}(i)
			}
			wg.Wait()
			close(errCh)
			for err := range errCh {
				t.Error(err)
			}

			sent := tx.packets()
			if len(sent) != writers {
				t.Fatalf("tx recorded %d datagrams, want %d", len(sent), writers)
			}
			outSeen := make(map[string]bool, writers)
			for _, d := range sent {
				if d.src != local || d.dst != remote {
					t.Fatalf("sent tuple = %v -> %v, want %v -> %v", d.src, d.dst, local, remote)
				}
				outSeen[string(d.payload)] = true
			}
			if len(outSeen) != writers {
				t.Fatalf("tx recorded %d distinct payloads, want %d", len(outSeen), writers)
			}
		})
	}
}

// TestXplatUDPConcurrentBindSameSourcePort verifies that a single local tuple
// has exactly one owner even when binds race.
func TestXplatUDPConcurrentBindSameSourcePort(t *testing.T) {
	const racers = 32
	mux := udp.NewMux(udp.Config{}, &xplatUDPTx{})
	defer mux.Close()

	local := mustAddrPort(t, "192.0.2.1:5353")
	var wg sync.WaitGroup
	results := make(chan error, racers)
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := mux.Bind(local)
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	var ok, inUse int
	for err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, udp.ErrAlreadyBound):
			inUse++
		default:
			t.Fatalf("Bind error = %v, want nil or ErrAlreadyBound", err)
		}
	}
	if ok != 1 || inUse != racers-1 {
		t.Fatalf("bind results: %d ok, %d in use; want 1, %d", ok, inUse, racers-1)
	}
}

// xplatQueue captures native TCP engine output and wakes the pump when a
// packet arrives.
type xplatQueue struct {
	mu    sync.Mutex
	pkts  []*pkt.Buffer
	notif chan struct{}
}

func newXplatQueue() *xplatQueue {
	return &xplatQueue{notif: make(chan struct{}, 1)}
}

func (q *xplatQueue) send(b *pkt.Buffer) error {
	q.mu.Lock()
	q.pkts = append(q.pkts, b)
	q.mu.Unlock()
	select {
	case q.notif <- struct{}{}:
	default:
	}
	return nil
}

func (q *xplatQueue) take() []*pkt.Buffer {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := q.pkts
	q.pkts = nil
	return out
}

func (q *xplatQueue) empty() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.pkts) == 0
}

func (q *xplatQueue) waitPackets(tb testing.TB) []*pkt.Buffer {
	tb.Helper()
	select {
	case <-q.notif:
	case <-time.After(2 * time.Second):
		tb.Fatal("timed out waiting for TCP packets")
	}
	return q.take()
}

type xplatStack struct {
	e   *native.Engine
	out *xplatQueue
}

func newXplatStack(tb testing.TB, tweak func(*native.Config)) *xplatStack {
	tb.Helper()
	cfg := native.DefaultConfig()
	// Keep the protocol timer out of the way; tests drive packet delivery
	// explicitly and Close bounds shutdown with ShutdownGrace.
	cfg.TickInterval = time.Hour
	cfg.ShutdownGrace = 20 * time.Millisecond
	cfg.TimeWait = 100 * time.Millisecond
	cfg.WindowScale = 0
	cfg.Backlog = 8
	if tweak != nil {
		tweak(&cfg)
	}
	e, err := native.New(cfg)
	if err != nil {
		tb.Fatalf("native.New: %v", err)
	}
	q := newXplatQueue()
	e.SetSink(q.send)
	tb.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = e.Close(ctx)
	})
	return &xplatStack{e: e, out: q}
}

func xplatInjectOne(tb testing.TB, b *pkt.Buffer, dst *native.Engine, headroom int) {
	tb.Helper()
	raw := b.Bytes()
	in := xplatBuffer(raw, headroom)
	if err := dst.Inject(in); err != nil &&
		!errors.Is(err, native.ErrNoConn) &&
		!errors.Is(err, native.ErrClosed) {
		tb.Errorf("Inject: %v", err)
	}
}

func xplatDeliver(tb testing.TB, from *xplatQueue, dst *native.Engine, headroom int) int {
	tb.Helper()
	pkts := from.take()
	for _, b := range pkts {
		xplatInjectOne(tb, b, dst, headroom)
	}
	return len(pkts)
}

func xplatEstablish(tb testing.TB, cli, srv *xplatStack, local, remote netip.AddrPort, headroom int) (tcpterm.Conn, tcpterm.Conn) {
	tb.Helper()
	return xplatEstablishWith(tb, cli, srv, local, remote,
		func(tb testing.TB, b *pkt.Buffer, dst *native.Engine) {
			xplatInjectOne(tb, b, dst, headroom)
		})
}

// xplatEstablishWith runs the three-way handshake through an injector so a
// caller can vary the wire shape (for example, adding IPv6 extension headers)
// without duplicating the dial/accept orchestration.
func xplatEstablishWith(tb testing.TB, cli, srv *xplatStack, local, remote netip.AddrPort, inject func(testing.TB, *pkt.Buffer, *native.Engine)) (tcpterm.Conn, tcpterm.Conn) {
	tb.Helper()
	l, err := srv.e.Listen(remote)
	if err != nil {
		tb.Fatalf("Listen: %v", err)
	}

	type dialResult struct {
		conn tcpterm.Conn
		err  error
	}
	dialCh := make(chan dialResult, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() {
		c, err := cli.e.Dial(ctx, local, remote)
		dialCh <- dialResult{conn: c, err: err}
	}()

	for _, b := range cli.out.waitPackets(tb) { // SYN
		inject(tb, b, srv.e)
	}
	for _, b := range srv.out.waitPackets(tb) { // SYN-ACK
		inject(tb, b, cli.e)
	}
	for _, b := range cli.out.waitPackets(tb) { // ACK
		inject(tb, b, srv.e)
	}

	var dr dialResult
	select {
	case dr = <-dialCh:
	case <-time.After(3 * time.Second):
		tb.Fatal("dial did not complete")
	}
	if dr.err != nil {
		tb.Fatalf("Dial: %v", dr.err)
	}

	actx, acancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer acancel()
	sconn, err := l.Accept(actx)
	if err != nil {
		tb.Fatalf("Accept: %v", err)
	}
	return dr.conn, sconn
}

func xplatTCPDataLen(tb testing.TB, b *pkt.Buffer) int {
	tb.Helper()
	info, err := ip.Parse(b.Bytes())
	if err != nil {
		tb.Fatalf("ip.Parse: %v", err)
	}
	if info.Proto != protoTCP || info.L4Off < 0 || info.L4Len < 20 {
		tb.Fatalf("not a TCP packet: %+v", info)
	}
	l4 := b.Bytes()[info.L4Off : info.L4Off+info.L4Len]
	hdr := int(l4[12]>>4) * 4
	if hdr < 20 || hdr > len(l4) {
		tb.Fatalf("bad TCP header length %d in %d-byte segment", hdr, len(l4))
	}
	return len(l4) - hdr
}

// xplatTransfer writes payload, pumps packets in both directions, and reads
// the stream back. It returns the observed outbound segment sizes.
func xplatTransfer(tb testing.TB, cli, srv *xplatStack, cc, sc tcpterm.Conn, payload []byte, headroom int) []int {
	tb.Helper()
	var sizes []int
	if len(payload) == 0 {
		n, err := cc.Write(nil)
		if err != nil || n != 0 {
			tb.Fatalf("Write(nil) = %d, %v", n, err)
		}
		if !cli.out.empty() {
			tb.Fatalf("Write(nil) emitted %d segments", len(cli.out.take()))
		}
		return sizes
	}

	writeCh := make(chan error, 1)
	go func() {
		_, err := cc.Write(payload)
		writeCh <- err
	}()
	got := make([]byte, len(payload))
	readCh := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(sc, got)
		readCh <- err
	}()

	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	writeDone, readDone := false, false
	for !writeDone || !readDone {
		select {
		case err := <-writeCh:
			if err != nil {
				tb.Fatalf("Write: %v", err)
			}
			writeDone = true
		case err := <-readCh:
			if err != nil {
				tb.Fatalf("ReadFull: %v", err)
			}
			readDone = true
		case <-deadline.C:
			tb.Fatal("timed out pumping TCP stream")
		default:
			clientPkts := cli.out.take()
			for _, b := range clientPkts {
				if n := xplatTCPDataLen(tb, b); n > 0 {
					sizes = append(sizes, n)
				}
				xplatInjectOne(tb, b, srv.e, headroom)
			}
			serverPkts := srv.out.take()
			for _, b := range serverPkts {
				xplatInjectOne(tb, b, cli.e, headroom)
			}
			if len(clientPkts) == 0 && len(serverPkts) == 0 {
				time.Sleep(time.Millisecond)
			}
		}
	}
	if !bytes.Equal(got, payload) {
		tb.Fatalf("stream mismatch: got %d bytes, want %d", len(got), len(payload))
	}
	return sizes
}

// TestXplatTCPForwardingContract pins stream semantics for the same cases on
// all four targets: empty writes, exact MSS, MSS+1, and a write far larger
// than one segment (the stream-level "oversized packet" case).
func TestXplatTCPForwardingContract(t *testing.T) {
	type testCase struct {
		name      string
		mss       int
		payload   []byte
		wantSizes []int
	}
	cases := []testCase{
		{name: "zero-length", mss: 64, payload: nil},
		{name: "one-byte", mss: 64, payload: []byte("x"), wantSizes: []int{1}},
		{name: "exactly-mss", mss: 64, payload: bytes.Repeat([]byte("e"), 64), wantSizes: []int{64}},
		{name: "mss-plus-one", mss: 64, payload: bytes.Repeat([]byte("o"), 65), wantSizes: []int{64, 1}},
		{
			name:    "oversized-stream-write",
			mss:     1024,
			payload: bytes.Repeat([]byte("L"), 32*1024+17),
		},
	}

	for _, target := range xplatTargets {
		target := target
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range cases {
				tc := tc
				t.Run(tc.name, func(t *testing.T) {
					cli := newXplatStack(t, func(c *native.Config) { c.MSS = tc.mss })
					srv := newXplatStack(t, func(c *native.Config) { c.MSS = tc.mss })

					cc, sc := xplatEstablish(
						t,
						cli,
						srv,
						mustAddrPort(t, "10.0.0.1:40000"),
						mustAddrPort(t, "10.0.0.2:8080"),
						target.headroom,
					)
					sizes := xplatTransfer(t, cli, srv, cc, sc, tc.payload, target.headroom)

					if tc.wantSizes != nil {
						if len(sizes) != len(tc.wantSizes) {
							t.Fatalf("segment sizes = %v, want %v", sizes, tc.wantSizes)
						}
						for i := range sizes {
							if sizes[i] != tc.wantSizes[i] {
								t.Fatalf("segment sizes = %v, want %v", sizes, tc.wantSizes)
							}
						}
					}
					if len(tc.payload) > 0 {
						total := 0
						for _, n := range sizes {
							if n <= 0 || n > tc.mss {
								t.Fatalf("segment payload %d outside (0, %d]", n, tc.mss)
							}
							total += n
						}
						if total != len(tc.payload) {
							t.Fatalf("segmented %d bytes, want %d", total, len(tc.payload))
						}
					}
				})
			}
		})
	}
}

// TestXplatTCPConcurrentSameSourcePort opens two flows from the same local
// port to different remote ports, keeps them alive concurrently, transfers
// data on both, and checks that duplicate local tuples are rejected.
func TestXplatTCPConcurrentSameSourcePort(t *testing.T) {
	type dialOut struct {
		conn   tcpterm.Conn
		remote netip.AddrPort
		err    error
	}
	type acceptOut struct {
		conn tcpterm.Conn
		err  error
	}

	for _, target := range xplatTargets {
		target := target
		t.Run(target.name, func(t *testing.T) {
			const mss = 256
			cli := newXplatStack(t, func(c *native.Config) { c.MSS = mss })
			srv := newXplatStack(t, func(c *native.Config) { c.MSS = mss })

			local := mustAddrPort(t, "10.0.0.1:40000")
			remotes := []netip.AddrPort{
				mustAddrPort(t, "10.0.0.2:8080"),
				mustAddrPort(t, "10.0.0.2:8081"),
			}
			listeners := make([]tcpterm.Listener, len(remotes))
			for i, remote := range remotes {
				l, err := srv.e.Listen(remote)
				if err != nil {
					t.Fatalf("Listen %v: %v", remote, err)
				}
				listeners[i] = l
			}

			dialCh := make(chan dialOut, len(remotes))
			acceptCh := make(chan acceptOut, len(remotes))
			for _, remote := range remotes {
				remote := remote
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					c, err := cli.e.Dial(ctx, local, remote)
					dialCh <- dialOut{conn: c, remote: remote, err: err}
				}()
			}
			for _, l := range listeners {
				l := l
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					c, err := l.Accept(ctx)
					acceptCh <- acceptOut{conn: c, err: err}
				}()
			}

			dials := make(map[netip.AddrPort]tcpterm.Conn, len(remotes))
			accepts := make(map[netip.AddrPort]tcpterm.Conn, len(remotes))
			deadline := time.After(5 * time.Second)
			for len(dials) < len(remotes) || len(accepts) < len(remotes) {
				select {
				case d := <-dialCh:
					if d.err != nil {
						t.Fatalf("Dial %v: %v", d.remote, d.err)
					}
					dials[d.remote] = d.conn
				case a := <-acceptCh:
					if a.err != nil {
						t.Fatalf("Accept: %v", a.err)
					}
					accepts[a.conn.LocalAddr()] = a.conn
				case <-deadline:
					t.Fatalf("handshakes did not complete: %d dials, %d accepts", len(dials), len(accepts))
				default:
					n := xplatDeliver(t, cli.out, srv.e, target.headroom) +
						xplatDeliver(t, srv.out, cli.e, target.headroom)
					if n == 0 {
						time.Sleep(time.Millisecond)
					}
				}
			}

			// A second flow to the same remote from the same local tuple must
			// not steal or duplicate the established connection.
			if _, err := cli.e.Dial(context.Background(), local, remotes[0]); !errors.Is(err, native.ErrAddrInUse) {
				t.Fatalf("duplicate Dial error = %v, want ErrAddrInUse", err)
			}

			payloads := make(map[netip.AddrPort][]byte, len(remotes))
			for i, remote := range remotes {
				payloads[remote] = bytes.Repeat([]byte{byte('A' + i)}, 8*1024+i)
			}

			writeCh := make(chan error, len(remotes))
			for _, remote := range remotes {
				c := dials[remote]
				payload := payloads[remote]
				go func() {
					_, err := c.Write(payload)
					writeCh <- err
				}()
			}
			readCh := make(chan error, len(remotes))
			for remote, c := range accepts {
				payload := payloads[remote]
				go func() {
					buf := make([]byte, len(payload))
					_, err := io.ReadFull(c, buf)
					if err == nil && !bytes.Equal(buf, payload) {
						err = fmt.Errorf("stream payload mismatch for %v", remote)
					}
					readCh <- err
				}()
			}

			remaining := 2 * len(remotes)
			deadline = time.After(10 * time.Second)
			for remaining > 0 {
				select {
				case err := <-writeCh:
					if err != nil {
						t.Fatalf("Write: %v", err)
					}
					remaining--
				case err := <-readCh:
					if err != nil {
						t.Fatalf("ReadFull: %v", err)
					}
					remaining--
				case <-deadline:
					t.Fatalf("concurrent streams did not finish; %d events remaining", remaining)
				default:
					n := xplatDeliver(t, cli.out, srv.e, target.headroom) +
						xplatDeliver(t, srv.out, cli.e, target.headroom)
					if n == 0 {
						time.Sleep(time.Millisecond)
					}
				}
			}

			if stats := cli.e.Stats(); stats.Dialed != uint64(len(remotes)) {
				t.Fatalf("client Dialed = %d, want %d", stats.Dialed, len(remotes))
			}
			if stats := srv.e.Stats(); stats.Accepted != uint64(len(remotes)) {
				t.Fatalf("server Accepted = %d, want %d", stats.Accepted, len(remotes))
			}
		})
	}
}
