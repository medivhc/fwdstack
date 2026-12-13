package contracts_test

// ICMPv6/UDPv6/TCPv6 cross-platform comparison matrix.
//
// The IPv4 matrix (`TestXplatProtocolMatrix`) compares normalized outcomes
// between the linux and darwin target profiles. IPv6 has a different transport
// checksum pseudo-header and a distinct ICMP echo type, so the same comparison
// is repeated here: every protocol has at least two cases, each case runs on
// both profiles, and the two signatures must be byte-identical. This is the
// IPv6 counterpart of the macOS data-plane smoke matrix and keeps a host GOOS
// or headroom dependency from leaking into the v6 path unnoticed.
//
// Cases:
//
//	ICMPv6  echo-reply, checksum-rejected
//	UDPv6   datagram-roundtrip, bad-checksum-rejected
//	TCPv6   handshake-tuple, mss-segmentation

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"testing"

	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/udp"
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
		},
	},
	{
		protocol: "UDPv6",
		cases: []xplatIPv6Case{
			{name: "datagram-roundtrip", run: xplatMatrixUDPv6Datagram},
			{name: "bad-checksum-rejected", run: xplatMatrixUDPv6Checksum},
		},
	},
	{
		protocol: "TCPv6",
		cases: []xplatIPv6Case{
			{name: "handshake-tuple", run: xplatMatrixTCPv6Handshake},
			{name: "mss-segmentation", run: xplatMatrixTCPv6MSS},
		},
	},
}

// TestXplatIPv6ProtocolMatrix runs each IPv6 case under both targets and
// requires the normalized outcomes to match.
func TestXplatIPv6ProtocolMatrix(t *testing.T) {
	for _, group := range xplatIPv6Matrix {
		group := group
		t.Run(group.protocol, func(t *testing.T) {
			for _, tc := range group.cases {
				tc := tc
				t.Run(tc.name, func(t *testing.T) {
					sigs := make(map[string]string, len(xplatTargets))
					for _, target := range xplatTargets {
						target := target
						if ok := t.Run(target.name, func(t *testing.T) {
							sigs[target.name] = tc.run(t, target)
						}); !ok {
							return
						}
					}
					if sigs["linux"] != sigs["darwin"] {
						t.Fatalf("platform outcomes differ:\nlinux:  %s\ndarwin: %s",
							sigs["linux"], sigs["darwin"])
					}
					t.Logf("linux == darwin: %s", sigs["linux"])
				})
			}
		})
	}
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
