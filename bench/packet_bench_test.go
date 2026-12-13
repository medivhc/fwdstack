package bench

import (
	"encoding/binary"
	"net/netip"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/udp"
)

type discardICMPTx struct{}

func (discardICMPTx) Send(*pkt.Buffer) error { return nil }

type discardUDPTx struct{}

func (discardUDPTx) Send([]byte, netip.AddrPort, netip.AddrPort) error { return nil }

func fill(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = seed + byte(i)
	}
	return b
}

func icmpv4EchoRequest(id, seq uint16, payload []byte) []byte {
	msg := make([]byte, 8+len(payload))
	msg[0] = 8 // echo request
	binary.BigEndian.PutUint16(msg[4:6], id)
	binary.BigEndian.PutUint16(msg[6:8], seq)
	copy(msg[8:], payload)
	binary.BigEndian.PutUint16(msg[2:4], ip.Checksum(msg))
	return msg
}

// icmpv6EchoRequest builds an ICMPv6 echo request. Unlike ICMPv4, the checksum
// covers the IPv6 pseudo-header, and a computed zero is encoded as 0xffff.
func icmpv6EchoRequest(src, dst netip.Addr, id, seq uint16, payload []byte) []byte {
	msg := make([]byte, 8+len(payload))
	msg[0] = 128 // echo request
	binary.BigEndian.PutUint16(msg[4:6], id)
	binary.BigEndian.PutUint16(msg[6:8], seq)
	copy(msg[8:], payload)
	sum := ip.L4Checksum(src, dst, 58, msg)
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(msg[2:4], sum)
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

// BenchmarkIPv4Reassembly measures the full reassembly path for a two-fragment
// datagram: parse each fragment, copy its payload into the reassembly entry,
// detect completion and build the output packet. Fragment buffers are reused;
// the reassembler allocates the output because it is created without a pool.
func BenchmarkIPv4Reassembly(b *testing.B) {
	src := netip.MustParseAddr("198.51.100.10")
	dst := netip.MustParseAddr("192.0.2.1")
	first := fill(1480, 0)
	last := fill(480, 0x80)
	total := len(first) + len(last)

	frag1 := buildIPv4Fragment(src, dst, 0x4242, 17, 0, true, first)
	frag2 := buildIPv4Fragment(src, dst, 0x4242, 17, len(first), false, last)
	info1, err := ip.Parse(frag1.Bytes())
	if err != nil {
		b.Fatalf("Parse first fragment: %v", err)
	}
	info2, err := ip.Parse(frag2.Bytes())
	if err != nil {
		b.Fatalf("Parse second fragment: %v", err)
	}

	r := ip.NewReassembler()
	b.SetBytes(int64(total))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now := int64(i)
		if _, complete, err := r.Feed(info1, frag1, now); err != nil || complete {
			b.Fatalf("Feed first fragment = complete %v, err %v", complete, err)
		}
		out, complete, err := r.Feed(info2, frag2, now)
		if err != nil {
			b.Fatalf("Feed second fragment: %v", err)
		}
		if !complete || out == nil {
			b.Fatal("second fragment did not complete reassembly")
		}
		if got, want := len(out.Bytes()), 20+total; got != want {
			b.Fatalf("reassembled length = %d, want %d", got, want)
		}
	}
}

// BenchmarkICMPEchoIPv4 measures receiving an echo request addressed to the
// stack, validating it and building the echo reply handed to egress.
func BenchmarkICMPEchoIPv4(b *testing.B) {
	src := netip.MustParseAddr("198.51.100.10")
	dst := netip.MustParseAddr("192.0.2.1")
	payload := fill(56, 1)
	req := buildIPv4(src, dst, 1, icmpv4EchoRequest(0x1234, 7, payload))
	info, err := ip.Parse(req.Bytes())
	if err != nil {
		b.Fatalf("Parse: %v", err)
	}
	h := icmp.NewHandler(icmp.Config{
		Rate:  1 << 30,
		Burst: 1 << 30,
		Now:   func() int64 { return int64(time.Second) },
	}, discardICMPTx{})

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		handled, err := h.Handle(req, info, int64(time.Second))
		if err != nil || !handled {
			b.Fatalf("Handle = %v, %v", handled, err)
		}
	}
}

// BenchmarkICMPErrorIPv4 measures forward-plane ICMP error generation: a TTL
// exceeded message that quotes the triggering UDP datagram.
func BenchmarkICMPErrorIPv4(b *testing.B) {
	src := netip.MustParseAddr("198.51.100.10")
	dst := netip.MustParseAddr("192.0.2.1")
	orig := buildIPv4(src, dst, 17, udpSegment(
		netip.MustParseAddrPort("198.51.100.10:12345"),
		netip.MustParseAddrPort("192.0.2.1:443"),
		fill(1200, 2),
	))
	info, err := ip.Parse(orig.Bytes())
	if err != nil {
		b.Fatalf("Parse: %v", err)
	}
	h := icmp.NewHandler(icmp.Config{
		Rate:  1 << 30,
		Burst: 1 << 30,
		Now:   func() int64 { return int64(time.Second) },
	}, discardICMPTx{})

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := h.SendError(icmp.ErrTimeExceeded, orig, info, 0); err != nil {
			b.Fatalf("SendError: %v", err)
		}
	}
}

// BenchmarkUDPLocalDeliverIPv4 measures the local UDP path: validate the
// checksum, look up the bound endpoint, copy the payload into its receive
// queue and read it back out.
func BenchmarkUDPLocalDeliverIPv4(b *testing.B) {
	local := netip.MustParseAddrPort("192.0.2.1:5353")
	remote := netip.MustParseAddrPort("198.51.100.10:12345")
	payload := fill(1200, 3)

	m := udp.NewMux(udp.Config{}, discardUDPTx{})
	defer m.Close()
	ep, err := m.Bind(local)
	if err != nil {
		b.Fatalf("Bind: %v", err)
	}

	in := buildIPv4(remote.Addr(), local.Addr(), 17, udpSegment(remote, local, payload))
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		b.Fatalf("Parse: %v", err)
	}
	out := make([]byte, len(payload))

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		handled, err := m.Deliver(in, info)
		if err != nil || !handled {
			b.Fatalf("Deliver = %v, %v", handled, err)
		}
		n, _, err := ep.ReadFrom(out)
		if err != nil {
			b.Fatalf("ReadFrom: %v", err)
		}
		if n != len(payload) {
			b.Fatalf("ReadFrom read %d bytes, want %d", n, len(payload))
		}
	}
}

// BenchmarkICMPv6Echo measures the ICMPv6 local counterpart of
// BenchmarkICMPEchoIPv4: parse the IPv6 packet, validate the pseudo-header
// checksum and build an echo reply with the mirrored tuple.
func BenchmarkICMPv6Echo(b *testing.B) {
	src := netip.MustParseAddr("2001:db8:ffff::10")
	dst := netip.MustParseAddr("2001:db8::1")
	payload := fill(56, 4)
	req := buildIPv6(src, dst, 58, icmpv6EchoRequest(src, dst, 0x1234, 7, payload))
	info, err := ip.Parse(req.Bytes())
	if err != nil {
		b.Fatalf("Parse: %v", err)
	}
	h := icmp.NewHandler(icmp.Config{
		Rate:  1 << 30,
		Burst: 1 << 30,
		Now:   func() int64 { return int64(time.Second) },
	}, discardICMPTx{})

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		handled, err := h.Handle(req, info, int64(time.Second))
		if err != nil || !handled {
			b.Fatalf("Handle = %v, %v", handled, err)
		}
	}
}

// BenchmarkICMPv6Error measures ICMPv6 error generation for a TTL/hop-limit
// exceeded event, quoting the triggering UDPv6 datagram.
func BenchmarkICMPv6Error(b *testing.B) {
	src := netip.MustParseAddr("2001:db8:ffff::10")
	dst := netip.MustParseAddr("2001:db8::1")
	orig := buildIPv6(src, dst, 17, udpSegment(
		netip.AddrPortFrom(src, 12345),
		netip.AddrPortFrom(dst, 443),
		fill(1200, 5),
	))
	info, err := ip.Parse(orig.Bytes())
	if err != nil {
		b.Fatalf("Parse: %v", err)
	}
	h := icmp.NewHandler(icmp.Config{
		Rate:  1 << 30,
		Burst: 1 << 30,
		Now:   func() int64 { return int64(time.Second) },
	}, discardICMPTx{})

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := h.SendError(icmp.ErrTimeExceeded, orig, info, 0); err != nil {
			b.Fatalf("SendError: %v", err)
		}
	}
}

// BenchmarkUDPLocalDeliverIPv6 measures the IPv6 local UDP path: validate the
// mandatory pseudo-header checksum, look up the bound endpoint, copy the
// payload into its receive queue and read it back out.
func BenchmarkUDPLocalDeliverIPv6(b *testing.B) {
	local := netip.MustParseAddrPort("[2001:db8::1]:5353")
	remote := netip.MustParseAddrPort("[2001:db8:ffff::10]:12345")
	payload := fill(1200, 6)

	m := udp.NewMux(udp.Config{}, discardUDPTx{})
	defer m.Close()
	ep, err := m.Bind(local)
	if err != nil {
		b.Fatalf("Bind: %v", err)
	}

	in := buildIPv6(remote.Addr(), local.Addr(), 17, udpSegment(remote, local, payload))
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		b.Fatalf("Parse: %v", err)
	}
	out := make([]byte, len(payload))

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		handled, err := m.Deliver(in, info)
		if err != nil || !handled {
			b.Fatalf("Deliver = %v, %v", handled, err)
		}
		n, _, err := ep.ReadFrom(out)
		if err != nil {
			b.Fatalf("ReadFrom: %v", err)
		}
		if n != len(payload) {
			b.Fatalf("ReadFrom read %d bytes, want %d", n, len(payload))
		}
	}
}
