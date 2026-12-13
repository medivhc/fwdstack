package ip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/testutil"
)

func mustAddr(s string) netip.Addr {
	a, err := netip.ParseAddr(s)
	if err != nil {
		panic(err)
	}
	return a
}

func mustAddrPort(s string) netip.AddrPort {
	a, err := netip.ParseAddrPort(s)
	if err != nil {
		panic(err)
	}
	return a
}

func TestParseIPv4AndChecksum(t *testing.T) {
	src := mustAddrPort("192.0.2.10:12345")
	dst := mustAddrPort("198.51.100.20:53")
	payload := []byte("hello ip")
	b := testutil.BuildIPv4UDP(src, dst, payload)

	info, err := Parse(b.Bytes())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.Version != V4 || info.Src != src.Addr() || info.Dst != dst.Addr() {
		t.Fatalf("unexpected addresses: %+v", info)
	}
	if info.Proto != 17 || info.TTL != 64 || info.IHL != 20 || info.L4Off != 20 {
		t.Fatalf("unexpected IP fields: %+v", info)
	}
	if info.L4Len != 8+len(payload) || info.IsFrag {
		t.Fatalf("unexpected length/fragment fields: %+v", info)
	}
	if !ValidateChecksum(b.Bytes(), info) {
		t.Fatal("valid packet failed header checksum")
	}

	b.B[10] ^= 0xff
	if ValidateChecksum(b.Bytes(), info) {
		t.Fatal("corrupt header passed checksum")
	}

	// SetTTL must update both the TTL and the IPv4 header checksum.
	b2 := testutil.BuildIPv4UDP(src, dst, payload)
	info2, err := Parse(b2.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	SetTTL(b2.Bytes(), &info2, 1)
	if got := b2.Bytes()[8]; got != 1 {
		t.Fatalf("TTL = %d, want 1", got)
	}
	if info2.TTL != 1 {
		t.Fatalf("Info.TTL = %d, want 1", info2.TTL)
	}
	if !ValidateChecksum(b2.Bytes(), info2) {
		t.Fatal("SetTTL did not refresh header checksum")
	}
}

func TestParseIPv4Options(t *testing.T) {
	b := make([]byte, 24+8)
	b[0] = 0x46 // version 4, IHL 24
	binary.BigEndian.PutUint16(b[2:4], uint16(len(b)))
	b[8] = 42
	b[9] = 1
	copy(b[12:16], mustAddr("10.0.0.1").AsSlice())
	copy(b[16:20], mustAddr("10.0.0.2").AsSlice())
	copy(b[20:24], []byte{1, 1, 1, 0}) // NOP, NOP, NOP, EOL
	binary.BigEndian.PutUint16(b[10:12], ^uint16(checksum(b[:24])))

	info, err := Parse(b)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.IHL != 24 || info.L4Off != 24 || info.L4Len != 8 {
		t.Fatalf("unexpected options parse: %+v", info)
	}
	if !ValidateChecksum(b, info) {
		t.Fatal("header checksum rejected")
	}
}

func TestParseIncludesFragments(t *testing.T) {
	src := mustAddrPort("192.0.2.10:1000")
	dst := mustAddrPort("198.51.100.20:2000")
	full := testutil.BuildIPv4UDP(src, dst, []byte("0123456789abcdef")).Bytes()
	first, _ := makeFragment(t, full, 0, 16, true, 0x1234, 9)
	second, _ := makeFragment(t, full, 16, len(full)-20-16, false, 0x1234, 9)

	b1 := &pkt.Buffer{B: append([]byte(nil), first...), Len: len(first)}
	i1, err := Parse(b1.Bytes())
	if err != nil {
		t.Fatalf("Parse first: %v", err)
	}
	if !i1.IsFrag || !i1.MoreFrag || i1.FragOff != 0 || i1.FragID != 0x1234 {
		t.Fatalf("unexpected first fragment info: %+v", i1)
	}
	b2 := &pkt.Buffer{B: append([]byte(nil), second...), Len: len(second)}
	i2, err := Parse(b2.Bytes())
	if err != nil {
		t.Fatalf("Parse second: %v", err)
	}
	if !i2.IsFrag || i2.MoreFrag || i2.FragOff != 16 {
		t.Fatalf("unexpected second fragment info: %+v", i2)
	}
}

func TestParseIPv6AndExtensionHeaders(t *testing.T) {
	base := makeIPv6(mustAddr("2001:db8::1"), mustAddr("2001:db8::2"), 17, []byte{0, 1, 2, 3, 4, 5, 6, 7})
	base[0] = 0x60 | 0x0a // traffic class 0xa1: DSCP 0x28, ECN 1
	base[1] = 0x10

	info, err := Parse(base)
	if err != nil {
		t.Fatalf("Parse IPv6: %v", err)
	}
	if info.Version != V6 || info.Proto != 17 || info.IHL != 40 || info.L4Off != 40 || info.L4Len != 8 {
		t.Fatalf("unexpected IPv6 info: %+v", info)
	}
	if info.DSCP != 0x28 || info.ECN != 1 {
		t.Fatalf("DSCP/ECN = %#x/%d, want 0x28/1", info.DSCP, info.ECN)
	}
	if !ValidateChecksum(base, info) {
		t.Fatal("IPv6 should not require a header checksum")
	}

	// Hop-by-Hop (0) -> Routing (43) -> Destination Options (60) -> UDP.
	ext := make([]byte, 40+8+8+8+8)
	copy(ext[:40], base[:40])
	ext[6] = 0
	ext[40], ext[41] = 43, 0
	ext[48], ext[49] = 60, 0
	ext[56], ext[57] = 17, 0
	copy(ext[64:], []byte{0, 1, 2, 3, 4, 5, 6, 7})
	binary.BigEndian.PutUint16(ext[4:6], uint16(len(ext)-40))
	i2, err := Parse(ext)
	if err != nil {
		t.Fatalf("Parse ext headers: %v", err)
	}
	if i2.Proto != 17 || i2.IHL != 64 || i2.L4Off != 64 || i2.L4Len != 8 {
		t.Fatalf("unexpected ext header parse: %+v", i2)
	}

	// Fragment header: first fragment, offset 0, MF set.
	frag := make([]byte, 40+8+8)
	copy(frag[:40], base[:40])
	frag[6] = 44
	frag[40] = 17
	binary.BigEndian.PutUint16(frag[42:44], 0x0001) // offset 0*8, MF
	binary.BigEndian.PutUint32(frag[44:48], 0xdeadbeef)
	copy(frag[48:], []byte{0, 1, 2, 3, 4, 5, 6, 7})
	binary.BigEndian.PutUint16(frag[4:6], uint16(len(frag)-40))
	i3, err := Parse(frag)
	if err != nil {
		t.Fatalf("Parse fragment: %v", err)
	}
	if !i3.IsFrag || !i3.MoreFrag || i3.FragOff != 0 || i3.FragID != 0xdeadbeef {
		t.Fatalf("unexpected IPv6 fragment info: %+v", i3)
	}
	if i3.Proto != 17 || i3.L4Off != 48 || i3.L4Len != 8 {
		t.Fatalf("unexpected IPv6 fragment offsets: %+v", i3)
	}

	// Non-first fragment: stop at the fragment header.
	nonFirst := append([]byte(nil), frag...)
	nonFirst[42], nonFirst[43] = 0x00, 0x10 // offset 16 bytes, no MF
	binary.BigEndian.PutUint16(nonFirst[4:6], uint16(len(nonFirst)-40))
	i4, err := Parse(nonFirst)
	if err != nil {
		t.Fatalf("Parse non-first fragment: %v", err)
	}
	if !i4.IsFrag || i4.MoreFrag || i4.FragOff != 16 || i4.L4Off != 48 {
		t.Fatalf("unexpected non-first fragment: %+v", i4)
	}
}

func TestParseIPv6ExtensionChainBoundary(t *testing.T) {
	src := mustAddr("2001:db8::1")
	dst := mustAddr("2001:db8::2")
	payload := []byte{0xde, 0xad, 0xbe, 0xef}

	// maxExtHeaders is the documented cap. A chain of exactly that many
	// 8-byte destination-options headers must still yield the transport
	// protocol and L4 offset; the next header must not be counted as one more
	// extension header.
	chain := func(depth int) []byte {
		b := make([]byte, 40+depth*8+len(payload))
		copy(b[:40], makeIPv6(src, dst, protoDestOptions, nil)[:40])
		binary.BigEndian.PutUint16(b[4:6], uint16(depth*8+len(payload)))
		next := byte(protoDestOptions)
		for i := 0; i < depth; i++ {
			off := 40 + i*8
			if i == depth-1 {
				next = 17
			}
			b[off] = next
			b[off+1] = 0 // 8-byte header
		}
		copy(b[40+depth*8:], payload)
		return b
	}

	atLimit := chain(maxExtHeaders)
	info, err := Parse(atLimit)
	if err != nil {
		t.Fatalf("Parse %d-header chain: %v", maxExtHeaders, err)
	}
	if info.Proto != 17 || info.IHL != 40+maxExtHeaders*8 || info.L4Len != len(payload) {
		t.Fatalf("unexpected %d-header info: %+v", maxExtHeaders, info)
	}

	overLimit := chain(maxExtHeaders + 1)
	if _, err := Parse(overLimit); !errors.Is(err, ErrMalformed) {
		t.Fatalf("Parse %d-header chain error = %v, want ErrMalformed", maxExtHeaders+1, err)
	}
}

func TestParseMalformed(t *testing.T) {
	valid4 := testutil.BuildIPv4UDP(mustAddrPort("192.0.2.1:1"), mustAddrPort("192.0.2.2:2"), []byte("x")).Bytes()
	valid6 := makeIPv6(mustAddr("2001:db8::1"), mustAddr("2001:db8::2"), 59, nil)

	cases := []struct {
		name string
		b    []byte
	}{
		{"empty", nil},
		{"bad version", []byte{0x30, 0, 0, 0}},
		{"short v4", valid4[:10]},
		{"v4 ihl too small", cloneWith(valid4, 0, 0x44)},
		{"v4 total below ihl", cloneWith16(valid4, 2, 10)},
		{"v4 total beyond buffer", cloneWith16(valid4, 2, uint16(len(valid4)+1))},
		{"short v6", valid6[:20]},
		{"v6 payload beyond buffer", cloneWith16(valid6, 4, 100)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(tc.b); !errors.Is(err, ErrMalformed) {
				t.Fatalf("Parse error = %v, want ErrMalformed", err)
			}
		})
	}
}

func TestReassembleOutOfOrder(t *testing.T) {
	src := mustAddrPort("192.0.2.10:1000")
	dst := mustAddrPort("198.51.100.20:2000")
	payload := []byte("0123456789abcdefghijklmnopqrstuv") // 32 bytes
	full := testutil.BuildIPv4UDP(src, dst, payload).Bytes()
	if len(full) != 20+8+len(payload) {
		t.Fatalf("fixture length = %d", len(full))
	}

	first, _ := makeFragment(t, full, 0, 24, true, 0x4242, 3)
	second, _ := makeFragment(t, full, 24, len(full)-20-24, false, 0x4242, 3)

	r := NewReassembler()
	b2 := &pkt.Buffer{B: append([]byte(nil), second...), Len: len(second), Meta: pkt.Meta{IfIndex: 11}}
	i2, err := Parse(b2.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if out, complete, err := r.Feed(i2, b2, 0); err != nil || complete || out != nil {
		t.Fatalf("second fragment: out=%v complete=%v err=%v", out, complete, err)
	}

	b1 := &pkt.Buffer{B: append([]byte(nil), first...), Len: len(first), Meta: pkt.Meta{IfIndex: 11}}
	i1, err := Parse(b1.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	out, complete, err := r.Feed(i1, b1, 10)
	if err != nil || !complete || out == nil {
		t.Fatalf("first fragment: out=%v complete=%v err=%v", out, complete, err)
	}
	if out.Meta.IfIndex != 11 {
		t.Fatalf("output metadata lost: %+v", out.Meta)
	}
	oi, err := Parse(out.Bytes())
	if err != nil {
		t.Fatalf("Parse reassembled: %v", err)
	}
	if oi.IsFrag || oi.L4Len != 8+len(payload) || !ValidateChecksum(out.Bytes(), oi) {
		t.Fatalf("bad reassembled packet: %+v", oi)
	}
	if !bytes.Equal(out.Bytes()[20:], full[20:]) {
		t.Fatal("reassembled payload differs")
	}
	stats := r.Stats()
	if stats.Reassembled != 1 || stats.Dropped != 0 || stats.Timeouts != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestReassemblerTimeout(t *testing.T) {
	src := mustAddrPort("192.0.2.10:1000")
	dst := mustAddrPort("198.51.100.20:2000")
	full := testutil.BuildIPv4UDP(src, dst, make([]byte, 24)).Bytes()
	first, _ := makeFragment(t, full, 0, 24, true, 7, 1)
	b := &pkt.Buffer{B: first, Len: len(first)}
	info, err := Parse(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	r := NewReassemblerWithConfig(nil, ReassemblerConfig{MaxKeys: 8, MaxBytes: 1 << 20, Timeout: 30 * time.Second})
	if _, complete, err := r.Feed(info, b, 0); err != nil || complete {
		t.Fatalf("Feed: complete=%v err=%v", complete, err)
	}
	if n := r.GC(int64(30 * time.Second)); n != 0 {
		t.Fatalf("GC at timeout boundary = %d, want 0", n)
	}
	if n := r.GC(int64(30*time.Second + time.Nanosecond)); n != 1 {
		t.Fatalf("GC after timeout = %d, want 1", n)
	}
	if stats := r.Stats(); stats.Timeouts != 1 || stats.Reassembled != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestReassemblerRejectsConflictingOverlap(t *testing.T) {
	src := mustAddrPort("192.0.2.10:1000")
	dst := mustAddrPort("198.51.100.20:2000")
	full := testutil.BuildIPv4UDP(src, dst, []byte("0123456789abcdef")).Bytes()
	first, _ := makeFragment(t, full, 0, 16, true, 9, 1)

	b1 := &pkt.Buffer{B: first, Len: len(first)}
	i1, _ := Parse(b1.Bytes())
	r := NewReassembler()
	if _, _, err := r.Feed(i1, b1, 0); err != nil {
		t.Fatal(err)
	}

	// Overlap bytes 8..23 but corrupt one byte that was already present.
	bad, _ := makeFragment(t, full, 8, 16, false, 9, 1)
	bad[20] ^= 0xff // first payload byte overlaps bytes 8..15
	b2 := &pkt.Buffer{B: bad, Len: len(bad)}
	i2, _ := Parse(b2.Bytes())
	if _, _, err := r.Feed(i2, b2, 1); !errors.Is(err, ErrMalformed) {
		t.Fatalf("Feed overlap error = %v, want ErrMalformed", err)
	}
	if stats := r.Stats(); stats.Dropped != 1 {
		t.Fatalf("dropped = %d, want 1", stats.Dropped)
	}
}

func TestReassemblerPassesThroughNonFragments(t *testing.T) {
	b := testutil.BuildIPv4UDP(mustAddrPort("192.0.2.1:1"), mustAddrPort("192.0.2.2:2"), []byte("x"))
	info, _ := Parse(b.Bytes())
	r := NewReassembler()
	out, complete, err := r.Feed(info, b, 0)
	if err != nil || !complete || out != b {
		t.Fatalf("pass-through: out=%v complete=%v err=%v", out, complete, err)
	}
	stats := r.Stats()
	if stats.Reassembled != 0 || stats.Dropped != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestReassemblerLimit(t *testing.T) {
	src := mustAddrPort("192.0.2.10:1000")
	dst := mustAddrPort("198.51.100.20:2000")
	full := testutil.BuildIPv4UDP(src, dst, make([]byte, 64)).Bytes()
	first, _ := makeFragment(t, full, 0, 40, true, 1, 1)
	b := &pkt.Buffer{B: first, Len: len(first)}
	info, _ := Parse(b.Bytes())
	r := NewReassemblerWithConfig(nil, ReassemblerConfig{MaxKeys: 1, MaxBytes: 16, Timeout: time.Second})
	if _, _, err := r.Feed(info, b, 0); !errors.Is(err, ErrReassemblyLimit) {
		t.Fatalf("Feed error = %v, want ErrReassemblyLimit", err)
	}
	if stats := r.Stats(); stats.Dropped != 1 {
		t.Fatalf("dropped = %d, want 1", stats.Dropped)
	}
}

func makeFragment(t *testing.T, full []byte, offset, n int, more bool, id uint16, ifIndex int) ([]byte, []byte) {
	t.Helper()
	ihl := int(full[0]&0x0f) * 4
	if ihl+offset+n > len(full) {
		t.Fatalf("fragment range %d+%d beyond packet %d", ihl+offset, n, len(full))
	}
	frag := make([]byte, ihl+n)
	copy(frag[:ihl], full[:ihl])
	copy(frag[ihl:], full[ihl+offset:ihl+offset+n])
	binary.BigEndian.PutUint16(frag[2:4], uint16(len(frag)))
	binary.BigEndian.PutUint16(frag[4:6], id)
	flags := uint16(offset / 8)
	if more {
		flags |= 0x2000
	}
	binary.BigEndian.PutUint16(frag[6:8], flags)
	frag[10], frag[11] = 0, 0
	binary.BigEndian.PutUint16(frag[10:12], ^uint16(checksum(frag[:ihl])))
	return frag, frag
}

func makeIPv6(src, dst netip.Addr, next uint8, payload []byte) []byte {
	b := make([]byte, 40+len(payload))
	b[0] = 0x60
	binary.BigEndian.PutUint16(b[4:6], uint16(len(payload)))
	b[6] = next
	b[7] = 64
	s := src.As16()
	d := dst.As16()
	copy(b[8:24], s[:])
	copy(b[24:40], d[:])
	copy(b[40:], payload)
	return b
}

func cloneWith(b []byte, i int, v byte) []byte {
	out := append([]byte(nil), b...)
	out[i] = v
	return out
}

func cloneWith16(b []byte, i int, v uint16) []byte {
	out := append([]byte(nil), b...)
	binary.BigEndian.PutUint16(out[i:i+2], v)
	return out
}
