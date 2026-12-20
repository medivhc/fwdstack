package nat

import (
	"encoding/binary"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/testutil"
)

func a(s string) netip.Addr      { return netip.MustParseAddr(s) }
func ap(s string) netip.AddrPort { return netip.MustParseAddrPort(s) }

func origTuple(src, dst string, sp, dp uint16, proto uint8) conntrack.Tuple {
	return conntrack.Tuple{Src: a(src), Dst: a(dst), SPort: sp, DPort: dp, Proto: proto}
}

func newTestEntry(tp conntrack.Tuple) *conntrack.Entry {
	return &conntrack.Entry{Orig: tp, Reply: tp.Reverse(), KeyOrig: tp, KeyReply: tp.Reverse(), Proto: tp.Proto, Zone: tp.Zone}
}

func buildTCP(src, dst netip.AddrPort, flags byte, payload []byte) *pkt.Buffer {
	total := 20 + 20 + len(payload)
	raw := make([]byte, total)
	raw[0] = 0x45
	binary.BigEndian.PutUint16(raw[2:4], uint16(total))
	raw[8] = 64
	raw[9] = 6
	s4, d4 := src.Addr().As4(), dst.Addr().As4()
	copy(raw[12:16], s4[:])
	copy(raw[16:20], d4[:])
	l4 := raw[20:]
	binary.BigEndian.PutUint16(l4[0:2], src.Port())
	binary.BigEndian.PutUint16(l4[2:4], dst.Port())
	binary.BigEndian.PutUint32(l4[4:8], 1000)
	binary.BigEndian.PutUint32(l4[8:12], 0)
	l4[12] = 0x50
	l4[13] = flags
	binary.BigEndian.PutUint16(l4[14:16], 4096)
	copy(l4[20:], payload)
	sum := ip.L4Checksum(src.Addr(), dst.Addr(), 6, l4)
	binary.BigEndian.PutUint16(l4[16:18], sum)
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	return &pkt.Buffer{B: raw, Len: total}
}

func buildICMPEcho(src, dst netip.Addr, id, seq uint16, payload []byte) *pkt.Buffer {
	msg := make([]byte, 8+len(payload))
	msg[0] = 8
	binary.BigEndian.PutUint16(msg[4:6], id)
	binary.BigEndian.PutUint16(msg[6:8], seq)
	copy(msg[8:], payload)
	binary.BigEndian.PutUint16(msg[2:4], ip.Checksum(msg))
	raw := make([]byte, 20+len(msg))
	raw[0] = 0x45
	binary.BigEndian.PutUint16(raw[2:4], uint16(len(raw)))
	raw[8] = 64
	raw[9] = 1
	s4, d4 := src.As4(), dst.As4()
	copy(raw[12:16], s4[:])
	copy(raw[16:20], d4[:])
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	copy(raw[20:], msg)
	return &pkt.Buffer{B: raw, Len: len(raw)}
}

func TestSNATAllocationReuseAndRelease(t *testing.T) {
	clk := clock.NewVirtualClock(1)
	cfg := Config{
		Enabled: true,
		SNAT: []SNATRule{{
			OutIf:  1,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     a("203.0.113.1"),
		}},
		PortMin: 40000,
		PortMax: 40002,
	}
	n := New(cfg, clk)
	ct := conntrack.New(conntrack.Config{MaxEntries: 8, OnDelete: n.Release}, clk)
	defer ct.Close()

	tp1 := origTuple("10.0.0.2", "198.51.100.2", 40000, 80, 17)
	e1 := newTestEntry(tp1)
	if err := n.ApplySNAT(e1, 1); err != nil {
		t.Fatalf("ApplySNAT e1: %v", err)
	}
	if !e1.NAT.SrcSet || e1.NAT.SrcXlate.String() != "203.0.113.1:40000" {
		t.Fatalf("e1 NAT = %+v", e1.NAT)
	}
	wantReply := conntrack.Tuple{Src: a("198.51.100.2"), Dst: a("203.0.113.1"), SPort: 80, DPort: 40000, Proto: 17}
	if e1.KeyReply != wantReply {
		t.Fatalf("e1 KeyReply = %+v, want %+v", e1.KeyReply, wantReply)
	}
	if err := ct.Create(e1, 1); err != nil {
		t.Fatal(err)
	}

	// Same internal source/port to a different destination gets its own
	// endpoint-dependent mapping and the next free port.
	e2 := newTestEntry(origTuple("10.0.0.2", "198.51.100.3", 40000, 443, 17))
	if err := n.ApplySNAT(e2, 1); err != nil {
		t.Fatalf("ApplySNAT e2: %v", err)
	}
	if e2.NAT.SrcXlate.Addr() != a("203.0.113.1") {
		t.Fatalf("e2 ext addr = %s", e2.NAT.SrcXlate.Addr())
	}
	if p := e2.NAT.SrcXlate.Port(); p < 40000 || p > 40002 || p == 40000 {
		t.Fatalf("e2 ext port = %d, want free port in [40000,40002] other than 40000", p)
	}
	// No rule for this egress interface: no translation, no error.
	eNoRule := newTestEntry(origTuple("10.0.0.2", "198.51.100.4", 40010, 53, 17))
	if err := n.ApplySNAT(eNoRule, 2); err != nil || eNoRule.NAT.SrcSet {
		t.Fatalf("ApplySNAT no-rule = %v/%+v", err, eNoRule.NAT)
	}
	// Non-matching source prefix also leaves the flow untouched.
	eOut := newTestEntry(origTuple("10.9.0.2", "198.51.100.4", 40011, 53, 17))
	if err := n.ApplySNAT(eOut, 1); err != nil || eOut.NAT.SrcSet {
		t.Fatalf("ApplySNAT out-of-prefix = %v/%+v", err, eOut.NAT)
	}

	// Deleting e1 through conntrack must release port 40000 so a later flow
	// can immediately reuse it.
	ct.Delete(e1)
	e3 := newTestEntry(origTuple("10.0.0.2", "198.51.100.5", 40000, 9000, 17))
	if err := n.ApplySNAT(e3, 1); err != nil {
		t.Fatalf("ApplySNAT e3: %v", err)
	}
	if e3.NAT.SrcXlate.String() != "203.0.113.1:40000" {
		t.Fatalf("e3 ext = %s, want reused 203.0.113.1:40000", e3.NAT.SrcXlate)
	}
	// Stats: e1, e2, e3 allocations; release of e1 does not allocate.
	st := n.Stats()
	if st.SNATAllocs != 3 || st.SNATFailures != 0 || st.PortExhausted != 0 {
		t.Fatalf("Stats = %+v", st)
	}
}

func TestSNATEndpointIndependentAndExhaustion(t *testing.T) {
	n := New(Config{
		Enabled: true,
		Mode:    MappingEndpointIndependent,
		SNAT: []SNATRule{{
			OutIf:  1,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     a("203.0.113.1"),
		}},
		PortMin: 50000,
		PortMax: 50000,
	}, clock.NewVirtualClock(1))

	e1 := newTestEntry(origTuple("10.0.0.2", "198.51.100.2", 50000, 80, 6))
	e2 := newTestEntry(origTuple("10.0.0.2", "198.51.100.3", 50000, 443, 6))
	if err := n.ApplySNAT(e1, 1); err != nil {
		t.Fatal(err)
	}
	if err := n.ApplySNAT(e2, 1); err != nil {
		t.Fatal(err)
	}
	if e1.NAT.SrcXlate != e2.NAT.SrcXlate || e1.NAT.SrcXlate.String() != "203.0.113.1:50000" {
		t.Fatalf("endpoint-independent ext = %v vs %v", e1.NAT.SrcXlate, e2.NAT.SrcXlate)
	}
	if st := n.Stats(); st.SNATAllocs != 1 {
		t.Fatalf("allocs = %d, want 1 reused mapping", st.SNATAllocs)
	}
	// The reused mapping stays alive until every entry releases it.
	n.Release(e1)
	if n.Stats().SNATAllocs != 1 {
		t.Fatal("unexpected allocation after partial release")
	}
	n.Release(e1) // idempotent
	n.Release(e2)

	// With a single-port range, two distinct internal sources cannot both map.
	n2 := New(Config{
		Enabled: true,
		SNAT: []SNATRule{{
			OutIf:  1,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     a("203.0.113.1"),
		}},
		PortMin: 51000,
		PortMax: 51000,
	}, clock.NewVirtualClock(1))
	a1 := newTestEntry(origTuple("10.0.0.2", "198.51.100.2", 1234, 80, 17))
	a2 := newTestEntry(origTuple("10.0.0.3", "198.51.100.2", 1234, 80, 17))
	if err := n2.ApplySNAT(a1, 1); err != nil {
		t.Fatal(err)
	}
	if err := n2.ApplySNAT(a2, 1); err != ErrExhausted {
		t.Fatalf("ApplySNAT exhausted = %v, want ErrExhausted", err)
	}
	if st := n2.Stats(); st.PortExhausted != 1 || st.SNATFailures != 1 || st.SNATAllocs != 1 {
		t.Fatalf("exhaustion Stats = %+v", st)
	}

	// A rule that delegates to the egress interface address works, and an
	// unresolvable address fails cleanly.
	n3 := New(Config{
		Enabled:        true,
		SNAT:           []SNATRule{{OutIf: 1, Source: netip.MustParsePrefix("10.0.0.0/24")}},
		InterfaceAddrs: map[int]netip.Addr{1: a("192.0.2.1")},
	}, clock.NewVirtualClock(1))
	b1 := newTestEntry(origTuple("10.0.0.2", "198.51.100.2", 4000, 53, 17))
	if err := n3.ApplySNAT(b1, 1); err != nil || b1.NAT.SrcXlate.Addr() != a("192.0.2.1") {
		t.Fatalf("interface SNAT = %v/%+v", err, b1.NAT)
	}
	n3.cfg.InterfaceAddrs = nil
	b2 := newTestEntry(origTuple("10.0.0.2", "198.51.100.3", 4001, 53, 17))
	if err := n3.ApplySNAT(b2, 1); err != ErrExhausted {
		t.Fatalf("missing interface address = %v, want ErrExhausted", err)
	}
}

func TestDNATForwardReplyRewriteAndChecksums(t *testing.T) {
	clk := clock.NewVirtualClock(1)
	n := New(Config{
		Enabled: true,
		DNAT: []DNATRule{{
			InIf:    1,
			Proto:   6,
			Dest:    ap("203.0.113.1:8080"),
			To:      ap("10.0.0.2:80"),
			Enabled: true,
		}},
	}, clk)
	e := newTestEntry(origTuple("192.0.2.10", "203.0.113.1", 50000, 8080, 6))
	if !n.ApplyDNAT(e, 1) {
		t.Fatal("ApplyDNAT did not match")
	}
	if e.NAT.DstXlate != ap("10.0.0.2:80") || !e.NAT.DstSet {
		t.Fatalf("NAT = %+v", e.NAT)
	}
	wantReply := conntrack.Tuple{Src: a("10.0.0.2"), Dst: a("192.0.2.10"), SPort: 80, DPort: 50000, Proto: 6}
	if e.KeyReply != wantReply {
		t.Fatalf("KeyReply = %+v, want %+v", e.KeyReply, wantReply)
	}
	if st := n.Stats(); st.DNATAllocs != 1 {
		t.Fatalf("DNATAllocs = %d", st.DNATAllocs)
	}

	fwd := buildTCP(ap("192.0.2.10:50000"), ap("203.0.113.1:8080"), 0x02, []byte("hello"))
	info := mustParse(t, fwd)
	if err := n.RewriteForward(e, fwd, &info); err != nil {
		t.Fatalf("RewriteForward: %v", err)
	}
	if info.Src != a("192.0.2.10") || info.Dst != a("10.0.0.2") || !ip.ValidateChecksum(fwd.Bytes(), info) {
		t.Fatalf("forward header = %+v checksum=%v", info, ip.ValidateChecksum(fwd.Bytes(), info))
	}
	if sp, dp, ok := l4Ports(fwd.Bytes(), &info); !ok || sp != 50000 || dp != 80 {
		t.Fatalf("forward ports = %d/%d ok=%v", sp, dp, ok)
	}
	l4 := fwd.Bytes()[info.L4Off : info.L4Off+info.L4Len]
	if ip.L4Checksum(info.Src, info.Dst, 6, l4) != 0 {
		t.Fatal("forward TCP checksum invalid")
	}

	reply := buildTCP(ap("10.0.0.2:80"), ap("192.0.2.10:50000"), 0x12, []byte("world"))
	rinfo := mustParse(t, reply)
	if err := n.RewriteReply(e, reply, &rinfo); err != nil {
		t.Fatalf("RewriteReply: %v", err)
	}
	if rinfo.Src != a("203.0.113.1") || rinfo.Dst != a("192.0.2.10") ||
		!ip.ValidateChecksum(reply.Bytes(), rinfo) {
		t.Fatalf("reply header = %+v checksum=%v", rinfo, ip.ValidateChecksum(reply.Bytes(), rinfo))
	}
	if sp, dp, ok := l4Ports(reply.Bytes(), &rinfo); !ok || sp != 8080 || dp != 50000 {
		t.Fatalf("reply ports = %d/%d ok=%v", sp, dp, ok)
	}
	rl4 := reply.Bytes()[rinfo.L4Off : rinfo.L4Off+rinfo.L4Len]
	if ip.L4Checksum(rinfo.Src, rinfo.Dst, 6, rl4) != 0 {
		t.Fatal("reply TCP checksum invalid")
	}
	if st := n.Stats(); st.Rewrites != 2 {
		t.Fatalf("Rewrites = %d, want 2", st.Rewrites)
	}

	// A disabled rule or wrong ingress interface must not match.
	n2 := New(Config{Enabled: true, DNAT: []DNATRule{{
		InIf: 1, Proto: 6, Dest: ap("203.0.113.1:8080"), To: ap("10.0.0.2:80"), Enabled: false,
	}}}, clk)
	e2 := newTestEntry(origTuple("192.0.2.10", "203.0.113.1", 50001, 8080, 6))
	if n2.ApplyDNAT(e2, 1) || n2.ApplyDNAT(e2, 2) {
		t.Fatal("disabled/wrong-if DNAT unexpectedly matched")
	}
}

func TestSNATUDPAndICMPRewriteChecksums(t *testing.T) {
	clk := clock.NewVirtualClock(1)
	n := New(Config{
		Enabled: true,
		SNAT: []SNATRule{{
			OutIf:  1,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     a("203.0.113.1"),
		}},
	}, clk)
	e := newTestEntry(origTuple("10.0.0.2", "198.51.100.2", 40000, 53, 17))
	if err := n.ApplySNAT(e, 1); err != nil {
		t.Fatal(err)
	}
	fwd := testutil.BuildIPv4UDP(ap("10.0.0.2:40000"), ap("198.51.100.2:53"), []byte("dns"))
	info := mustParse(t, fwd)
	if err := n.RewriteForward(e, fwd, &info); err != nil {
		t.Fatal(err)
	}
	if info.Src != a("203.0.113.1") || info.Dst != a("198.51.100.2") {
		t.Fatalf("SNAT UDP header = %+v", info)
	}
	if !ip.ValidateChecksum(fwd.Bytes(), info) {
		t.Fatal("SNAT UDP IPv4 header checksum invalid")
	}
	l4 := fwd.Bytes()[info.L4Off : info.L4Off+info.L4Len]
	if ip.L4Checksum(info.Src, info.Dst, 17, l4) != 0 {
		t.Fatal("SNAT UDP checksum invalid")
	}
	reply := testutil.BuildIPv4UDP(ap("198.51.100.2:53"), ap("203.0.113.1:40000"), []byte("ans"))
	rinfo := mustParse(t, reply)
	if err := n.RewriteReply(e, reply, &rinfo); err != nil {
		t.Fatal(err)
	}
	if rinfo.Src != a("198.51.100.2") || rinfo.Dst != a("10.0.0.2") {
		t.Fatalf("SNAT reply header = %+v", rinfo)
	}
	rl4 := reply.Bytes()[rinfo.L4Off : rinfo.L4Off+rinfo.L4Len]
	if ip.L4Checksum(rinfo.Src, rinfo.Dst, 17, rl4) != 0 || !ip.ValidateChecksum(reply.Bytes(), rinfo) {
		t.Fatal("SNAT reply checksum invalid")
	}

	// UDP zero checksum in IPv4 stays zero after rewriting addresses.
	zero := testutil.BuildIPv4UDP(ap("10.0.0.2:40001"), ap("198.51.100.2:53"), []byte("z"))
	zero.B[26], zero.B[27] = 0, 0
	ip.UpdateChecksum(zero.Bytes(), ip.Info{Version: ip.V4, IHL: 20})
	ze := newTestEntry(origTuple("10.0.0.2", "198.51.100.2", 40001, 53, 17))
	if err := n.ApplySNAT(ze, 1); err != nil {
		t.Fatal(err)
	}
	zinfo := mustParse(t, zero)
	if err := n.RewriteForward(ze, zero, &zinfo); err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint16(zero.Bytes()[26:28]) != 0 {
		t.Fatal("zero UDP checksum was not preserved")
	}

	// ICMP echo: only the source address changes; ICMP checksum stays valid.
	ie := newTestEntry(origTuple("10.0.0.2", "198.51.100.2", 0, 0, 1))
	if err := n.ApplySNAT(ie, 1); err != nil {
		t.Fatal(err)
	}
	icmpPkt := buildICMPEcho(a("10.0.0.2"), a("198.51.100.2"), 7, 1, []byte("ping"))
	iinfo := mustParse(t, icmpPkt)
	if err := n.RewriteForward(ie, icmpPkt, &iinfo); err != nil {
		t.Fatal(err)
	}
	if iinfo.Src != a("203.0.113.1") || iinfo.Dst != a("198.51.100.2") {
		t.Fatalf("ICMP SNAT header = %+v", iinfo)
	}
	msg := icmpPkt.Bytes()[iinfo.L4Off : iinfo.L4Off+iinfo.L4Len]
	if ip.Checksum(msg) != 0 || !ip.ValidateChecksum(icmpPkt.Bytes(), iinfo) {
		t.Fatal("ICMP SNAT checksum invalid")
	}
}

func TestRewriteHelpersRejectInvalidAndNoop(t *testing.T) {
	if err := RewriteForward(nil, nil, nil); err != ErrInvalid {
		t.Fatalf("RewriteForward(nil) = %v, want ErrInvalid", err)
	}
	if err := RewriteReply(nil, nil, nil); err != ErrInvalid {
		t.Fatalf("RewriteReply(nil) = %v, want ErrInvalid", err)
	}
	e := &conntrack.Entry{}
	b := &pkt.Buffer{B: make([]byte, 20), Len: 20}
	b.B[0] = 0x45
	info := &ip.Info{Version: ip.V4, IHL: 20}
	if err := RewriteForward(e, b, info); err != nil {
		t.Fatalf("no-op RewriteForward = %v", err)
	}
	if err := RewriteReply(e, b, info); err != nil {
		t.Fatalf("no-op RewriteReply = %v", err)
	}
	// A disabled translator never allocates or matches rules.
	n := New(Config{Enabled: false, SNAT: []SNATRule{{OutIf: 1, Source: netip.MustParsePrefix("10.0.0.0/24"), To: a("203.0.113.1")}}}, clock.NewVirtualClock(1))
	e2 := newTestEntry(origTuple("10.0.0.2", "198.51.100.2", 1, 2, 17))
	if err := n.ApplySNAT(e2, 1); err != nil || e2.NAT.SrcSet {
		t.Fatalf("disabled ApplySNAT = %v/%+v", err, e2.NAT)
	}
	if st := n.Stats(); st != (Stats{}) {
		t.Fatalf("disabled Stats = %+v", st)
	}
	_ = time.Second
}

func mustParse(t *testing.T, b *pkt.Buffer) ip.Info {
	t.Helper()
	info, err := ip.Parse(b.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	return info
}

func TestHairpinDNATWithSNATForwardReply(t *testing.T) {
	clk := clock.NewVirtualClock(1)
	rules := Config{
		Enabled: true,
		Hairpin: true,
		SNAT: []SNATRule{{
			OutIf:  0,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     a("10.0.0.1"),
		}},
		DNAT: []DNATRule{{
			InIf:    1,
			Proto:   17,
			Dest:    ap("203.0.113.1:8080"),
			To:      ap("10.0.0.3:80"),
			Enabled: true,
		}},
	}
	n := New(rules, clk)
	e := newTestEntry(origTuple("10.0.0.2", "203.0.113.1", 40000, 8080, 17))
	// Hairpin allows the internal client's packet arriving on tun0 to match
	// the DNAT rule published on tun1.
	if !n.ApplyDNAT(e, 0) {
		t.Fatal("hairpin ApplyDNAT on non-rule ingress did not match")
	}
	if err := n.ApplySNAT(e, 0); err != nil {
		t.Fatalf("hairpin ApplySNAT: %v", err)
	}
	if e.NAT.SrcXlate.String() != "10.0.0.1:40000" || !e.NAT.SrcSet {
		t.Fatalf("hairpin SrcXlate = %+v", e.NAT)
	}
	wantReply := conntrack.Tuple{
		Src: a("10.0.0.3"), Dst: a("10.0.0.1"), SPort: 80, DPort: 40000, Proto: 17,
	}
	if e.KeyReply != wantReply {
		t.Fatalf("hairpin KeyReply = %+v, want %+v", e.KeyReply, wantReply)
	}
	fwd := testutil.BuildIPv4UDP(ap("10.0.0.2:40000"), ap("203.0.113.1:8080"), []byte("in"))
	info := mustParse(t, fwd)
	if err := n.RewriteForward(e, fwd, &info); err != nil {
		t.Fatal(err)
	}
	if info.Src != a("10.0.0.1") || info.Dst != a("10.0.0.3") ||
		!ip.ValidateChecksum(fwd.Bytes(), info) {
		t.Fatalf("hairpin forward = %+v", info)
	}
	if sp, dp, ok := l4Ports(fwd.Bytes(), &info); !ok || sp != 40000 || dp != 80 {
		t.Fatalf("hairpin forward ports = %d/%d ok=%v", sp, dp, ok)
	}

	reply := testutil.BuildIPv4UDP(ap("10.0.0.3:80"), ap("10.0.0.1:40000"), []byte("out"))
	rinfo := mustParse(t, reply)
	if err := n.RewriteReply(e, reply, &rinfo); err != nil {
		t.Fatal(err)
	}
	if rinfo.Src != a("203.0.113.1") || rinfo.Dst != a("10.0.0.2") ||
		!ip.ValidateChecksum(reply.Bytes(), rinfo) {
		t.Fatalf("hairpin reply = %+v", rinfo)
	}
	if sp, dp, ok := l4Ports(reply.Bytes(), &rinfo); !ok || sp != 8080 || dp != 40000 {
		t.Fatalf("hairpin reply ports = %d/%d ok=%v", sp, dp, ok)
	}
	l4 := reply.Bytes()[rinfo.L4Off : rinfo.L4Off+rinfo.L4Len]
	if ip.L4Checksum(rinfo.Src, rinfo.Dst, 17, l4) != 0 {
		t.Fatal("hairpin reply UDP checksum invalid")
	}

	// With hairpin disabled the ingress interface must match the rule.
	off := rules
	off.Hairpin = false
	nOff := New(off, clk)
	e2 := newTestEntry(origTuple("10.0.0.2", "203.0.113.1", 40001, 8080, 17))
	if nOff.ApplyDNAT(e2, 0) {
		t.Fatal("non-hairpin DNAT matched on wrong ingress interface")
	}
}

func TestSNATICMPEchoIDRemapAndDistinctHosts(t *testing.T) {
	clk := clock.NewVirtualClock(1)
	n := New(Config{
		Enabled: true,
		SNAT: []SNATRule{{
			OutIf:  1,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     a("203.0.113.1"),
		}},
		PortMin: 40000,
		PortMax: 40010,
	}, clk)
	ct := conntrack.New(conntrack.Config{MaxEntries: 8, OnDelete: n.Release}, clk)
	defer ct.Close()

	e1 := newTestEntry(origTuple("10.0.0.2", "198.51.100.20", 111, 0, 1))
	e2 := newTestEntry(origTuple("10.0.0.3", "198.51.100.20", 222, 0, 1))
	if err := n.ApplySNAT(e1, 1); err != nil {
		t.Fatalf("ApplySNAT e1: %v", err)
	}
	if err := n.ApplySNAT(e2, 1); err != nil {
		t.Fatalf("ApplySNAT e2: %v", err)
	}
	id1, id2 := e1.NAT.SrcXlate.Port(), e2.NAT.SrcXlate.Port()
	if id1 < 40000 || id1 > 40010 || id2 < 40000 || id2 > 40010 || id1 == id2 {
		t.Fatalf("ICMP echo ids = %d/%d, want distinct values in [40000,40010]", id1, id2)
	}
	if err := ct.Create(e1, 1); err != nil {
		t.Fatal(err)
	}
	if err := ct.Create(e2, 1); err != nil {
		t.Fatal(err)
	}
	wantReply1 := conntrack.Tuple{
		Src: a("198.51.100.20"), Dst: a("203.0.113.1"), SPort: 0, DPort: id1, Proto: 1,
	}
	if e1.KeyReply != wantReply1 {
		t.Fatalf("e1 KeyReply = %+v, want %+v", e1.KeyReply, wantReply1)
	}
	if _, ok := ct.Lookup(wantReply1); !ok {
		t.Fatal("ICMP reply key did not resolve to entry")
	}

	req := buildICMPEcho(a("10.0.0.2"), a("198.51.100.20"), 111, 7, []byte("ping1"))
	info := mustParse(t, req)
	if err := n.RewriteForward(e1, req, &info); err != nil {
		t.Fatal(err)
	}
	if info.Src != a("203.0.113.1") {
		t.Fatalf("ICMP SNAT src = %s", info.Src)
	}
	if got, ok := icmpEchoID(req.Bytes(), &info, 8); !ok || got != id1 {
		t.Fatalf("forward echo id = %d ok=%v, want %d", got, ok, id1)
	}
	if !ip.ValidateChecksum(req.Bytes(), info) {
		t.Fatal("forward ICMP IPv4 checksum invalid")
	}
	msg := req.Bytes()[info.L4Off : info.L4Off+info.L4Len]
	if ip.Checksum(msg) != 0 {
		t.Fatal("forward ICMP checksum invalid")
	}

	reply := buildICMPEchoReply(a("198.51.100.20"), a("203.0.113.1"), id1, 7, []byte("ping1"))
	rinfo := mustParse(t, reply)
	if err := n.RewriteReply(e1, reply, &rinfo); err != nil {
		t.Fatal(err)
	}
	if rinfo.Src != a("198.51.100.20") || rinfo.Dst != a("10.0.0.2") {
		t.Fatalf("ICMP reply header = %+v", rinfo)
	}
	if got, ok := icmpEchoID(reply.Bytes(), &rinfo, 0); !ok || got != 111 {
		t.Fatalf("reply echo id = %d ok=%v, want 111", got, ok)
	}
	msg = reply.Bytes()[rinfo.L4Off : rinfo.L4Off+rinfo.L4Len]
	if ip.Checksum(msg) != 0 || !ip.ValidateChecksum(reply.Bytes(), rinfo) {
		t.Fatal("reply ICMP checksum invalid")
	}

	// Releasing both entries makes the ports reusable.
	ct.Delete(e1)
	ct.Delete(e2)
	e3 := newTestEntry(origTuple("10.0.0.4", "198.51.100.20", 333, 0, 1))
	if err := n.ApplySNAT(e3, 1); err != nil {
		t.Fatal(err)
	}
	if p := e3.NAT.SrcXlate.Port(); p < 40000 || p > 40010 {
		t.Fatalf("reused ICMP id = %d", p)
	}
}

func buildICMPEchoReply(src, dst netip.Addr, id, seq uint16, payload []byte) *pkt.Buffer {
	b := buildICMPEcho(src, dst, id, seq, payload)
	raw := b.Bytes()
	raw[20] = 0 // echo reply
	msg := raw[20:]
	if len(msg) >= 4 {
		msg[2], msg[3] = 0, 0
		binary.BigEndian.PutUint16(msg[2:4], ip.Checksum(msg))
	}
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	return b
}

func TestConcurrentSNATAllocateRelease(t *testing.T) {
	n := New(Config{
		Enabled: true,
		SNAT: []SNATRule{{
			OutIf:  1,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     a("203.0.113.1"),
		}},
		PortMin: 1024,
		PortMax: 65535,
	}, clock.NewVirtualClock(1))

	var wg sync.WaitGroup
	ready := make(chan struct{})
	errCh := make(chan error, 4)
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			<-ready
			for i := 0; i < 500; i++ {
				sp := uint16(1 + (g*500+i)%60000)
				e := newTestEntry(origTuple("10.0.0.2", "198.51.100.2", sp, 80, 17))
				if err := n.ApplySNAT(e, 1); err != nil {
					select {
					case errCh <- err:
					default:
					}
					return
				}
				if e.NAT.SrcXlate.Addr() != a("203.0.113.1") {
					select {
					case errCh <- ErrInvalid:
					default:
					}
					return
				}
				n.Release(e)
				n.Release(e)
			}
		}(g)
	}
	close(ready)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent ApplySNAT: %v", err)
	}
	if st := n.Stats(); st.SNATAllocs != 2000 || st.PortExhausted != 0 || st.SNATFailures != 0 {
		t.Fatalf("Stats = %+v, want 2000 allocations and no failures", st)
	}
	// All released mappings must be reusable.
	e := newTestEntry(origTuple("10.0.0.9", "198.51.100.2", 40000, 80, 17))
	if err := n.ApplySNAT(e, 1); err != nil {
		t.Fatalf("ApplySNAT after concurrent releases: %v", err)
	}
	if got := e.NAT.SrcXlate.Port(); got != 40000 {
		t.Fatalf("reused port = %d, want preferred 40000", got)
	}
}
