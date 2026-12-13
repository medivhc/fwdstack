package contracts_test

import (
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/testutil"
	"github.com/medivhc/fwdstack/internal/udp"
)

const (
	protoTCP = 6
	protoUDP = 17

	tcpFlagSYN = 0x02
	tcpFlagACK = 0x10

	fragID = 0x5151
)

// retainUDPTx keeps the slice passed to Send without copying so the contract
// test can prove WriteTo owns its egress copy.
type retainUDPTx struct {
	payload []byte
}

func (t *retainUDPTx) Send(payload []byte, _, _ netip.AddrPort) error {
	t.payload = payload
	return nil
}

func mustAddrPort(t *testing.T, s string) netip.AddrPort {
	t.Helper()
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		t.Fatalf("ParseAddrPort(%q): %v", s, err)
	}
	return ap
}

func mustAddr(t *testing.T, s string) netip.Addr {
	t.Helper()
	a, err := netip.ParseAddr(s)
	if err != nil {
		t.Fatalf("ParseAddr(%q): %v", s, err)
	}
	return a
}

func buildIPv4Packet(src, dst netip.Addr, proto uint8, l4 []byte) *pkt.Buffer {
	b := make([]byte, 20+len(l4))
	b[0] = 0x45
	binary.BigEndian.PutUint16(b[2:4], uint16(len(b)))
	b[8] = 64
	b[9] = proto
	s, d := src.As4(), dst.As4()
	copy(b[12:16], s[:])
	copy(b[16:20], d[:])
	copy(b[20:], l4)
	ip.UpdateChecksum(b, ip.Info{Version: ip.V4, IHL: 20})
	return &pkt.Buffer{B: b, Len: len(b)}
}

func buildIPv6Packet(src, dst netip.Addr, next uint8, l4 []byte) *pkt.Buffer {
	b := make([]byte, 40+len(l4))
	b[0] = 0x60
	binary.BigEndian.PutUint16(b[4:6], uint16(len(l4)))
	b[6] = next
	b[7] = 64
	s, d := src.As16(), dst.As16()
	copy(b[8:24], s[:])
	copy(b[24:40], d[:])
	copy(b[40:], l4)
	return &pkt.Buffer{B: b, Len: len(b)}
}

func icmpv4Echo(typ, code uint8, id, seq uint16, payload []byte) []byte {
	msg := make([]byte, 8+len(payload))
	msg[0], msg[1] = typ, code
	binary.BigEndian.PutUint16(msg[4:6], id)
	binary.BigEndian.PutUint16(msg[6:8], seq)
	copy(msg[8:], payload)
	binary.BigEndian.PutUint16(msg[2:4], ip.Checksum(msg))
	return msg
}

func icmpv6Echo(src, dst netip.Addr, typ, code uint8, id, seq uint16, payload []byte) []byte {
	msg := make([]byte, 8+len(payload))
	msg[0], msg[1] = typ, code
	binary.BigEndian.PutUint16(msg[4:6], id)
	binary.BigEndian.PutUint16(msg[6:8], seq)
	copy(msg[8:], payload)
	binary.BigEndian.PutUint16(msg[2:4], ip.L4Checksum(src, dst, 58, msg))
	return msg
}

// buildTCPv4 builds a complete IPv4/TCP packet with a valid transport checksum.
func buildTCPv4(src, dst netip.AddrPort, seq uint32, flags uint8, window uint16) *pkt.Buffer {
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
	return buildIPv4Packet(src.Addr(), dst.Addr(), protoTCP, tcp)
}

type fragChunk struct {
	offset int
	n      int
	more   bool
}

// fragmentIPv4 splits a complete IPv4 packet into non-overlapping fragments.
// Every non-final payload length must be a multiple of 8 bytes.
func fragmentIPv4(t *testing.T, full []byte, chunks []fragChunk) [][]byte {
	t.Helper()
	ihl := int(full[0]&0x0f) * 4
	if ihl < 20 || ihl > len(full) {
		t.Fatalf("invalid IPv4 header length %d for %d-byte packet", ihl, len(full))
	}
	out := make([][]byte, 0, len(chunks))
	for i, ch := range chunks {
		if ch.offset < 0 || ch.n < 0 || ch.offset%8 != 0 || ihl+ch.offset+ch.n > len(full) {
			t.Fatalf("chunk %d: invalid range offset=%d n=%d packet=%d", i, ch.offset, ch.n, len(full))
		}
		if ch.more && ch.n%8 != 0 {
			t.Fatalf("chunk %d: non-final fragment length %d is not a multiple of 8", i, ch.n)
		}
		frag := make([]byte, ihl+ch.n)
		copy(frag[:ihl], full[:ihl])
		copy(frag[ihl:], full[ihl+ch.offset:ihl+ch.offset+ch.n])
		binary.BigEndian.PutUint16(frag[2:4], uint16(len(frag)))
		binary.BigEndian.PutUint16(frag[4:6], fragID)
		flags := uint16(ch.offset / 8)
		if ch.more {
			flags |= 0x2000
		}
		binary.BigEndian.PutUint16(frag[6:8], flags)
		ip.UpdateChecksum(frag, ip.Info{Version: ip.V4, IHL: ihl})
		out = append(out, frag)
	}
	return out
}

type icmpTx struct {
	packets []*pkt.Buffer
	err     error
}

func (t *icmpTx) Send(b *pkt.Buffer) error {
	t.packets = append(t.packets, b)
	return t.err
}

// TestContractICMPRejectsProtocolFamilyMismatch fixes the ip -> icmp boundary:
// a packet whose transport protocol does not match its IP version is malformed,
// not a reason to panic while building a reply.
func TestContractICMPRejectsProtocolFamilyMismatch(t *testing.T) {
	t.Run("IPv6 carrying an ICMPv4 echo", func(t *testing.T) {
		src := mustAddr(t, "2001:db8::10")
		dst := mustAddr(t, "2001:db8::1")
		// ICMPv4 has no IPv6 pseudo-header, so an attacker can make the inner
		// checksum valid even though the protocol/version pair is illegal.
		msg := icmpv4Echo(8, 0, 0x1111, 1, []byte("mismatch"))
		req := buildIPv6Packet(src, dst, 1, msg)
		info, err := ip.Parse(req.Bytes())
		if err != nil {
			t.Fatalf("ip.Parse: %v", err)
		}

		tx := &icmpTx{}
		handled, err := icmp.NewHandler(icmp.Config{}, tx).Handle(req, info, 1)
		if !handled || !errors.Is(err, icmp.ErrMalformed) {
			t.Fatalf("Handle = %v, %v; want true, ErrMalformed", handled, err)
		}
		if len(tx.packets) != 0 {
			t.Fatalf("mismatched packet generated %d reply packet(s)", len(tx.packets))
		}
	})

	t.Run("IPv4 carrying an ICMPv6 echo", func(t *testing.T) {
		src := mustAddr(t, "198.51.100.10")
		dst := mustAddr(t, "192.0.2.1")
		// Checksum the ICMPv6-shaped body with the pseudo-header that ip.L4Checksum
		// derives from this IPv4 packet, so only the family mismatch is wrong.
		msg := icmpv6Echo(src, dst, 128, 0, 0x2222, 2, []byte("mismatch"))
		req := buildIPv4Packet(src, dst, 58, msg)
		info, err := ip.Parse(req.Bytes())
		if err != nil {
			t.Fatalf("ip.Parse: %v", err)
		}

		tx := &icmpTx{}
		handled, err := icmp.NewHandler(icmp.Config{}, tx).Handle(req, info, 1)
		if !handled || !errors.Is(err, icmp.ErrMalformed) {
			t.Fatalf("Handle = %v, %v; want true, ErrMalformed", handled, err)
		}
		if len(tx.packets) != 0 {
			t.Fatalf("mismatched packet generated %d reply packet(s)", len(tx.packets))
		}
	})
}

// TestContractICMPFragmentWaitsForReassembly fixes the ip -> icmp boundary for
// fragments. A local transport handler may only answer after IPv4 reassembly;
// before that it must decline the packet so the forwarder can reassemble it.
func TestContractICMPFragmentWaitsForReassembly(t *testing.T) {
	src := mustAddrPort(t, "198.51.100.10:1000")
	dst := mustAddrPort(t, "192.0.2.1:2000")
	full := buildIPv4Packet(
		src.Addr(),
		dst.Addr(),
		1,
		icmpv4Echo(8, 0, 0x3333, 3, []byte("0123456789abcdef")),
	)
	// The first fragment stops in the middle of the ICMP echo. Its checksum is
	// therefore invalid in isolation; the handler must not consume it with a
	// checksum error before reassembly has a chance to run.
	fragments := fragmentIPv4(t, full.Bytes(), []fragChunk{
		{offset: 0, n: 16, more: true},
		{offset: 16, n: len(full.Bytes()) - 20 - 16, more: false},
	})
	first, second := fragments[0], fragments[1]

	firstBuf := &pkt.Buffer{B: append([]byte(nil), first...), Len: len(first)}
	firstInfo, err := ip.Parse(firstBuf.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse first fragment: %v", err)
	}
	if !firstInfo.IsFrag || !firstInfo.MoreFrag {
		t.Fatalf("first fragment info = %+v, want IsFrag and MoreFrag", firstInfo)
	}

	tx := &icmpTx{}
	handler := icmp.NewHandler(icmp.Config{}, tx)
	handled, err := handler.Handle(firstBuf, firstInfo, 1)
	if handled || err != nil {
		t.Fatalf("Handle(first fragment) = %v, %v; want false, nil", handled, err)
	}
	if len(tx.packets) != 0 {
		t.Fatalf("fragment generated %d reply packet(s) before reassembly", len(tx.packets))
	}

	pool := pkt.NewPool(512)
	r := ip.NewReassemblerWithPool(pool)
	var complete *pkt.Buffer
	feedOrder := [][]byte{second, first}
	for i, raw := range feedOrder {
		b := pool.Get()
		copy(b.B, raw)
		b.Len = len(raw)
		info, err := ip.Parse(b.Bytes())
		if err != nil {
			t.Fatalf("ip.Parse fragment %d: %v", i, err)
		}
		out, done, err := r.Feed(info, b, int64(i+1))
		if err != nil {
			t.Fatalf("Feed fragment %d: %v", i, err)
		}
		if done {
			if complete != nil {
				t.Fatal("reassembler completed twice")
			}
			complete = out
		}
	}
	if complete == nil {
		t.Fatal("reassembler did not complete the datagram")
	}
	if got := pool.Outstanding(); got != 1 {
		t.Fatalf("pool outstanding after reassembly = %d, want 1 (the output)", got)
	}

	info, err := ip.Parse(complete.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse reassembled: %v", err)
	}
	if info.IsFrag || info.L4Len != 8+16 || !ip.ValidateChecksum(complete.Bytes(), info) {
		t.Fatalf("reassembled packet info = %+v", info)
	}
	handled, err = handler.Handle(complete, info, 2)
	if !handled || err != nil {
		t.Fatalf("Handle(reassembled) = %v, %v; want true, nil", handled, err)
	}
	if len(tx.packets) != 1 {
		t.Fatalf("reassembled echo generated %d replies, want 1", len(tx.packets))
	}
	reply := tx.packets[0]
	ri, err := ip.Parse(reply.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse reply: %v", err)
	}
	if ri.Src != dst.Addr() || ri.Dst != src.Addr() || ri.Proto != 1 {
		t.Fatalf("reply tuple = %v -> %v proto %d", ri.Src, ri.Dst, ri.Proto)
	}
	msg := reply.Bytes()[ri.L4Off : ri.L4Off+ri.L4Len]
	if msg[0] != 0 || ip.Checksum(msg) != 0 {
		t.Fatalf("reply type/checksum = %d/%#x, want echo reply with valid checksum", msg[0], ip.Checksum(msg))
	}

	pool.Put(complete)
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after return = %d, want 0", got)
	}
}

// TestContractIPv4ReassemblyFeedsUDPMux exercises the ownership chain
// pkt.Pool -> ip.Reassembler -> udp.Mux. The completed buffer must carry a valid
// IP/UDP checksum and the caller must still own it after Deliver.
func TestContractIPv4ReassemblyFeedsUDPMux(t *testing.T) {
	remote := mustAddrPort(t, "198.51.100.10:12345")
	local := mustAddrPort(t, "192.0.2.1:5353")
	payload := []byte("contract-udp-payload-across-three-fragments")
	full := testutil.BuildIPv4UDP(remote, local, payload)

	const ihl = 20
	l4len := len(full.Bytes()) - ihl
	chunks := []fragChunk{
		{offset: 0, n: 16, more: true},
		{offset: 16, n: 16, more: true},
		{offset: 32, n: l4len - 32, more: false},
	}
	fragments := fragmentIPv4(t, full.Bytes(), chunks)

	pool := pkt.NewPool(512)
	r := ip.NewReassemblerWithPool(pool)
	var complete *pkt.Buffer
	for i, idx := range []int{2, 0, 1} {
		raw := fragments[idx]
		b := pool.Get()
		copy(b.B, raw)
		b.Len = len(raw)
		info, err := ip.Parse(b.Bytes())
		if err != nil {
			t.Fatalf("ip.Parse fragment %d: %v", idx, err)
		}
		out, done, err := r.Feed(info, b, int64(i+1))
		if err != nil {
			t.Fatalf("Feed fragment %d: %v", idx, err)
		}
		if done {
			if complete != nil {
				t.Fatal("reassembler completed twice")
			}
			complete = out
		}
	}
	if complete == nil {
		t.Fatal("reassembler did not complete the datagram")
	}
	if stats := r.Stats(); stats.Reassembled != 1 || stats.Dropped != 0 {
		t.Fatalf("reassembly stats = %+v", stats)
	}
	if got := pool.Outstanding(); got != 1 {
		t.Fatalf("pool outstanding after reassembly = %d, want 1", got)
	}

	info, err := ip.Parse(complete.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse reassembled: %v", err)
	}
	if info.IsFrag || info.Proto != protoUDP || info.Src != remote.Addr() || info.Dst != local.Addr() {
		t.Fatalf("reassembled info = %+v", info)
	}
	if !ip.ValidateChecksum(complete.Bytes(), info) {
		t.Fatal("reassembled IPv4 header checksum is invalid")
	}
	l4 := complete.Bytes()[info.L4Off : info.L4Off+info.L4Len]
	if ip.L4Checksum(info.Src, info.Dst, protoUDP, l4) != 0 {
		t.Fatal("reassembled UDP checksum is invalid")
	}

	mux := udp.NewMux(udp.Config{}, nil)
	defer mux.Close()
	ep, err := mux.Bind(local)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	handled, err := mux.Deliver(complete, info)
	if !handled || err != nil {
		t.Fatalf("Deliver = %v, %v; want true, nil", handled, err)
	}
	buf := make([]byte, len(payload)+8)
	n, src, err := ep.ReadFrom(buf)
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if string(buf[:n]) != string(payload) || src != remote {
		t.Fatalf("ReadFrom = %q from %v, want %q from %v", buf[:n], src, payload, remote)
	}

	// Deliver is read-only: ownership stays with the caller.
	if complete.Len != 20+8+len(payload) {
		t.Fatalf("Deliver mutated the buffer length to %d", complete.Len)
	}
	pool.Put(complete)
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after return = %d, want 0", got)
	}
}

// TestContractIPv6ExtensionHeadersReachUDPMux verifies that ip.Parse's L4 view
// is what the UDP mux consumes when extension headers precede the datagram.
func TestContractIPv6ExtensionHeadersReachUDPMux(t *testing.T) {
	remote := mustAddrPort(t, "[2001:db8::10]:12345")
	local := mustAddrPort(t, "[2001:db8::1]:5353")
	payload := []byte("ipv6-extension-header-contract")

	udpMsg := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(udpMsg[0:2], remote.Port())
	binary.BigEndian.PutUint16(udpMsg[2:4], local.Port())
	binary.BigEndian.PutUint16(udpMsg[4:6], uint16(len(udpMsg)))
	copy(udpMsg[8:], payload)
	sum := ip.L4Checksum(remote.Addr(), local.Addr(), protoUDP, udpMsg)
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(udpMsg[6:8], sum)

	// IPv6 -> Hop-by-Hop (8 bytes) -> Destination Options (8 bytes) -> UDP.
	const extLen = 16
	b := make([]byte, 40+extLen+len(udpMsg))
	b[0] = 0x60
	binary.BigEndian.PutUint16(b[4:6], uint16(extLen+len(udpMsg)))
	b[6] = 0 // Hop-by-Hop
	b[7] = 64
	s, d := remote.Addr().As16(), local.Addr().As16()
	copy(b[8:24], s[:])
	copy(b[24:40], d[:])
	b[40] = 60 // next: Destination Options
	b[41] = 0
	b[48] = protoUDP
	b[49] = 0
	copy(b[56:], udpMsg)
	in := &pkt.Buffer{B: b, Len: len(b)}

	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	if info.Version != ip.V6 || info.Proto != protoUDP || info.L4Off != 56 || info.L4Len != len(udpMsg) {
		t.Fatalf("extension-header info = %+v", info)
	}
	if ip.L4Checksum(info.Src, info.Dst, protoUDP, in.Bytes()[info.L4Off:info.L4Off+info.L4Len]) != 0 {
		t.Fatal("IPv6 UDP checksum is invalid")
	}

	mux := udp.NewMux(udp.Config{}, nil)
	defer mux.Close()
	ep, err := mux.Bind(local)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	handled, err := mux.Deliver(in, info)
	if !handled || err != nil {
		t.Fatalf("Deliver = %v, %v; want true, nil", handled, err)
	}
	buf := make([]byte, len(payload)+8)
	n, src, err := ep.ReadFrom(buf)
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if string(buf[:n]) != string(payload) || src != remote {
		t.Fatalf("ReadFrom = %q from %v, want %q from %v", buf[:n], src, payload, remote)
	}
}

// TestContractUDPMuxPayloadOwnership pins the buffer boundary between the IP
// parser, udp.Mux and an egress Tx: Deliver and WriteTo must copy payloads so
// callers can immediately reuse their buffers (for example a packet pool).
func TestContractUDPMuxPayloadOwnership(t *testing.T) {
	local := mustAddrPort(t, "192.0.2.1:5353")
	remote := mustAddrPort(t, "198.51.100.10:12345")
	tx := &retainUDPTx{}
	mux := udp.NewMux(udp.Config{}, tx)
	defer mux.Close()

	ep, err := mux.Bind(local)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	payload := []byte("contract-udp-ownership")
	in := xplatBuffer(testutil.BuildIPv4UDP(remote, local, payload).Bytes(), 10)
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	handled, err := mux.Deliver(in, info)
	if !handled || err != nil {
		t.Fatalf("Deliver = %v, %v; want true, nil", handled, err)
	}

	// A pool-backed ingress path may overwrite the whole buffer as soon as
	// Deliver returns; the queued datagram must be independent of it.
	for i := range in.B {
		in.B[i] ^= 0xff
	}
	got := make([]byte, len(payload))
	n, src, err := ep.ReadFrom(got)
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if n != len(payload) || string(got[:n]) != string(payload) || src != remote {
		t.Fatalf("ReadFrom = %q from %v, %v; want %q from %v",
			got[:n], src, err, payload, remote)
	}

	// The application owns the WriteTo buffer and may reuse it immediately.
	out := []byte("contract-udp-egress")
	if n, err := ep.WriteTo(out, remote); err != nil || n != len(out) {
		t.Fatalf("WriteTo = %d, %v", n, err)
	}
	for i := range out {
		out[i] = 0
	}
	if string(tx.payload) != "contract-udp-egress" {
		t.Fatalf("Tx retained %q, want contract-udp-egress", tx.payload)
	}
}

// TestContractReassembledTCPHandshakeReachesNativeEngine covers the other
// defragmentation consumer: after ip.Reassembler, the packet must be accepted by
// the native TCP stack and its SYN-ACK must be a valid IPv4/TCP packet.
func TestContractReassembledTCPHandshakeReachesNativeEngine(t *testing.T) {
	client := mustAddrPort(t, "198.51.100.10:40000")
	server := mustAddrPort(t, "192.0.2.1:8080")
	syn := buildTCPv4(client, server, 12345, tcpFlagSYN, 64240)
	full := syn.Bytes()
	chunks := []fragChunk{
		{offset: 0, n: 16, more: true},
		{offset: 16, n: len(full) - 20 - 16, more: false},
	}
	fragments := fragmentIPv4(t, full, chunks)

	r := ip.NewReassembler()
	var reassembled *pkt.Buffer
	for i, raw := range fragments {
		b := &pkt.Buffer{B: raw, Len: len(raw)}
		info, err := ip.Parse(b.Bytes())
		if err != nil {
			t.Fatalf("ip.Parse fragment %d: %v", i, err)
		}
		out, done, err := r.Feed(info, b, int64(i+1))
		if err != nil {
			t.Fatalf("Feed fragment %d: %v", i, err)
		}
		if done {
			reassembled = out
		}
	}
	if reassembled == nil {
		t.Fatal("reassembler did not complete the SYN")
	}

	cfg := native.DefaultConfig()
	cfg.Now = func() int64 { return 0 }
	cfg.ISN = func() uint32 { return 9000 }
	cfg.TickInterval = time.Hour
	cfg.ShutdownGrace = 20 * time.Millisecond
	engine, err := native.New(cfg)
	if err != nil {
		t.Fatalf("native.New: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		_ = engine.Close(ctx)
	}()

	var mu sync.Mutex
	var outbound []*pkt.Buffer
	engine.SetSink(func(b *pkt.Buffer) error {
		mu.Lock()
		outbound = append(outbound, b)
		mu.Unlock()
		return nil
	})
	if _, err := engine.Listen(server); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	if err := engine.Inject(reassembled); err != nil {
		t.Fatalf("Inject(reassembled SYN): %v", err)
	}

	mu.Lock()
	replies := append([]*pkt.Buffer(nil), outbound...)
	mu.Unlock()
	if len(replies) != 1 {
		t.Fatalf("native engine emitted %d packets, want one SYN-ACK", len(replies))
	}
	reply := replies[0]
	info, err := ip.Parse(reply.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse SYN-ACK: %v", err)
	}
	if info.Version != ip.V4 || info.Proto != protoTCP {
		t.Fatalf("SYN-ACK info = %+v", info)
	}
	if info.Src != server.Addr() || info.Dst != client.Addr() {
		t.Fatalf("SYN-ACK tuple = %v -> %v", info.Src, info.Dst)
	}
	if !ip.ValidateChecksum(reply.Bytes(), info) {
		t.Fatal("SYN-ACK IPv4 header checksum is invalid")
	}
	tcp := reply.Bytes()[info.L4Off : info.L4Off+info.L4Len]
	if len(tcp) < 20 {
		t.Fatalf("SYN-ACK TCP header is %d bytes", len(tcp))
	}
	if got := binary.BigEndian.Uint16(tcp[0:2]); got != server.Port() {
		t.Fatalf("SYN-ACK source port = %d, want %d", got, server.Port())
	}
	if got := binary.BigEndian.Uint16(tcp[2:4]); got != client.Port() {
		t.Fatalf("SYN-ACK destination port = %d, want %d", got, client.Port())
	}
	if flags := tcp[13]; flags&(tcpFlagSYN|tcpFlagACK) != tcpFlagSYN|tcpFlagACK {
		t.Fatalf("SYN-ACK flags = %#x, want SYN|ACK", flags)
	}
	if ip.L4Checksum(info.Src, info.Dst, protoTCP, tcp) != 0 {
		t.Fatal("SYN-ACK TCP checksum is invalid")
	}
}
