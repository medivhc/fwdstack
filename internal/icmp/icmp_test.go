package icmp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/testutil"
)

type captureTx struct {
	packets []*pkt.Buffer
	err     error
}

func (t *captureTx) Send(b *pkt.Buffer) error {
	t.packets = append(t.packets, b)
	return t.err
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

func ipv4Packet(src, dst netip.Addr, proto uint8, l4 []byte) *pkt.Buffer {
	b := make([]byte, 20+len(l4))
	b[0] = 0x45
	binary.BigEndian.PutUint16(b[2:4], uint16(len(b)))
	b[8] = 64
	b[9] = proto
	s, d := src.As4(), dst.As4()
	copy(b[12:16], s[:])
	copy(b[16:20], d[:])
	copy(b[20:], l4)
	ip.UpdateChecksum(b, ip.Info{Version: ip.V4, IHL: 20})
	return &pkt.Buffer{B: b, Len: len(b)}
}

func ipv6Packet(src, dst netip.Addr, proto uint8, l4 []byte) *pkt.Buffer {
	b := make([]byte, 40+len(l4))
	b[0] = 0x60
	binary.BigEndian.PutUint16(b[4:6], uint16(len(l4)))
	b[6] = proto
	b[7] = 64
	s, d := src.As16(), dst.As16()
	copy(b[8:24], s[:])
	copy(b[24:40], d[:])
	copy(b[40:], l4)
	return &pkt.Buffer{B: b, Len: len(b)}
}

func icmpv4Echo(typ, code uint8, id, seq uint16, payload []byte) []byte {
	msg := make([]byte, 8+len(payload))
	msg[0], msg[1] = typ, code
	binary.BigEndian.PutUint16(msg[4:6], id)
	binary.BigEndian.PutUint16(msg[6:8], seq)
	copy(msg[8:], payload)
	binary.BigEndian.PutUint16(msg[2:4], ip.Checksum(msg))
	return msg
}

func icmpv6Echo(src, dst netip.Addr, typ, code uint8, id, seq uint16, payload []byte) []byte {
	msg := make([]byte, 8+len(payload))
	msg[0], msg[1] = typ, code
	binary.BigEndian.PutUint16(msg[4:6], id)
	binary.BigEndian.PutUint16(msg[6:8], seq)
	copy(msg[8:], payload)
	binary.BigEndian.PutUint16(msg[2:4], ip.L4Checksum(src, dst, 58, msg))
	return msg
}

func udpSegment(src, dst netip.AddrPort, payload []byte) []byte {
	seg := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(seg[0:2], src.Port())
	binary.BigEndian.PutUint16(seg[2:4], dst.Port())
	binary.BigEndian.PutUint16(seg[4:6], uint16(len(seg)))
	copy(seg[8:], payload)
	sum := ip.L4Checksum(src.Addr(), dst.Addr(), 17, seg)
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(seg[6:8], sum)
	return seg
}

func TestHandleEchoRequestIPv4(t *testing.T) {
	src := mustAddr(t, "198.51.100.10")
	dst := mustAddr(t, "192.0.2.1")
	msg := icmpv4Echo(8, 0, 0x1234, 7, []byte("ping"))
	req := ipv4Packet(src, dst, 1, msg)
	info, err := ip.Parse(req.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	tx := &captureTx{}
	h := NewHandler(Config{Rate: 100, Burst: 100}, tx)

	handled, err := h.Handle(req, info, 0)
	if err != nil || !handled {
		t.Fatalf("Handle = %v, %v", handled, err)
	}
	if len(tx.packets) != 1 {
		t.Fatalf("sent %d packets, want 1", len(tx.packets))
	}
	reply := tx.packets[0]
	ri, err := ip.Parse(reply.Bytes())
	if err != nil {
		t.Fatalf("Parse reply: %v", err)
	}
	if ri.Src != dst || ri.Dst != src || ri.Proto != 1 || !ip.ValidateChecksum(reply.Bytes(), ri) {
		t.Fatalf("bad reply IP header: %+v", ri)
	}
	rmsg := reply.Bytes()[ri.L4Off : ri.L4Off+ri.L4Len]
	if rmsg[0] != 0 || rmsg[1] != 0 {
		t.Fatalf("reply type/code = %d/%d", rmsg[0], rmsg[1])
	}
	if binary.BigEndian.Uint16(rmsg[4:6]) != 0x1234 || binary.BigEndian.Uint16(rmsg[6:8]) != 7 {
		t.Fatal("echo id/seq not preserved")
	}
	if string(rmsg[8:]) != "ping" {
		t.Fatalf("echo payload = %q", rmsg[8:])
	}
	if ip.Checksum(rmsg) != 0 {
		t.Fatal("reply checksum invalid")
	}
}

func TestHandleEchoRequestIPv6(t *testing.T) {
	src := mustAddr(t, "2001:db8::10")
	dst := mustAddr(t, "2001:db8::1")
	msg := icmpv6Echo(src, dst, 128, 0, 0xabcd, 9, []byte("v6"))
	req := ipv6Packet(src, dst, 58, msg)
	info, err := ip.Parse(req.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	tx := &captureTx{}
	h := NewHandler(Config{}, tx)

	handled, err := h.Handle(req, info, 0)
	if err != nil || !handled || len(tx.packets) != 1 {
		t.Fatalf("Handle = %v, %v, sent %d", handled, err, len(tx.packets))
	}
	reply := tx.packets[0]
	ri, err := ip.Parse(reply.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if ri.Src != dst || ri.Dst != src || ri.Proto != 58 {
		t.Fatalf("bad reply IP header: %+v", ri)
	}
	rmsg := reply.Bytes()[ri.L4Off : ri.L4Off+ri.L4Len]
	if rmsg[0] != 129 || ip.L4Checksum(ri.Src, ri.Dst, 58, rmsg) != 0 {
		t.Fatalf("bad ICMPv6 reply type=%d checksum=%#x", rmsg[0], ip.L4Checksum(ri.Src, ri.Dst, 58, rmsg))
	}
	if string(rmsg[8:]) != "v6" {
		t.Fatalf("payload = %q", rmsg[8:])
	}
}

func TestHandleEchoReplyAndICMPErrorAreConsumed(t *testing.T) {
	src := mustAddr(t, "198.51.100.10")
	dst := mustAddr(t, "192.0.2.1")
	for _, typ := range []uint8{0, 3, 11} {
		msg := icmpv4Echo(typ, 0, 1, 2, nil)
		req := ipv4Packet(src, dst, 1, msg)
		info, _ := ip.Parse(req.Bytes())
		tx := &captureTx{}
		handled, err := NewHandler(Config{}, tx).Handle(req, info, 0)
		if err != nil || !handled {
			t.Fatalf("type %d: Handle = %v, %v", typ, handled, err)
		}
		if len(tx.packets) != 0 {
			t.Fatalf("type %d generated a reply", typ)
		}
	}
}

func TestHandleBadChecksum(t *testing.T) {
	src := mustAddr(t, "198.51.100.10")
	dst := mustAddr(t, "192.0.2.1")
	msg := icmpv4Echo(8, 0, 1, 2, []byte("x"))
	msg[2] ^= 0xff
	req := ipv4Packet(src, dst, 1, msg)
	info, _ := ip.Parse(req.Bytes())
	tx := &captureTx{}
	handled, err := NewHandler(Config{}, tx).Handle(req, info, 0)
	if !handled || !errors.Is(err, ErrChecksum) {
		t.Fatalf("Handle = %v, %v, want ErrChecksum", handled, err)
	}
	if len(tx.packets) != 0 {
		t.Fatal("bad checksum generated a reply")
	}
}

func TestHandleNonICMPAndMalformed(t *testing.T) {
	src := mustAddr(t, "198.51.100.10")
	dst := mustAddr(t, "192.0.2.1")
	udp := testutil.BuildIPv4UDP(
		mustAddrPort(t, "198.51.100.10:1000"),
		mustAddrPort(t, "192.0.2.1:2000"),
		[]byte("x"),
	)
	info, _ := ip.Parse(udp.Bytes())
	if handled, err := NewHandler(Config{}, &captureTx{}).Handle(udp, info, 0); handled || err != nil {
		t.Fatalf("non-ICMP Handle = %v, %v", handled, err)
	}

	short := ipv4Packet(src, dst, 1, []byte{8, 0, 0, 0})
	sinfo, _ := ip.Parse(short.Bytes())
	handled, err := NewHandler(Config{}, &captureTx{}).Handle(short, sinfo, 0)
	if !handled || !errors.Is(err, ErrMalformed) {
		t.Fatalf("short ICMP Handle = %v, %v", handled, err)
	}
}

func TestSendErrorIPv4(t *testing.T) {
	orig := testutil.BuildIPv4UDP(
		mustAddrPort(t, "198.51.100.10:1000"),
		mustAddrPort(t, "192.0.2.1:2000"),
		[]byte("quote-me"),
	)
	info, err := ip.Parse(orig.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	tx := &captureTx{}
	h := NewHandler(Config{}, tx)

	cases := []struct {
		kind      ErrorKind
		typ, code uint8
		mtu       int
	}{
		{ErrDestUnreach, 3, 3, 0},
		{ErrTimeExceeded, 11, 0, 0},
		{ErrFragNeeded, 3, 4, 1400},
		{ErrParamProblem, 12, 0, 0},
	}
	for _, tc := range cases {
		tx.packets = nil
		if err := h.SendError(tc.kind, orig, info, tc.mtu); err != nil {
			t.Fatalf("kind %d: SendError: %v", tc.kind, err)
		}
		if len(tx.packets) != 1 {
			t.Fatalf("kind %d: sent %d", tc.kind, len(tx.packets))
		}
		out := tx.packets[0]
		oi, err := ip.Parse(out.Bytes())
		if err != nil {
			t.Fatalf("kind %d: Parse: %v", tc.kind, err)
		}
		if oi.Src != info.Dst || oi.Dst != info.Src || oi.Proto != 1 {
			t.Fatalf("kind %d: bad outer header: %+v", tc.kind, oi)
		}
		if !ip.ValidateChecksum(out.Bytes(), oi) || out.Len > 576 {
			t.Fatalf("kind %d: bad outer checksum/length %d", tc.kind, out.Len)
		}
		msg := out.Bytes()[oi.L4Off : oi.L4Off+oi.L4Len]
		if msg[0] != tc.typ || msg[1] != tc.code {
			t.Fatalf("kind %d: type/code = %d/%d, want %d/%d", tc.kind, msg[0], msg[1], tc.typ, tc.code)
		}
		if ip.Checksum(msg) != 0 {
			t.Fatalf("kind %d: bad ICMP checksum", tc.kind)
		}
		wantQuote := orig.Bytes()[:info.IHL+8]
		if !bytes.Equal(msg[8:], wantQuote) {
			t.Fatalf("kind %d: quoted bytes differ", tc.kind)
		}
		if tc.kind == ErrFragNeeded && binary.BigEndian.Uint16(msg[6:8]) != uint16(tc.mtu) {
			t.Fatalf("frag-needed MTU = %d", binary.BigEndian.Uint16(msg[6:8]))
		}
	}
}

func TestSendErrorIPv6(t *testing.T) {
	src := mustAddrPort(t, "[2001:db8::10]:1000")
	dst := mustAddrPort(t, "[2001:db8::1]:2000")
	orig := ipv6Packet(src.Addr(), dst.Addr(), 17, udpSegment(src, dst, []byte("v6-quote")))
	info, err := ip.Parse(orig.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	tx := &captureTx{}
	h := NewHandler(Config{}, tx)

	cases := []struct {
		kind      ErrorKind
		typ, code uint8
		mtu       int
	}{
		{ErrDestUnreach, 1, 4, 0},
		{ErrTimeExceeded, 3, 0, 0},
		{ErrFragNeeded, 2, 0, 1280},
		{ErrParamProblem, 4, 0, 0},
	}
	for _, tc := range cases {
		tx.packets = nil
		if err := h.SendError(tc.kind, orig, info, tc.mtu); err != nil {
			t.Fatalf("kind %d: SendError: %v", tc.kind, err)
		}
		out := tx.packets[0]
		oi, err := ip.Parse(out.Bytes())
		if err != nil {
			t.Fatalf("kind %d: Parse: %v", tc.kind, err)
		}
		if oi.Src != info.Dst || oi.Dst != info.Src || oi.Proto != 58 {
			t.Fatalf("kind %d: bad outer header: %+v", tc.kind, oi)
		}
		msg := out.Bytes()[oi.L4Off : oi.L4Off+oi.L4Len]
		if msg[0] != tc.typ || msg[1] != tc.code {
			t.Fatalf("kind %d: type/code = %d/%d", tc.kind, msg[0], msg[1])
		}
		if ip.L4Checksum(oi.Src, oi.Dst, 58, msg) != 0 {
			t.Fatalf("kind %d: bad ICMPv6 checksum", tc.kind)
		}
		if tc.kind == ErrFragNeeded && binary.BigEndian.Uint32(msg[4:8]) != uint32(tc.mtu) {
			t.Fatalf("packet-too-big MTU = %d", binary.BigEndian.Uint32(msg[4:8]))
		}
		wantQuote := orig.Bytes()[:info.IHL+8]
		if !bytes.Equal(msg[8:], wantQuote) {
			t.Fatalf("kind %d: quoted bytes differ", tc.kind)
		}
	}
}

func TestSendErrorRateLimit(t *testing.T) {
	orig := testutil.BuildIPv4UDP(
		mustAddrPort(t, "198.51.100.10:1000"),
		mustAddrPort(t, "192.0.2.1:2000"),
		[]byte("x"),
	)
	info, _ := ip.Parse(orig.Bytes())
	now := int64(0)
	tx := &captureTx{}
	h := NewHandler(Config{Rate: 2, Burst: 2, Now: func() int64 { return now }}, tx)

	for i := 0; i < 2; i++ {
		if err := h.SendError(ErrDestUnreach, orig, info, 0); err != nil {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if err := h.SendError(ErrDestUnreach, orig, info, 0); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limit error = %v, want ErrRateLimited", err)
	}
	if len(tx.packets) != 2 {
		t.Fatalf("sent %d, want 2", len(tx.packets))
	}
	now += int64(time.Second)
	if err := h.SendError(ErrDestUnreach, orig, info, 0); err != nil {
		t.Fatalf("after refill: %v", err)
	}
	if len(tx.packets) != 3 {
		t.Fatalf("sent %d after refill, want 3", len(tx.packets))
	}
}

func TestSendErrorSuppression(t *testing.T) {
	local := mustAddr(t, "192.0.2.1")
	icmpErr := ipv4Packet(
		mustAddr(t, "198.51.100.10"),
		local,
		1,
		icmpv4Echo(3, 3, 0, 0, nil),
	)
	multicast := ipv4Packet(
		mustAddr(t, "224.0.0.1"),
		local,
		17,
		make([]byte, 8),
	)
	frag := ipv4Packet(
		mustAddr(t, "198.51.100.10"),
		local,
		17,
		make([]byte, 8),
	)
	binary.BigEndian.PutUint16(frag.B[6:8], 8/8)
	ip.UpdateChecksum(frag.B, ip.Info{Version: ip.V4, IHL: 20})

	for name, orig := range map[string]*pkt.Buffer{
		"icmp-error": icmpErr,
		"multicast":  multicast,
		"fragment":   frag,
	} {
		info, err := ip.Parse(orig.Bytes())
		if err != nil {
			t.Fatalf("%s: Parse: %v", name, err)
		}
		tx := &captureTx{}
		err = NewHandler(Config{}, tx).SendError(ErrDestUnreach, orig, info, 0)
		if !errors.Is(err, ErrSuppressed) {
			t.Fatalf("%s: error = %v, want ErrSuppressed", name, err)
		}
		if len(tx.packets) != 0 {
			t.Fatalf("%s: generated a packet", name)
		}
	}
}

func TestLimiterIsPerDestinationAndKind(t *testing.T) {
	l := NewLimiter(Config{Rate: 1, Burst: 1})
	a := mustAddr(t, "198.51.100.1")
	b := mustAddr(t, "198.51.100.2")
	if !l.Allow(a, ErrDestUnreach, 0) {
		t.Fatal("first token denied")
	}
	if l.Allow(a, ErrDestUnreach, 0) {
		t.Fatal("second token allowed")
	}
	if !l.Allow(a, ErrTimeExceeded, 0) {
		t.Fatal("different kind should have its own bucket")
	}
	if !l.Allow(b, ErrDestUnreach, 0) {
		t.Fatal("different destination should have its own bucket")
	}
	if !l.Allow(a, ErrDestUnreach, int64(time.Second)) {
		t.Fatal("token did not refill")
	}
}

func TestHandlerSendErrorUsesConfiguredNow(t *testing.T) {
	orig := testutil.BuildIPv4UDP(
		mustAddrPort(t, "198.51.100.10:1000"),
		mustAddrPort(t, "192.0.2.1:2000"),
		nil,
	)
	info, _ := ip.Parse(orig.Bytes())
	tx := &captureTx{}
	var now int64
	h := NewHandler(Config{Rate: 1, Burst: 1, Now: func() int64 { return now }}, tx)
	if err := h.SendError(ErrDestUnreach, orig, info, 0); err != nil {
		t.Fatal(err)
	}
	if err := h.SendError(ErrDestUnreach, orig, info, 0); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("error = %v", err)
	}
	now = int64(time.Second)
	if err := h.SendError(ErrDestUnreach, orig, info, 0); err != nil {
		t.Fatalf("refill: %v", err)
	}
}

func TestHandlerTxError(t *testing.T) {
	src := mustAddr(t, "198.51.100.10")
	dst := mustAddr(t, "192.0.2.1")
	req := ipv4Packet(src, dst, 1, icmpv4Echo(8, 0, 1, 1, nil))
	info, _ := ip.Parse(req.Bytes())
	tx := &captureTx{err: errors.New("send failed")}
	handled, err := NewHandler(Config{}, tx).Handle(req, info, 0)
	if !handled || err == nil {
		t.Fatalf("Handle = %v, %v", handled, err)
	}
}

func TestSendErrorSuppressionMore(t *testing.T) {
	local := mustAddr(t, "192.0.2.1")
	udp := make([]byte, 8)

	cases := []struct {
		name string
		orig *pkt.Buffer
	}{
		{
			"unspecified-source",
			ipv4Packet(mustAddr(t, "0.0.0.0"), local, 17, udp),
		},
		{
			"multicast-destination",
			ipv4Packet(mustAddr(t, "198.51.100.1"), mustAddr(t, "224.0.0.1"), 17, udp),
		},
		{
			"icmpv6-error",
			ipv6Packet(
				mustAddr(t, "2001:db8::10"),
				mustAddr(t, "2001:db8::1"),
				58,
				icmpv6Echo(
					mustAddr(t, "2001:db8::10"),
					mustAddr(t, "2001:db8::1"),
					1, 4,
					0, 0, nil,
				),
			),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info, err := ip.Parse(tc.orig.Bytes())
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			tx := &captureTx{}
			if err := NewHandler(Config{}, tx).SendError(ErrDestUnreach, tc.orig, info, 0); !errors.Is(err, ErrSuppressed) {
				t.Fatalf("SendError = %v, want ErrSuppressed", err)
			}
			if len(tx.packets) != 0 {
				t.Fatal("suppressed error was sent")
			}
		})
	}
}

func TestSendErrorInvalidKindAndNoTx(t *testing.T) {
	orig := testutil.BuildIPv4UDP(
		mustAddrPort(t, "198.51.100.10:1000"),
		mustAddrPort(t, "192.0.2.1:2000"),
		nil,
	)
	info, _ := ip.Parse(orig.Bytes())

	if err := NewHandler(Config{}, &captureTx{}).SendError(ErrorKind(99), orig, info, 0); !errors.Is(err, ErrInvalidKind) {
		t.Fatalf("invalid kind error = %v", err)
	}
	if err := NewHandler(Config{}, nil).SendError(ErrDestUnreach, orig, info, 0); !errors.Is(err, ErrNoTx) {
		t.Fatalf("nil tx error = %v", err)
	}
	if handled, err := NewHandler(Config{}, nil).Handle(orig, info, 0); handled || err != nil {
		t.Fatalf("non-ICMP Handle = %v, %v", handled, err)
	}
}

func TestPacketTooBigClampsToIPv6MinimumMTU(t *testing.T) {
	orig := ipv6Packet(
		mustAddr(t, "2001:db8::10"),
		mustAddr(t, "2001:db8::1"),
		17,
		udpSegment(
			mustAddrPort(t, "[2001:db8::10]:1000"),
			mustAddrPort(t, "[2001:db8::1]:2000"),
			nil,
		),
	)
	info, err := ip.Parse(orig.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	tx := &captureTx{}
	if err := NewHandler(Config{}, tx).SendError(ErrFragNeeded, orig, info, 1000); err != nil {
		t.Fatalf("SendError: %v", err)
	}
	out := tx.packets[0]
	oi, err := ip.Parse(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	msg := out.Bytes()[oi.L4Off : oi.L4Off+oi.L4Len]
	if got := binary.BigEndian.Uint32(msg[4:8]); got != 1280 {
		t.Fatalf("packet-too-big MTU = %d, want 1280", got)
	}
}

func TestHandleEchoRequestIPv4WithOptions(t *testing.T) {
	src := mustAddr(t, "198.51.100.10")
	dst := mustAddr(t, "192.0.2.1")
	msg := icmpv4Echo(8, 0, 0x55aa, 3, []byte("opts"))

	// 24-byte IPv4 header: one 4-byte option area (EOL + padding).
	b := make([]byte, 24+len(msg))
	b[0] = 0x46
	binary.BigEndian.PutUint16(b[2:4], uint16(len(b)))
	b[8] = 64
	b[9] = 1
	s4, d4 := src.As4(), dst.As4()
	copy(b[12:16], s4[:])
	copy(b[16:20], d4[:])
	copy(b[24:], msg)
	ip.UpdateChecksum(b, ip.Info{Version: ip.V4, IHL: 24})

	req := &pkt.Buffer{B: b, Len: len(b)}
	info, err := ip.Parse(req.Bytes())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.IHL != 24 || info.L4Off != 24 {
		t.Fatalf("IHL/L4Off = %d/%d", info.IHL, info.L4Off)
	}
	tx := &captureTx{}
	if handled, err := NewHandler(Config{}, tx).Handle(req, info, 0); err != nil || !handled {
		t.Fatalf("Handle = %v, %v", handled, err)
	}
	if len(tx.packets) != 1 {
		t.Fatalf("sent %d packets", len(tx.packets))
	}
	reply := tx.packets[0]
	ri, err := ip.Parse(reply.Bytes())
	if err != nil {
		t.Fatalf("Parse reply: %v", err)
	}
	rmsg := reply.Bytes()[ri.L4Off : ri.L4Off+ri.L4Len]
	if rmsg[0] != 0 || ip.Checksum(rmsg) != 0 || string(rmsg[8:]) != "opts" {
		t.Fatalf("bad reply type=%d payload=%q", rmsg[0], rmsg[8:])
	}
}
