// Package ip parses and validates IPv4/IPv6 headers, checksums and IPv4
// fragment reassembly.
package ip

import (
	"net/netip"

	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/pkt"
)

// Version is an IP version number.
type Version uint8

const (
	V4 Version = 4
	V6 Version = 6
)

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
}

// Parse parses an IPv4 or IPv6 packet without modifying it.
func Parse(b []byte) (Info, error) {
	return Info{}, errs.ErrNotImplemented
}

// ValidateChecksum verifies the IPv4 header checksum.
func ValidateChecksum(b []byte, info Info) bool {
	panic(errs.ErrNotImplemented)
}

// SetTTL writes a new TTL/hop limit and updates the IPv4 header checksum.
func SetTTL(b []byte, info *Info, ttl uint8) {
	panic(errs.ErrNotImplemented)
}

// UpdateChecksum recomputes the IPv4 header checksum.
func UpdateChecksum(b []byte, info Info) {
	panic(errs.ErrNotImplemented)
}

// FragStats reports IPv4 reassembly activity.
type FragStats struct {
	Reassembled uint64
	Dropped     uint64
	Timeouts    uint64
}

// Reassembler reassembles IPv4 fragments. IPv6 fragments are passed through.
type Reassembler interface {
	// Feed consumes b; when complete it returns a newly owned buffer.
	Feed(info Info, b *pkt.Buffer, now int64) (out *pkt.Buffer, complete bool, err error)
	GC(now int64) int
	Stats() FragStats
}
