package contracts_test

// Cross-platform IPv6 extension-header contract.
//
// The P22 suite covers ICMPv6/UDPv6/TCPv6 behind a plain 40-byte IPv6 header.
// This file fixes the next layer of the forwarding contract: the extension
// chain must be walked identically on every target profile, the hop limit must
// be decremented in place without disturbing the chain, and the transport
// checksum (which excludes extension headers) must stay valid.
//
// Leaves per target:
//
//	hop-by-hop-dest-options, hop-limit-decrement, routing-header-lengths,
//	fragment-first, fragment-non-first, truncated-extension-rejected,
//	extension-chain-limit, ah-header-lengths, mixed-chain-order,
//	fragment-after-dest-options, no-next-header, truncated-ah-rejected,
//	fragment-before-dest-options, non-first-fragment-opaque-payload

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
)

// ipv6UDPWithChecksum returns a UDPv6 segment with a valid pseudo-header
// checksum. IPv6 forbids a zero checksum, so a zero result is encoded 0xffff.
func ipv6UDPWithChecksum(src, dst netip.Addr, payload []byte) []byte {
	l4 := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(l4[0:2], 12345)
	binary.BigEndian.PutUint16(l4[2:4], 443)
	binary.BigEndian.PutUint16(l4[4:6], uint16(len(l4)))
	copy(l4[8:], payload)
	sum := ip.L4Checksum(src, dst, protoUDP, l4)
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(l4[6:8], sum)
	return l4
}

// buildIPv6ExtChain serializes an IPv6 packet whose next-header chain is
// extTypes with the given byte sizes (multiples of eight), followed by l4.
func buildIPv6ExtChain(src, dst netip.Addr, extTypes []uint8, extSizes []int, l4 []byte) []byte {
	hlen := 40
	for _, size := range extSizes {
		hlen += size
	}
	raw := make([]byte, hlen+len(l4))
	raw[0] = 0x60
	binary.BigEndian.PutUint16(raw[4:6], uint16(len(raw)-40))
	raw[7] = 64
	s, d := src.As16(), dst.As16()
	copy(raw[8:24], s[:])
	copy(raw[24:40], d[:])
	if len(extTypes) == 0 {
		raw[6] = protoUDP
	} else {
		raw[6] = extTypes[0]
	}
	off := 40
	for i := range extTypes {
		next := uint8(protoUDP)
		if i+1 < len(extTypes) {
			next = extTypes[i+1]
		}
		raw[off] = next
		if extTypes[i] == 51 {
			// AH payload length is (len+2)*4 bytes, not the
			// 8-byte-unit encoding used by the other headers.
			raw[off+1] = uint8(extSizes[i]/4 - 2)
		} else {
			raw[off+1] = uint8(extSizes[i]/8 - 1)
		}
		off += extSizes[i]
	}
	copy(raw[hlen:], l4)
	return raw
}

// buildIPv6Fragment serializes an IPv6 fragment with a fragment header.
// fragOff is a byte offset and must be a multiple of eight.
func buildIPv6Fragment(src, dst netip.Addr, fragOff int, more bool, id uint32, l4 []byte) []byte {
	raw := make([]byte, 48+len(l4))
	raw[0] = 0x60
	binary.BigEndian.PutUint16(raw[4:6], uint16(len(raw)-40))
	raw[6] = 44 // fragment header
	raw[7] = 64
	s, d := src.As16(), dst.As16()
	copy(raw[8:24], s[:])
	copy(raw[24:40], d[:])
	raw[40] = protoUDP
	frag := uint16(fragOff)
	if more {
		frag |= 0x1
	}
	binary.BigEndian.PutUint16(raw[42:44], frag)
	binary.BigEndian.PutUint32(raw[44:48], id)
	copy(raw[48:], l4)
	return raw
}

// TestXplatIPv6ExtensionHeaderContract runs the same extension-chain
// assertions over the linux (10 B headroom), darwin (no headroom), android
// (VpnService fd, no headroom) and windows (Wintun session, no headroom)
// targets.
func TestXplatIPv6ExtensionHeaderContract(t *testing.T) {
	src := netip.MustParseAddr("2001:db8:ffff::10")
	dst := netip.MustParseAddr("2001:db8::1")
	payload := []byte("xplat-ext6")
	l4 := ipv6UDPWithChecksum(src, dst, payload)

	for _, target := range xplatIPv6Targets {
		target := target
		t.Run(target.name, func(t *testing.T) {
			t.Run("hop-by-hop-dest-options", func(t *testing.T) {
				raw := buildIPv6ExtChain(src, dst, []uint8{0, 60}, []int{8, 8}, l4)
				b := xplatBuffer(raw, target.headroom)
				info, err := ip.Parse(b.Bytes())
				if err != nil {
					t.Fatalf("ip.Parse: %v", err)
				}
				if info.Version != ip.V6 || info.Proto != protoUDP {
					t.Fatalf("family/protocol = v%d/%d, want v6/17", info.Version, info.Proto)
				}
				if info.IHL != 56 || info.L4Off != 56 || info.L4Len != len(l4) {
					t.Fatalf("offsets = IHL %d L4Off %d L4Len %d, want 56/56/%d",
						info.IHL, info.L4Off, info.L4Len, len(l4))
				}
				if info.IsFrag {
					t.Fatal("packet with extension chain was marked as a fragment")
				}
				got := b.Bytes()[info.L4Off : info.L4Off+info.L4Len]
				if !bytes.Equal(got, l4) {
					t.Fatalf("transport bytes = %x, want %x", got, l4)
				}
				if ip.L4Checksum(info.Src, info.Dst, protoUDP, got) != 0 {
					t.Fatal("UDPv6 checksum does not validate behind extension chain")
				}
			})

			t.Run("hop-limit-decrement", func(t *testing.T) {
				raw := buildIPv6ExtChain(src, dst, []uint8{0, 60}, []int{8, 8}, l4)
				b := xplatBuffer(raw, target.headroom)
				before := append([]byte(nil), b.Bytes()...)
				info, err := ip.Parse(b.Bytes())
				if err != nil {
					t.Fatalf("ip.Parse before: %v", err)
				}
				if info.TTL != 64 {
					t.Fatalf("initial hop limit = %d, want 64", info.TTL)
				}
				b.B[b.Off+7]--
				after, err := ip.Parse(b.Bytes())
				if err != nil {
					t.Fatalf("ip.Parse after: %v", err)
				}
				if after.TTL != 63 {
					t.Fatalf("decremented hop limit = %d, want 63", after.TTL)
				}
				if after.IHL != info.IHL || after.L4Off != info.L4Off || after.L4Len != info.L4Len || after.Proto != info.Proto {
					t.Fatalf("parse changed after hop-limit update: before %+v after %+v", info, after)
				}
				if !bytes.Equal(b.Bytes()[40:after.L4Off], before[40:info.L4Off]) {
					t.Fatal("extension chain changed during hop-limit update")
				}
				if !bytes.Equal(b.Bytes()[after.L4Off:], before[info.L4Off:]) {
					t.Fatal("transport bytes changed during hop-limit update")
				}
			})

			t.Run("routing-header-lengths", func(t *testing.T) {
				for _, tc := range []struct {
					size int
					ihl  int
				}{
					{size: 8, ihl: 48},
					{size: 16, ihl: 56},
				} {
					raw := buildIPv6ExtChain(src, dst, []uint8{43}, []int{tc.size}, l4)
					info, err := ip.Parse(xplatBuffer(raw, target.headroom).Bytes())
					if err != nil {
						t.Fatalf("routing header %d B: %v", tc.size, err)
					}
					if info.IHL != tc.ihl || info.L4Off != tc.ihl {
						t.Fatalf("routing header %d B: IHL/L4Off = %d/%d, want %d/%d",
							tc.size, info.IHL, info.L4Off, tc.ihl, tc.ihl)
					}
					if info.L4Len != len(l4) {
						t.Fatalf("routing header %d B: L4Len = %d, want %d", tc.size, info.L4Len, len(l4))
					}
				}
			})

			t.Run("fragment-first", func(t *testing.T) {
				raw := buildIPv6Fragment(src, dst, 0, true, 0xdeadbeef, l4)
				info, err := ip.Parse(xplatBuffer(raw, target.headroom).Bytes())
				if err != nil {
					t.Fatalf("ip.Parse: %v", err)
				}
				if !info.IsFrag || !info.MoreFrag || info.FragOff != 0 || info.FragID != 0xdeadbeef {
					t.Fatalf("fragment info = %+v, want first fragment id 0xdeadbeef", info)
				}
				if info.Proto != protoUDP || info.L4Off != 48 || info.L4Len != len(l4) {
					t.Fatalf("fragment offsets = proto %d L4Off %d L4Len %d, want 17/48/%d",
						info.Proto, info.L4Off, info.L4Len, len(l4))
				}
			})

			t.Run("fragment-non-first", func(t *testing.T) {
				raw := buildIPv6Fragment(src, dst, 16, false, 0xdeadbeef, l4)
				info, err := ip.Parse(xplatBuffer(raw, target.headroom).Bytes())
				if err != nil {
					t.Fatalf("ip.Parse: %v", err)
				}
				if !info.IsFrag || info.MoreFrag || info.FragOff != 16 || info.FragID != 0xdeadbeef {
					t.Fatalf("fragment info = %+v, want non-first offset 16", info)
				}
				if info.L4Off != 48 || info.L4Len != len(l4) {
					t.Fatalf("non-first offsets = L4Off %d L4Len %d, want 48/%d",
						info.L4Off, info.L4Len, len(l4))
				}
			})

			t.Run("truncated-extension-rejected", func(t *testing.T) {
				raw := buildIPv6ExtChain(src, dst, []uint8{0}, []int{8}, l4)
				raw = raw[:44] // 40 B IPv6 + 4 B of an 8 B extension header
				binary.BigEndian.PutUint16(raw[4:6], 4)
				_, err := ip.Parse(xplatBuffer(raw, target.headroom).Bytes())
				if !errors.Is(err, ip.ErrMalformed) {
					t.Fatalf("truncated extension header error = %v, want ErrMalformed", err)
				}
			})

			t.Run("extension-chain-limit", func(t *testing.T) {
				// Extension-chain parsing is capped at 16 headers. The cap must
				// behave the same on every target buffer shape: the 16th header
				// is accepted, the 17th is rejected as malformed.
				const limit = 16
				chain := func(depth int) []byte {
					types := make([]uint8, depth)
					sizes := make([]int, depth)
					for i := range types {
						types[i] = 60 // destination options
						sizes[i] = 8
					}
					return buildIPv6ExtChain(src, dst, types, sizes, l4)
				}
				info, err := ip.Parse(xplatBuffer(chain(limit), target.headroom).Bytes())
				if err != nil {
					t.Fatalf("parse %d-header chain: %v", limit, err)
				}
				if info.IHL != 40+limit*8 || info.L4Off != info.IHL || info.Proto != protoUDP || info.L4Len != len(l4) {
					t.Fatalf("%d-header offsets = IHL %d L4Off %d proto %d L4Len %d, want %d/%d/17/%d",
						limit, info.IHL, info.L4Off, info.Proto, info.L4Len,
						40+limit*8, 40+limit*8, len(l4))
				}
				if _, err := ip.Parse(xplatBuffer(chain(limit+1), target.headroom).Bytes()); !errors.Is(err, ip.ErrMalformed) {
					t.Fatalf("%d-header chain error = %v, want ErrMalformed", limit+1, err)
				}
			})

			t.Run("ah-header-lengths", func(t *testing.T) {
				// AH is the only extension header whose length field is a
				// 4-byte count minus two, so a chain with only AH entries
				// pins the alternate offset arithmetic.
				for _, tc := range []struct {
					size int
					ihl  int
				}{
					{size: 12, ihl: 52},
					{size: 24, ihl: 64},
				} {
					raw := buildIPv6ExtChain(src, dst, []uint8{51}, []int{tc.size}, l4)
					info, err := ip.Parse(xplatBuffer(raw, target.headroom).Bytes())
					if err != nil {
						t.Fatalf("AH %d B: %v", tc.size, err)
					}
					if info.Proto != protoUDP || info.IHL != tc.ihl || info.L4Off != tc.ihl || info.L4Len != len(l4) {
						t.Fatalf("AH %d B: proto/IHL/L4Off/L4Len = %d/%d/%d/%d, want 17/%d/%d/%d",
							tc.size, info.Proto, info.IHL, info.L4Off, info.L4Len, tc.ihl, tc.ihl, len(l4))
					}
					got := raw[info.L4Off : info.L4Off+info.L4Len]
					if !bytes.Equal(got, l4) {
						t.Fatalf("AH %d B: transport bytes = %x, want %x", tc.size, got, l4)
					}
					if ip.L4Checksum(info.Src, info.Dst, protoUDP, got) != 0 {
						t.Fatalf("AH %d B: UDPv6 checksum does not validate", tc.size)
					}
				}
			})

			t.Run("mixed-chain-order", func(t *testing.T) {
				// Hop-by-hop, routing, destination options and AH in one
				// chain: the parser must accumulate every header's real
				// length, not just the first one.
				types := []uint8{0, 43, 60, 51}
				sizes := []int{8, 24, 8, 12}
				const wantIHL = 40 + 8 + 24 + 8 + 12
				raw := buildIPv6ExtChain(src, dst, types, sizes, l4)
				b := xplatBuffer(raw, target.headroom)
				info, err := ip.Parse(b.Bytes())
				if err != nil {
					t.Fatalf("ip.Parse: %v", err)
				}
				if info.Proto != protoUDP || info.IHL != wantIHL || info.L4Off != wantIHL || info.L4Len != len(l4) {
					t.Fatalf("mixed chain: proto/IHL/L4Off/L4Len = %d/%d/%d/%d, want 17/%d/%d/%d",
						info.Proto, info.IHL, info.L4Off, info.L4Len, wantIHL, wantIHL, len(l4))
				}
				got := b.Bytes()[info.L4Off : info.L4Off+info.L4Len]
				if !bytes.Equal(got, l4) {
					t.Fatalf("mixed chain: transport bytes = %x, want %x", got, l4)
				}
				if ip.L4Checksum(info.Src, info.Dst, protoUDP, got) != 0 {
					t.Fatal("mixed chain: UDPv6 checksum does not validate")
				}
			})

			t.Run("fragment-after-dest-options", func(t *testing.T) {
				// Only the first fragment carries the fragmentable part's
				// extension headers, so the fragment header may follow a
				// destination-options header.
				raw := buildIPv6ExtChain(src, dst, []uint8{60, 44}, []int{8, 8}, l4)
				binary.BigEndian.PutUint16(raw[50:52], 0x0001) // offset 0, more fragments
				binary.BigEndian.PutUint32(raw[52:56], 0xcafebabe)
				info, err := ip.Parse(xplatBuffer(raw, target.headroom).Bytes())
				if err != nil {
					t.Fatalf("ip.Parse: %v", err)
				}
				if !info.IsFrag || !info.MoreFrag || info.FragOff != 0 || info.FragID != 0xcafebabe {
					t.Fatalf("fragment info = %+v, want first fragment id 0xcafebabe", info)
				}
				if info.Proto != protoUDP || info.IHL != 56 || info.L4Off != 56 || info.L4Len != len(l4) {
					t.Fatalf("offsets = proto %d IHL %d L4Off %d L4Len %d, want 17/56/56/%d",
						info.Proto, info.IHL, info.L4Off, info.L4Len, len(l4))
				}
				got := raw[info.L4Off : info.L4Off+info.L4Len]
				if !bytes.Equal(got, l4) {
					t.Fatalf("transport bytes = %x, want %x", got, l4)
				}
				if ip.L4Checksum(info.Src, info.Dst, protoUDP, got) != 0 {
					t.Fatal("UDPv6 checksum does not validate behind fragment header")
				}
			})

			t.Run("no-next-header", func(t *testing.T) {
				// A destination-options header may terminate the chain with
				// "no next header" instead of a transport protocol.
				raw := buildIPv6ExtChain(src, dst, []uint8{60}, []int{8}, nil)
				raw[40] = 59
				info, err := ip.Parse(xplatBuffer(raw, target.headroom).Bytes())
				if err != nil {
					t.Fatalf("ip.Parse: %v", err)
				}
				if info.Proto != 59 || info.IHL != 48 || info.L4Off != 48 || info.L4Len != 0 {
					t.Fatalf("no-next-header: proto/IHL/L4Off/L4Len = %d/%d/%d/%d, want 59/48/48/0",
						info.Proto, info.IHL, info.L4Off, info.L4Len)
				}
				if info.IsFrag {
					t.Fatal("no-next-header chain was marked as a fragment")
				}
			})

			t.Run("truncated-ah-rejected", func(t *testing.T) {
				raw := buildIPv6ExtChain(src, dst, []uint8{51}, []int{12}, l4)

				// One byte short of the AH next-header/length pair.
				stub := append([]byte(nil), raw[:41]...)
				binary.BigEndian.PutUint16(stub[4:6], 1)
				if _, err := ip.Parse(xplatBuffer(stub, target.headroom).Bytes()); !errors.Is(err, ip.ErrMalformed) {
					t.Fatalf("1-byte AH error = %v, want ErrMalformed", err)
				}

				// The declared AH length runs past the IPv6 payload.
				short := append([]byte(nil), raw[:44]...)
				binary.BigEndian.PutUint16(short[4:6], 4)
				if _, err := ip.Parse(xplatBuffer(short, target.headroom).Bytes()); !errors.Is(err, ip.ErrMalformed) {
					t.Fatalf("truncated 12-byte AH error = %v, want ErrMalformed", err)
				}
			})

			t.Run("fragment-before-dest-options", func(t *testing.T) {
				// A first fragment may carry destination options after the
				// fragment header; the parser must keep walking the chain and
				// locate the transport byte-for-byte behind both headers.
				raw := buildIPv6ExtChain(src, dst, []uint8{44, 60}, []int{8, 8}, l4)
				binary.BigEndian.PutUint16(raw[42:44], 0x0001) // offset 0, more fragments
				binary.BigEndian.PutUint32(raw[44:48], 0x0badf00d)
				info, err := ip.Parse(xplatBuffer(raw, target.headroom).Bytes())
				if err != nil {
					t.Fatalf("ip.Parse: %v", err)
				}
				if !info.IsFrag || !info.MoreFrag || info.FragOff != 0 || info.FragID != 0x0badf00d {
					t.Fatalf("fragment info = %+v, want first fragment id 0x0badf00d", info)
				}
				if info.Proto != protoUDP || info.IHL != 56 || info.L4Off != 56 || info.L4Len != len(l4) {
					t.Fatalf("offsets = proto %d IHL %d L4Off %d L4Len %d, want 17/56/56/%d",
						info.Proto, info.IHL, info.L4Off, info.L4Len, len(l4))
				}
				got := raw[info.L4Off : info.L4Off+info.L4Len]
				if !bytes.Equal(got, l4) {
					t.Fatalf("transport bytes = %x, want %x", got, l4)
				}
				if ip.L4Checksum(info.Src, info.Dst, protoUDP, got) != 0 {
					t.Fatal("UDPv6 checksum does not validate behind fragment+options")
				}
			})

			t.Run("non-first-fragment-opaque-payload", func(t *testing.T) {
				// Later fragments have no fragmentable extension headers: the
				// parser must stop at the fragment header and treat the rest as
				// opaque payload, even if it looks like destination options.
				raw := buildIPv6ExtChain(src, dst, []uint8{0, 44}, []int{8, 8}, l4)
				binary.BigEndian.PutUint16(raw[50:52], 0x0010) // offset 16, no more fragments
				binary.BigEndian.PutUint32(raw[52:56], 0xc001d00d)
				info, err := ip.Parse(xplatBuffer(raw, target.headroom).Bytes())
				if err != nil {
					t.Fatalf("ip.Parse: %v", err)
				}
				if !info.IsFrag || info.MoreFrag || info.FragOff != 16 || info.FragID != 0xc001d00d {
					t.Fatalf("fragment info = %+v, want non-first offset 16 id 0xc001d00d", info)
				}
				if info.Proto != protoUDP || info.IHL != 56 || info.L4Off != 56 || info.L4Len != len(l4) {
					t.Fatalf("offsets = proto %d IHL %d L4Off %d L4Len %d, want 17/56/56/%d",
						info.Proto, info.IHL, info.L4Off, info.L4Len, len(l4))
				}
				if !bytes.Equal(raw[info.L4Off:info.L4Off+info.L4Len], l4) {
					t.Fatal("opaque payload behind non-first fragment was rewritten")
				}
			})
		})
	}
}
