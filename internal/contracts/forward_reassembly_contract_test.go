package contracts_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/forward"
	"github.com/medivhc/fwdstack/internal/hostpath"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/testutil"
	"github.com/medivhc/fwdstack/internal/udp"
)

func contractParseConfigRoutes(t *testing.T, doc string) (config.Config, route.Table) {
	t.Helper()
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	idx := make(map[string]int, len(cfg.Ifaces))
	for i, iface := range cfg.Ifaces {
		idx[iface.Name] = i
	}
	routes := route.New()
	for i, rc := range cfg.Routes {
		dst, err := netip.ParsePrefix(rc.Dst)
		if err != nil {
			t.Fatalf("routes[%d] dst: %v", i, err)
		}
		if err := routes.Add(route.Route{Dst: dst.Masked(), IfIndex: idx[rc.Iface], Metric: rc.Metric}); err != nil {
			t.Fatalf("routes.Add[%d]: %v", i, err)
		}
	}
	return cfg, routes
}

func contractAddConfigIfaces(t *testing.T, eng *forward.Engine, cfg config.Config, devs ...*contractDevice) {
	t.Helper()
	if len(devs) != len(cfg.Ifaces) {
		t.Fatalf("contractAddConfigIfaces: %d devices for %d interfaces", len(devs), len(cfg.Ifaces))
	}
	for i, iface := range cfg.Ifaces {
		addrs := make([]netip.Prefix, 0, len(iface.Addrs))
		for _, raw := range iface.Addrs {
			p, err := netip.ParsePrefix(raw)
			if err != nil {
				t.Fatalf("iface %s addr %q: %v", iface.Name, raw, err)
			}
			addrs = append(addrs, p)
		}
		if err := eng.AddInterface(forward.Interface{
			ID:      i,
			Name:    iface.Name,
			Device:  devs[i],
			MTU:     iface.MTU,
			Addrs:   addrs,
			Forward: iface.Forward,
		}); err != nil {
			t.Fatalf("AddInterface %s: %v", iface.Name, err)
		}
	}
}

func contractBuffer(raw []byte) *pkt.Buffer {
	b := make([]byte, len(raw))
	copy(b, raw)
	return &pkt.Buffer{B: b, Len: len(b)}
}

func contractIPv6UDP(t *testing.T, src, dst netip.AddrPort, payload []byte) []byte {
	t.Helper()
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
	return buildIPv6Packet(src.Addr(), dst.Addr(), protoUDP, l4).Bytes()
}

// contractFragmentIPv6 splits a plain IPv6/IPv4 packet (40-byte IPv6 header,
// no pre-fragment extension headers) into non-overlapping Fragment-header
// fragments. Offsets are relative to the start of the fragmentable payload.
func contractFragmentIPv6(t *testing.T, full []byte, chunks []fragChunk, id uint32) [][]byte {
	t.Helper()
	const hdr = 40
	if len(full) < hdr {
		t.Fatalf("IPv6 packet too short: %d", len(full))
	}
	next := full[6]
	out := make([][]byte, 0, len(chunks))
	for i, ch := range chunks {
		if ch.offset < 0 || ch.n < 0 || ch.offset%8 != 0 || hdr+ch.offset+ch.n > len(full) {
			t.Fatalf("chunk %d: invalid range offset=%d n=%d packet=%d", i, ch.offset, ch.n, len(full))
		}
		if ch.more && ch.n%8 != 0 {
			t.Fatalf("chunk %d: non-final fragment length %d is not a multiple of 8", i, ch.n)
		}
		frag := make([]byte, hdr+8+ch.n)
		copy(frag[:hdr], full[:hdr])
		binary.BigEndian.PutUint16(frag[4:6], uint16(8+ch.n))
		frag[6] = 44 // Fragment header
		frag[hdr] = next
		off := uint16(ch.offset)
		if ch.more {
			off |= 0x1
		}
		binary.BigEndian.PutUint16(frag[hdr+2:hdr+4], off)
		binary.BigEndian.PutUint32(frag[hdr+4:hdr+8], id)
		copy(frag[hdr+8:], full[hdr+ch.offset:hdr+ch.offset+ch.n])
		out = append(out, frag)
	}
	return out
}

// TestContractIPv6FragmentIngressForwardAndLocalDelivery fixes the P52 IPv6
// reassembly chain at the cross-package level: out-of-order fragments enter
// forward.Engine.Ingest, incomplete fragments are buffered without an egress
// write or malformed drop, the completed datagram is routed with a decremented
// hop limit (Fragment header removed, UDPv6 checksum/payload preserved), and a
// fragment destined for a bound local UDP endpoint is delivered to the mux so
// the endpoint's WriteTo reply leaves through Engine.SendUDP.
func TestContractIPv6FragmentIngressForwardAndLocalDelivery(t *testing.T) {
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
	var err error
	eng, err = forward.New(cfg, forward.Dependencies{
		Clock:  clk,
		Pool:   pool,
		Routes: routes,
		UDP:    udpMux,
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

	// 1. Forwarded fragmented UDP: second fragment first (buffered), then the
	// first fragment completes reassembly and egresses on tun1.
	remote := netip.MustParseAddrPort("[2001:db8:1::2]:40000")
	forwardDst := netip.MustParseAddrPort("[2001:db8:2::2]:5353")
	fwdPayload := []byte("contract-ipv6-fragmented-forward-payload")
	full := contractIPv6UDP(t, remote, forwardDst, fwdPayload)
	fwdFrags := contractFragmentIPv6(t, full, []fragChunk{
		{offset: 0, n: 24, more: true},
		{offset: 24, n: len(full) - 40 - 24, more: false},
	}, 0x5301)

	if v := eng.Ingest(0, contractBuffer(fwdFrags[1]), 10); v != forward.VerdictDrop {
		t.Fatalf("partial IPv6 fragment verdict = %v, want VerdictDrop", v)
	}
	if got := len(dev1.written()); got != 0 {
		t.Fatalf("egress writes after partial IPv6 fragment = %d, want 0", got)
	}
	if snap := eng.Snapshot(); snap.Global.Drops != 0 || snap.Global.Packets != 1 {
		t.Fatalf("stats after buffered IPv6 fragment = %+v", snap.Global)
	}

	if v := eng.Ingest(0, contractBuffer(fwdFrags[0]), 20); v != forward.VerdictForward {
		t.Fatalf("completing IPv6 fragment verdict = %v, want VerdictForward", v)
	}
	if got := len(dev0.written()); got != 0 {
		t.Fatalf("ingress tun0 writes on forwarded IPv6 fragment = %d, want 0", got)
	}
	out := dev1.written()
	if len(out) != 1 {
		t.Fatalf("tun1 writes after IPv6 reassembly = %d, want 1", len(out))
	}
	info, err := ip.Parse(out[0])
	if err != nil {
		t.Fatalf("parse reassembled forwarded IPv6 packet: %v", err)
	}
	if info.Version != ip.V6 || info.IsFrag || info.Proto != protoUDP || info.IHL != 40 || info.TTL != 63 {
		t.Fatalf("reassembled forwarded IPv6 header = %+v", info)
	}
	if info.Src != remote.Addr() || info.Dst != forwardDst.Addr() {
		t.Fatalf("reassembled forwarded tuple = %v -> %v", info.Src, info.Dst)
	}
	if got := binary.BigEndian.Uint16(out[0][4:6]); got != uint16(len(fwdPayload)+8) {
		t.Fatalf("reassembled IPv6 payload length = %d, want %d", got, len(fwdPayload)+8)
	}
	l4 := out[0][info.L4Off : info.L4Off+info.L4Len]
	if ip.L4Checksum(info.Src, info.Dst, protoUDP, l4) != 0 {
		t.Fatal("forwarded IPv6 UDP checksum invalid")
	}
	if got := l4[8:]; !bytes.Equal(got, fwdPayload) {
		t.Fatalf("forwarded IPv6 payload = %q, want %q", got, fwdPayload)
	}

	// 2. Local fragmented UDP: completed datagram is delivered to the bound
	// endpoint; WriteTo replies through Engine.SendUDP.
	localEP := netip.MustParseAddrPort("[2001:db8:1::1]:5353")
	ep, err := udpMux.Bind(localEP)
	if err != nil {
		t.Fatalf("udp.Mux.Bind: %v", err)
	}
	localRemote := netip.MustParseAddrPort("[2001:db8:2::9]:41000")
	localPayload := []byte("contract-ipv6-fragmented-local")
	localFull := contractIPv6UDP(t, localRemote, localEP, localPayload)
	localFrags := contractFragmentIPv6(t, localFull, []fragChunk{
		{offset: 0, n: 16, more: true},
		{offset: 16, n: len(localFull) - 40 - 16, more: false},
	}, 0x5302)

	if v := eng.Ingest(0, contractBuffer(localFrags[1]), 30); v != forward.VerdictDrop {
		t.Fatalf("partial local IPv6 fragment verdict = %v, want VerdictDrop", v)
	}
	if v := eng.Ingest(0, contractBuffer(localFrags[0]), 40); v != forward.VerdictLocal {
		t.Fatalf("completing local IPv6 fragment verdict = %v, want VerdictLocal", v)
	}
	if got := len(dev0.written()); got != 0 {
		t.Fatalf("tun0 writes on local IPv6 fragment = %d, want 0", got)
	}
	buf := make([]byte, 128)
	n, src, err := ep.ReadFrom(buf)
	if err != nil {
		t.Fatalf("endpoint ReadFrom: %v", err)
	}
	if !bytes.Equal(buf[:n], localPayload) || src != localRemote {
		t.Fatalf("local IPv6 UDP delivery = %q from %v, want %q from %v", buf[:n], src, localPayload, localRemote)
	}
	if _, err := ep.WriteTo(buf[:n], src); err != nil {
		t.Fatalf("endpoint WriteTo: %v", err)
	}
	writes1 := dev1.written()
	if len(writes1) != 2 {
		t.Fatalf("tun1 writes after local IPv6 UDP reply = %d, want 2", len(writes1))
	}
	reply := writes1[1]
	replyInfo, err := ip.Parse(reply)
	if err != nil {
		t.Fatalf("parse IPv6 UDP reply: %v", err)
	}
	if replyInfo.Version != ip.V6 || replyInfo.Proto != protoUDP || replyInfo.TTL != 64 ||
		replyInfo.Src != localEP.Addr() || replyInfo.Dst != localRemote.Addr() {
		t.Fatalf("IPv6 UDP reply header = %+v", replyInfo)
	}
	replyL4 := reply[replyInfo.L4Off : replyInfo.L4Off+replyInfo.L4Len]
	if binary.BigEndian.Uint16(replyL4[0:2]) != localEP.Port() ||
		binary.BigEndian.Uint16(replyL4[2:4]) != localRemote.Port() {
		t.Fatalf("IPv6 UDP reply ports = %d -> %d",
			binary.BigEndian.Uint16(replyL4[0:2]), binary.BigEndian.Uint16(replyL4[2:4]))
	}
	if ip.L4Checksum(replyInfo.Src, replyInfo.Dst, protoUDP, replyL4) != 0 {
		t.Fatal("IPv6 UDP reply checksum invalid")
	}
	if got := replyL4[8:]; !bytes.Equal(got, localPayload) {
		t.Fatalf("IPv6 UDP reply payload = %q, want %q", got, localPayload)
	}

	snap := eng.Snapshot()
	wantPackets := uint64(4)
	wantBytes := uint64(len(fwdFrags[0]) + len(fwdFrags[1]) + len(localFrags[0]) + len(localFrags[1]))
	if snap.Global.Packets != wantPackets || snap.Global.Bytes != wantBytes || snap.Global.Drops != 0 {
		t.Fatalf("global stats after IPv6 fragment paths = %+v, want packets=%d bytes=%d drops=0",
			snap.Global, wantPackets, wantBytes)
	}
	if snap.Ifaces[0].Counters.Packets != wantPackets || snap.Ifaces[0].Counters.Bytes != wantBytes ||
		snap.Ifaces[0].Counters.Drops != 0 {
		t.Fatalf("iface 0 stats after IPv6 fragment paths = %+v", snap.Ifaces[0].Counters)
	}
}

// TestContractIPv4FragmentForwardAndMalformedDrop fixes the IPv4 side of the
// same reassembly-before-forwarding contract plus the error boundary: three
// out-of-order fragments reassemble and forward with TTL-1, valid checksums
// and payload preserved; a conflicting overlap is rejected as one forward
// malformed drop with no egress write; and later valid traffic still forwards.
func TestContractIPv4FragmentForwardAndMalformedDrop(t *testing.T) {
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
  - dst: 10.0.2.0/24
    iface: tun1
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	clk := clock.NewVirtualClock(1_000)
	pool := pkt.NewPool(65535)
	collector := stats.NewCollector()
	eng, err := forward.New(cfg, forward.Dependencies{
		Clock:  clk,
		Pool:   pool,
		Routes: routes,
		Stats:  collector,
	})
	if err != nil {
		t.Fatalf("forward.New: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close(context.Background()) })
	dev0 := &contractDevice{name: "tun0"}
	dev1 := &contractDevice{name: "tun1"}
	contractAddConfigIfaces(t, eng, cfg, dev0, dev1)

	// 1. Three fragments arrive 3-1-2: the first two are buffered without a
	// malformed drop, the last completes and forwards.
	remote := netip.MustParseAddrPort("10.0.0.2:40000")
	forwardDst := netip.MustParseAddrPort("10.0.1.2:5353")
	payload := []byte("contract-ipv4-fragmented-forward-payload")
	full := testutil.BuildIPv4UDP(remote, forwardDst, payload)
	raw := append([]byte(nil), full.Bytes()...)
	l4len := len(raw) - 20
	frags := fragmentIPv4(t, raw, []fragChunk{
		{offset: 0, n: 16, more: true},
		{offset: 16, n: 16, more: true},
		{offset: 32, n: l4len - 32, more: false},
	})

	for i, idx := range []int{2, 0} {
		if v := eng.Ingest(0, contractBuffer(frags[idx]), int64(i+1)); v != forward.VerdictDrop {
			t.Fatalf("partial IPv4 fragment[%d] verdict = %v, want VerdictDrop", idx, v)
		}
	}
	if got := len(dev1.written()); got != 0 {
		t.Fatalf("egress writes after partial IPv4 fragments = %d, want 0", got)
	}
	if snap := eng.Snapshot(); snap.Global.Drops != 0 || snap.Global.Packets != 2 {
		t.Fatalf("stats after buffered IPv4 fragments = %+v", snap.Global)
	}
	if v := eng.Ingest(0, contractBuffer(frags[1]), 3); v != forward.VerdictForward {
		t.Fatalf("completing IPv4 fragment verdict = %v, want VerdictForward", v)
	}
	if got := len(dev0.written()); got != 0 {
		t.Fatalf("ingress tun0 writes on forwarded IPv4 fragments = %d, want 0", got)
	}
	out := dev1.written()
	if len(out) != 1 {
		t.Fatalf("tun1 writes after IPv4 reassembly = %d, want 1", len(out))
	}
	info, err := ip.Parse(out[0])
	if err != nil {
		t.Fatalf("parse reassembled forwarded IPv4 packet: %v", err)
	}
	if info.Version != ip.V4 || info.IsFrag || info.Proto != protoUDP || info.IHL != 20 || info.TTL != 63 {
		t.Fatalf("reassembled forwarded IPv4 header = %+v", info)
	}
	if info.Src != remote.Addr() || info.Dst != forwardDst.Addr() {
		t.Fatalf("reassembled forwarded IPv4 tuple = %v -> %v", info.Src, info.Dst)
	}
	if !ip.ValidateChecksum(out[0], info) {
		t.Fatal("forwarded IPv4 header checksum invalid")
	}
	l4 := out[0][info.L4Off : info.L4Off+info.L4Len]
	if ip.L4Checksum(info.Src, info.Dst, protoUDP, l4) != 0 {
		t.Fatal("forwarded IPv4 UDP checksum invalid")
	}
	if got := l4[8:]; !bytes.Equal(got, payload) {
		t.Fatalf("forwarded IPv4 payload = %q, want %q", got, payload)
	}
	snap := eng.Snapshot()
	wantBytes := uint64(len(frags[0]) + len(frags[1]) + len(frags[2]))
	if snap.Global.Packets != 3 || snap.Global.Bytes != wantBytes || snap.Global.Drops != 0 {
		t.Fatalf("global stats after IPv4 reassembly = %+v, want packets=3 bytes=%d drops=0", snap.Global, wantBytes)
	}
	if snap.Ifaces[0].Counters.Packets != 3 || snap.Ifaces[0].Counters.Bytes != wantBytes ||
		snap.Ifaces[0].Counters.Drops != 0 {
		t.Fatalf("iface 0 stats after IPv4 reassembly = %+v", snap.Ifaces[0].Counters)
	}

	// 2. Overlapping fragments with a conflicting byte must be rejected as
	// malformed and counted once by forward, with no egress write.
	badFull := testutil.BuildIPv4UDP(
		netip.MustParseAddrPort("10.0.0.2:40001"),
		netip.MustParseAddrPort("10.0.1.3:5353"),
		[]byte("overlap-conflict-payload"),
	).Bytes()
	badRaw := append([]byte(nil), badFull...)
	badL4Len := len(badRaw) - 20
	badFrags := fragmentIPv4(t, badRaw, []fragChunk{
		{offset: 0, n: 16, more: true},
		{offset: 8, n: badL4Len - 8, more: false},
	})
	// The second fragment begins at transport offset 8; flip the overlapping
	// byte so reassembly detects a conflict with the first fragment.
	badFrags[1][20] ^= 0xff
	if v := eng.Ingest(0, contractBuffer(badFrags[0]), 10); v != forward.VerdictDrop {
		t.Fatalf("first overlapping IPv4 fragment verdict = %v, want VerdictDrop", v)
	}
	if snap := eng.Snapshot(); snap.Global.Drops != 0 {
		t.Fatalf("drops after first overlapping fragment = %+v, want 0", snap.Global)
	}
	if v := eng.Ingest(0, contractBuffer(badFrags[1]), 11); v != forward.VerdictDrop {
		t.Fatalf("conflicting overlapping IPv4 fragment verdict = %v, want VerdictDrop", v)
	}
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("tun1 writes after malformed IPv4 overlap = %d, want 1", got)
	}
	snap = eng.Snapshot()
	if snap.Global.Packets != 5 || snap.Global.Drops != 1 {
		t.Fatalf("global stats after malformed IPv4 overlap = %+v, want packets=5 drops=1", snap.Global)
	}
	if snap.Ifaces[0].Counters.Packets != 5 || snap.Ifaces[0].Counters.Drops != 1 {
		t.Fatalf("iface 0 stats after malformed IPv4 overlap = %+v", snap.Ifaces[0].Counters)
	}

	// 3. A subsequent valid datagram still forwards and leaves the drop count
	// unchanged.
	after := testutil.BuildIPv4UDP(
		netip.MustParseAddrPort("10.0.0.2:40002"),
		netip.MustParseAddrPort("10.0.1.4:5353"),
		[]byte("after-malformed-overlap"),
	)
	if v := eng.Ingest(0, after, 20); v != forward.VerdictForward {
		t.Fatalf("valid IPv4 packet after malformed overlap verdict = %v, want VerdictForward", v)
	}
	if got := len(dev1.written()); got != 2 {
		t.Fatalf("tun1 writes after valid packet following overlap = %d, want 2", got)
	}
	if snap := eng.Snapshot(); snap.Global.Drops != 1 || snap.Global.Packets != 6 {
		t.Fatalf("global stats after recovery packet = %+v, want packets=6 drops=1", snap.Global)
	}
}

// TestContractLocalTCPTerminationGateAndErrors fixes the hostpath -> forward ->
// tcpterm/native local termination boundary: a TCP SYN whose destination is not
// a local hostpath address is routed out tun1, a local SYN is intercepted
// before routing and handed to the native stack which emits a valid SYN-ACK
// through its sink, and a local SYN with a corrupt TCP checksum is rejected by
// the native stack and surfaces as one forward drop with no device write.
func TestContractLocalTCPTerminationGateAndErrors(t *testing.T) {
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
  - dst: 10.0.2.0/24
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
	if ln.Addr() != server {
		t.Fatalf("native listener addr = %v, want %v", ln.Addr(), server)
	}
	var mu sync.Mutex
	var outbound [][]byte
	nativeEng.SetSink(func(b *pkt.Buffer) error {
		mu.Lock()
		outbound = append(outbound, append([]byte(nil), b.Bytes()...))
		mu.Unlock()
		return nil
	})
	outboundCopy := func() [][]byte {
		mu.Lock()
		defer mu.Unlock()
		out := make([][]byte, len(outbound))
		for i := range outbound {
			out[i] = append([]byte(nil), outbound[i]...)
		}
		return out
	}

	hp := hostpath.New()
	hp.AddAddr(netip.MustParsePrefix("10.0.0.1/24"))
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
	dev0 := &contractDevice{name: "tun0"}
	dev1 := &contractDevice{name: "tun1"}
	contractAddConfigIfaces(t, eng, cfg, dev0, dev1)

	// 1. Non-local TCP SYN is forwarded, not terminated.
	client := netip.MustParseAddrPort("10.0.0.2:40000")
	forwardDst := netip.MustParseAddrPort("10.0.2.9:8080")
	syn := buildTCPv4(client, forwardDst, 12345, tcpFlagSYN, 64240)
	if v := eng.Ingest(0, syn, 10); v != forward.VerdictForward {
		t.Fatalf("non-local TCP SYN verdict = %v, want VerdictForward", v)
	}
	if got := len(dev0.written()); got != 0 {
		t.Fatalf("tun0 writes on forwarded TCP SYN = %d, want 0", got)
	}
	writes1 := dev1.written()
	if len(writes1) != 1 {
		t.Fatalf("tun1 writes on forwarded TCP SYN = %d, want 1", len(writes1))
	}
	fwdInfo, err := ip.Parse(writes1[0])
	if err != nil {
		t.Fatalf("parse forwarded TCP SYN: %v", err)
	}
	if fwdInfo.Version != ip.V4 || fwdInfo.Proto != protoTCP || fwdInfo.TTL != 63 ||
		fwdInfo.Src != client.Addr() || fwdInfo.Dst != forwardDst.Addr() {
		t.Fatalf("forwarded TCP SYN header = %+v", fwdInfo)
	}
	if !ip.ValidateChecksum(writes1[0], fwdInfo) {
		t.Fatal("forwarded TCP SYN IPv4 checksum invalid")
	}
	fwdTCP := writes1[0][fwdInfo.L4Off : fwdInfo.L4Off+fwdInfo.L4Len]
	if fwdTCP[13]&tcpFlagSYN == 0 || ip.L4Checksum(fwdInfo.Src, fwdInfo.Dst, protoTCP, fwdTCP) != 0 {
		t.Fatalf("forwarded TCP SYN flags/checksum invalid: flags=%#x", fwdTCP[13])
	}
	if got := outboundCopy(); len(got) != 0 {
		t.Fatalf("native sink emitted %d packets for non-local SYN, want 0", len(got))
	}
	if st := nativeEng.Stats(); st.Injected != 0 || st.Outbound != 0 || st.InjectDrops != 0 {
		t.Fatalf("native stats after non-local SYN = %+v", st)
	}

	// 2. Local TCP SYN is intercepted and answered by native with SYN-ACK.
	const localSeq = 777
	synLocal := buildTCPv4(client, server, localSeq, tcpFlagSYN, 64240)
	if v := eng.Ingest(0, synLocal, 20); v != forward.VerdictTerminated {
		t.Fatalf("local TCP SYN verdict = %v, want VerdictTerminated", v)
	}
	if got := len(dev0.written()); got != 0 {
		t.Fatalf("tun0 writes on local TCP SYN = %d, want 0", got)
	}
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("tun1 writes after local TCP SYN = %d, want 1", got)
	}
	replies := outboundCopy()
	if len(replies) != 1 {
		t.Fatalf("native sink packets after local SYN = %d, want 1", len(replies))
	}
	replyInfo, err := ip.Parse(replies[0])
	if err != nil {
		t.Fatalf("parse native SYN-ACK: %v", err)
	}
	if replyInfo.Version != ip.V4 || replyInfo.Proto != protoTCP ||
		replyInfo.Src != server.Addr() || replyInfo.Dst != client.Addr() {
		t.Fatalf("native SYN-ACK header = %+v", replyInfo)
	}
	if !ip.ValidateChecksum(replies[0], replyInfo) {
		t.Fatal("native SYN-ACK IPv4 checksum invalid")
	}
	replyTCP := replies[0][replyInfo.L4Off : replyInfo.L4Off+replyInfo.L4Len]
	if len(replyTCP) < 20 {
		t.Fatalf("native SYN-ACK TCP header = %d bytes", len(replyTCP))
	}
	if binary.BigEndian.Uint16(replyTCP[0:2]) != server.Port() ||
		binary.BigEndian.Uint16(replyTCP[2:4]) != client.Port() {
		t.Fatalf("native SYN-ACK ports = %d -> %d, want %d -> %d",
			binary.BigEndian.Uint16(replyTCP[0:2]), binary.BigEndian.Uint16(replyTCP[2:4]),
			server.Port(), client.Port())
	}
	if flags := replyTCP[13]; flags&(tcpFlagSYN|tcpFlagACK) != tcpFlagSYN|tcpFlagACK {
		t.Fatalf("native SYN-ACK flags = %#x, want SYN|ACK", flags)
	}
	if ack := binary.BigEndian.Uint32(replyTCP[8:12]); ack != localSeq+1 {
		t.Fatalf("native SYN-ACK ack = %d, want %d", ack, localSeq+1)
	}
	if ip.L4Checksum(replyInfo.Src, replyInfo.Dst, protoTCP, replyTCP) != 0 {
		t.Fatal("native SYN-ACK TCP checksum invalid")
	}
	if st := nativeEng.Stats(); st.Injected != 1 || st.Outbound != 1 || st.InjectDrops != 0 {
		t.Fatalf("native stats after local SYN = %+v", st)
	}

	// 3. Local SYN with a corrupt TCP checksum is rejected by native and
	// translated into one forward drop with no egress write or new sink packet.
	badClient := netip.MustParseAddrPort("10.0.0.3:40001")
	badSyn := buildTCPv4(badClient, server, 888, tcpFlagSYN, 64240)
	badSyn.B[20+16] ^= 0xff // TCP checksum byte; IPv4 header checksum stays valid
	if v := eng.Ingest(0, badSyn, 30); v != forward.VerdictDrop {
		t.Fatalf("bad-checksum local TCP SYN verdict = %v, want VerdictDrop", v)
	}
	if got := len(dev0.written()); got != 0 {
		t.Fatalf("tun0 writes on bad-checksum local TCP SYN = %d, want 0", got)
	}
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("tun1 writes after bad-checksum local TCP SYN = %d, want 1", got)
	}
	if got := outboundCopy(); len(got) != 1 {
		t.Fatalf("native sink packets after bad-checksum SYN = %d, want 1", len(got))
	}
	if st := nativeEng.Stats(); st.Injected != 1 || st.InjectDrops != 1 || st.Outbound != 1 {
		t.Fatalf("native stats after bad-checksum SYN = %+v", st)
	}
	snap := eng.Snapshot()
	if snap.Global.Packets != 3 || snap.Global.Drops != 1 {
		t.Fatalf("forward global stats after TCP termination path = %+v, want packets=3 drops=1", snap.Global)
	}
	if snap.Ifaces[0].Counters.Packets != 3 || snap.Ifaces[0].Counters.Drops != 1 {
		t.Fatalf("forward iface 0 stats after TCP termination path = %+v", snap.Ifaces[0].Counters)
	}
}
