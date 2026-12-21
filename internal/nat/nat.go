// Package nat implements IPv4 NAT44 translation and port allocation.
package nat

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"sync"
	"sync/atomic"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/conntrack"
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

// AnyInterface is the wildcard interface index for SNAT/DNAT rules. A rule
// with OutIf or InIf set to AnyInterface matches every interface; concrete
// interface rules are tried before wildcard rules so an explicit override
// wins regardless of declaration order.
const AnyInterface = -1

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

	// InterfaceAddrs supplies the egress interface address used by SNAT rules
	// whose To address is invalid. Keys are config interface indices.
	InterfaceAddrs map[int]netip.Addr
}

// Stats is a NAT snapshot.
type Stats struct {
	SNATAllocs, SNATFailures uint64
	DNATAllocs, DNATFailures uint64
	PortExhausted            uint64
	Rewrites                 uint64
}

var (
	// ErrExhausted reports that no free SNAT address/port could be allocated.
	ErrExhausted = errors.New("nat: port exhausted")
	// ErrInvalid reports a nil or malformed packet handed to a rewrite helper.
	ErrInvalid = errors.New("nat: invalid rewrite")
)

type mappingKey struct {
	zone  conntrack.Zone
	proto uint8
	src   netip.Addr
	sport uint16
	dst   netip.Addr
	dport uint16
}

type portKey struct {
	proto uint8
	addr  netip.Addr
	port  uint16
}

type mapping struct {
	key mappingKey
	ext netip.AddrPort
	ref int
}

// NAT holds the NAT44 rules and port allocator.
type NAT struct {
	cfg Config
	clk clock.Clock

	mu       sync.Mutex
	mappings map[mappingKey]*mapping
	byPort   map[portKey]*mapping
	byEntry  map[*conntrack.Entry]*mapping

	snatAllocs    atomic.Uint64
	snatFailures  atomic.Uint64
	dnatAllocs    atomic.Uint64
	dnatFailures  atomic.Uint64
	portExhausted atomic.Uint64
	rewrites      atomic.Uint64
}

// New returns a NAT44 translator.
func New(cfg Config, clk clock.Clock) *NAT {
	if clk == nil {
		clk = clock.NewSystemClock()
	}
	if cfg.PortMin == 0 {
		cfg.PortMin = 1024
	}
	if cfg.PortMax == 0 {
		cfg.PortMax = 65535
	}
	if cfg.PortMin > cfg.PortMax {
		cfg.PortMin, cfg.PortMax = cfg.PortMax, cfg.PortMin
	}
	return &NAT{
		cfg:      cfg,
		clk:      clk,
		mappings: make(map[mappingKey]*mapping),
		byPort:   make(map[portKey]*mapping),
		byEntry:  make(map[*conntrack.Entry]*mapping),
	}
}

// Stats returns a snapshot of NAT counters.
func (n *NAT) Stats() Stats {
	if n == nil {
		return Stats{}
	}
	return Stats{
		SNATAllocs:    n.snatAllocs.Load(),
		SNATFailures:  n.snatFailures.Load(),
		DNATAllocs:    n.dnatAllocs.Load(),
		DNATFailures:  n.dnatFailures.Load(),
		PortExhausted: n.portExhausted.Load(),
		Rewrites:      n.rewrites.Load(),
	}
}

// Enabled reports whether translation is configured.
func (n *NAT) Enabled() bool { return n != nil && n.cfg.Enabled }

func updateKeys(e *conntrack.Entry) {
	if e == nil {
		return
	}
	if e.Orig.IsZero() && !e.KeyOrig.IsZero() {
		e.Orig = e.KeyOrig
	}
	e.KeyOrig = e.Orig
	fwd := e.Orig
	if e.NAT.DstSet {
		fwd.Dst = e.NAT.DstXlate.Addr()
		fwd.DPort = e.NAT.DstXlate.Port()
	}
	if e.NAT.SrcSet {
		fwd.Src = e.NAT.SrcXlate.Addr()
		fwd.SPort = e.NAT.SrcXlate.Port()
	}
	e.Reply = e.Orig.Reverse()
	e.KeyReply = fwd.Reverse()
}

// ApplyDNAT decides and records the destination translation for a new entry.
// It returns true when a rule matched. The caller routes using the updated
// KeyReply/destination and then calls ApplySNAT before Create.
func (n *NAT) ApplyDNAT(e *conntrack.Entry, inIf int) bool {
	if n == nil || !n.cfg.Enabled || e == nil {
		return false
	}
	orig := e.Orig
	if orig.IsZero() {
		orig = e.KeyOrig
	}
	if !orig.Src.Is4() || !orig.Dst.Is4() {
		return false
	}
	// Prefer a rule bound to this exact interface; fall back to a wildcard
	// (AnyInterface) rule if no concrete rule matches. Hairpin keeps its
	// existing meaning for concrete rules: the ingress interface is ignored.
	for pass := 0; pass < 2; pass++ {
		wantWildcard := pass == 1
		for _, rule := range n.cfg.DNAT {
			if !rule.Enabled || rule.Proto != orig.Proto {
				continue
			}
			if (rule.InIf == AnyInterface) != wantWildcard {
				continue
			}
			if !wantWildcard && rule.InIf != inIf && !n.cfg.Hairpin {
				continue
			}
			if rule.Dest.Addr().Unmap() != orig.Dst.Unmap() || rule.Dest.Port() != orig.DPort {
				continue
			}
			if !rule.To.Addr().Is4() || rule.To.Port() == 0 {
				n.dnatFailures.Add(1)
				return false
			}
			e.NAT.DstXlate = rule.To
			e.NAT.DstSet = true
			e.Status |= conntrack.StatusDstNAT
			updateKeys(e)
			n.dnatAllocs.Add(1)
			return true
		}
	}
	return false
}

// ApplySNAT allocates or reuses a source mapping for a new entry based on the
// egress interface. On success it fills Entry.NAT and updates KeyReply.
func (n *NAT) ApplySNAT(e *conntrack.Entry, outIf int) error {
	if n == nil || !n.cfg.Enabled || e == nil {
		return nil
	}
	orig := e.Orig
	if orig.IsZero() {
		orig = e.KeyOrig
	}
	if !orig.Src.Is4() || !orig.Dst.Is4() {
		return nil
	}
	var rule *SNATRule
	// Exact egress-interface rules take precedence over AnyInterface wildcard
	// rules; within each group declaration order decides.
	for pass := 0; pass < 2 && rule == nil; pass++ {
		wantWildcard := pass == 1
		for i := range n.cfg.SNAT {
			r := &n.cfg.SNAT[i]
			if (r.OutIf == AnyInterface) != wantWildcard {
				continue
			}
			if !wantWildcard && r.OutIf != outIf {
				continue
			}
			if !r.Source.IsValid() || !r.Source.Contains(orig.Src) {
				continue
			}
			rule = r
			break
		}
	}
	if rule == nil {
		return nil
	}
	extAddr := rule.To.Unmap()
	if !extAddr.IsValid() || !extAddr.Is4() {
		extAddr = n.cfg.InterfaceAddrs[outIf]
		extAddr = extAddr.Unmap()
	}
	if !extAddr.Is4() {
		n.snatFailures.Add(1)
		return ErrExhausted
	}

	minPort, maxPort := n.cfg.PortMin, n.cfg.PortMax
	if rule.PortMin != 0 {
		minPort = rule.PortMin
	}
	if rule.PortMax != 0 {
		maxPort = rule.PortMax
	}
	if minPort == 0 {
		minPort = 1
	}
	if maxPort < minPort {
		n.snatFailures.Add(1)
		return ErrExhausted
	}

	key := mappingKey{zone: orig.Zone, proto: orig.Proto, src: orig.Src.Unmap(), sport: orig.SPort}
	if n.cfg.Mode == MappingEndpointDependent {
		key.dst = orig.Dst.Unmap()
		key.dport = orig.DPort
	}
	portProto := usesPort(orig.Proto, orig.SPort)

	n.mu.Lock()
	defer n.mu.Unlock()
	if old, ok := n.byEntry[e]; ok {
		_ = old
		return nil
	}
	if m, ok := n.mappings[key]; ok {
		if m.ext.Addr() != extAddr {
			n.snatFailures.Add(1)
			return ErrExhausted
		}
		m.ref++
		n.byEntry[e] = m
		e.NAT.SrcXlate = m.ext
		e.NAT.SrcSet = true
		e.Status |= conntrack.StatusSrcNAT
		updateKeys(e)
		return nil
	}

	var ext netip.AddrPort
	if !portProto {
		ext = netip.AddrPortFrom(extAddr, 0)
	} else {
		port, ok := n.allocPortLocked(orig.Proto, extAddr, orig.SPort, minPort, maxPort, mappingSeed(orig))
		if !ok {
			n.portExhausted.Add(1)
			n.snatFailures.Add(1)
			return ErrExhausted
		}
		ext = netip.AddrPortFrom(extAddr, port)
	}
	m := &mapping{key: key, ext: ext, ref: 1}
	n.mappings[key] = m
	if portProto {
		n.byPort[portKey{proto: orig.Proto, addr: extAddr, port: ext.Port()}] = m
	}
	n.byEntry[e] = m
	e.NAT.SrcXlate = ext
	e.NAT.SrcSet = true
	e.Status |= conntrack.StatusSrcNAT
	updateKeys(e)
	n.snatAllocs.Add(1)
	return nil
}

// usesPort reports whether a mapping needs a port/ICMP-echo-id allocation.
// TCP and UDP always do; ICMPv4 echo requests carry a non-zero identifier in
// Tuple.SPort and share the same allocator.
func usesPort(proto uint8, sport uint16) bool {
	return proto == 6 || proto == 17 || (proto == 1 && sport != 0)
}

// mappingSeed hashes the internal side of a flow so collision probing starts
// at a non-sequential, deterministic offset instead of always minPort.
func mappingSeed(tp conntrack.Tuple) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h := uint64(offset64)
	mix := func(c byte) {
		h ^= uint64(c)
		h *= prime64
	}
	mix(tp.Proto)
	if tp.Src.Is4() {
		b := tp.Src.As4()
		for _, c := range b {
			mix(c)
		}
	}
	mix(uint8(tp.SPort >> 8))
	mix(uint8(tp.SPort))
	if tp.Dst.Is4() {
		b := tp.Dst.As4()
		for _, c := range b {
			mix(c)
		}
	}
	mix(uint8(tp.DPort >> 8))
	mix(uint8(tp.DPort))
	return h
}

func (n *NAT) allocPortLocked(proto uint8, addr netip.Addr, preferred, minPort, maxPort uint16, seed uint64) (uint16, bool) {
	span := int(maxPort) - int(minPort) + 1
	if span <= 0 {
		return 0, false
	}
	if preferred >= minPort && preferred <= maxPort && preferred != 0 {
		if _, taken := n.byPort[portKey{proto: proto, addr: addr, port: preferred}]; !taken {
			return preferred, true
		}
	}
	start := int(seed % uint64(span))
	for i := 0; i < span; i++ {
		p := int(minPort) + (start+i)%span
		if p <= 0 || p > 65535 {
			continue
		}
		port := uint16(p)
		if _, taken := n.byPort[portKey{proto: proto, addr: addr, port: port}]; !taken {
			return port, true
		}
	}
	return 0, false
}

// Release releases the SNAT mapping held by an entry. It is idempotent and is
// intended to be wired as conntrack.Config.OnDelete.
func (n *NAT) Release(e *conntrack.Entry) {
	if n == nil || !n.cfg.Enabled || e == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	m, ok := n.byEntry[e]
	if !ok {
		return
	}
	delete(n.byEntry, e)
	m.ref--
	if m.ref > 0 {
		return
	}
	if n.mappings[m.key] == m {
		delete(n.mappings, m.key)
	}
	if usesPort(m.key.proto, m.key.sport) || m.ext.Port() != 0 {
		pk := portKey{proto: m.key.proto, addr: m.ext.Addr(), port: m.ext.Port()}
		if n.byPort[pk] == m {
			delete(n.byPort, pk)
		}
	}
}

// RewriteForward applies the original-direction translation recorded on e.
func (n *NAT) RewriteForward(e *conntrack.Entry, b *pkt.Buffer, info *ip.Info) error {
	if err := RewriteForward(e, b, info); err != nil {
		return err
	}
	if n != nil && e != nil && info != nil && info.Version == ip.V4 && (e.NAT.SrcSet || e.NAT.DstSet) {
		n.rewrites.Add(1)
	}
	return nil
}

// RewriteReply applies the reply-direction translation recorded on e.
func (n *NAT) RewriteReply(e *conntrack.Entry, b *pkt.Buffer, info *ip.Info) error {
	if err := RewriteReply(e, b, info); err != nil {
		return err
	}
	if n != nil && e != nil && info != nil && info.Version == ip.V4 && (e.NAT.SrcSet || e.NAT.DstSet) {
		n.rewrites.Add(1)
	}
	return nil
}

func l4Ports(raw []byte, info *ip.Info) (sp, dp uint16, ok bool) {
	if info.L4Off < 0 || info.L4Len < 4 || info.L4Off+info.L4Len > len(raw) {
		return 0, 0, false
	}
	if info.Proto != 6 && info.Proto != 17 {
		return 0, 0, false
	}
	l4 := raw[info.L4Off : info.L4Off+info.L4Len]
	return binary.BigEndian.Uint16(l4[0:2]), binary.BigEndian.Uint16(l4[2:4]), true
}

func writePorts(raw []byte, info *ip.Info, sp, dp uint16) {
	if info.L4Off < 0 || info.L4Len < 4 || info.L4Off+info.L4Len > len(raw) {
		return
	}
	if info.Proto != 6 && info.Proto != 17 {
		return
	}
	l4 := raw[info.L4Off : info.L4Off+info.L4Len]
	binary.BigEndian.PutUint16(l4[0:2], sp)
	binary.BigEndian.PutUint16(l4[2:4], dp)
}

func writeIPv4Addrs(raw []byte, src, dst netip.Addr) bool {
	if len(raw) < 20 || !src.Is4() || !dst.Is4() {
		return false
	}
	s4, d4 := src.As4(), dst.As4()
	copy(raw[12:16], s4[:])
	copy(raw[16:20], d4[:])
	return true
}

func recomputeChecksums(raw []byte, info *ip.Info, src, dst netip.Addr) error {
	if info.IHL < 20 || info.IHL > len(raw) || info.L4Off < info.IHL || info.L4Len < 0 ||
		info.L4Off+info.L4Len > len(raw) {
		return ErrInvalid
	}
	info.Src = src
	info.Dst = dst
	ip.UpdateChecksum(raw, *info)
	l4 := raw[info.L4Off : info.L4Off+info.L4Len]
	switch info.Proto {
	case 6:
		if len(l4) < 20 {
			return nil
		}
		l4[16], l4[17] = 0, 0
		sum := ip.L4Checksum(src, dst, 6, l4)
		binary.BigEndian.PutUint16(l4[16:18], sum)
	case 17:
		if len(l4) < 8 {
			return nil
		}
		old := binary.BigEndian.Uint16(l4[6:8])
		if old == 0 {
			return nil // IPv4 UDP checksum is optional; preserve its absence.
		}
		l4[6], l4[7] = 0, 0
		sum := ip.L4Checksum(src, dst, 17, l4)
		if sum == 0 {
			sum = 0xffff
		}
		binary.BigEndian.PutUint16(l4[6:8], sum)
	case 1:
		if len(l4) < 4 {
			return nil
		}
		l4[2], l4[3] = 0, 0
		binary.BigEndian.PutUint16(l4[2:4], ip.Checksum(l4))
	}
	return nil
}

// RewriteForward applies the original-direction translation recorded in
// e.NAT to the IPv4 packet. It is a no-op when no translation is set.
func RewriteForward(e *conntrack.Entry, b *pkt.Buffer, info *ip.Info) error {
	if e == nil || b == nil || info == nil {
		return ErrInvalid
	}
	if info.Version != ip.V4 {
		return nil
	}
	if !e.NAT.SrcSet && !e.NAT.DstSet {
		return nil
	}
	raw := b.Bytes()
	if len(raw) < 20 || info.IHL < 20 || info.IHL > len(raw) {
		return ErrInvalid
	}
	src, dst := info.Src.Unmap(), info.Dst.Unmap()
	sp, dp, hasPorts := l4Ports(raw, info)
	if e.NAT.DstSet {
		if !e.NAT.DstXlate.Addr().Is4() {
			return ErrInvalid
		}
		dst = e.NAT.DstXlate.Addr().Unmap()
		if hasPorts {
			dp = e.NAT.DstXlate.Port()
		}
	}
	if e.NAT.SrcSet {
		if !e.NAT.SrcXlate.Addr().Is4() {
			return ErrInvalid
		}
		src = e.NAT.SrcXlate.Addr().Unmap()
		if hasPorts {
			sp = e.NAT.SrcXlate.Port()
		}
	}
	if !writeIPv4Addrs(raw, src, dst) {
		return ErrInvalid
	}
	if hasPorts {
		writePorts(raw, info, sp, dp)
	}
	if info.Proto == 1 && e.NAT.SrcSet && e.NAT.SrcXlate.Port() != 0 {
		if _, ok := icmpEchoID(raw, info, 8); ok {
			binary.BigEndian.PutUint16(raw[info.L4Off+4:info.L4Off+6], e.NAT.SrcXlate.Port())
		}
	}
	return recomputeChecksums(raw, info, src, dst)
}

// RewriteReply applies the reverse translation to a reply packet. The original
// pre-NAT destination is restored into the reply source (DNAT) and the original
// pre-NAT source is restored into the reply destination (SNAT).
func RewriteReply(e *conntrack.Entry, b *pkt.Buffer, info *ip.Info) error {
	if e == nil || b == nil || info == nil {
		return ErrInvalid
	}
	if info.Version != ip.V4 {
		return nil
	}
	if !e.NAT.SrcSet && !e.NAT.DstSet {
		return nil
	}
	raw := b.Bytes()
	if len(raw) < 20 || info.IHL < 20 || info.IHL > len(raw) {
		return ErrInvalid
	}
	orig := e.Orig
	if orig.IsZero() {
		orig = e.KeyOrig
	}
	src, dst := info.Src.Unmap(), info.Dst.Unmap()
	sp, dp, hasPorts := l4Ports(raw, info)
	if e.NAT.DstSet {
		if !orig.Dst.Is4() {
			return ErrInvalid
		}
		src = orig.Dst.Unmap()
		if hasPorts {
			sp = orig.DPort
		}
	}
	if e.NAT.SrcSet {
		if !orig.Src.Is4() {
			return ErrInvalid
		}
		dst = orig.Src.Unmap()
		if hasPorts {
			dp = orig.SPort
		}
	}
	if !writeIPv4Addrs(raw, src, dst) {
		return ErrInvalid
	}
	if hasPorts {
		writePorts(raw, info, sp, dp)
	}
	if info.Proto == 1 && e.NAT.SrcSet && orig.SPort != 0 {
		if _, ok := icmpEchoID(raw, info, 0); ok {
			binary.BigEndian.PutUint16(raw[info.L4Off+4:info.L4Off+6], orig.SPort)
		}
	}
	return recomputeChecksums(raw, info, src, dst)
}

// icmpEchoID returns the echo identifier when the L4 payload is an ICMPv4
// echo request/reply of the expected type.
func icmpEchoID(raw []byte, info *ip.Info, wantType byte) (uint16, bool) {
	if info == nil || info.L4Off < 0 || info.L4Len < 8 || info.L4Off+8 > len(raw) {
		return 0, false
	}
	l4 := raw[info.L4Off : info.L4Off+info.L4Len]
	if l4[0] != wantType {
		return 0, false
	}
	return binary.BigEndian.Uint16(l4[4:6]), true
}
