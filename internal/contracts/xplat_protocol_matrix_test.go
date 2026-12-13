package contracts_test

// ICMP/UDP/TCP cross-platform comparison matrix.
//
// Every protocol below has at least two independent comparison cases. Each
// case runs against both target profiles (linux with 10 B virtio-net headroom,
// darwin without it) and produces a normalized signature; the two signatures
// must be byte-identical. This catches a data-path dependency on the host GOOS
// or on buffer headroom, not just a missing assertion on one platform.
//
// The matrix is also a release smoke condition: scripts/smoke-xplat.sh requires
// at least two leaf passes per protocol.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"testing"

	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/testutil"
	"github.com/medivhc/fwdstack/internal/udp"
)

type xplatProtocolCase struct {
	name string
	run  func(t *testing.T, target xplatTarget) string
}

var xplatProtocolMatrix = []struct {
	protocol string
	cases    []xplatProtocolCase
}{
	{
		protocol: "ICMP",
		cases: []xplatProtocolCase{
			{name: "echo-reply", run: xplatMatrixICMPEcho},
			{name: "fragment-reassembly", run: xplatMatrixICMPFragment},
		},
	},
	{
		protocol: "UDP",
		cases: []xplatProtocolCase{
			{name: "datagram-roundtrip", run: xplatMatrixUDPDatagram},
			{name: "malformed-length-rejected", run: xplatMatrixUDPMalformed},
			{name: "ip-padding-ignored", run: xplatMatrixUDPPadding},
		},
	},
	{
		protocol: "TCP",
		cases: []xplatProtocolCase{
			{name: "handshake-tuple", run: xplatMatrixTCPHandshake},
			{name: "mss-segmentation", run: xplatMatrixTCPMSS},
		},
	},
}

// TestXplatProtocolMatrix runs each protocol case under both targets and
// requires the normalized outcomes to match.
func TestXplatProtocolMatrix(t *testing.T) {
	for _, group := range xplatProtocolMatrix {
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

func xplatMatrixICMPEcho(t *testing.T, target xplatTarget) string {
	t.Helper()
	reqInfo, tx := xplatICMPEcho(t, target)
	if len(tx.packets) != 1 {
		t.Fatalf("[%s] echo request produced %d replies, want 1", target.name, len(tx.packets))
	}
	reply := tx.packets[0]
	info, err := ip.Parse(reply.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse reply: %v", target.name, err)
	}
	if info.Version != ip.V4 || info.Proto != 1 {
		t.Fatalf("[%s] reply family/protocol = v%d/%d, want v4/1", target.name, info.Version, info.Proto)
	}
	if info.Src != reqInfo.Dst || info.Dst != reqInfo.Src {
		t.Fatalf("[%s] reply tuple = %v -> %v, want %v -> %v",
			target.name, info.Src, info.Dst, reqInfo.Dst, reqInfo.Src)
	}
	msg := reply.Bytes()[info.L4Off : info.L4Off+info.L4Len]
	if len(msg) < 8 {
		t.Fatalf("[%s] reply ICMP body = %d bytes, want at least 8", target.name, len(msg))
	}
	if msg[0] != 0 || msg[1] != 0 {
		t.Fatalf("[%s] reply type/code = %d/%d, want 0/0", target.name, msg[0], msg[1])
	}
	if ip.Checksum(msg) != 0 {
		t.Fatalf("[%s] reply ICMP checksum does not validate", target.name)
	}
	id, seq := binary.BigEndian.Uint16(msg[4:6]), binary.BigEndian.Uint16(msg[6:8])
	if id != 0x7a7a || seq != 9 {
		t.Fatalf("[%s] reply id/seq = %#x/%d, want 0x7a7a/9", target.name, id, seq)
	}
	if !bytes.Equal(msg[8:], []byte("xplat-icmp")) {
		t.Fatalf("[%s] reply payload = %q, want %q", target.name, msg[8:], "xplat-icmp")
	}
	return fmt.Sprintf("replies=1 type=%d code=%d src=%s dst=%s id=%#x seq=%d payload=%q",
		msg[0], msg[1], info.Src, info.Dst, id, seq, msg[8:])
}

func xplatMatrixICMPFragment(t *testing.T, target xplatTarget) string {
	t.Helper()
	src := mustAddrPort(t, "198.51.100.10:1000")
	dst := mustAddrPort(t, "192.0.2.1:2000")
	payload := []byte("0123456789abcdef")
	full := buildIPv4Packet(
		src.Addr(),
		dst.Addr(),
		1,
		icmpv4Echo(8, 0, 0x4444, 4, payload),
	)
	fragments := fragmentIPv4(t, full.Bytes(), []fragChunk{
		{offset: 0, n: 16, more: true},
		{offset: 16, n: len(full.Bytes()) - 20 - 16, more: false},
	})

	pool := pkt.NewPool(512)
	r := ip.NewReassemblerWithPool(pool)
	var complete *pkt.Buffer
	for i, idx := range []int{1, 0} { // feed out of order
		raw := fragments[idx]
		b := pool.Get()
		copy(b.B[target.headroom:], raw)
		b.Off = target.headroom
		b.Len = len(raw)
		info, err := ip.Parse(b.Bytes())
		if err != nil {
			t.Fatalf("[%s] ip.Parse fragment %d: %v", target.name, idx, err)
		}
		out, done, err := r.Feed(info, b, int64(i+1))
		if err != nil {
			t.Fatalf("[%s] Feed fragment %d: %v", target.name, idx, err)
		}
		if done {
			if complete != nil {
				t.Fatalf("[%s] reassembler completed twice", target.name)
			}
			complete = out
		}
	}
	if complete == nil {
		t.Fatalf("[%s] reassembler did not complete the datagram", target.name)
	}
	info, err := ip.Parse(complete.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse reassembled: %v", target.name, err)
	}
	if info.IsFrag || info.L4Len != 8+len(payload) || !ip.ValidateChecksum(complete.Bytes(), info) {
		t.Fatalf("[%s] reassembled packet info = %+v", target.name, info)
	}

	tx := &icmpTx{}
	handled, err := icmp.NewHandler(icmp.Config{}, tx).Handle(complete, info, 2)
	if !handled || err != nil {
		t.Fatalf("[%s] Handle(reassembled) = %v, %v; want true, nil", target.name, handled, err)
	}
	pool.Put(complete)
	if outstanding := pool.Outstanding(); outstanding != 0 {
		t.Fatalf("[%s] pool outstanding = %d, want 0", target.name, outstanding)
	}
	if len(tx.packets) != 1 {
		t.Fatalf("[%s] reassembled echo produced %d replies, want 1", target.name, len(tx.packets))
	}
	reply := tx.packets[0]
	ri, err := ip.Parse(reply.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse reply: %v", target.name, err)
	}
	msg := reply.Bytes()[ri.L4Off : ri.L4Off+ri.L4Len]
	if ri.Src != dst.Addr() || ri.Dst != src.Addr() || ri.Proto != 1 {
		t.Fatalf("[%s] reply tuple = %v -> %v proto %d", target.name, ri.Src, ri.Dst, ri.Proto)
	}
	if msg[0] != 0 || msg[1] != 0 || ip.Checksum(msg) != 0 {
		t.Fatalf("[%s] reply type/code/checksum = %d/%d/%#x", target.name, msg[0], msg[1], ip.Checksum(msg))
	}
	id, seq := binary.BigEndian.Uint16(msg[4:6]), binary.BigEndian.Uint16(msg[6:8])
	if id != 0x4444 || seq != 4 || !bytes.Equal(msg[8:], payload) {
		t.Fatalf("[%s] reply id/seq/payload = %#x/%d/%q", target.name, id, seq, msg[8:])
	}
	return fmt.Sprintf("fragments=2 replies=1 type=%d code=%d src=%s dst=%s id=%#x seq=%d payload=%q",
		msg[0], msg[1], ri.Src, ri.Dst, id, seq, msg[8:])
}

func xplatMatrixUDPDatagram(t *testing.T, target xplatTarget) string {
	t.Helper()
	payload := []byte("xplat-matrix-udp")
	local, remote, ep, tx := xplatUDPFlow(t, target, payload)

	buf := make([]byte, len(payload)+8)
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

func xplatMatrixUDPMalformed(t *testing.T, target xplatTarget) string {
	t.Helper()
	tx := &xplatUDPTx{}
	mux := udp.NewMux(udp.Config{}, tx)
	defer mux.Close()
	local := mustAddrPort(t, "192.0.2.1:5353")
	if _, err := mux.Bind(local); err != nil {
		t.Fatalf("[%s] Bind: %v", target.name, err)
	}
	in := xplatBuffer(testutil.BuildIPv4UDP(
		mustAddrPort(t, "198.51.100.10:12345"),
		local,
		[]byte("short"),
	).Bytes(), target.headroom)
	// Claim the maximum UDP length while the enclosing IPv4 packet stays small.
	in.B[in.Off+24], in.B[in.Off+25] = 0xff, 0xff
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	handled, err := mux.Deliver(in, info)
	if !handled || !errors.Is(err, udp.ErrMalformed) {
		t.Fatalf("[%s] Deliver = %v, %v; want true, ErrMalformed", target.name, handled, err)
	}
	if len(tx.packets()) != 0 {
		t.Fatalf("[%s] malformed datagram produced %d egress packets", target.name, len(tx.packets()))
	}
	return fmt.Sprintf("handled=%t err=%v egress=0", handled, err)
}

// xplatMatrixUDPPadding pins the UDP length field as the authoritative
// datagram boundary. Bytes appended after the UDP datagram are part of the IP
// payload, but they must be neither delivered to the endpoint nor included in
// checksum validation; the IPv4 total length is updated so the packet itself
// stays structurally valid.
func xplatMatrixUDPPadding(t *testing.T, target xplatTarget) string {
	t.Helper()
	tx := &xplatUDPTx{}
	mux := udp.NewMux(udp.Config{}, tx)
	defer mux.Close()

	local := mustAddrPort(t, "192.0.2.1:5353")
	remote := mustAddrPort(t, "198.51.100.10:12345")
	ep, err := mux.Bind(local)
	if err != nil {
		t.Fatalf("[%s] Bind: %v", target.name, err)
	}

	payload := []byte("udp-length-is-authoritative")
	base := testutil.BuildIPv4UDP(remote, local, payload)
	padding := []byte{0xde, 0xad, 0xbe, 0xef, 0x00, 0x11}
	raw := append(append([]byte(nil), base.Bytes()...), padding...)
	binary.BigEndian.PutUint16(raw[2:4], uint16(len(raw)))
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	in := xplatBuffer(raw, target.headroom)

	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("[%s] ip.Parse: %v", target.name, err)
	}
	if want := 8 + len(payload) + len(padding); info.L4Len != want {
		t.Fatalf("[%s] parser L4Len = %d, want %d (UDP datagram plus IP padding)",
			target.name, info.L4Len, want)
	}
	handled, err := mux.Deliver(in, info)
	if !handled || err != nil {
		t.Fatalf("[%s] Deliver = %v, %v; want true, nil", target.name, handled, err)
	}

	buf := make([]byte, len(payload)+len(padding))
	n, src, err := ep.ReadFrom(buf)
	if err != nil {
		t.Fatalf("[%s] ReadFrom: %v", target.name, err)
	}
	if n != len(payload) || !bytes.Equal(buf[:n], payload) {
		t.Fatalf("[%s] ReadFrom = %d bytes %q, want %d bytes %q (padding must be ignored)",
			target.name, n, buf[:n], len(payload), payload)
	}
	if src != remote {
		t.Fatalf("[%s] ReadFrom source = %v, want %v", target.name, src, remote)
	}
	if len(tx.packets()) != 0 {
		t.Fatalf("[%s] padded delivery produced %d egress packets", target.name, len(tx.packets()))
	}

	return fmt.Sprintf("payload=%q ip-l4=%d padding=%d delivered=%d",
		payload, info.L4Len, len(padding), n)
}

func xplatMatrixTCPHandshake(t *testing.T, target xplatTarget) string {
	t.Helper()
	local := mustAddrPort(t, "10.0.2.1:40000")
	remote := mustAddrPort(t, "10.0.2.2:8080")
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

func xplatMatrixTCPMSS(t *testing.T, target xplatTarget) string {
	t.Helper()
	const mss = 64
	payload := bytes.Repeat([]byte("s"), 3*mss+5)
	cli := newXplatStack(t, func(c *native.Config) { c.MSS = mss })
	srv := newXplatStack(t, func(c *native.Config) { c.MSS = mss })
	cc, sc := xplatEstablish(
		t,
		cli,
		srv,
		mustAddrPort(t, "10.0.3.1:40000"),
		mustAddrPort(t, "10.0.3.2:8080"),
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
