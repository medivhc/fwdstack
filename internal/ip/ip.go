// Package ip parses and validates IPv4/IPv6 headers, checksums and IPv4/IPv6
// fragment reassembly.
package ip

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"

	"github.com/medivhc/fwdstack/internal/pkt"
)

// Version is an IP version number.
type Version uint8

const (
	V4 Version = 4
	V6 Version = 6
)

const (
	minIPv4Header = 20
	maxIPv4Header = 60
	minIPv6Header = 40

	protoHopByHop     = 0
	protoRouting      = 43
	protoFragment     = 44
	protoAH           = 51
	protoNoNextHeader = 59
	protoDestOptions  = 60

	maxExtHeaders = 16
)

// ErrMalformed identifies a truncated or invalid IP packet.
var ErrMalformed = errors.New("ip: malformed packet")

// Info is the parsed, allocation-free description of an IP packet.
type Info struct {
	Version  Version
	Src      netip.Addr
	Dst      netip.Addr
	Proto    uint8 // transport protocol after IPv6 extension headers
	TTL      uint8
	DSCP     uint8
	ECN      uint8
	IHL      int // IPv4 header length; IPv6 40 + parsed extensions
	L4Off    int
	L4Len    int
	FragOff  int
	MoreFrag bool
	FragID   uint32
	IsFrag   bool

	// FragHdrOff, FragPrevOff and FragNext describe the IPv6 Fragment header
	// when IsFrag is set. FragHdrOff is the offset of the 8-byte Fragment
	// header, FragPrevOff is the offset of the Next Header byte that points at
	// it (6 for the fixed header or the start of the preceding extension
	// header), and FragNext is the Fragment header's Next Header field. They
	// are zero for IPv4 and non-fragmented IPv6 packets.
	FragHdrOff  int
	FragPrevOff int
	FragNext    uint8
}

// Parse parses an IPv4 or IPv6 packet without modifying it. Trailing bytes
// after the packet declared length are ignored.
func Parse(b []byte) (Info, error) {
	if len(b) == 0 {
		return Info{}, ErrMalformed
	}
	switch Version(b[0] >> 4) {
	case V4:
		return parseIPv4(b)
	case V6:
		return parseIPv6(b)
	default:
		return Info{}, fmt.Errorf("%w: unsupported version %d", ErrMalformed, b[0]>>4)
	}
}

func parseIPv4(b []byte) (Info, error) {
	if len(b) < minIPv4Header {
		return Info{}, fmt.Errorf("%w: short IPv4 header", ErrMalformed)
	}
	ihl := int(b[0]&0x0f) * 4
	if ihl < minIPv4Header || ihl > maxIPv4Header || len(b) < ihl {
		return Info{}, fmt.Errorf("%w: invalid IPv4 header length", ErrMalformed)
	}
	total := int(binary.BigEndian.Uint16(b[2:4]))
	if total < ihl || total > len(b) {
		return Info{}, fmt.Errorf("%w: invalid IPv4 total length", ErrMalformed)
	}

	var src4, dst4 [4]byte
	copy(src4[:], b[12:16])
	copy(dst4[:], b[16:20])

	frag := binary.BigEndian.Uint16(b[6:8])
	info := Info{
		Version:  V4,
		Src:      netip.AddrFrom4(src4),
		Dst:      netip.AddrFrom4(dst4),
		Proto:    b[9],
		TTL:      b[8],
		DSCP:     b[1] >> 2,
		ECN:      b[1] & 0x03,
		IHL:      ihl,
		L4Off:    ihl,
		L4Len:    total - ihl,
		FragOff:  int(frag&0x1fff) * 8,
		MoreFrag: frag&0x2000 != 0,
		FragID:   uint32(binary.BigEndian.Uint16(b[4:6])),
	}
	info.IsFrag = info.MoreFrag || info.FragOff != 0
	return info, nil
}

func parseIPv6(b []byte) (Info, error) {
	if len(b) < minIPv6Header {
		return Info{}, fmt.Errorf("%w: short IPv6 header", ErrMalformed)
	}
	payloadLen := int(binary.BigEndian.Uint16(b[4:6]))
	total := minIPv6Header + payloadLen
	if total > len(b) {
		return Info{}, fmt.Errorf("%w: invalid IPv6 payload length", ErrMalformed)
	}

	var src16, dst16 [16]byte
	copy(src16[:], b[8:24])
	copy(dst16[:], b[24:40])

	tc := uint8(b[0]&0x0f)<<4 | b[1]>>4
	info := Info{
		Version: V6,
		Src:     netip.AddrFrom16(src16),
		Dst:     netip.AddrFrom16(dst16),
		TTL:     b[7],
		DSCP:    tc >> 2,
		ECN:     tc & 0x03,
		IHL:     minIPv6Header,
	}

	next := b[6]
	off := minIPv6Header
	prevNextOff := 6
	for depth := 0; ; depth++ {
		switch next {
		case protoHopByHop, protoRouting, protoDestOptions:
			if depth >= maxExtHeaders {
				return Info{}, fmt.Errorf("%w: IPv6 extension header chain too long", ErrMalformed)
			}
			if off+2 > total {
				return Info{}, fmt.Errorf("%w: truncated IPv6 extension header", ErrMalformed)
			}
			hlen := (int(b[off+1]) + 1) * 8
			if hlen < 8 || off+hlen > total {
				return Info{}, fmt.Errorf("%w: invalid IPv6 extension header length", ErrMalformed)
			}
			next = b[off]
			prevNextOff = off
			off += hlen
			info.IHL = off

		case protoAH:
			if depth >= maxExtHeaders {
				return Info{}, fmt.Errorf("%w: IPv6 extension header chain too long", ErrMalformed)
			}
			if off+2 > total {
				return Info{}, fmt.Errorf("%w: truncated IPv6 AH header", ErrMalformed)
			}
			hlen := (int(b[off+1]) + 2) * 4
			if hlen < 8 || off+hlen > total {
				return Info{}, fmt.Errorf("%w: invalid IPv6 AH length", ErrMalformed)
			}
			next = b[off]
			prevNextOff = off
			off += hlen
			info.IHL = off

		case protoFragment:
			if depth >= maxExtHeaders {
				return Info{}, fmt.Errorf("%w: IPv6 extension header chain too long", ErrMalformed)
			}
			if off+8 > total {
				return Info{}, fmt.Errorf("%w: truncated IPv6 fragment header", ErrMalformed)
			}
			info.IsFrag = true
			info.FragID = binary.BigEndian.Uint32(b[off+4 : off+8])
			frag := binary.BigEndian.Uint16(b[off+2 : off+4])
			info.FragOff = int(frag & 0xfff8)
			info.MoreFrag = frag&0x1 != 0
			next = b[off]
			info.FragHdrOff = off
			info.FragPrevOff = prevNextOff
			info.FragNext = next
			off += 8
			info.IHL = off
			// Only the first fragment contains the fragmentable part's
			// extension headers. For later fragments, next is already the
			// transport protocol (or an opaque payload for the caller).
			if info.FragOff != 0 {
				return finishIPv6(info, next, off, total)
			}

		case protoNoNextHeader:
			i, err := finishIPv6(info, next, off, total)
			if err != nil {
				return Info{}, err
			}
			i.L4Len = 0
			return i, nil

		default:
			return finishIPv6(info, next, off, total)
		}
	}
}

func finishIPv6(info Info, proto uint8, off, total int) (Info, error) {
	if off < minIPv6Header || off > total {
		return Info{}, fmt.Errorf("%w: invalid IPv6 extension header chain", ErrMalformed)
	}
	info.Proto = proto
	info.L4Off = off
	info.L4Len = total - off
	return info, nil
}

// ValidateChecksum verifies the IPv4 header checksum. IPv6 has no header
// checksum and therefore always returns true for a well-formed Info.
func ValidateChecksum(b []byte, info Info) bool {
	version := info.Version
	if version == 0 && len(b) > 0 {
		version = Version(b[0] >> 4)
	}
	switch version {
	case V4:
		ihl := info.IHL
		if ihl < minIPv4Header || ihl > maxIPv4Header {
			ihl = int(b[0]&0x0f) * 4
		}
		if ihl < minIPv4Header || ihl > maxIPv4Header || len(b) < ihl {
			return false
		}
		return checksum(b[:ihl]) == 0xffff
	case V6:
		return len(b) >= minIPv6Header
	default:
		return false
	}
}

// SetTTL writes a new TTL/hop limit and updates the IPv4 header checksum.
func SetTTL(b []byte, info *Info, ttl uint8) {
	if info == nil || len(b) == 0 {
		return
	}
	version := info.Version
	if version == 0 {
		version = Version(b[0] >> 4)
	}
	switch version {
	case V4:
		if len(b) < 9 {
			return
		}
		b[8] = ttl
		info.TTL = ttl
		UpdateChecksum(b, *info)
	case V6:
		if len(b) < 8 {
			return
		}
		b[7] = ttl
		info.TTL = ttl
	}
}

// UpdateChecksum recomputes the IPv4 header checksum.
func UpdateChecksum(b []byte, info Info) {
	if len(b) < minIPv4Header {
		return
	}
	version := info.Version
	if version == 0 {
		version = Version(b[0] >> 4)
	}
	if version != V4 {
		return
	}
	ihl := info.IHL
	if ihl < minIPv4Header || ihl > maxIPv4Header || len(b) < ihl {
		ihl = int(b[0]&0x0f) * 4
	}
	if ihl < minIPv4Header || ihl > maxIPv4Header || len(b) < ihl {
		return
	}
	b[10], b[11] = 0, 0
	binary.BigEndian.PutUint16(b[10:12], ^uint16(checksum(b[:ihl])))
}

// Checksum returns the RFC 1071 one's-complement checksum of data. Computing
// it over a block whose checksum field is zero yields the value to store;
// running it over a valid block (checksum included) returns zero.
func Checksum(data []byte) uint16 { return ^uint16(checksum(data)) }

// L4Checksum returns the transport checksum for l4 using the IPv4 or IPv6
// pseudo-header derived from src/dst and proto. As with Checksum, the field
// must be zero when computing a value to store; a valid packet returns zero.
func L4Checksum(src, dst netip.Addr, proto uint8, l4 []byte) uint16 {
	if !src.IsValid() || !dst.IsValid() {
		return 0
	}
	src, dst = src.Unmap(), dst.Unmap()
	var sum uint32
	switch {
	case src.Is4() && dst.Is4():
		s, d := src.As4(), dst.As4()
		sum = checksum(s[:]) + checksum(d[:])
		sum += uint32(proto)
		sum += uint32(len(l4))
	case src.Is6() && dst.Is6():
		s, d := src.As16(), dst.As16()
		sum = checksum(s[:]) + checksum(d[:])
		sum += uint32(len(l4) >> 16)
		sum += uint32(len(l4) & 0xffff)
		sum += uint32(proto)
	default:
		return 0
	}
	sum += checksum(l4)
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}

// checksum returns the one's-complement sum of data, folded to 16 bits.
func checksum(data []byte) uint32 {
	var sum uint32
	for len(data) >= 2 {
		sum += uint32(binary.BigEndian.Uint16(data[:2]))
		data = data[2:]
	}
	if len(data) == 1 {
		sum += uint32(data[0]) << 8
	}
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return sum
}

// FragStats reports IPv4/IPv6 reassembly activity.
type FragStats struct {
	Reassembled uint64
	Dropped     uint64
	Timeouts    uint64
}

// Reassembler reassembles IPv4 and IPv6 fragments. Non-fragmented packets are
// passed through untouched.
type Reassembler interface {
	// Feed consumes b; when complete it returns a newly owned buffer.
	Feed(info Info, b *pkt.Buffer, now int64) (out *pkt.Buffer, complete bool, err error)
	GC(now int64) int
	Stats() FragStats
}
