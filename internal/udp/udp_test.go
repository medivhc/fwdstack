package udp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/netip"
	"sync"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/testutil"
)

type sentPacket struct {
	payload []byte
	src     netip.AddrPort
	dst     netip.AddrPort
}

type captureTx struct {
	mu   sync.Mutex
	sent []sentPacket
	err  error
}

func (t *captureTx) Send(payload []byte, src, dst netip.AddrPort) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sent = append(t.sent, sentPacket{
		payload: append([]byte(nil), payload...),
		src:     src,
		dst:     dst,
	})
	return t.err
}

func (t *captureTx) packets() []sentPacket {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]sentPacket(nil), t.sent...)
}

// retainTx keeps the slice handed to Send without copying it. It lets tests
// verify that WriteTo owns a private copy instead of exposing the caller's
// buffer to an asynchronous egress path.
type retainTx struct {
	payload []byte
}

func (t *retainTx) Send(payload []byte, _, _ netip.AddrPort) error {
	t.payload = payload
	return nil
}

func mustAddr(t *testing.T, s string) netip.Addr {
	t.Helper()
	a, err := netip.ParseAddr(s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func mustAddrPort(t *testing.T, s string) netip.AddrPort {
	t.Helper()
	a, err := netip.ParseAddrPort(s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func parseIPv4(t *testing.T, b *pkt.Buffer) ip.Info {
	t.Helper()
	info, err := ip.Parse(b.Bytes())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return info
}

func ipv6UDP(src, dst netip.AddrPort, payload []byte, withChecksum bool) *pkt.Buffer {
	total := 40 + 8 + len(payload)
	b := make([]byte, total)
	b[0] = 0x60
	binary.BigEndian.PutUint16(b[4:6], uint16(8+len(payload)))
	b[6] = 17
	b[7] = 64
	s16, d16 := src.Addr().As16(), dst.Addr().As16()
	copy(b[8:24], s16[:])
	copy(b[24:40], d16[:])
	binary.BigEndian.PutUint16(b[40:42], src.Port())
	binary.BigEndian.PutUint16(b[42:44], dst.Port())
	binary.BigEndian.PutUint16(b[44:46], uint16(8+len(payload)))
	copy(b[48:], payload)
	if withChecksum {
		sum := ip.L4Checksum(src.Addr(), dst.Addr(), 17, b[40:])
		if sum == 0 {
			sum = 0xffff
		}
		binary.BigEndian.PutUint16(b[46:48], sum)
	}
	return &pkt.Buffer{B: b, Len: total}
}

func TestBindAndDeliverIPv4(t *testing.T) {
	tx := &captureTx{}
	m := NewMux(Config{}, tx)
	defer m.Close()

	local := mustAddrPort(t, "192.0.2.1:5353")
	ep, err := m.Bind(local)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	if got := ep.LocalAddr(); got != local {
		t.Fatalf("LocalAddr = %v, want %v", got, local)
	}

	remote := mustAddrPort(t, "198.51.100.10:12345")
	// The source address in the packet header differs from the endpoint's
	// local address: only the destination selects the listener.
	pktIn := testutil.BuildIPv4UDP(remote, local, []byte("hello"))
	info := parseIPv4(t, pktIn)
	handled, err := m.Deliver(pktIn, info)
	if err != nil || !handled {
		t.Fatalf("Deliver = %v, %v", handled, err)
	}

	buf := make([]byte, 32)
	n, src, err := ep.ReadFrom(buf)
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if string(buf[:n]) != "hello" || src != remote {
		t.Fatalf("ReadFrom = %q from %v, want hello from %v", buf[:n], src, remote)
	}
	if len(tx.packets()) != 0 {
		t.Fatal("Deliver sent a packet")
	}
}

// TestDeliverCopiesPayload pins endpoint ownership: once Deliver returns, the
// caller may reuse or recycle the input buffer without changing the queued
// datagram.
func TestDeliverCopiesPayload(t *testing.T) {
	m := NewMux(Config{}, &captureTx{})
	defer m.Close()

	local := mustAddrPort(t, "192.0.2.1:5353")
	ep, err := m.Bind(local)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	remote := mustAddrPort(t, "198.51.100.10:12345")
	payload := []byte("owned-by-mux")
	pktIn := testutil.BuildIPv4UDP(remote, local, payload)
	handled, err := m.Deliver(pktIn, parseIPv4(t, pktIn))
	if err != nil || !handled {
		t.Fatalf("Deliver = %v, %v", handled, err)
	}

	// Reuse the receive buffer the way a pool-backed ingress path would.
	for i := range pktIn.B {
		pktIn.B[i] ^= 0xff
	}

	buf := make([]byte, len(payload))
	n, src, err := ep.ReadFrom(buf)
	if err != nil || n != len(payload) || string(buf[:n]) != "owned-by-mux" || src != remote {
		t.Fatalf("ReadFrom = %q from %v, %v; want %q from %v",
			buf[:n], src, err, payload, remote)
	}
}

func TestDeliverIPv6(t *testing.T) {
	m := NewMux(Config{}, &captureTx{})
	defer m.Close()

	local := mustAddrPort(t, "[2001:db8::1]:53")
	ep, err := m.Bind(local)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	remote := mustAddrPort(t, "[2001:db8::10]:9999")
	pktIn := ipv6UDP(remote, local, []byte("v6"), true)
	info, err := ip.Parse(pktIn.Bytes())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	handled, err := m.Deliver(pktIn, info)
	if err != nil || !handled {
		t.Fatalf("Deliver = %v, %v", handled, err)
	}
	buf := make([]byte, 8)
	n, src, err := ep.ReadFrom(buf)
	if err != nil || string(buf[:n]) != "v6" || src != remote {
		t.Fatalf("ReadFrom = %q, %v, %v", buf[:n], src, err)
	}
}

// TestDeliverZeroLengthPayload pins the empty-datagram boundary: a UDP header
// whose length field is exactly 8 is valid, delivers an empty payload, and
// still reports the remote source to the application.
func TestDeliverZeroLengthPayload(t *testing.T) {
	for _, tc := range []struct {
		name string
		v6   bool
	}{
		{"ipv4", false},
		{"ipv6", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := mustAddrPort(t, "192.0.2.1:5353")
			remote := mustAddrPort(t, "198.51.100.10:12345")
			if tc.v6 {
				local = mustAddrPort(t, "[2001:db8::1]:5353")
				remote = mustAddrPort(t, "[2001:db8::10]:12345")
			}

			m := NewMux(Config{}, &captureTx{})
			defer m.Close()
			ep, err := m.Bind(local)
			if err != nil {
				t.Fatalf("Bind: %v", err)
			}

			var pktIn *pkt.Buffer
			var info ip.Info
			if tc.v6 {
				pktIn = ipv6UDP(remote, local, nil, true)
				info, err = ip.Parse(pktIn.Bytes())
				if err != nil {
					t.Fatalf("Parse: %v", err)
				}
			} else {
				pktIn = testutil.BuildIPv4UDP(remote, local, nil)
				info = parseIPv4(t, pktIn)
			}
			if info.L4Len != 8 {
				t.Fatalf("L4Len = %d, want 8", info.L4Len)
			}
			handled, err := m.Deliver(pktIn, info)
			if err != nil || !handled {
				t.Fatalf("Deliver = %v, %v", handled, err)
			}

			buf := make([]byte, 8)
			n, src, err := ep.ReadFrom(buf)
			if err != nil || n != 0 || src != remote {
				t.Fatalf("ReadFrom = %d from %v, %v; want 0 from %v", n, src, err, remote)
			}
		})
	}
}

// TestDeliverMaxIPv4Payload pins the largest legal IPv4/UDP payload: the
// 65,535-byte IP total length leaves 65,507 bytes after the 20-byte IP and
// 8-byte UDP headers, and the endpoint must deliver all of it verbatim.
func TestDeliverMaxIPv4Payload(t *testing.T) {
	const payloadLen = 65507

	local := mustAddrPort(t, "192.0.2.1:5353")
	remote := mustAddrPort(t, "198.51.100.10:12345")
	m := NewMux(Config{}, &captureTx{})
	defer m.Close()
	ep, err := m.Bind(local)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}

	payload := bytes.Repeat([]byte{0x5a}, payloadLen)
	pktIn := testutil.BuildIPv4UDP(remote, local, payload)
	if got := len(pktIn.Bytes()); got != 20+8+payloadLen {
		t.Fatalf("packet length = %d, want %d", got, 20+8+payloadLen)
	}
	info := parseIPv4(t, pktIn)
	if info.L4Len != 8+payloadLen {
		t.Fatalf("L4Len = %d, want %d", info.L4Len, 8+payloadLen)
	}
	handled, err := m.Deliver(pktIn, info)
	if err != nil || !handled {
		t.Fatalf("Deliver = %v, %v", handled, err)
	}

	buf := make([]byte, payloadLen)
	n, src, err := ep.ReadFrom(buf)
	if err != nil || n != payloadLen || src != remote || !bytes.Equal(buf, payload) {
		t.Fatalf("ReadFrom = %d from %v, %v; want %d from %v", n, src, err, payloadLen, remote)
	}
}

func TestDeliverUnboundReturnsFalse(t *testing.T) {
	m := NewMux(Config{}, &captureTx{})
	defer m.Close()

	if _, err := m.Bind(mustAddrPort(t, "192.0.2.1:53")); err != nil {
		t.Fatal(err)
	}
	pktIn := testutil.BuildIPv4UDP(
		mustAddrPort(t, "198.51.100.10:1234"),
		mustAddrPort(t, "192.0.2.1:54"),
		[]byte("x"),
	)
	handled, err := m.Deliver(pktIn, parseIPv4(t, pktIn))
	if handled || err != nil {
		t.Fatalf("Deliver = %v, %v, want false, nil", handled, err)
	}
}

func TestDeliverChecksum(t *testing.T) {
	local := mustAddrPort(t, "192.0.2.1:53")
	remote := mustAddrPort(t, "198.51.100.10:1234")

	t.Run("ipv4-bad", func(t *testing.T) {
		m := NewMux(Config{}, &captureTx{})
		defer m.Close()
		if _, err := m.Bind(local); err != nil {
			t.Fatal(err)
		}
		pktIn := testutil.BuildIPv4UDP(remote, local, []byte("bad"))
		pktIn.B[26] ^= 0xff
		handled, err := m.Deliver(pktIn, parseIPv4(t, pktIn))
		if !handled || !errors.Is(err, ErrChecksum) {
			t.Fatalf("Deliver = %v, %v, want ErrChecksum", handled, err)
		}
	})

	t.Run("ipv4-zero-accepted", func(t *testing.T) {
		m := NewMux(Config{}, &captureTx{})
		defer m.Close()
		ep, err := m.Bind(local)
		if err != nil {
			t.Fatal(err)
		}
		pktIn := testutil.BuildIPv4UDP(remote, local, []byte("zero"))
		pktIn.B[26], pktIn.B[27] = 0, 0
		handled, err := m.Deliver(pktIn, parseIPv4(t, pktIn))
		if !handled || err != nil {
			t.Fatalf("Deliver = %v, %v", handled, err)
		}
		buf := make([]byte, 8)
		if n, _, err := ep.ReadFrom(buf); err != nil || string(buf[:n]) != "zero" {
			t.Fatalf("ReadFrom = %q, %v", buf[:n], err)
		}
	})

	t.Run("ipv6-bad", func(t *testing.T) {
		m := NewMux(Config{}, &captureTx{})
		defer m.Close()
		if _, err := m.Bind(mustAddrPort(t, "[2001:db8::1]:53")); err != nil {
			t.Fatal(err)
		}
		pktIn := ipv6UDP(
			mustAddrPort(t, "[2001:db8::10]:1234"),
			mustAddrPort(t, "[2001:db8::1]:53"),
			[]byte("bad"),
			true,
		)
		pktIn.B[46] ^= 0xff
		info, err := ip.Parse(pktIn.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		handled, err := m.Deliver(pktIn, info)
		if !handled || !errors.Is(err, ErrChecksum) {
			t.Fatalf("Deliver = %v, %v, want ErrChecksum", handled, err)
		}
	})

	t.Run("ipv6-zero-rejected", func(t *testing.T) {
		m := NewMux(Config{}, &captureTx{})
		defer m.Close()
		if _, err := m.Bind(mustAddrPort(t, "[2001:db8::1]:53")); err != nil {
			t.Fatal(err)
		}
		pktIn := ipv6UDP(
			mustAddrPort(t, "[2001:db8::10]:1234"),
			mustAddrPort(t, "[2001:db8::1]:53"),
			[]byte("zero"),
			false,
		)
		info, err := ip.Parse(pktIn.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		handled, err := m.Deliver(pktIn, info)
		if !handled || !errors.Is(err, ErrChecksum) {
			t.Fatalf("Deliver = %v, %v, want ErrChecksum", handled, err)
		}
	})
}

func TestDeliverMalformed(t *testing.T) {
	m := NewMux(Config{}, &captureTx{})
	defer m.Close()
	if _, err := m.Bind(mustAddrPort(t, "192.0.2.1:53")); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		fix  func(*pkt.Buffer)
	}{
		{"udp-length-too-small", func(b *pkt.Buffer) {
			binary.BigEndian.PutUint16(b.B[24:26], 4)
		}},
		{"udp-length-beyond-ip", func(b *pkt.Buffer) {
			binary.BigEndian.PutUint16(b.B[24:26], 1000)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pktIn := testutil.BuildIPv4UDP(
				mustAddrPort(t, "198.51.100.10:1234"),
				mustAddrPort(t, "192.0.2.1:53"),
				[]byte("x"),
			)
			tc.fix(pktIn)
			handled, err := m.Deliver(pktIn, parseIPv4(t, pktIn))
			if !handled || !errors.Is(err, ErrMalformed) {
				t.Fatalf("Deliver = %v, %v, want ErrMalformed", handled, err)
			}
		})
	}
}

func TestDeliverIgnoresNonUDP(t *testing.T) {
	m := NewMux(Config{}, &captureTx{})
	defer m.Close()
	if _, err := m.Bind(mustAddrPort(t, "192.0.2.1:53")); err != nil {
		t.Fatal(err)
	}
	pktIn := testutil.BuildIPv4UDP(
		mustAddrPort(t, "198.51.100.10:1234"),
		mustAddrPort(t, "192.0.2.1:53"),
		[]byte("x"),
	)
	info := parseIPv4(t, pktIn)
	info.Proto = 6
	if handled, err := m.Deliver(pktIn, info); handled || err != nil {
		t.Fatalf("Deliver = %v, %v", handled, err)
	}
}

func TestWriteToUsesBoundSource(t *testing.T) {
	tx := &captureTx{}
	m := NewMux(Config{}, tx)
	defer m.Close()

	local := mustAddrPort(t, "192.0.2.1:5353")
	ep, err := m.Bind(local)
	if err != nil {
		t.Fatal(err)
	}
	dst := mustAddrPort(t, "198.51.100.20:80")
	n, err := ep.WriteTo([]byte("reply"), dst)
	if err != nil || n != 5 {
		t.Fatalf("WriteTo = %d, %v", n, err)
	}
	sent := tx.packets()
	if len(sent) != 1 {
		t.Fatalf("sent %d packets", len(sent))
	}
	if string(sent[0].payload) != "reply" || sent[0].src != local || sent[0].dst != dst {
		t.Fatalf("sent = %+v", sent[0])
	}
}

// TestWriteToCopiesPayload pins egress ownership: WriteTo must not expose the
// caller's slice to Tx, because the caller may reuse it immediately after the
// call returns.
func TestWriteToCopiesPayload(t *testing.T) {
	tx := &retainTx{}
	m := NewMux(Config{}, tx)
	defer m.Close()

	ep, err := m.Bind(mustAddrPort(t, "192.0.2.1:5353"))
	if err != nil {
		t.Fatal(err)
	}
	dst := mustAddrPort(t, "198.51.100.20:80")
	src := []byte("caller-buffer")
	n, err := ep.WriteTo(src, dst)
	if err != nil || n != len(src) {
		t.Fatalf("WriteTo = %d, %v", n, err)
	}

	for i := range src {
		src[i] = 0
	}
	if string(tx.payload) != "caller-buffer" {
		t.Fatalf("Tx retained %q, want caller-buffer", tx.payload)
	}
}

// TestWriteToZeroLengthPayload pins empty egress: nil and zero-length buffers
// are legal application payloads, produce a zero-length datagram, and still
// carry the bound source and requested destination to Tx.
func TestWriteToZeroLengthPayload(t *testing.T) {
	tx := &captureTx{}
	m := NewMux(Config{}, tx)
	defer m.Close()

	local := mustAddrPort(t, "192.0.2.1:5353")
	ep, err := m.Bind(local)
	if err != nil {
		t.Fatal(err)
	}
	dst := mustAddrPort(t, "198.51.100.20:80")
	for _, payload := range [][]byte{nil, []byte{}} {
		n, err := ep.WriteTo(payload, dst)
		if err != nil || n != 0 {
			t.Fatalf("WriteTo(%v) = %d, %v; want 0, nil", payload, n, err)
		}
	}

	sent := tx.packets()
	if len(sent) != 2 {
		t.Fatalf("sent %d packets, want 2", len(sent))
	}
	for i, p := range sent {
		if len(p.payload) != 0 || p.src != local || p.dst != dst {
			t.Fatalf("sent[%d] = %+v, want empty payload from %v to %v", i, p, local, dst)
		}
	}
}

// TestReadFromZeroLengthBuffer pins the read-side zero-length boundary: an
// empty destination buffer is not an error, reports the datagram source, and
// consumes the queued datagram.
func TestReadFromZeroLengthBuffer(t *testing.T) {
	local := mustAddrPort(t, "192.0.2.1:5353")
	remote := mustAddrPort(t, "198.51.100.10:12345")
	m := NewMux(Config{}, &captureTx{})
	defer m.Close()
	ep, err := m.Bind(local)
	if err != nil {
		t.Fatal(err)
	}
	pktIn := testutil.BuildIPv4UDP(remote, local, []byte("consumed"))
	if _, err := m.Deliver(pktIn, parseIPv4(t, pktIn)); err != nil {
		t.Fatal(err)
	}
	n, src, err := ep.ReadFrom(nil)
	if err != nil || n != 0 || src != remote {
		t.Fatalf("ReadFrom(nil) = %d from %v, %v; want 0 from %v", n, src, err, remote)
	}
}

func TestWriteToErrors(t *testing.T) {
	tx := &captureTx{err: errors.New("tx failed")}
	m := NewMux(Config{}, tx)
	defer m.Close()
	ep, err := m.Bind(mustAddrPort(t, "192.0.2.1:53"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ep.WriteTo([]byte("x"), mustAddrPort(t, "198.51.100.20:80")); err == nil {
		t.Fatal("tx error was swallowed")
	}
	if _, err := ep.WriteTo(nil, netip.AddrPort{}); !errors.Is(err, ErrInvalidAddr) {
		t.Fatalf("invalid destination error = %v", err)
	}
}

func TestBindValidationAndLimits(t *testing.T) {
	m := NewMux(Config{MaxEndpoints: 1}, &captureTx{})
	defer m.Close()

	if _, err := m.Bind(netip.AddrPort{}); !errors.Is(err, ErrInvalidAddr) {
		t.Fatalf("empty addr error = %v", err)
	}
	if _, err := m.Bind(mustAddrPort(t, "192.0.2.1:0")); !errors.Is(err, ErrInvalidAddr) {
		t.Fatalf("port 0 error = %v", err)
	}
	first := mustAddrPort(t, "192.0.2.1:53")
	if _, err := m.Bind(first); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Bind(first); !errors.Is(err, ErrAlreadyBound) {
		t.Fatalf("duplicate bind error = %v", err)
	}
	if _, err := m.Bind(mustAddrPort(t, "192.0.2.1:54")); !errors.Is(err, ErrMaxEndpoints) {
		t.Fatalf("limit error = %v", err)
	}
}

// TestBindUnmapsIPv4Mapped pins the address normalization used by Bind and
// WriteTo: a v4-mapped IPv6 tuple and its plain IPv4 form are the same
// endpoint, and egress records the unmapped destination.
func TestBindUnmapsIPv4Mapped(t *testing.T) {
	tx := &captureTx{}
	m := NewMux(Config{}, tx)
	defer m.Close()

	mapped := mustAddrPort(t, "[::ffff:192.0.2.1]:5353")
	plain := mustAddrPort(t, "192.0.2.1:5353")
	ep, err := m.Bind(mapped)
	if err != nil {
		t.Fatalf("Bind(%v): %v", mapped, err)
	}
	if got := ep.LocalAddr(); got != plain {
		t.Fatalf("LocalAddr = %v, want %v", got, plain)
	}
	if _, err := m.Bind(plain); !errors.Is(err, ErrAlreadyBound) {
		t.Fatalf("Bind(%v) = %v, want ErrAlreadyBound", plain, err)
	}

	mappedDst := mustAddrPort(t, "[::ffff:198.51.100.20]:80")
	wantDst := mustAddrPort(t, "198.51.100.20:80")
	if n, err := ep.WriteTo([]byte("x"), mappedDst); err != nil || n != 1 {
		t.Fatalf("WriteTo(mapped) = %d, %v", n, err)
	}
	sent := tx.packets()
	if len(sent) != 1 || sent[0].dst != wantDst {
		t.Fatalf("egress dst = %v, want %v", sent[0].dst, wantDst)
	}
}

func TestCloseEndpointAndMux(t *testing.T) {
	m := NewMux(Config{}, &captureTx{})
	local := mustAddrPort(t, "192.0.2.1:53")
	ep, err := m.Bind(local)
	if err != nil {
		t.Fatal(err)
	}
	if err := ep.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := ep.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, _, err := ep.ReadFrom(make([]byte, 1)); !errors.Is(err, ErrClosed) {
		t.Fatalf("ReadFrom after close = %v", err)
	}
	if _, err := ep.WriteTo([]byte("x"), mustAddrPort(t, "198.51.100.1:1")); !errors.Is(err, ErrClosed) {
		t.Fatalf("WriteTo after close = %v", err)
	}

	// Closing the endpoint frees its slot and unbinds it.
	ep2, err := m.Bind(local)
	if err != nil {
		t.Fatalf("re-Bind: %v", err)
	}
	pktIn := testutil.BuildIPv4UDP(
		mustAddrPort(t, "198.51.100.10:1234"),
		local,
		[]byte("x"),
	)
	if handled, err := m.Deliver(pktIn, parseIPv4(t, pktIn)); !handled || err != nil {
		t.Fatalf("Deliver = %v, %v", handled, err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("mux Close: %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("mux second Close: %v", err)
	}
	if _, err := m.Bind(mustAddrPort(t, "192.0.2.1:55")); !errors.Is(err, ErrClosed) {
		t.Fatalf("Bind after mux close = %v", err)
	}
	if _, _, err := ep2.ReadFrom(make([]byte, 1)); !errors.Is(err, ErrClosed) {
		t.Fatalf("endpoint ReadFrom after mux close = %v", err)
	}
	if handled, err := m.Deliver(pktIn, parseIPv4(t, pktIn)); handled || !errors.Is(err, ErrClosed) {
		t.Fatalf("Deliver after mux close = %v, %v", handled, err)
	}
}

func TestReadFromTruncatesToBuffer(t *testing.T) {
	m := NewMux(Config{}, &captureTx{})
	defer m.Close()
	local := mustAddrPort(t, "192.0.2.1:53")
	ep, err := m.Bind(local)
	if err != nil {
		t.Fatal(err)
	}
	pktIn := testutil.BuildIPv4UDP(
		mustAddrPort(t, "198.51.100.10:1234"),
		local,
		[]byte("truncate-me"),
	)
	if _, err := m.Deliver(pktIn, parseIPv4(t, pktIn)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	n, _, err := ep.ReadFrom(buf)
	if err != nil || n != 4 || string(buf[:n]) != "trun" {
		t.Fatalf("ReadFrom = %q, %d, %v", buf[:n], n, err)
	}
}

func TestDeliverIgnoresFragments(t *testing.T) {
	m := NewMux(Config{}, &captureTx{})
	defer m.Close()
	local := mustAddrPort(t, "192.0.2.1:53")
	if _, err := m.Bind(local); err != nil {
		t.Fatal(err)
	}
	pktIn := testutil.BuildIPv4UDP(
		mustAddrPort(t, "198.51.100.10:1234"),
		local,
		[]byte("fragment"),
	)
	info := parseIPv4(t, pktIn)
	info.IsFrag = true
	info.MoreFrag = true
	if handled, err := m.Deliver(pktIn, info); handled || err != nil {
		t.Fatalf("Deliver = %v, %v, want false, nil", handled, err)
	}
}

func TestDeliverMatchesExactAddressAndPort(t *testing.T) {
	m := NewMux(Config{}, &captureTx{})
	defer m.Close()
	if _, err := m.Bind(mustAddrPort(t, "192.0.2.1:53")); err != nil {
		t.Fatal(err)
	}
	for _, dst := range []string{"192.0.2.2:53", "192.0.2.1:54"} {
		pktIn := testutil.BuildIPv4UDP(
			mustAddrPort(t, "198.51.100.10:1234"),
			mustAddrPort(t, dst),
			[]byte("x"),
		)
		if handled, err := m.Deliver(pktIn, parseIPv4(t, pktIn)); handled || err != nil {
			t.Fatalf("Deliver to %s = %v, %v", dst, handled, err)
		}
	}
}

func TestWriteToWithoutTx(t *testing.T) {
	m := NewMux(Config{}, nil)
	defer m.Close()
	ep, err := m.Bind(mustAddrPort(t, "192.0.2.1:53"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ep.WriteTo([]byte("x"), mustAddrPort(t, "198.51.100.1:1")); !errors.Is(err, ErrNoTx) {
		t.Fatalf("WriteTo error = %v, want ErrNoTx", err)
	}
}

func TestEndpointQueueDropsOldest(t *testing.T) {
	m := NewMux(Config{}, &captureTx{})
	defer m.Close()
	local := mustAddrPort(t, "192.0.2.1:53")
	ep, err := m.Bind(local)
	if err != nil {
		t.Fatal(err)
	}

	const extra = 1
	for i := 0; i < maxQueuedDatagrams+extra; i++ {
		payload := []byte{byte(i >> 8), byte(i)}
		pktIn := testutil.BuildIPv4UDP(
			mustAddrPort(t, "198.51.100.10:1234"),
			local,
			payload,
		)
		if _, err := m.Deliver(pktIn, parseIPv4(t, pktIn)); err != nil {
			t.Fatalf("Deliver %d: %v", i, err)
		}
	}

	buf := make([]byte, 2)
	for i := 0; i < maxQueuedDatagrams; i++ {
		n, _, err := ep.ReadFrom(buf)
		if err != nil {
			t.Fatalf("ReadFrom %d: %v", i, err)
		}
		want := i + extra
		if n != 2 || int(buf[0])<<8|int(buf[1]) != want {
			t.Fatalf("ReadFrom %d = %x, want %d", i, buf[:n], want)
		}
	}
}
