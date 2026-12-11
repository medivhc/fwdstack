package native

import (
	"encoding/binary"
	"net/netip"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
)

const (
	protoTCP = 6

	tcpHeaderMin = 20
	tcpHeaderMax = 60

	flagFIN = 0x01
	flagSYN = 0x02
	flagRST = 0x04
	flagPSH = 0x08
	flagACK = 0x10
	flagURG = 0x20
	flagECE = 0x40
	flagCWR = 0x80

	tcpOptionEOL        = 0
	tcpOptionNOP        = 1
	tcpOptionMSS        = 2
	tcpOptionWScale     = 3
	tcpOptionSACKOK     = 4
	tcpOptionSACK       = 5
	tcpOptionTimestamps = 8
)

// sackBlock is one selective-acknowledgement range: [start, end).
type sackBlock struct {
	start uint32
	end   uint32
}

// tcpSegment is the parsed, allocation-light view of one TCP segment.
type tcpSegment struct {
	srcPort uint16
	dstPort uint16
	seq     uint32
	ack     uint32
	flags   uint8
	window  uint16

	data []byte

	// Options carried by SYN/SYN-ACK.
	mss    int // 0 when absent
	wscale int // -1 when absent
	sackOK bool

	// SACK ranges carried by an ACK.
	sackBlocks []sackBlock
}

func (s tcpSegment) has(flag uint8) bool { return s.flags&flag != 0 }

// parseSegment validates and parses a TCP segment from an IP packet.
func parseSegment(b []byte, info ip.Info) (tcpSegment, error) {
	if info.Proto != protoTCP {
		return tcpSegment{}, ErrNotTCP
	}
	if info.IsFrag {
		return tcpSegment{}, ErrFragment
	}
	if info.L4Off < 0 || info.L4Len < tcpHeaderMin {
		return tcpSegment{}, ErrMalformed
	}
	raw := b
	if info.L4Off > len(raw) || info.L4Len > len(raw)-info.L4Off {
		return tcpSegment{}, ErrMalformed
	}
	l4 := raw[info.L4Off : info.L4Off+info.L4Len]
	hdrLen := int(l4[12]>>4) * 4
	if hdrLen < tcpHeaderMin || hdrLen > tcpHeaderMax || hdrLen > len(l4) {
		return tcpSegment{}, ErrMalformed
	}
	if ip.L4Checksum(info.Src, info.Dst, protoTCP, l4) != 0 {
		return tcpSegment{}, ErrChecksum
	}

	seg := tcpSegment{
		srcPort: binary.BigEndian.Uint16(l4[0:2]),
		dstPort: binary.BigEndian.Uint16(l4[2:4]),
		seq:     binary.BigEndian.Uint32(l4[4:8]),
		ack:     binary.BigEndian.Uint32(l4[8:12]),
		flags:   l4[13],
		window:  binary.BigEndian.Uint16(l4[14:16]),
		wscale:  -1,
	}
	if hdrLen < len(l4) {
		seg.data = l4[hdrLen:]
	}
	parseOptions(l4[tcpHeaderMin:hdrLen], &seg)
	return seg, nil
}

func parseOptions(opts []byte, seg *tcpSegment) {
	for i := 0; i < len(opts); {
		kind := opts[i]
		switch kind {
		case tcpOptionEOL:
			return
		case tcpOptionNOP:
			i++
			continue
		}
		if i+1 >= len(opts) {
			return
		}
		l := int(opts[i+1])
		if l < 2 || i+l > len(opts) {
			return
		}
		switch kind {
		case tcpOptionMSS:
			if l == 4 {
				if v := int(binary.BigEndian.Uint16(opts[i+2 : i+4])); v >= 64 {
					seg.mss = v
				}
			}
		case tcpOptionWScale:
			if l == 3 {
				v := int(opts[i+2])
				if v > 14 {
					v = 14
				}
				seg.wscale = v
			}
		case tcpOptionSACKOK:
			if l == 2 {
				seg.sackOK = true
			}
		case tcpOptionSACK:
			if l < 10 || (l-2)%8 != 0 {
				break
			}
			for j := i + 2; j+8 <= i+l; j += 8 {
				start := binary.BigEndian.Uint32(opts[j : j+4])
				end := binary.BigEndian.Uint32(opts[j+4 : j+8])
				if seqLT(start, end) {
					seg.sackBlocks = append(seg.sackBlocks, sackBlock{start: start, end: end})
				}
			}
		}
		i += l
	}
}

// synOptions builds the option block carried by SYN and SYN-ACK segments.
func synOptions(mss int, wscale uint8) []byte {
	if mss <= 0 {
		mss = 1460
	}
	opts := make([]byte, 0, 20)
	opts = append(opts,
		tcpOptionMSS, 4, byte(mss>>8), byte(mss),
		tcpOptionSACKOK, 2,
		tcpOptionWScale, 3, wscale,
	)
	for len(opts)%4 != 0 {
		opts = append(opts, tcpOptionNOP)
	}
	return opts
}

// sackOptions encodes up to three out-of-order ranges as a padded SACK option.
func sackOptions(chunks []oooChunk) []byte {
	n := len(chunks)
	if n == 0 {
		return nil
	}
	if n > 3 {
		n = 3
	}
	opts := make([]byte, 0, 2+8*n+3)
	opts = append(opts, tcpOptionSACK, byte(2+8*n))
	for _, ch := range chunks[:n] {
		var raw [8]byte
		binary.BigEndian.PutUint32(raw[0:4], ch.seq)
		binary.BigEndian.PutUint32(raw[4:8], ch.seq+uint32(len(ch.data)))
		opts = append(opts, raw[:]...)
	}
	for len(opts)%4 != 0 {
		opts = append(opts, tcpOptionNOP)
	}
	return opts
}

// buildTCPPacket builds a complete IPv4 or IPv6 TCP packet. opts must already
// be padded to a 4-byte boundary.
func buildTCPPacket(src, dst netip.AddrPort, seq, ack uint32, flags uint8, window uint16, opts, payload []byte, ipID uint16) (*pkt.Buffer, error) {
	if !src.IsValid() || !dst.IsValid() || src.Port() == 0 || dst.Port() == 0 {
		return nil, ErrMalformed
	}
	if !sameFamily(src.Addr(), dst.Addr()) {
		return nil, ErrMalformed
	}
	if len(opts)%4 != 0 {
		return nil, ErrMalformed
	}
	tcpLen := tcpHeaderMin + len(opts) + len(payload)
	if tcpLen > 0xffff {
		return nil, ErrMalformed
	}

	ipHdr := 20
	v6 := src.Addr().Is6()
	if v6 {
		ipHdr = 40
	}
	total := ipHdr + tcpLen
	b := make([]byte, total)

	if v6 {
		b[0] = 0x60
		binary.BigEndian.PutUint16(b[4:6], uint16(tcpLen))
		b[6] = protoTCP
		b[7] = 64
		s, d := src.Addr().As16(), dst.Addr().As16()
		copy(b[8:24], s[:])
		copy(b[24:40], d[:])
	} else {
		b[0] = 0x45
		binary.BigEndian.PutUint16(b[2:4], uint16(total))
		binary.BigEndian.PutUint16(b[4:6], ipID)
		binary.BigEndian.PutUint16(b[6:8], 0x4000) // DF
		b[8] = 64
		b[9] = protoTCP
		s, d := src.Addr().As4(), dst.Addr().As4()
		copy(b[12:16], s[:])
		copy(b[16:20], d[:])
	}

	tcp := b[ipHdr:]
	binary.BigEndian.PutUint16(tcp[0:2], src.Port())
	binary.BigEndian.PutUint16(tcp[2:4], dst.Port())
	binary.BigEndian.PutUint32(tcp[4:8], seq)
	binary.BigEndian.PutUint32(tcp[8:12], ack)
	tcp[12] = byte((tcpHeaderMin+len(opts))/4) << 4
	tcp[13] = flags
	binary.BigEndian.PutUint16(tcp[14:16], window)
	copy(tcp[tcpHeaderMin:], opts)
	copy(tcp[tcpHeaderMin+len(opts):], payload)

	sum := ip.L4Checksum(src.Addr(), dst.Addr(), protoTCP, tcp)
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(tcp[16:18], sum)

	if !v6 {
		binary.BigEndian.PutUint16(b[10:12], ip.Checksum(b[:20]))
	}
	return &pkt.Buffer{
		B:   b,
		Len: total,
		Meta: pkt.Meta{
			Origin:    pkt.OriginTerminated,
			Direction: pkt.DirEgress,
		},
	}, nil
}

func sameFamily(a, b netip.Addr) bool {
	return (a.Is4() && b.Is4()) || (a.Is6() && b.Is6())
}
