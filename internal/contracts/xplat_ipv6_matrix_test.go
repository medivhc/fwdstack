package contracts_test

// ICMPv6/UDPv6/TCPv6 cross-platform comparison matrix.
//
// The IPv4 matrix (`TestXplatProtocolMatrix`) compares normalized outcomes
// between the linux and darwin target profiles. IPv6 has a different transport
// checksum pseudo-header and a distinct ICMP echo type, so the same comparison
// is repeated here: every protocol has at least two cases, each case runs on
// every profile, and all signatures must be byte-identical. This is the IPv6
// counterpart of the macOS data-plane smoke matrix and keeps a host GOOS or
// headroom dependency from leaking into the v6 path unnoticed.
//
// P32 extends the comparison to the Android VpnService profile. Android, like
// darwin, receives whole IP packets with no virtio-net header, but it is a
// separate supported platform whose fd/transport path must not diverge. The
// matrix also pins the two checksum rules that differ from IPv4: an IPv6 UDP
// checksum of zero is illegal, and a TCP checksum is mandatory.
//
// Cases:
//
//	ICMPv6  echo-reply, checksum-rejected, packet-too-big,
//	        echo-behind-ext-chain, echo-reply-consumed, short-echo-rejected
//	UDPv6   datagram-roundtrip, bad-checksum-rejected, zero-checksum-rejected,
//	        bad-length-rejected, datagram-behind-ext-chain,
//	        zero-length-datagram, length-below-header-rejected
//	TCPv6   handshake-tuple, mss-segmentation, bad-checksum-rejected,
//	        handshake-behind-ext-chain, data-offset-rejected,
//	        fragment-direct-inject-rejected

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"testing"

	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/udp"
)

// xplatIPv6Targets adds the Android VpnService and Windows Wintun profiles to
// the shared linux/darwin buffer targets. Android hands whole IP packets to the
// data path from a VpnService fd and Wintun does the same from its session
// ring, so neither has a virtio-net header; keeping distinct target names
// makes a single-platform regression visible instead of being folded into the
// macOS signature.
var xplatIPv6Targets = append(
	append([]xplatTarget(nil), xplatTargets...),
	xplatTarget{name: "android", headroom: 0},
	xplatTarget{name: "windows", headroom: 0},
)

type xplatIPv6Case struct {
	name string
	run  func(t *testing.T, target xplatTarget) string
}

var xplatIPv6Matrix = []struct {
	protocol string
	cases    []xplatIPv6Case
}{
	{
		protocol: "ICMPv6",
		cases: []xplatIPv6Case{
			{name: "echo-reply", run: xplatMatrixICMPv6Echo},
			{name: "checksum-rejected", run: xplatMatrixICMPv6Checksum},
			{name: "packet-too-big", run: xplatMatrixICMPv6PacketTooBig},
			{name: "echo-behind-ext-chain", run: xplatMatrixICMPv6EchoExtChain},
			{name: "echo-reply-consumed", run: xplatMatrixICMPv6ReplyConsumed},
			{name: "short-echo-rejected", run: xplatMatrixICMPv6ShortEcho},
		},
	},
	{
		protocol: "UDPv6",
		cases: []xplatIPv6Case{
			{name: "datagram-roundtrip", run: xplatMatrixUDPv6Datagram},
			{name: "bad-checksum-rejected", run: xplatMatrixUDPv6Checksum},
			{name: "zero-checksum-rejected", run: xplatMatrixUDPv6ZeroChecksum},
			{name: "bad-length-rejected", run: xplatMatrixUDPv6BadLength},
			{name: "datagram-behind-ext-chain", run: xplatMatrixUDPv6ExtChain},
			{name: "zero-length-datagram", run: xplatMatrixUDPv6ZeroLength},
			{name: "length-below-header-rejected", run: xplatMatrixUDPv6ShortLength},
		},
	},
	{
		protocol: "TCPv6",
		cases: []xplatIPv6Case{
			{name: "handshake-tuple", run: xplatMatrixTCPv6Handshake},
			{name: "mss-segmentation", run: xplatMatrixTCPv6MSS},
			{name: "bad-checksum-rejected", run: xplatMatrixTCPv6Checksum},
			{name: "handshake-behind-ext-chain", run: xplatMatrixTCPv6ExtChain},
			{name: "data-offset-rejected", run: xplatMatrixTCPv6DataOffset},
			{name: "fragment-direct-inject-rejected", run: xplatMatrixTCPv6Fragment},
		},
	},
}

// TestXplatIPv6ProtocolMatrix runs each IPv6 case under linux, darwin, android
// and windows and requires every normalized outcome to match.
func TestXplatIPv6ProtocolMatrix(t *testing.T) {
	for _, group := range xplatIPv6Matrix {
		group := group
		t.Run(group.protocol, func(t *testing.T) {
			for _, tc := range group.cases {
				tc := tc
				t.Run(tc.name, func(t *testing.T) {
					sigs := make(map[string]string, len(xplatIPv6Targets))
					for _, target := range xplatIPv6Targets {
						target := target
						if ok := t.Run(target.name, func(t *testing.T) {
							sigs[target.name] = tc.run(t, target)
						}); !ok {
							return
						}
					}
					xplatCompareIPv6Signatures(t, sigs)
				})
			}
		})
	}
}

// xplatCompareIPv6Signatures requires all target signatures to be identical and
// logs the parity in the form smoke-xplat.sh can grep.
func xplatCompareIPv6Signatures(t *testing.T, sigs map[string]string) {
	t.Helper()
	names := make([]string, len(xplatIPv6Targets))
	for i, target := range xplatIPv6Targets {
		names[i] = target.name
	}
	base := names[0]
	want, ok := sigs[base]
	if !ok {
		t.Fatalf("%s signature missing", base)
	}
	for _, name := range names[1:] {
		if got := sigs[name]; got != want {
			t.Fatalf("platform outcomes differ:\n%s: %s\n%s: %s", base, want, name, got)
		}
	}
	t.Logf("%s: %s", strings.Join(names, " == "), want)
}

func xplatMatrixICMPv6Echo(t *testing.T, target xplatTarget) string {
	t.Helper()
	reqInfo, tx := xplatICMPv6Echo(t, target)
	if len(tx.packets) != 1 {
		t.Fatalf("[%s] echo request produced %d replies, want 1", target.name, len(tx.packets))
	}
	reply := tx.packets[0]
	info, err := ip.Parse(reply.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse reply: %v", target.name, err)
	}
	if info.Version != ip.V6 || info.Proto != 58 {
		t.Fatalf("[%s] reply family/protocol = v%d/%d, want v6/58", target.name, info.Version, info.Proto)
	}
	if info.Src != reqInfo.Dst || info.Dst != reqInfo.Src {
		t.Fatalf("[%s] reply tuple = %v -> %v, want %v -> %v",
			target.name, info.Src, info.Dst, reqInfo.Dst, reqInfo.Src)
	}
	msg := reply.Bytes()[info.L4Off : info.L4Off+info.L4Len]
	if len(msg) < 8 {
		t.Fatalf("[%s] reply ICMPv6 body = %d bytes, want at least 8", target.name, len(msg))
	}
	if msg[0] != 129 || msg[1] != 0 {
		t.Fatalf("[%s] reply type/code = %d/%d, want 129/0", target.name, msg[0], msg[1])
	}
	if ip.L4Checksum(info.Src, info.Dst, 58, msg) != 0 {
		t.Fatalf("[%s] reply ICMPv6 checksum does not validate", target.name)
	}
	id, seq := binary.BigEndian.Uint16(msg[4:6]), binary.BigEndian.Uint16(msg[6:8])
	if id != 0x6a6a || seq != 7 || !bytes.Equal(msg[8:], []byte("xplat-icmp6")) {
		t.Fatalf("[%s] reply id/seq/payload = %#x/%d/%q", target.name, id, seq, msg[8:])
	}
	return fmt.Sprintf("replies=1 type=%d code=%d src=%s dst=%s id=%#x seq=%d payload=%q",
		msg[0], msg[1], info.Src, info.Dst, id, seq, msg[8:])
}

func xplatMatrixICMPv6Checksum(t *testing.T, target xplatTarget) string {
	t.Helper()
	src := mustAddr(t, "2001:db8::10")
	dst := mustAddr(t, "2001:db8::1")
	l4 := icmpv6Echo(src, dst, 128, 0, 0x6b6b, 1, []byte("bad-icmp6"))
	l4[2] ^= 0xff // corrupt the ICMPv6 checksum

	in := xplatBuffer(buildIPv6Packet(src, dst, 58, l4).Bytes(), target.headroom)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	tx := &icmpTx{}
	handled, err := icmp.NewHandler(icmp.Config{}, tx).Handle(in, info, 1)
	if !handled || !errors.Is(err, icmp.ErrChecksum) {
		t.Fatalf("[%s] Handle = %v, %v; want true, ErrChecksum", target.name, handled, err)
	}
	if len(tx.packets) != 0 {
		t.Fatalf("[%s] bad checksum produced %d replies, want 0", target.name, len(tx.packets))
	}
	return fmt.Sprintf("handled=%t err=%v replies=0", handled, err)
}

func xplatMatrixICMPv6PacketTooBig(t *testing.T, target xplatTarget) string {
	t.Helper()
	src := mustAddrPort(t, "[2001:db8::10]:12345")
	dst := mustAddrPort(t, "[2001:db8::1]:443")
	orig := xplatBuffer(
		buildIPv6UDP(src, dst, []byte("xplat-ptb6")).Bytes(),
		target.headroom,
	)
	info, err := ip.Parse(orig.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	tx := &icmpTx{}
	if err := icmp.NewHandler(icmp.Config{}, tx).SendError(icmp.ErrFragNeeded, orig, info, 900); err != nil {
		t.Fatalf("[%s] SendError: %v", target.name, err)
	}
	if len(tx.packets) != 1 {
		t.Fatalf("[%s] packet-too-big produced %d packets, want 1", target.name, len(tx.packets))
	}
	reply := tx.packets[0]
	oi, err := ip.Parse(reply.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse reply: %v", target.name, err)
	}
	if oi.Version != ip.V6 || oi.Proto != 58 {
		t.Fatalf("[%s] reply family/protocol = v%d/%d, want v6/58", target.name, oi.Version, oi.Proto)
	}
	if oi.Src != info.Dst || oi.Dst != info.Src {
		t.Fatalf("[%s] reply tuple = %v -> %v, want %v -> %v",
			target.name, oi.Src, oi.Dst, info.Dst, info.Src)
	}
	msg := reply.Bytes()[oi.L4Off : oi.L4Off+oi.L4Len]
	if len(msg) < 8 || msg[0] != 2 || msg[1] != 0 {
		t.Fatalf("[%s] reply type/code = %d/%d, want 2/0", target.name, msg[0], msg[1])
	}
	mtu := binary.BigEndian.Uint32(msg[4:8])
	if mtu != 1280 {
		t.Fatalf("[%s] packet-too-big MTU = %d, want clamped 1280", target.name, mtu)
	}
	if ip.L4Checksum(oi.Src, oi.Dst, 58, msg) != 0 {
		t.Fatalf("[%s] reply ICMPv6 checksum does not validate", target.name)
	}
	wantQuote := orig.Bytes()[:info.IHL+8]
	if !bytes.Equal(msg[8:], wantQuote) {
		t.Fatalf("[%s] quoted bytes = %x, want %x", target.name, msg[8:], wantQuote)
	}
	return fmt.Sprintf("replies=1 type=%d code=%d mtu=%d quoted=%d src=%s dst=%s",
		msg[0], msg[1], mtu, len(msg)-8, oi.Src, oi.Dst)
}

func xplatMatrixUDPv6Datagram(t *testing.T, target xplatTarget) string {
	t.Helper()
	payload := []byte("xplat-matrix-udp6")
	local, remote, ep, tx := xplatUDPv6Flow(t, target, payload)

	buf := make([]byte, len(payload)+16)
	n, src, err := ep.ReadFrom(buf)
	if err != nil {
		t.Fatalf("[%s] ReadFrom: %v", target.name, err)
	}
	if n != len(payload) || !bytes.Equal(buf[:n], payload) {
		t.Fatalf("[%s] ReadFrom = %d bytes %q, want %d bytes %q",
			target.name, n, buf[:n], len(payload), payload)
	}
	if src != remote {
		t.Fatalf("[%s] ReadFrom source = %v, want %v", target.name, src, remote)
	}
	if got := ep.LocalAddr(); got != local {
		t.Fatalf("[%s] endpoint local addr = %v, want %v", target.name, got, local)
	}

	n, err = ep.WriteTo(payload, remote)
	if err != nil || n != len(payload) {
		t.Fatalf("[%s] WriteTo = %d, %v; want %d, nil", target.name, n, err, len(payload))
	}
	sent := tx.packets()
	if len(sent) != 1 {
		t.Fatalf("[%s] egress recorded %d datagrams, want 1", target.name, len(sent))
	}
	if !bytes.Equal(sent[0].payload, payload) || sent[0].src != local || sent[0].dst != remote {
		t.Fatalf("[%s] egress = %q %v -> %v, want %q %v -> %v",
			target.name, sent[0].payload, sent[0].src, sent[0].dst, payload, local, remote)
	}
	return fmt.Sprintf("payload=%q src=%s local=%s egress=1", payload, src, local)
}

func xplatMatrixUDPv6Checksum(t *testing.T, target xplatTarget) string {
	t.Helper()
	tx := &xplatUDPTx{}
	mux := udp.NewMux(udp.Config{}, tx)
	defer mux.Close()
	local := mustAddrPort(t, "[2001:db8::1]:5353")
	remote := mustAddrPort(t, "[2001:db8::10]:12345")
	if _, err := mux.Bind(local); err != nil {
		t.Fatalf("[%s] Bind: %v", target.name, err)
	}

	raw := buildIPv6UDP(remote, local, []byte("bad-udp6")).Bytes()
	raw = append([]byte(nil), raw...)
	raw[40+6] ^= 0xff // corrupt the UDP checksum
	in := xplatBuffer(raw, target.headroom)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	handled, err := mux.Deliver(in, info)
	if !handled || !errors.Is(err, udp.ErrChecksum) {
		t.Fatalf("[%s] Deliver = %v, %v; want true, ErrChecksum", target.name, handled, err)
	}
	if len(tx.packets()) != 0 {
		t.Fatalf("[%s] bad checksum produced %d egress packets", target.name, len(tx.packets()))
	}
	return fmt.Sprintf("handled=%t err=%v egress=0", handled, err)
}

func xplatMatrixUDPv6ZeroChecksum(t *testing.T, target xplatTarget) string {
	t.Helper()
	tx := &xplatUDPTx{}
	mux := udp.NewMux(udp.Config{}, tx)
	defer mux.Close()
	local := mustAddrPort(t, "[2001:db8::1]:5353")
	remote := mustAddrPort(t, "[2001:db8::10]:12345")
	if _, err := mux.Bind(local); err != nil {
		t.Fatalf("[%s] Bind: %v", target.name, err)
	}

	raw := buildIPv6UDP(remote, local, []byte("zero-udp6")).Bytes()
	raw = append([]byte(nil), raw...)
	raw[40+6], raw[40+7] = 0, 0 // IPv6 forbids the IPv4 "checksum not computed" value
	in := xplatBuffer(raw, target.headroom)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	handled, err := mux.Deliver(in, info)
	if !handled || !errors.Is(err, udp.ErrChecksum) {
		t.Fatalf("[%s] Deliver = %v, %v; want true, ErrChecksum", target.name, handled, err)
	}
	if len(tx.packets()) != 0 {
		t.Fatalf("[%s] zero checksum produced %d egress packets", target.name, len(tx.packets()))
	}
	return fmt.Sprintf("handled=%t err=%v egress=0", handled, err)
}

func xplatMatrixUDPv6BadLength(t *testing.T, target xplatTarget) string {
	t.Helper()
	tx := &xplatUDPTx{}
	mux := udp.NewMux(udp.Config{}, tx)
	defer mux.Close()
	local := mustAddrPort(t, "[2001:db8::1]:5353")
	remote := mustAddrPort(t, "[2001:db8::10]:12345")
	if _, err := mux.Bind(local); err != nil {
		t.Fatalf("[%s] Bind: %v", target.name, err)
	}

	raw := buildIPv6UDP(remote, local, []byte("bad-len-udp6")).Bytes()
	raw = append([]byte(nil), raw...)
	// A UDP length larger than the IPv6 payload is structurally invalid even
	// though the checksum was computed over the original datagram.
	binary.BigEndian.PutUint16(raw[40+4:40+6], uint16(len(raw)))
	in := xplatBuffer(raw, target.headroom)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	handled, err := mux.Deliver(in, info)
	if !handled || !errors.Is(err, udp.ErrMalformed) {
		t.Fatalf("[%s] Deliver = %v, %v; want true, ErrMalformed", target.name, handled, err)
	}
	if len(tx.packets()) != 0 {
		t.Fatalf("[%s] bad length produced %d egress packets", target.name, len(tx.packets()))
	}
	return fmt.Sprintf("handled=%t err=%v egress=0", handled, err)
}

// buildTCPv6 returns a complete IPv6/TCP packet with a valid pseudo-header
// checksum. The segment carries no options and no payload.
func buildTCPv6(src, dst netip.AddrPort, seq uint32, flags uint8, window uint16) []byte {
	tcp := make([]byte, 20)
	binary.BigEndian.PutUint16(tcp[0:2], src.Port())
	binary.BigEndian.PutUint16(tcp[2:4], dst.Port())
	binary.BigEndian.PutUint32(tcp[4:8], seq)
	tcp[12] = 5 << 4
	tcp[13] = flags
	binary.BigEndian.PutUint16(tcp[14:16], window)
	sum := ip.L4Checksum(src.Addr(), dst.Addr(), protoTCP, tcp)
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(tcp[16:18], sum)
	return buildIPv6Packet(src.Addr(), dst.Addr(), protoTCP, tcp).Bytes()
}

func xplatMatrixTCPv6Checksum(t *testing.T, target xplatTarget) string {
	t.Helper()
	raw := buildTCPv6(
		mustAddrPort(t, "[2001:db8::1]:40000"),
		mustAddrPort(t, "[2001:db8::2]:8080"),
		0x11223344, tcpFlagSYN, 64240,
	)
	raw[40+16] ^= 0xff // corrupt the TCP checksum field
	in := xplatBuffer(raw, target.headroom)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	if info.Version != ip.V6 || info.Proto != protoTCP {
		t.Fatalf("[%s] family/protocol = v%d/%d, want v6/6", target.name, info.Version, info.Proto)
	}
	stack := newXplatStack(t, nil)
	if err := stack.e.Inject(in); !errors.Is(err, native.ErrChecksum) {
		t.Fatalf("[%s] Inject corrupted TCPv6 = %v, want native.ErrChecksum", target.name, err)
	}
	return fmt.Sprintf("err=%v", native.ErrChecksum)
}

func xplatMatrixTCPv6Handshake(t *testing.T, target xplatTarget) string {
	t.Helper()
	local := mustAddrPort(t, "[2001:db8::1]:40000")
	remote := mustAddrPort(t, "[2001:db8::2]:8080")
	cli := newXplatStack(t, nil)
	srv := newXplatStack(t, nil)
	cc, sc := xplatEstablish(t, cli, srv, local, remote, target.headroom)

	if cc.LocalAddr() != local || cc.RemoteAddr() != remote {
		t.Fatalf("[%s] client tuple = %v -> %v, want %v -> %v",
			target.name, cc.LocalAddr(), cc.RemoteAddr(), local, remote)
	}
	if sc.LocalAddr() != remote || sc.RemoteAddr() != local {
		t.Fatalf("[%s] server tuple = %v -> %v, want %v -> %v",
			target.name, sc.LocalAddr(), sc.RemoteAddr(), remote, local)
	}
	cs, ss := cli.e.Stats(), srv.e.Stats()
	if cs.Dialed != 1 || cs.HandshakeErr != 0 || ss.Accepted != 1 || ss.HandshakeErr != 0 {
		t.Fatalf("[%s] stats client dialed/handshake=%d/%d server accepted/handshake=%d/%d",
			target.name, cs.Dialed, cs.HandshakeErr, ss.Accepted, ss.HandshakeErr)
	}
	return fmt.Sprintf("client=%s->%s server=%s->%s dialed=%d accepted=%d handshake_err=%d",
		cc.LocalAddr(), cc.RemoteAddr(), sc.LocalAddr(), sc.RemoteAddr(),
		cs.Dialed, ss.Accepted, cs.HandshakeErr+ss.HandshakeErr)
}

func xplatMatrixTCPv6MSS(t *testing.T, target xplatTarget) string {
	t.Helper()
	const mss = 64
	payload := bytes.Repeat([]byte("w"), 3*mss+5)
	cli := newXplatStack(t, func(c *native.Config) { c.MSS = mss })
	srv := newXplatStack(t, func(c *native.Config) { c.MSS = mss })
	cc, sc := xplatEstablish(
		t,
		cli,
		srv,
		mustAddrPort(t, "[2001:db8::1]:40000"),
		mustAddrPort(t, "[2001:db8::2]:8080"),
		target.headroom,
	)
	sizes := xplatTransfer(t, cli, srv, cc, sc, payload, target.headroom)
	total := 0
	for _, n := range sizes {
		if n <= 0 || n > mss {
			t.Fatalf("[%s] segment payload %d outside (0, %d]", target.name, n, mss)
		}
		total += n
	}
	if total != len(payload) {
		t.Fatalf("[%s] segmented %d bytes, want %d", target.name, total, len(payload))
	}
	sorted := append([]int(nil), sizes...)
	sort.Ints(sorted)
	return fmt.Sprintf("segments=%v bytes=%d", sorted, total)
}

// xplatWrapIPv6ExtChain inserts an extension-header chain directly after the
// fixed 40-byte IPv6 header. The transport checksum excludes extension
// headers, so wrapping a valid packet must not change its checksum.
func xplatWrapIPv6ExtChain(raw []byte, extTypes []uint8, extSizes []int) []byte {
	extra := 0
	for _, size := range extSizes {
		extra += size
	}
	out := make([]byte, len(raw)+extra)
	copy(out[:40], raw[:40])
	binary.BigEndian.PutUint16(out[4:6], binary.BigEndian.Uint16(raw[4:6])+uint16(extra))
	next := raw[6]
	out[6] = extTypes[0]
	off := 40
	for i := range extTypes {
		n := next
		if i+1 < len(extTypes) {
			n = extTypes[i+1]
		}
		out[off] = n
		if extTypes[i] == 51 {
			out[off+1] = uint8(extSizes[i]/4 - 2)
		} else {
			out[off+1] = uint8(extSizes[i]/8 - 1)
		}
		off += extSizes[i]
	}
	copy(out[40+extra:], raw[40:])
	return out
}

func xplatMatrixICMPv6EchoExtChain(t *testing.T, target xplatTarget) string {
	t.Helper()
	src := mustAddr(t, "2001:db8::10")
	dst := mustAddr(t, "2001:db8::1")
	inner := buildIPv6Packet(src, dst, 58,
		icmpv6Echo(src, dst, 128, 0, 0x6c6c, 9, []byte("ext-icmp6"))).Bytes()
	raw := xplatWrapIPv6ExtChain(inner, []uint8{0, 60}, []int{8, 8})
	in := xplatBuffer(raw, target.headroom)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	if info.Proto != 58 || info.L4Off != 56 {
		t.Fatalf("[%s] request proto/L4Off = %d/%d, want 58/56", target.name, info.Proto, info.L4Off)
	}
	tx := &icmpTx{}
	handled, err := icmp.NewHandler(icmp.Config{}, tx).Handle(in, info, 1)
	if !handled || err != nil {
		t.Fatalf("[%s] Handle = %v, %v; want true, nil", target.name, handled, err)
	}
	if len(tx.packets) != 1 {
		t.Fatalf("[%s] echo behind chain produced %d replies, want 1", target.name, len(tx.packets))
	}
	reply := tx.packets[0]
	ri, err := ip.Parse(reply.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse reply: %v", target.name, err)
	}
	msg := reply.Bytes()[ri.L4Off : ri.L4Off+ri.L4Len]
	if ri.Proto != 58 || len(msg) < 8 || msg[0] != 129 {
		t.Fatalf("[%s] reply proto/type = %d/%d, want 58/129", target.name, ri.Proto, msg[0])
	}
	id, seq := binary.BigEndian.Uint16(msg[4:6]), binary.BigEndian.Uint16(msg[6:8])
	if id != 0x6c6c || seq != 9 {
		t.Fatalf("[%s] reply id/seq = %#x/%d, want 0x6c6c/9", target.name, id, seq)
	}
	if !bytes.Equal(msg[8:], []byte("ext-icmp6")) {
		t.Fatalf("[%s] reply payload = %q, want %q", target.name, msg[8:], "ext-icmp6")
	}
	if ip.L4Checksum(ri.Src, ri.Dst, 58, msg) != 0 {
		t.Fatalf("[%s] reply ICMPv6 checksum does not validate", target.name)
	}
	return fmt.Sprintf("l4off=%d replies=1 type=%d id=%#x seq=%d payload=%q",
		info.L4Off, msg[0], id, seq, msg[8:])
}

func xplatMatrixUDPv6ExtChain(t *testing.T, target xplatTarget) string {
	t.Helper()
	payload := []byte("xplat-ext-udp6")
	tx := &xplatUDPTx{}
	mux := udp.NewMux(udp.Config{}, tx)
	defer mux.Close()
	local := mustAddrPort(t, "[2001:db8::1]:5353")
	remote := mustAddrPort(t, "[2001:db8::10]:12345")
	ep, err := mux.Bind(local)
	if err != nil {
		t.Fatalf("[%s] Bind: %v", target.name, err)
	}

	inner := buildIPv6UDP(remote, local, payload).Bytes()
	raw := xplatWrapIPv6ExtChain(inner, []uint8{0, 60}, []int{8, 8})
	in := xplatBuffer(raw, target.headroom)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	if info.Proto != protoUDP || info.L4Off != 56 {
		t.Fatalf("[%s] datagram proto/L4Off = %d/%d, want 17/56", target.name, info.Proto, info.L4Off)
	}
	handled, err := mux.Deliver(in, info)
	if !handled || err != nil {
		t.Fatalf("[%s] Deliver = %v, %v; want true, nil", target.name, handled, err)
	}
	buf := make([]byte, len(payload)+16)
	n, src, err := ep.ReadFrom(buf)
	if err != nil {
		t.Fatalf("[%s] ReadFrom: %v", target.name, err)
	}
	if n != len(payload) || !bytes.Equal(buf[:n], payload) || src != remote {
		t.Fatalf("[%s] ReadFrom = %d %q from %v, want %d %q from %v",
			target.name, n, buf[:n], src, len(payload), payload, remote)
	}
	if n, err := ep.WriteTo(payload, remote); err != nil || n != len(payload) {
		t.Fatalf("[%s] WriteTo = %d, %v; want %d, nil", target.name, n, err, len(payload))
	}
	sent := tx.packets()
	if len(sent) != 1 || !bytes.Equal(sent[0].payload, payload) {
		t.Fatalf("[%s] egress = %d datagrams, want 1 carrying %q", target.name, len(sent), payload)
	}
	return fmt.Sprintf("payload=%q src=%s l4off=%d egress=1", payload, src, info.L4Off)
}

func xplatMatrixTCPv6ExtChain(t *testing.T, target xplatTarget) string {
	t.Helper()
	inject := func(tb testing.TB, b *pkt.Buffer, dst *native.Engine) {
		tb.Helper()
		raw := xplatWrapIPv6ExtChain(b.Bytes(), []uint8{60}, []int{8})
		in := xplatBuffer(raw, target.headroom)
		info, err := ip.Parse(in.Bytes())
		if err != nil {
			tb.Fatalf("[%s] ip.Parse wrapped TCP: %v", target.name, err)
		}
		if info.Proto != protoTCP || info.L4Off != 48 {
			tb.Fatalf("[%s] wrapped TCP proto/L4Off = %d/%d, want 6/48",
				target.name, info.Proto, info.L4Off)
		}
		if err := dst.Inject(in); err != nil &&
			!errors.Is(err, native.ErrNoConn) && !errors.Is(err, native.ErrClosed) {
			tb.Errorf("[%s] Inject wrapped TCP: %v", target.name, err)
		}
	}

	local := mustAddrPort(t, "[2001:db8::1]:40000")
	remote := mustAddrPort(t, "[2001:db8::2]:8080")
	cli := newXplatStack(t, nil)
	srv := newXplatStack(t, nil)
	cc, sc := xplatEstablishWith(t, cli, srv, local, remote, inject)

	if cc.LocalAddr() != local || cc.RemoteAddr() != remote {
		t.Fatalf("[%s] client tuple = %v -> %v, want %v -> %v",
			target.name, cc.LocalAddr(), cc.RemoteAddr(), local, remote)
	}
	if sc.LocalAddr() != remote || sc.RemoteAddr() != local {
		t.Fatalf("[%s] server tuple = %v -> %v, want %v -> %v",
			target.name, sc.LocalAddr(), sc.RemoteAddr(), remote, local)
	}
	cs, ss := cli.e.Stats(), srv.e.Stats()
	if cs.Dialed != 1 || cs.HandshakeErr != 0 || ss.Accepted != 1 || ss.HandshakeErr != 0 {
		t.Fatalf("[%s] stats client dialed/handshake=%d/%d server accepted/handshake=%d/%d",
			target.name, cs.Dialed, cs.HandshakeErr, ss.Accepted, ss.HandshakeErr)
	}
	return fmt.Sprintf("l4off=48 client=%s->%s server=%s->%s dialed=1 accepted=1",
		cc.LocalAddr(), cc.RemoteAddr(), sc.LocalAddr(), sc.RemoteAddr())
}

func xplatMatrixICMPv6ReplyConsumed(t *testing.T, target xplatTarget) string {
	t.Helper()
	src := mustAddr(t, "2001:db8::10")
	dst := mustAddr(t, "2001:db8::1")
	in := xplatBuffer(
		buildIPv6Packet(src, dst, 58,
			icmpv6Echo(src, dst, 129, 0, 0x7a7a, 3, []byte("not-a-request"))).Bytes(),
		target.headroom,
	)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	tx := &icmpTx{}
	handled, err := icmp.NewHandler(icmp.Config{}, tx).Handle(in, info, 1)
	if !handled || err != nil {
		t.Fatalf("[%s] Handle = %v, %v; want true, nil", target.name, handled, err)
	}
	if len(tx.packets) != 0 {
		t.Fatalf("[%s] inbound echo reply produced %d packets, want 0", target.name, len(tx.packets))
	}
	return "handled=true type=129 replies=0"
}

func xplatMatrixICMPv6ShortEcho(t *testing.T, target xplatTarget) string {
	t.Helper()
	src := mustAddr(t, "2001:db8::10")
	dst := mustAddr(t, "2001:db8::1")
	// Four bytes is shorter than the fixed ICMPv6 header; the handler must
	// consume the packet but report ErrMalformed instead of echoing.
	in := xplatBuffer(
		buildIPv6Packet(src, dst, 58, []byte{128, 0, 0, 0}).Bytes(),
		target.headroom,
	)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	if info.L4Len != 4 {
		t.Fatalf("[%s] L4Len = %d, want 4", target.name, info.L4Len)
	}
	tx := &icmpTx{}
	handled, err := icmp.NewHandler(icmp.Config{}, tx).Handle(in, info, 1)
	if !handled || !errors.Is(err, icmp.ErrMalformed) {
		t.Fatalf("[%s] Handle = %v, %v; want true, ErrMalformed", target.name, handled, err)
	}
	if len(tx.packets) != 0 {
		t.Fatalf("[%s] short echo produced %d packets, want 0", target.name, len(tx.packets))
	}
	return fmt.Sprintf("handled=%t err=%v replies=0", handled, err)
}

func xplatMatrixUDPv6ZeroLength(t *testing.T, target xplatTarget) string {
	t.Helper()
	tx := &xplatUDPTx{}
	mux := udp.NewMux(udp.Config{}, tx)
	defer mux.Close()
	local := mustAddrPort(t, "[2001:db8::1]:5353")
	remote := mustAddrPort(t, "[2001:db8::10]:12345")
	ep, err := mux.Bind(local)
	if err != nil {
		t.Fatalf("[%s] Bind: %v", target.name, err)
	}

	in := xplatBuffer(buildIPv6UDP(remote, local, nil).Bytes(), target.headroom)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	if info.L4Len != 8 {
		t.Fatalf("[%s] L4Len = %d, want header-only 8", target.name, info.L4Len)
	}
	handled, err := mux.Deliver(in, info)
	if !handled || err != nil {
		t.Fatalf("[%s] Deliver = %v, %v; want true, nil", target.name, handled, err)
	}
	buf := make([]byte, 8)
	n, src, err := ep.ReadFrom(buf)
	if err != nil || n != 0 || src != remote {
		t.Fatalf("[%s] ReadFrom = %d from %v, %v; want 0 from %v", target.name, n, src, err, remote)
	}
	if n, err := ep.WriteTo(nil, remote); err != nil || n != 0 {
		t.Fatalf("[%s] WriteTo nil = %d, %v; want 0, nil", target.name, n, err)
	}
	sent := tx.packets()
	if len(sent) != 1 || len(sent[0].payload) != 0 {
		t.Fatalf("[%s] egress = %d datagrams, want 1 carrying 0 bytes", target.name, len(sent))
	}
	return fmt.Sprintf("l4len=8 payload=0 src=%s egress=1", src)
}

func xplatMatrixUDPv6ShortLength(t *testing.T, target xplatTarget) string {
	t.Helper()
	tx := &xplatUDPTx{}
	mux := udp.NewMux(udp.Config{}, tx)
	defer mux.Close()
	local := mustAddrPort(t, "[2001:db8::1]:5353")
	remote := mustAddrPort(t, "[2001:db8::10]:12345")
	if _, err := mux.Bind(local); err != nil {
		t.Fatalf("[%s] Bind: %v", target.name, err)
	}

	raw := buildIPv6UDP(remote, local, []byte("short-udp6")).Bytes()
	raw = append([]byte(nil), raw...)
	binary.BigEndian.PutUint16(raw[44:46], 7) // smaller than the 8-byte header
	in := xplatBuffer(raw, target.headroom)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	handled, err := mux.Deliver(in, info)
	if !handled || !errors.Is(err, udp.ErrMalformed) {
		t.Fatalf("[%s] Deliver = %v, %v; want true, ErrMalformed", target.name, handled, err)
	}
	if len(tx.packets()) != 0 {
		t.Fatalf("[%s] short length produced %d egress packets", target.name, len(tx.packets()))
	}
	return fmt.Sprintf("handled=%t err=%v egress=0", handled, err)
}

func xplatMatrixTCPv6DataOffset(t *testing.T, target xplatTarget) string {
	t.Helper()
	src := mustAddrPort(t, "[2001:db8::1]:40000")
	dst := mustAddrPort(t, "[2001:db8::2]:8080")
	raw := buildTCPv6(src, dst, 0x11223344, tcpFlagSYN, 64240)
	raw[52] = 4 << 4 // data offset 4, below the 5-word minimum
	sum := ip.L4Checksum(src.Addr(), dst.Addr(), protoTCP, raw[40:])
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(raw[56:58], sum)

	in := xplatBuffer(raw, target.headroom)
	if _, err := ip.Parse(in.Bytes()); err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	stack := newXplatStack(t, nil)
	if err := stack.e.Inject(in); !errors.Is(err, native.ErrMalformed) {
		t.Fatalf("[%s] Inject offset-4 TCP = %v, want native.ErrMalformed", target.name, err)
	}
	return fmt.Sprintf("err=%v", native.ErrMalformed)
}

func xplatMatrixTCPv6Fragment(t *testing.T, target xplatTarget) string {
	t.Helper()
	src := mustAddrPort(t, "[2001:db8::1]:40000")
	dst := mustAddrPort(t, "[2001:db8::2]:8080")
	full := buildTCPv6(src, dst, 0x11223344, tcpFlagSYN, 64240)
	raw := buildIPv6Fragment(src.Addr(), dst.Addr(), 0, true, 0xfeedface, full[40:])
	raw[40] = protoTCP // fragment header next-header points at TCP

	in := xplatBuffer(raw, target.headroom)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	if !info.IsFrag || !info.MoreFrag || info.FragOff != 0 {
		t.Fatalf("[%s] fragment info = %+v, want first fragment", target.name, info)
	}
	stack := newXplatStack(t, nil)
	if err := stack.e.Inject(in); !errors.Is(err, native.ErrFragment) {
		t.Fatalf("[%s] Inject fragment = %v, want native.ErrFragment", target.name, err)
	}
	return fmt.Sprintf("is_frag=%t err=%v", info.IsFrag, native.ErrFragment)
}
