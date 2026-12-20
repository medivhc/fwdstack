package queue

import (
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
)

// MarkECN rewrites the ECN field of an ECN-capable transport packet (ECT(0)
// or ECT(1)) to Congestion Experienced (CE) in place. It updates the packet
// metadata and recomputes the IPv4 header checksum; IPv6 has no header
// checksum. Non-ECT, already-CE and malformed packets are left unchanged and
// return false. It is shared by the threshold ECN marking paths of the
// fifo, shaper, prio and fair queues.
func MarkECN(b *pkt.Buffer) bool {
	if b == nil || b.Len <= 0 {
		return false
	}
	raw := b.Bytes()
	info, err := ip.Parse(raw)
	if err != nil {
		return false
	}
	switch info.Version {
	case ip.V4:
		if info.ECN != 1 && info.ECN != 2 {
			return false
		}
		raw[1] = (raw[1] &^ 0x03) | 0x03
		b.Meta.ECN = 3
		ip.UpdateChecksum(raw, info)
		return true
	case ip.V6:
		if info.ECN != 1 && info.ECN != 2 {
			return false
		}
		// ECN occupies bits 5:4 of the second IPv6 header byte (the low
		// two bits of the 8-bit traffic-class field).
		raw[1] = (raw[1] &^ 0x30) | 0x30
		b.Meta.ECN = 3
		return true
	default:
		return false
	}
}
