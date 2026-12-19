package contracts_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/forward"
	"github.com/medivhc/fwdstack/internal/hostpath"
	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tcpterm"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/udp"
)

const (
	tcpFlagFIN = 0x01
	tcpFlagPSH = 0x08
)

// buildTCPv4Segment builds a complete IPv4/TCP packet with caller-supplied
// acknowledgement number and optional payload (data offset 5, no options).
func buildTCPv4Segment(src, dst netip.AddrPort, seq, ack uint32, flags uint8, window uint16, payload []byte) *pkt.Buffer {
	tcp := make([]byte, 20+len(payload))
	binary.BigEndian.PutUint16(tcp[0:2], src.Port())
	binary.BigEndian.PutUint16(tcp[2:4], dst.Port())
	binary.BigEndian.PutUint32(tcp[4:8], seq)
	binary.BigEndian.PutUint32(tcp[8:12], ack)
	tcp[12] = 5 << 4
	tcp[13] = flags
	binary.BigEndian.PutUint16(tcp[14:16], window)
	copy(tcp[20:], payload)
	sum := ip.L4Checksum(src.Addr(), dst.Addr(), protoTCP, tcp)
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(tcp[16:18], sum)
	return buildIPv4Packet(src.Addr(), dst.Addr(), protoTCP, tcp)
}

// TestContractLocalTCPFullFlowThroughForward fixes the complete local TCP
// termination chain beyond the P53 SYN gate: config routes + hostpath +
// tcpterm/native + forward.Engine handle a full handshake, client-to-server
// payload, server-to-client reply routed back through Engine.Send, and a client
// FIN that delivers EOF to the accepted server connection. Every packet stays
// on tun0 with valid checksums, no forward drops, and pool buffers are balanced.
func TestContractLocalTCPFullFlowThroughForward(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: [10.0.0.1/24]
    forward: true
  - name: tun1
    mtu: 1500
    addrs: [10.0.1.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
  - dst: 10.0.1.0/24
    iface: tun1
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	clk := clock.NewVirtualClock(1_000)
	pool := pkt.NewPool(65535)
	collector := stats.NewCollector()

	ncfg := native.DefaultConfig()
	ncfg.Now = clk.Now
	ncfg.ISN = func() uint32 { return 9000 }
	ncfg.TickInterval = time.Hour
	ncfg.WindowScale = 0
	ncfg.ShutdownGrace = 20 * time.Millisecond
	nativeEng, err := native.New(ncfg)
	if err != nil {
		t.Fatalf("native.New: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		if err := nativeEng.Close(ctx); err != nil {
			t.Errorf("native.Engine.Close: %v", err)
		}
	})

	server := netip.MustParseAddrPort("10.0.0.1:8080")
	ln, err := nativeEng.Listen(server)
	if err != nil {
		t.Fatalf("native.Engine.Listen: %v", err)
	}

	hp := hostpath.New()
	eng, err := forward.New(cfg, forward.Dependencies{
		Clock:    clk,
		Pool:     pool,
		Routes:   routes,
		HostPath: hp,
		TCPTerm:  nativeEng,
		Stats:    collector,
	})
	if err != nil {
		t.Fatalf("forward.New: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close(context.Background()) })

	// Route native outbound segments back through Engine.Send using pooled
	// buffers so ownership matches the rest of the data path.
	nativeEng.SetSink(func(b *pkt.Buffer) error {
		out := pool.Get()
		if out == nil {
			return errors.New("contract test: no pooled buffer")
		}
		raw := b.Bytes()
		if cap(out.B) < len(raw) {
			out.B = make([]byte, len(raw))
		} else {
			out.B = out.B[:len(raw)]
		}
		copy(out.B, raw)
		out.Len = len(raw)
		return eng.Send(out, clk.Now())
	})

	dev0 := &contractDevice{name: "tun0"}
	dev1 := &contractDevice{name: "tun1"}
	contractAddConfigIfaces(t, eng, cfg, dev0, dev1)

	client := netip.MustParseAddrPort("10.0.0.2:40000")
	const clientISN uint32 = 12345
	const window uint16 = 64240

	// 1. SYN -> SYN-ACK via native sink + Engine.Send.
	if v := eng.Ingest(0, buildTCPv4Segment(client, server, clientISN, 0, tcpFlagSYN, window, nil), 10); v != forward.VerdictTerminated {
		t.Fatalf("local TCP SYN verdict = %v, want VerdictTerminated", v)
	}
	writes := dev0.written()
	if len(writes) != 1 {
		t.Fatalf("tun0 writes after SYN = %d, want 1 SYN-ACK", len(writes))
	}
	if got := len(dev1.written()); got != 0 {
		t.Fatalf("tun1 writes on local TCP SYN = %d, want 0", got)
	}
	synAck := writes[0]
	synAckInfo, err := ip.Parse(synAck)
	if err != nil {
		t.Fatalf("parse SYN-ACK: %v", err)
	}
	if synAckInfo.Src != server.Addr() || synAckInfo.Dst != client.Addr() ||
		synAckInfo.Proto != protoTCP || synAckInfo.TTL != 64 {
		t.Fatalf("SYN-ACK header = %+v", synAckInfo)
	}
	if !ip.ValidateChecksum(synAck, synAckInfo) {
		t.Fatal("SYN-ACK IPv4 checksum invalid")
	}
	synAckTCP := synAck[synAckInfo.L4Off : synAckInfo.L4Off+synAckInfo.L4Len]
	if synAckTCP[13]&(tcpFlagSYN|tcpFlagACK) != tcpFlagSYN|tcpFlagACK ||
		ip.L4Checksum(synAckInfo.Src, synAckInfo.Dst, protoTCP, synAckTCP) != 0 {
		t.Fatalf("SYN-ACK flags/checksum invalid: flags=%#x", synAckTCP[13])
	}
	if ack := binary.BigEndian.Uint32(synAckTCP[8:12]); ack != clientISN+1 {
		t.Fatalf("SYN-ACK ack = %d, want %d", ack, clientISN+1)
	}
	serverISN := binary.BigEndian.Uint32(synAckTCP[4:8])

	// 2. Final ACK completes the handshake and Accept.
	acceptCh := make(chan error, 1)
	connCh := make(chan tcpterm.Conn, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c, err := ln.Accept(ctx)
		if err != nil {
			acceptCh <- err
			return
		}
		connCh <- c
		acceptCh <- nil
	}()
	if v := eng.Ingest(0, buildTCPv4Segment(client, server, clientISN+1, serverISN+1, tcpFlagACK, window, nil), 20); v != forward.VerdictTerminated {
		t.Fatalf("local TCP ACK verdict = %v, want VerdictTerminated", v)
	}
	if err := <-acceptCh; err != nil {
		t.Fatalf("listener Accept: %v", err)
	}
	var srv tcpterm.Conn
	select {
	case srv = <-connCh:
	case <-time.After(2 * time.Second):
		t.Fatal("listener Accept did not return a connection")
	}
	defer srv.Close()

	// 3. Client data -> server Read.
	reqPayload := []byte("contract-tcp-request")
	clientNext := clientISN + 1 + uint32(len(reqPayload))
	if v := eng.Ingest(0, buildTCPv4Segment(client, server, clientISN+1, serverISN+1, tcpFlagPSH|tcpFlagACK, window, reqPayload), 30); v != forward.VerdictTerminated {
		t.Fatalf("local TCP data verdict = %v, want VerdictTerminated", v)
	}
	if dl, ok := srv.(interface{ SetReadDeadline(time.Time) error }); ok {
		_ = dl.SetReadDeadline(time.Now().Add(2 * time.Second))
	}
	gotReq := make([]byte, len(reqPayload))
	if _, err := io.ReadFull(srv, gotReq); err != nil {
		t.Fatalf("server Read: %v", err)
	}
	if !bytes.Equal(gotReq, reqPayload) {
		t.Fatalf("server received %q, want %q", gotReq, reqPayload)
	}

	// 4. Server reply -> native emits data through sink -> Engine.Send writes
	// tun0; locate the data segment among any pure ACKs.
	replyPayload := []byte("contract-tcp-reply")
	if _, err := srv.Write(replyPayload); err != nil {
		t.Fatalf("server Write: %v", err)
	}
	writes = dev0.written()
	var replyPkt []byte
	for _, raw := range writes[1:] {
		info, err := ip.Parse(raw)
		if err != nil {
			t.Fatalf("parse native outbound packet: %v", err)
		}
		l4 := raw[info.L4Off : info.L4Off+info.L4Len]
		if len(l4) > 20 && bytes.Equal(l4[20:], replyPayload) {
			replyPkt = raw
			break
		}
	}
	if replyPkt == nil {
		t.Fatalf("native reply payload %q not found in %d tun0 writes", replyPayload, len(writes))
	}
	replyInfo, err := ip.Parse(replyPkt)
	if err != nil {
		t.Fatalf("parse TCP reply: %v", err)
	}
	if replyInfo.Src != server.Addr() || replyInfo.Dst != client.Addr() ||
		replyInfo.Proto != protoTCP || replyInfo.TTL != 64 {
		t.Fatalf("TCP reply header = %+v", replyInfo)
	}
	if !ip.ValidateChecksum(replyPkt, replyInfo) {
		t.Fatal("TCP reply IPv4 checksum invalid")
	}
	replyTCP := replyPkt[replyInfo.L4Off : replyInfo.L4Off+replyInfo.L4Len]
	if ip.L4Checksum(replyInfo.Src, replyInfo.Dst, protoTCP, replyTCP) != 0 {
		t.Fatal("TCP reply checksum invalid")
	}
	if ack := binary.BigEndian.Uint32(replyTCP[8:12]); ack != clientNext {
		t.Fatalf("TCP reply ack = %d, want %d", ack, clientNext)
	}
	serverNext := binary.BigEndian.Uint32(replyTCP[4:8]) + uint32(len(replyPayload))

	// 5. Client FIN -> server Read returns EOF and native emits FIN/ACK back
	// through the same routed path.
	if v := eng.Ingest(0, buildTCPv4Segment(client, server, clientNext, serverNext, tcpFlagFIN|tcpFlagACK, window, nil), 40); v != forward.VerdictTerminated {
		t.Fatalf("local TCP FIN verdict = %v, want VerdictTerminated", v)
	}
	if dl, ok := srv.(interface{ SetReadDeadline(time.Time) error }); ok {
		_ = dl.SetReadDeadline(time.Now().Add(2 * time.Second))
	}
	var one [1]byte
	if _, err := srv.Read(one[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("server Read after FIN = %v, want io.EOF", err)
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("server Close: %v", err)
	}
	seenFIN := false
	for _, raw := range dev0.written() {
		info, err := ip.Parse(raw)
		if err != nil {
			continue
		}
		l4 := raw[info.L4Off : info.L4Off+info.L4Len]
		if info.Proto == protoTCP && len(l4) >= 20 && l4[13]&tcpFlagFIN != 0 {
			if ip.L4Checksum(info.Src, info.Dst, protoTCP, l4) != 0 {
				t.Fatal("native FIN checksum invalid")
			}
			seenFIN = true
			break
		}
	}
	if !seenFIN {
		t.Fatal("native did not emit a FIN through forward.Engine")
	}

	if st := nativeEng.Stats(); st.InjectDrops != 0 || st.Injected != 4 || st.Accepted != 1 {
		t.Fatalf("native stats after full flow = %+v, want injected=4 accepted=1 injectDrops=0", st)
	}
	snap := eng.Snapshot()
	if snap.Global.Packets != 4 || snap.Global.Drops != 0 {
		t.Fatalf("forward global stats after full TCP flow = %+v, want packets=4 drops=0", snap.Global)
	}
	if snap.Ifaces[0].Counters.Packets != 4 || snap.Ifaces[0].Counters.Drops != 0 {
		t.Fatalf("forward iface 0 stats after full TCP flow = %+v", snap.Ifaces[0].Counters)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after full TCP flow = %d, want 0", got)
	}
}

// TestContractIPv6LocalHandlersAndSendBoundaries fixes the unfragmented IPv6
// local/forwarding entry points and locally generated packet error boundaries:
// a configured IPv6 interface answers local ICMPv6 echo and UDPv6 echo, routes
// an unfragmented UDPv6 packet with hop limit decrement, and Engine.Send /
// SendUDP reject malformed input, family mismatch, invalid ports, oversized
// payloads and missing routes without leaking pooled buffers.
func TestContractIPv6LocalHandlersAndSendBoundaries(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: ["2001:db8:1::1/64"]
    forward: true
  - name: tun1
    mtu: 1500
    addrs: ["2001:db8:2::1/64"]
    forward: true
routes:
  - dst: "2001:db8:1::/64"
    iface: tun0
  - dst: "2001:db8:2::/64"
    iface: tun1
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	clk := clock.NewVirtualClock(1_000)
	pool := pkt.NewPool(65535)
	collector := stats.NewCollector()
	var eng *forward.Engine
	udpMux := udp.NewMux(udp.Config{}, contractUDPTx{send: func(payload []byte, src, dst netip.AddrPort) error {
		return eng.SendUDP(src, dst, payload)
	}})
	icmpHandler := icmp.NewHandler(icmp.Config{Rate: 100, Burst: 100, Now: clk.Now}, contractICMPTx{send: func(b *pkt.Buffer) error {
		return eng.Send(b, clk.Now())
	}})
	var err error
	eng, err = forward.New(cfg, forward.Dependencies{
		Clock:  clk,
		Pool:   pool,
		Routes: routes,
		UDP:    udpMux,
		ICMP:   icmpHandler,
		Stats:  collector,
	})
	if err != nil {
		t.Fatalf("forward.New: %v", err)
	}
	t.Cleanup(func() {
		_ = udpMux.Close()
		_ = eng.Close(context.Background())
	})
	dev0 := &contractDevice{name: "tun0"}
	dev1 := &contractDevice{name: "tun1"}
	contractAddConfigIfaces(t, eng, cfg, dev0, dev1)

	localAddr := netip.MustParseAddr("2001:db8:1::1")
	remoteAddr := netip.MustParseAddr("2001:db8:1::2")

	// 1. Local ICMPv6 echo request -> reply via Engine.Send on tun0.
	icmpReq := buildIPv6Packet(remoteAddr, localAddr, 58,
		icmpv6Echo(remoteAddr, localAddr, 128, 0, 0x5454, 7, []byte("contract-icmp6")))
	if v := eng.Ingest(0, icmpReq, 10); v != forward.VerdictLocal {
		t.Fatalf("local ICMPv6 echo verdict = %v, want VerdictLocal", v)
	}
	writes0 := dev0.written()
	if len(writes0) != 1 {
		t.Fatalf("tun0 writes after ICMPv6 echo = %d, want 1", len(writes0))
	}
	icmpOut := writes0[0]
	icmpInfo, err := ip.Parse(icmpOut)
	if err != nil {
		t.Fatalf("parse ICMPv6 reply: %v", err)
	}
	if icmpInfo.Version != ip.V6 || icmpInfo.Proto != 58 || icmpInfo.TTL != 64 ||
		icmpInfo.Src != localAddr || icmpInfo.Dst != remoteAddr {
		t.Fatalf("ICMPv6 reply header = %+v", icmpInfo)
	}
	icmpMsg := icmpOut[icmpInfo.L4Off : icmpInfo.L4Off+icmpInfo.L4Len]
	if icmpMsg[0] != 129 || icmpMsg[1] != 0 {
		t.Fatalf("ICMPv6 reply type/code = %d/%d, want 129/0", icmpMsg[0], icmpMsg[1])
	}
	if ip.L4Checksum(icmpInfo.Src, icmpInfo.Dst, 58, icmpMsg) != 0 {
		t.Fatal("ICMPv6 reply checksum invalid")
	}
	if binary.BigEndian.Uint16(icmpMsg[4:6]) != 0x5454 ||
		binary.BigEndian.Uint16(icmpMsg[6:8]) != 7 ||
		string(icmpMsg[8:]) != "contract-icmp6" {
		t.Fatalf("ICMPv6 reply id/seq/payload = %x/%x/%q",
			binary.BigEndian.Uint16(icmpMsg[4:6]), binary.BigEndian.Uint16(icmpMsg[6:8]), icmpMsg[8:])
	}

	// 2. Local UDPv6 delivery + WriteTo reply through Engine.SendUDP.
	localEP := netip.MustParseAddrPort("[2001:db8:1::1]:5353")
	ep, err := udpMux.Bind(localEP)
	if err != nil {
		t.Fatalf("udp.Mux.Bind: %v", err)
	}
	udpRemote := netip.MustParseAddrPort("[2001:db8:1::2]:41000")
	udpPayload := []byte("contract-local-udp6")
	udpReq := buildIPv6UDP(udpRemote, localEP, udpPayload)
	if v := eng.Ingest(0, udpReq, 20); v != forward.VerdictLocal {
		t.Fatalf("local UDPv6 verdict = %v, want VerdictLocal", v)
	}
	buf := make([]byte, 128)
	n, src, err := ep.ReadFrom(buf)
	if err != nil {
		t.Fatalf("endpoint ReadFrom: %v", err)
	}
	if !bytes.Equal(buf[:n], udpPayload) || src != udpRemote {
		t.Fatalf("local UDPv6 delivery = %q from %v", buf[:n], src)
	}
	if _, err := ep.WriteTo(buf[:n], src); err != nil {
		t.Fatalf("endpoint WriteTo: %v", err)
	}
	writes0 = dev0.written()
	if len(writes0) != 2 {
		t.Fatalf("tun0 writes after UDPv6 reply = %d, want 2", len(writes0))
	}
	udpReply := writes0[1]
	udpInfo, err := ip.Parse(udpReply)
	if err != nil {
		t.Fatalf("parse UDPv6 reply: %v", err)
	}
	if udpInfo.Proto != protoUDP || udpInfo.TTL != 64 ||
		udpInfo.Src != localEP.Addr() || udpInfo.Dst != udpRemote.Addr() {
		t.Fatalf("UDPv6 reply header = %+v", udpInfo)
	}
	udpL4 := udpReply[udpInfo.L4Off : udpInfo.L4Off+udpInfo.L4Len]
	if binary.BigEndian.Uint16(udpL4[0:2]) != localEP.Port() ||
		binary.BigEndian.Uint16(udpL4[2:4]) != udpRemote.Port() ||
		ip.L4Checksum(udpInfo.Src, udpInfo.Dst, protoUDP, udpL4) != 0 ||
		!bytes.Equal(udpL4[8:], udpPayload) {
		t.Fatalf("UDPv6 reply invalid: %x", udpL4)
	}

	// 3. Unfragmented UDPv6 forwarded tun0 -> tun1 (hop limit 63).
	fwdSrc := netip.MustParseAddrPort("[2001:db8:1::2]:42000")
	fwdDst := netip.MustParseAddrPort("[2001:db8:2::9]:5353")
	fwdPayload := []byte("contract-forward-udp6")
	if v := eng.Ingest(0, buildIPv6UDP(fwdSrc, fwdDst, fwdPayload), 30); v != forward.VerdictForward {
		t.Fatalf("forwarded UDPv6 verdict = %v, want VerdictForward", v)
	}
	writes1 := dev1.written()
	if len(writes1) != 1 {
		t.Fatalf("tun1 writes after forwarded UDPv6 = %d, want 1", len(writes1))
	}
	fwdOut := writes1[0]
	fwdInfo, err := ip.Parse(fwdOut)
	if err != nil {
		t.Fatalf("parse forwarded UDPv6: %v", err)
	}
	if fwdInfo.Version != ip.V6 || fwdInfo.Proto != protoUDP || fwdInfo.TTL != 63 ||
		fwdInfo.Src != fwdSrc.Addr() || fwdInfo.Dst != fwdDst.Addr() {
		t.Fatalf("forwarded UDPv6 header = %+v", fwdInfo)
	}
	fwdL4 := fwdOut[fwdInfo.L4Off : fwdInfo.L4Off+fwdInfo.L4Len]
	if ip.L4Checksum(fwdInfo.Src, fwdInfo.Dst, protoUDP, fwdL4) != 0 ||
		!bytes.Equal(fwdL4[8:], fwdPayload) {
		t.Fatalf("forwarded UDPv6 payload/checksum invalid: %q", fwdL4[8:])
	}

	// 4. Locally generated packet boundaries and buffer ownership.
	if err := eng.SendUDP(
		netip.MustParseAddrPort("10.0.0.1:1"),
		netip.MustParseAddrPort("[2001:db8:1::2]:2"),
		[]byte("x"),
	); err == nil {
		t.Fatal("SendUDP with mixed address families returned nil")
	}
	if err := eng.SendUDP(
		netip.MustParseAddrPort("10.0.0.1:0"),
		netip.MustParseAddrPort("10.0.0.2:2"),
		[]byte("x"),
	); !errors.Is(err, udp.ErrInvalidAddr) {
		t.Fatalf("SendUDP with zero source port = %v, want udp.ErrInvalidAddr", err)
	}
	if err := eng.SendUDP(
		netip.MustParseAddrPort("10.0.0.1:1"),
		netip.MustParseAddrPort("10.0.0.2:2"),
		make([]byte, 65508),
	); err == nil {
		t.Fatal("SendUDP with oversized IPv4 payload returned nil")
	}
	if err := eng.SendUDP(
		netip.MustParseAddrPort("[2001:db8:1::1]:1"),
		netip.MustParseAddrPort("[2001:db8:9::2]:2"),
		[]byte("x"),
	); !errors.Is(err, forward.ErrNoRoute) {
		t.Fatalf("SendUDP with no route = %v, want forward.ErrNoRoute", err)
	}
	if err := eng.SendUDP(
		netip.MustParseAddrPort("203.0.113.1:5353"),
		netip.MustParseAddrPort("203.0.113.2:41000"),
		[]byte("no-route"),
	); !errors.Is(err, forward.ErrNoRoute) {
		t.Fatalf("SendUDP IPv4 with no route = %v, want forward.ErrNoRoute", err)
	}

	bad := pool.Get()
	bad.B = bad.B[:20]
	bad.B[0] = 0x45 // truncated IPv4 header
	bad.Len = 20
	if err := eng.Send(bad, 40); err == nil {
		t.Fatal("Send with truncated IPv4 header returned nil")
	}
	if err := eng.Send(nil, 40); err == nil {
		t.Fatal("Send(nil) returned nil")
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Send/SendUDP errors = %d, want 0", got)
	}

	snap := eng.Snapshot()
	if snap.Global.Packets != 3 || snap.Global.Drops != 0 {
		t.Fatalf("forward global stats after IPv6 paths = %+v, want packets=3 drops=0", snap.Global)
	}
	if snap.Ifaces[0].Counters.Packets != 3 || snap.Ifaces[0].Counters.Drops != 0 {
		t.Fatalf("forward iface 0 stats after IPv6 paths = %+v", snap.Ifaces[0].Counters)
	}
}
