package shaper

import (
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

// markECN delegates to the shared queue.MarkECN helper. It updates the packet
// metadata and recomputes the IPv4 header checksum; IPv6 has no header
// checksum. Non-ECT, already-CE and malformed packets are left unchanged and
// return false. It is shared by the threshold ECN marking paths of the
// shaper, prio and fair queues.
func markECN(b *pkt.Buffer) bool {
	return queue.MarkECN(b)
}
