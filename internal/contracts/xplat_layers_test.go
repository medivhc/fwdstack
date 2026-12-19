package contracts_test

// Cross-platform ICMP/UDP/TCP layered forwarding contract.
//
// `scripts/smoke-xplat.sh` runs this test as a release smoke and requires at
// least two passing leaf assertions per protocol on all four target profiles.
// Each leaf below fixes one externally visible forwarding property, so a layer
// cannot silently disappear from the smoke output:
//
//	ICMP  echo-reply-emitted, echo-reply-fields
//	UDP   local-delivery, egress-attribution
//	TCP   handshake, stream-roundtrip
//
// The four targets model the only platform difference that reaches the data
// path today: linux TUN may prepend a 10-byte virtio-net header when
// IFF_VNET_HDR is enabled, while darwin, Android VpnService fds and Windows
// Wintun sessions carry whole IP packets with no header. The assertions
// themselves are identical for every target.

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/testutil"
	"github.com/medivhc/fwdstack/internal/udp"
)

func TestXplatLayeredForwardingContract(t *testing.T) {
	for _, target := range xplatTargets {
		target := target
		t.Run(target.name, func(t *testing.T) {
			t.Run("ICMP", func(t *testing.T) {
				t.Run("echo-reply-emitted", func(t *testing.T) {
					_, tx := xplatICMPEcho(t, target)
					if len(tx.packets) != 1 {
						t.Fatalf("echo request produced %d replies, want 1", len(tx.packets))
					}
				})

				t.Run("echo-reply-fields", func(t *testing.T) {
					reqInfo, tx := xplatICMPEcho(t, target)
					if len(tx.packets) != 1 {
						t.Fatalf("echo request produced %d replies, want 1", len(tx.packets))
					}
					reply := tx.packets[0]
					info, err := ip.Parse(reply.Bytes())
					if err != nil {
						t.Fatalf("ip.Parse reply: %v", err)
					}
					if info.Version != ip.V4 || info.Proto != 1 {
						t.Fatalf("reply family/protocol = v%d/%d, want v4/1", info.Version, info.Proto)
					}
					if info.Src != reqInfo.Dst || info.Dst != reqInfo.Src {
						t.Fatalf("reply tuple = %v -> %v, want %v -> %v",
							info.Src, info.Dst, reqInfo.Dst, reqInfo.Src)
					}
					msg := reply.Bytes()[info.L4Off : info.L4Off+info.L4Len]
					if len(msg) < 8 {
						t.Fatalf("reply ICMP body = %d bytes, want at least 8", len(msg))
					}
					if msg[0] != 0 || msg[1] != 0 {
						t.Fatalf("reply type/code = %d/%d, want 0/0 (echo reply)", msg[0], msg[1])
					}
					if ip.Checksum(msg) != 0 {
						t.Fatal("reply ICMP checksum does not validate")
					}
					if id, seq := binary.BigEndian.Uint16(msg[4:6]), binary.BigEndian.Uint16(msg[6:8]); id != 0x7a7a || seq != 9 {
						t.Fatalf("reply id/seq = %#x/%d, want 0x7a7a/9", id, seq)
					}
					if !bytes.Equal(msg[8:], []byte("xplat-icmp")) {
						t.Fatalf("reply payload = %q, want %q", msg[8:], "xplat-icmp")
					}
				})
			})

			t.Run("UDP", func(t *testing.T) {
				t.Run("local-delivery", func(t *testing.T) {
					payload := []byte("xplat-udp")
					local, remote, ep, _ := xplatUDPFlow(t, target, payload)

					buf := make([]byte, len(payload)+16)
					n, src, err := ep.ReadFrom(buf)
					if err != nil {
						t.Fatalf("ReadFrom: %v", err)
					}
					if n != len(payload) || !bytes.Equal(buf[:n], payload) {
						t.Fatalf("ReadFrom = %d bytes %x, want %d bytes %x",
							n, buf[:n], len(payload), payload)
					}
					if src != remote {
						t.Fatalf("ReadFrom source = %v, want %v", src, remote)
					}
					if got := ep.LocalAddr(); got != local {
						t.Fatalf("endpoint local addr = %v, want %v", got, local)
					}
				})

				t.Run("egress-attribution", func(t *testing.T) {
					payload := []byte("xplat-udp")
					local, remote, ep, tx := xplatUDPFlow(t, target, payload)

					n, err := ep.WriteTo(payload, remote)
					if err != nil || n != len(payload) {
						t.Fatalf("WriteTo = %d, %v; want %d, nil", n, err, len(payload))
					}
					sent := tx.packets()
					if len(sent) != 1 {
						t.Fatalf("egress recorded %d datagrams, want 1", len(sent))
					}
					if !bytes.Equal(sent[0].payload, payload) {
						t.Fatalf("egress payload = %q, want %q", sent[0].payload, payload)
					}
					if sent[0].src != local || sent[0].dst != remote {
						t.Fatalf("egress tuple = %v -> %v, want %v -> %v",
							sent[0].src, sent[0].dst, local, remote)
					}
				})
			})

			t.Run("TCP", func(t *testing.T) {
				t.Run("handshake", func(t *testing.T) {
					local := mustAddrPort(t, "10.0.0.1:40000")
					remote := mustAddrPort(t, "10.0.0.2:8080")
					cli := newXplatStack(t, nil)
					srv := newXplatStack(t, nil)
					cc, sc := xplatEstablish(t, cli, srv, local, remote, target.headroom)

					if cc.LocalAddr() != local || cc.RemoteAddr() != remote {
						t.Fatalf("client tuple = %v -> %v, want %v -> %v",
							cc.LocalAddr(), cc.RemoteAddr(), local, remote)
					}
					if sc.LocalAddr() != remote || sc.RemoteAddr() != local {
						t.Fatalf("server tuple = %v -> %v, want %v -> %v",
							sc.LocalAddr(), sc.RemoteAddr(), remote, local)
					}
					if stats := cli.e.Stats(); stats.Dialed != 1 || stats.HandshakeErr != 0 {
						t.Fatalf("client stats Dialed/HandshakeErr = %d/%d, want 1/0",
							stats.Dialed, stats.HandshakeErr)
					}
					if stats := srv.e.Stats(); stats.Accepted != 1 || stats.HandshakeErr != 0 {
						t.Fatalf("server stats Accepted/HandshakeErr = %d/%d, want 1/0",
							stats.Accepted, stats.HandshakeErr)
					}
				})

				t.Run("stream-roundtrip", func(t *testing.T) {
					const mss = 64
					payload := bytes.Repeat([]byte("t"), 3*mss+5)
					cli := newXplatStack(t, func(c *native.Config) { c.MSS = mss })
					srv := newXplatStack(t, func(c *native.Config) { c.MSS = mss })
					local := mustAddrPort(t, "10.0.1.1:40000")
					remote := mustAddrPort(t, "10.0.1.2:8080")
					cc, sc := xplatEstablish(t, cli, srv, local, remote, target.headroom)

					sizes := xplatTransfer(t, cli, srv, cc, sc, payload, target.headroom)
					total := 0
					for _, n := range sizes {
						if n <= 0 || n > mss {
							t.Fatalf("segment payload %d outside (0, %d]", n, mss)
						}
						total += n
					}
					if total != len(payload) {
						t.Fatalf("segmented %d bytes, want %d", total, len(payload))
					}
				})
			})
		})
	}
}

// xplatICMPEcho injects one IPv4 echo request through ip.Parse and the local
// ICMP handler, returning the parsed request and the generated reply recorder.
func xplatICMPEcho(t *testing.T, target xplatTarget) (ip.Info, *icmpTx) {
	t.Helper()
	src := mustAddr(t, "198.51.100.10")
	dst := mustAddr(t, "192.0.2.1")
	req := xplatBuffer(
		buildIPv4Packet(src, dst, 1, icmpv4Echo(8, 0, 0x7a7a, 9, []byte("xplat-icmp"))).Bytes(),
		target.headroom,
	)
	info, err := ip.Parse(req.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	tx := &icmpTx{}
	handled, err := icmp.NewHandler(icmp.Config{}, tx).Handle(req, info, 1)
	if !handled || err != nil {
		t.Fatalf("ICMP Handle = %v, %v; want true, nil", handled, err)
	}
	return info, tx
}

// xplatUDPFlow delivers one datagram to a bound local endpoint and returns the
// endpoint plus the egress recorder for follow-up assertions.
func xplatUDPFlow(t *testing.T, target xplatTarget, payload []byte) (
	local, remote netip.AddrPort,
	ep udp.Endpoint,
	tx *xplatUDPTx,
) {
	t.Helper()
	tx = &xplatUDPTx{}
	mux := udp.NewMux(udp.Config{}, tx)
	t.Cleanup(func() { _ = mux.Close() })
	local = mustAddrPort(t, "192.0.2.1:5353")
	remote = mustAddrPort(t, "198.51.100.10:12345")
	ep, err := mux.Bind(local)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	in := xplatBuffer(testutil.BuildIPv4UDP(remote, local, payload).Bytes(), target.headroom)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	handled, err := mux.Deliver(in, info)
	if !handled || err != nil {
		t.Fatalf("Deliver = %v, %v; want true, nil", handled, err)
	}
	return local, remote, ep, tx
}
