// Package nat implements IPv4 NAT44 translation and port allocation.
package nat

import (
	"net/netip"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
)

// MappingMode selects endpoint-dependent or endpoint-independent mapping.
type MappingMode uint8

const (
	// MappingEndpointDependent maps each (proto, inner src, inner port,
	// outer dst) tuple separately.
	MappingEndpointDependent MappingMode = iota
	// MappingEndpointIndependent reuses one mapping across outer destinations.
	MappingEndpointIndependent
)

// SNATRule maps an internal source prefix to an external address.
type SNATRule struct {
	OutIf   int
	Source  netip.Prefix
	To      netip.Addr // invalid means use the egress interface address
	PortMin uint16
	PortMax uint16
}

// DNATRule maps an external destination to an internal target.
type DNATRule struct {
	InIf    int
	Proto   uint8
	Dest    netip.AddrPort // external listen address
	To      netip.AddrPort // internal target
	Enabled bool
}

// Config configures NAT44.
type Config struct {
	Enabled bool
	Mode    MappingMode
	SNAT    []SNATRule
	DNAT    []DNATRule
	PortMin uint16
	PortMax uint16
	Hairpin bool
}

// Stats is a NAT snapshot.
type Stats struct {
	SNATAllocs, SNATFailures uint64
	DNATAllocs, DNATFailures uint64
	PortExhausted            uint64
	Rewrites                 uint64
}

// NAT holds the NAT44 rules and port allocator.
type NAT struct {
	cfg Config
	clk clock.Clock
}

// New returns a NAT44 translator.
func New(cfg Config, clk clock.Clock) *NAT {
	return &NAT{cfg: cfg, clk: clk}
}

// Stats returns a snapshot of NAT counters.
func (n *NAT) Stats() Stats { return Stats{} }

// RewriteForward applies the original-direction translation.
func RewriteForward(e *conntrack.Entry, b *pkt.Buffer, info *ip.Info) error {
	return errs.ErrNotImplemented
}

// RewriteReply applies the reply-direction translation.
func RewriteReply(e *conntrack.Entry, b *pkt.Buffer, info *ip.Info) error {
	return errs.ErrNotImplemented
}
