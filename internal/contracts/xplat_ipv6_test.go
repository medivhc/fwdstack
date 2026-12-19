package contracts_test

// Cross-platform IPv6 forwarding contract.
//
// The existing xplat suites model the linux/darwin/android/windows buffer
// differences with IPv4 packets. This file adds the same layered coverage for
// IPv6, where the transport checksum uses a different pseudo-header and ICMP
// has its own echo type. The data path must stay byte-identical across
// targets; otherwise a host GOOS or headroom dependency has leaked into the
// v6 path.
//
// Each layer keeps two independent leaf assertions so `scripts/smoke-xplat.sh`
// can enforce "at least two per layer" for IPv6 as well:
//
//	ICMPv6  echo-reply-emitted, echo-reply-fields
//	UDPv6   local-delivery, egress-attribution
//	TCPv6   handshake, stream-roundtrip

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/udp"
)

// buildIPv6UDP builds a complete IPv6/UDP packet with a pseudo-header
// checksum. IPv6 forbids a zero UDP checksum, so a zero result is encoded as
// 0xffff.
func buildIPv6UDP(src, dst netip.AddrPort, payload []byte) *pkt.Buffer {
	l4 := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(l4[0:2], src.Port())
	binary.BigEndian.PutUint16(l4[2:4], dst.Port())
	binary.BigEndian.PutUint16(l4[4:6], uint16(len(l4)))
	copy(l4[8:], payload)
	sum := ip.L4Checksum(src.Addr(), dst.Addr(), protoUDP, l4)
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(l4[6:8], sum)
	return buildIPv6Packet(src.Addr(), dst.Addr(), protoUDP, l4)
}

// TestXplatIPv6LayeredForwardingContract runs ICMPv6, UDPv6 and TCPv6 over the
// same target profiles as the IPv4 layered suite plus the Android VpnService
// profile.
func TestXplatIPv6LayeredForwardingContract(t *testing.T) {
	for _, target := range xplatIPv6Targets {
		target := target
		t.Run(target.name, func(t *testing.T) {
			t.Run("ICMPv6", func(t *testing.T) {
				t.Run("echo-reply-emitted", func(t *testing.T) {
					_, tx := xplatICMPv6Echo(t, target)
					if len(tx.packets) != 1 {
						t.Fatalf("echo request produced %d replies, want 1", len(tx.packets))
					}
				})

				t.Run("echo-reply-fields", func(t *testing.T) {
					reqInfo, tx := xplatICMPv6Echo(t, target)
					if len(tx.packets) != 1 {
						t.Fatalf("echo request produced %d replies, want 1", len(tx.packets))
					}
					reply := tx.packets[0]
					info, err := ip.Parse(reply.Bytes())
					if err != nil {
						t.Fatalf("ip.Parse reply: %v", err)
					}
					if info.Version != ip.V6 || info.Proto != 58 {
						t.Fatalf("reply family/protocol = v%d/%d, want v6/58", info.Version, info.Proto)
					}
					if info.Src != reqInfo.Dst || info.Dst != reqInfo.Src {
						t.Fatalf("reply tuple = %v -> %v, want %v -> %v",
							info.Src, info.Dst, reqInfo.Dst, reqInfo.Src)
					}
					msg := reply.Bytes()[info.L4Off : info.L4Off+info.L4Len]
					if len(msg) < 8 {
						t.Fatalf("reply ICMPv6 body = %d bytes, want at least 8", len(msg))
					}
					if msg[0] != 129 || msg[1] != 0 {
						t.Fatalf("reply type/code = %d/%d, want 129/0 (echo reply)", msg[0], msg[1])
					}
					if ip.L4Checksum(info.Src, info.Dst, 58, msg) != 0 {
						t.Fatal("reply ICMPv6 checksum does not validate")
					}
					if id, seq := binary.BigEndian.Uint16(msg[4:6]), binary.BigEndian.Uint16(msg[6:8]); id != 0x6a6a || seq != 7 {
						t.Fatalf("reply id/seq = %#x/%d, want 0x6a6a/7", id, seq)
					}
					if !bytes.Equal(msg[8:], []byte("xplat-icmp6")) {
						t.Fatalf("reply payload = %q, want %q", msg[8:], "xplat-icmp6")
					}
				})
			})

			t.Run("UDPv6", func(t *testing.T) {
				t.Run("local-delivery", func(t *testing.T) {
					payload := []byte("xplat-udp6")
					local, remote, ep, _ := xplatUDPv6Flow(t, target, payload)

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
					payload := []byte("xplat-udp6")
					local, remote, ep, tx := xplatUDPv6Flow(t, target, payload)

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

			t.Run("TCPv6", func(t *testing.T) {
				t.Run("handshake", func(t *testing.T) {
					local := mustAddrPort(t, "[2001:db8::1]:40000")
					remote := mustAddrPort(t, "[2001:db8::2]:8080")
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
					payload := bytes.Repeat([]byte("v"), 3*mss+5)
					cli := newXplatStack(t, func(c *native.Config) { c.MSS = mss })
					srv := newXplatStack(t, func(c *native.Config) { c.MSS = mss })
					local := mustAddrPort(t, "[2001:db8::1]:40000")
					remote := mustAddrPort(t, "[2001:db8::2]:8080")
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

// xplatICMPv6Echo injects one IPv6 echo request through ip.Parse and the local
// ICMP handler, returning the parsed request and the generated reply recorder.
func xplatICMPv6Echo(t *testing.T, target xplatTarget) (ip.Info, *icmpTx) {
	t.Helper()
	src := mustAddr(t, "2001:db8::10")
	dst := mustAddr(t, "2001:db8::1")
	req := xplatBuffer(
		buildIPv6Packet(src, dst, 58, icmpv6Echo(src, dst, 128, 0, 0x6a6a, 7, []byte("xplat-icmp6"))).Bytes(),
		target.headroom,
	)
	info, err := ip.Parse(req.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	tx := &icmpTx{}
	handled, err := icmp.NewHandler(icmp.Config{}, tx).Handle(req, info, 1)
	if !handled || err != nil {
		t.Fatalf("ICMPv6 Handle = %v, %v; want true, nil", handled, err)
	}
	return info, tx
}

// xplatUDPv6Flow delivers one IPv6 datagram to a bound local endpoint and
// returns the endpoint plus the egress recorder.
func xplatUDPv6Flow(t *testing.T, target xplatTarget, payload []byte) (
	local, remote netip.AddrPort,
	ep udp.Endpoint,
	tx *xplatUDPTx,
) {
	t.Helper()
	tx = &xplatUDPTx{}
	mux := udp.NewMux(udp.Config{}, tx)
	t.Cleanup(func() { _ = mux.Close() })
	local = mustAddrPort(t, "[2001:db8::1]:5353")
	remote = mustAddrPort(t, "[2001:db8::10]:12345")
	ep, err := mux.Bind(local)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	in := xplatBuffer(buildIPv6UDP(remote, local, payload).Bytes(), target.headroom)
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
