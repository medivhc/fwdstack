package ip

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
)

func benchIPv6UDPPacket(src, dst netip.AddrPort, payload []byte) []byte {
	l4 := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(l4[0:2], src.Port())
	binary.BigEndian.PutUint16(l4[2:4], dst.Port())
	binary.BigEndian.PutUint16(l4[4:6], uint16(len(l4)))
	copy(l4[8:], payload)
	sum := L4Checksum(src.Addr(), dst.Addr(), 17, l4)
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(l4[6:8], sum)
	return makeIPv6(src.Addr(), dst.Addr(), 17, l4)
}

func benchIPv6FragmentPair(raw []byte, firstLen int, id uint32) (first, second []byte) {
	makeFrag := func(offset, n int, more bool) []byte {
		frag := make([]byte, 40+8+n)
		copy(frag[:40], raw[:40])
		binary.BigEndian.PutUint16(frag[4:6], uint16(8+n))
		frag[6] = 44 // Fragment header
		frag[40] = raw[6]
		off := uint16(offset)
		if more {
			off |= 0x1
		}
		binary.BigEndian.PutUint16(frag[42:44], off)
		binary.BigEndian.PutUint32(frag[44:48], id)
		copy(frag[48:], raw[40+offset:40+offset+n])
		return frag
	}
	l4Len := len(raw) - 40
	return makeFrag(0, firstLen, true), makeFrag(firstLen, l4Len-firstLen, false)
}

func benchPoolBuffer(pool *pkt.Pool, raw []byte) *pkt.Buffer {
	buf := pool.Get()
	if cap(buf.B) < len(raw) {
		buf.B = make([]byte, len(raw))
	} else {
		buf.B = buf.B[:len(raw)]
	}
	copy(buf.B, raw)
	buf.Len = len(raw)
	return buf
}

// BenchmarkReassembleIPv6OutOfOrder measures the P52 IPv6 reassembler directly:
// for each operation it parses and feeds the second fragment followed by the
// first fragment through ip.Reassembler with a pooled buffer, completes the
// datagram, and returns the reassembled pool buffer. Constructing the packet
// templates happens before ResetTimer; the fragment copies, table bookkeeping,
// header rewriting and pool ownership cycle are included.
func BenchmarkReassembleIPv6OutOfOrder(b *testing.B) {
	src := netip.MustParseAddrPort("[2001:db8:1::2]:40000")
	dst := netip.MustParseAddrPort("[2001:db8:2::2]:5353")
	full := benchIPv6UDPPacket(src, dst, bytes.Repeat([]byte("f"), 64))
	first, second := benchIPv6FragmentPair(full, 24, 0x5353)

	pool := pkt.NewPool(65535)
	r := NewReassemblerWithPool(pool)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now := int64(i*2 + 1)
		b2 := benchPoolBuffer(pool, second)
		i2, err := Parse(b2.Bytes())
		if err != nil {
			b.Fatalf("Parse second fragment: %v", err)
		}
		out, complete, err := r.Feed(i2, b2, now)
		if err != nil || complete || out != nil {
			b.Fatalf("Feed second fragment: out=%v complete=%v err=%v", out, complete, err)
		}

		b1 := benchPoolBuffer(pool, first)
		i1, err := Parse(b1.Bytes())
		if err != nil {
			b.Fatalf("Parse first fragment: %v", err)
		}
		out, complete, err = r.Feed(i1, b1, now+1)
		if err != nil || !complete || out == nil {
			b.Fatalf("Feed first fragment: out=%v complete=%v err=%v", out, complete, err)
		}
		pool.Put(out)
	}
	b.StopTimer()
	if got := pool.Outstanding(); got != 0 {
		b.Fatalf("pool outstanding after IPv6 reassembly benchmark = %d, want 0", got)
	}
}
