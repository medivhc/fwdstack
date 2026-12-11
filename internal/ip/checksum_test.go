package ip

import (
	"encoding/binary"
	"net/netip"
	"testing"
)

func TestChecksumRFC1071Vector(t *testing.T) {
	data := []byte{0x00, 0x01, 0xf2, 0x03, 0xf4, 0xf5, 0xf6, 0xf7}
	if got := Checksum(data); got != 0x220d {
		t.Fatalf("Checksum = %#04x, want 0x220d", got)
	}
	withSum := append(append([]byte(nil), data...), 0x22, 0x0d)
	if got := Checksum(withSum); got != 0 {
		t.Fatalf("Checksum with valid sum = %#04x, want 0", got)
	}
}

func TestChecksumOddLength(t *testing.T) {
	// A 5-byte message with the checksum field at bytes 2:4, like ICMP.
	msg := []byte{0x08, 0x00, 0x00, 0x00, 0x61}
	sum := Checksum(msg)
	if sum == 0 {
		t.Fatal("computed an all-zero checksum")
	}
	binary.BigEndian.PutUint16(msg[2:4], sum)
	if got := Checksum(msg); got != 0 {
		t.Fatalf("Checksum with valid sum = %#04x, want 0", got)
	}
}

func udpSegment(checksum uint16) []byte {
	b := make([]byte, 8+3)
	binary.BigEndian.PutUint16(b[0:2], 1234)
	binary.BigEndian.PutUint16(b[2:4], 53)
	binary.BigEndian.PutUint16(b[4:6], uint16(len(b)))
	copy(b[8:], "abc")
	binary.BigEndian.PutUint16(b[6:8], checksum)
	return b
}

func TestL4ChecksumRoundTrip(t *testing.T) {
	src := netip.MustParseAddr("192.0.2.1")
	dst := netip.MustParseAddr("198.51.100.10")
	seg := udpSegment(0)
	sum := L4Checksum(src, dst, 17, seg)
	if sum == 0 {
		t.Fatal("computed an all-zero checksum")
	}
	binary.BigEndian.PutUint16(seg[6:8], sum)
	if got := L4Checksum(src, dst, 17, seg); got != 0 {
		t.Fatalf("valid segment checksum = %#04x, want 0", got)
	}

	other := netip.MustParseAddr("192.0.2.2")
	if L4Checksum(other, dst, 17, seg) == 0 {
		t.Fatal("checksum ignored the source address")
	}
	if L4Checksum(src, dst, 6, seg) == 0 {
		t.Fatal("checksum ignored the protocol")
	}
}

func TestL4ChecksumIPv6AndMappedAddresses(t *testing.T) {
	src := netip.MustParseAddr("2001:db8::1")
	dst := netip.MustParseAddr("2001:db8::2")
	seg := udpSegment(0)
	sum := L4Checksum(src, dst, 17, seg)
	if sum == 0 {
		t.Fatal("computed an all-zero IPv6 checksum")
	}
	binary.BigEndian.PutUint16(seg[6:8], sum)
	if got := L4Checksum(src, dst, 17, seg); got != 0 {
		t.Fatalf("valid IPv6 segment checksum = %#04x, want 0", got)
	}

	v4src := netip.MustParseAddr("192.0.2.1")
	v4dst := netip.MustParseAddr("198.51.100.10")
	mappedSrc := netip.MustParseAddr("::ffff:192.0.2.1")
	mappedDst := netip.MustParseAddr("::ffff:198.51.100.10")
	v4seg := udpSegment(0)
	if got, want := L4Checksum(mappedSrc, mappedDst, 17, v4seg), L4Checksum(v4src, v4dst, 17, v4seg); got != want {
		t.Fatalf("mapped-address checksum = %#04x, want %#04x", got, want)
	}
	if got := L4Checksum(netip.Addr{}, dst, 17, seg); got != 0 {
		t.Fatalf("invalid source checksum = %#04x, want 0", got)
	}
}
