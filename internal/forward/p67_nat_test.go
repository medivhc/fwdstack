package forward

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/trace"
)

func TestIngestConntrackNATForwardReplyAndGC(t *testing.T) {
	clk := clock.NewVirtualClock(1000)
	pool := pkt.NewPool(4096)
	_ = pool
	n := nat.New(nat.Config{
		Enabled: true,
		SNAT: []nat.SNATRule{{
			OutIf:  1,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     netip.MustParseAddr("203.0.113.1"),
		}},
		DNAT: []nat.DNATRule{{
			InIf:    1,
			Proto:   17,
			Dest:    netip.MustParseAddrPort("203.0.113.1:8080"),
			To:      netip.MustParseAddrPort("10.0.1.2:80"),
			Enabled: true,
		}},
		PortMin: 40000,
		PortMax: 40010,
	}, clk)
	// Wire the same OnDelete callback the daemon uses so expiry frees ports.
	ct := conntrack.New(conntrack.Config{
		MaxEntries: 16,
		GCInterval: 1 << 60,
		OnDelete:   n.Release,
	}, clk)
	defer ct.Close()

	routes := route.New()
	for _, rt := range []route.Route{
		{Dst: netip.MustParsePrefix("10.0.0.0/24"), IfIndex: 0},
		{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1},
		{Dst: netip.MustParsePrefix("0.0.0.0/0"), IfIndex: 1},
	} {
		if err := routes.Add(rt); err != nil {
			t.Fatal(err)
		}
	}
	collector := stats.NewCollector()
	e, err := New(config.Config{}, Dependencies{
		Clock:     clk,
		Conntrack: ct,
		NAT:       n,
		Routes:    routes,
		Stats:     collector,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	dev0 := newMemDevice("tun0")
	dev1 := newMemDevice("tun1")
	for _, iface := range []Interface{
		{ID: 0, Device: dev0, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true},
		{ID: 1, Device: dev1, Addrs: []netip.Prefix{netip.MustParsePrefix("203.0.113.1/24"), netip.MustParsePrefix("10.0.1.1/24")}, Forward: true},
	} {
		if err := e.AddInterface(iface); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Original SNAT flow: 10.0.0.2:40000 -> 198.51.100.20:53 becomes
	// 203.0.113.1:40000 -> 198.51.100.20:53 on tun1.
	fwd := mustUDPPacket(t, "10.0.0.2:40000", "198.51.100.20:53", []byte("query"))
	if v := e.Ingest(0, packetBuffer(fwd), 1000); v != VerdictForward {
		t.Fatalf("SNAT forward verdict = %v", v)
	}
	out := dev1.written()
	if len(out) != 1 {
		t.Fatalf("tun1 writes = %d, want 1", len(out))
	}
	info, err := ip.Parse(out[0])
	if err != nil {
		t.Fatal(err)
	}
	if info.Src.String() != "203.0.113.1" || info.Dst.String() != "198.51.100.20" ||
		info.TTL != 63 || !ip.ValidateChecksum(out[0], info) {
		t.Fatalf("SNAT forward header = %+v", info)
	}
	l4 := out[0][info.L4Off : info.L4Off+info.L4Len]
	if binary.BigEndian.Uint16(l4[0:2]) != 40000 || binary.BigEndian.Uint16(l4[2:4]) != 53 {
		t.Fatalf("SNAT forward ports = %d/%d", binary.BigEndian.Uint16(l4[0:2]), binary.BigEndian.Uint16(l4[2:4]))
	}
	if ip.L4Checksum(info.Src, info.Dst, 17, l4) != 0 || !bytes.Equal(l4[8:], []byte("query")) {
		t.Fatal("SNAT forward UDP checksum/payload invalid")
	}

	// 2. Reply hits the same entry through KeyReply and is translated back to
	// the original internal address before egress on tun0.
	reply := mustUDPPacket(t, "198.51.100.20:53", "203.0.113.1:40000", []byte("answer"))
	if v := e.Ingest(1, packetBuffer(reply), 1001); v != VerdictForward {
		t.Fatalf("SNAT reply verdict = %v", v)
	}
	back := dev0.written()
	if len(back) != 1 {
		t.Fatalf("tun0 writes = %d, want 1", len(back))
	}
	rinfo, err := ip.Parse(back[0])
	if err != nil {
		t.Fatal(err)
	}
	if rinfo.Src.String() != "198.51.100.20" || rinfo.Dst.String() != "10.0.0.2" ||
		!ip.ValidateChecksum(back[0], rinfo) {
		t.Fatalf("SNAT reply header = %+v", rinfo)
	}
	rl4 := back[0][rinfo.L4Off : rinfo.L4Off+rinfo.L4Len]
	if binary.BigEndian.Uint16(rl4[2:4]) != 40000 || ip.L4Checksum(rinfo.Src, rinfo.Dst, 17, rl4) != 0 ||
		!bytes.Equal(rl4[8:], []byte("answer")) {
		t.Fatal("SNAT reply UDP checksum/port/payload invalid")
	}
	if entries := ct.Stats().Entries; entries != 1 {
		t.Fatalf("conntrack entries after reply = %d, want 1 (same entry)", entries)
	}

	// 3. DNAT: external client hits the published 203.0.113.1:8080 on tun1
	// and is delivered to 10.0.1.2:80. The reply is translated back to the
	// published address:port.
	dnatIn := mustUDPPacket(t, "192.0.2.10:50000", "203.0.113.1:8080", []byte("pub"))
	if v := e.Ingest(1, packetBuffer(dnatIn), 1002); v != VerdictForward {
		t.Fatalf("DNAT forward verdict = %v", v)
	}
	out = dev1.written()
	if len(out) != 2 {
		t.Fatalf("tun1 writes after DNAT = %d, want 2", len(out))
	}
	dinfo, err := ip.Parse(out[1])
	if err != nil {
		t.Fatal(err)
	}
	if dinfo.Src.String() != "192.0.2.10" || dinfo.Dst.String() != "10.0.1.2" {
		t.Fatalf("DNAT forward header = %+v", dinfo)
	}
	dl4 := out[1][dinfo.L4Off : dinfo.L4Off+dinfo.L4Len]
	if binary.BigEndian.Uint16(dl4[0:2]) != 50000 || binary.BigEndian.Uint16(dl4[2:4]) != 80 {
		t.Fatalf("DNAT forward ports = %d/%d", binary.BigEndian.Uint16(dl4[0:2]), binary.BigEndian.Uint16(dl4[2:4]))
	}
	dnatReply := mustUDPPacket(t, "10.0.1.2:80", "192.0.2.10:50000", []byte("pub-reply"))
	if v := e.Ingest(1, packetBuffer(dnatReply), 1003); v != VerdictForward {
		t.Fatalf("DNAT reply verdict = %v", v)
	}
	out = dev1.written()
	if len(out) != 3 {
		t.Fatalf("tun1 writes after DNAT reply = %d, want 3", len(out))
	}
	drInfo, err := ip.Parse(out[2])
	if err != nil {
		t.Fatal(err)
	}
	if drInfo.Src.String() != "203.0.113.1" || drInfo.Dst.String() != "192.0.2.10" {
		t.Fatalf("DNAT reply header = %+v", drInfo)
	}
	drl4 := out[2][drInfo.L4Off : drInfo.L4Off+drInfo.L4Len]
	if binary.BigEndian.Uint16(drl4[0:2]) != 8080 || binary.BigEndian.Uint16(drl4[2:4]) != 50000 {
		t.Fatalf("DNAT reply ports = %d/%d", binary.BigEndian.Uint16(drl4[0:2]), binary.BigEndian.Uint16(drl4[2:4]))
	}

	snap := collector.Snapshot()
	if snap.CT.Entries != 2 || snap.CT.LookupHit != 2 || snap.CT.Inserts != 2 {
		t.Fatalf("CT snapshot = %+v", snap.CT)
	}
	if snap.NAT.SNATAllocs != 1 || snap.NAT.DNATAllocs != 1 || snap.NAT.Rewrites != 4 {
		t.Fatalf("NAT snapshot = %+v", snap.NAT)
	}
	if snap.Global.Packets != 4 || snap.Global.Drops != 0 {
		t.Fatalf("global counters = %+v", snap.Global)
	}

	// 4. GC expires both UDP entries (30s timeout), invoking OnDelete so the
	// SNAT port is released; a fresh flow can allocate the same port again.
	if n := ct.GC(1000 + int64(31e9)); n != 2 {
		t.Fatalf("GC expired = %d, want 2", n)
	}
	if snap := collector.Snapshot(); snap.CT.Entries != 0 {
		t.Fatalf("CT entries after GC = %d", snap.CT.Entries)
	}
	fresh := mustUDPPacket(t, "10.0.0.2:40000", "198.51.100.21:53", []byte("again"))
	if v := e.Ingest(0, packetBuffer(fresh), 1000+int64(32e9)); v != VerdictForward {
		t.Fatalf("fresh verdict = %v", v)
	}
	if st := n.Stats(); st.SNATAllocs != 2 {
		t.Fatalf("SNATAllocs after GC+reuse = %d, want 2", st.SNATAllocs)
	}
}

func testTCPPacket(t *testing.T, src, dst netip.AddrPort, flags byte, ttl byte) []byte {
	t.Helper()
	total := 40
	raw := make([]byte, total)
	raw[0] = 0x45
	binary.BigEndian.PutUint16(raw[2:4], uint16(total))
	raw[8] = ttl
	raw[9] = 6
	s4, d4 := src.Addr().As4(), dst.Addr().As4()
	copy(raw[12:16], s4[:])
	copy(raw[16:20], d4[:])
	l4 := raw[20:]
	binary.BigEndian.PutUint16(l4[0:2], src.Port())
	binary.BigEndian.PutUint16(l4[2:4], dst.Port())
	binary.BigEndian.PutUint32(l4[4:8], 1)
	l4[12] = 0x50
	l4[13] = flags
	binary.BigEndian.PutUint16(l4[14:16], 4096)
	sum := ip.L4Checksum(src.Addr(), dst.Addr(), 6, l4)
	binary.BigEndian.PutUint16(l4[16:18], sum)
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	return raw
}

func testUDPPacketTTL(t *testing.T, src, dst string, payload []byte, ttl byte) []byte {
	t.Helper()
	raw := mustUDPPacket(t, src, dst, payload)
	info, err := ip.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	ip.SetTTL(raw, &info, ttl)
	return raw
}

func forwardDropEvents(tr *trace.Tracer) []string {
	var out []string
	for _, ev := range tr.Snapshot() {
		if ev.Name == "forward.drop" {
			out = append(out, fmt.Sprint(ev.KV["reason"]))
		}
	}
	return out
}

func TestForwardConntrackDropInvalidNATExhaustedAndTTL(t *testing.T) {
	clk := clock.NewVirtualClock(500)
	n := nat.New(nat.Config{
		Enabled: true,
		SNAT: []nat.SNATRule{{
			OutIf:  1,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     netip.MustParseAddr("203.0.113.1"),
		}},
		PortMin: 45000,
		PortMax: 45000,
	}, clk)
	ct := conntrack.New(conntrack.Config{
		MaxEntries: 8,
		TCPLoose:   false,
		OnDelete:   n.Release,
	}, clk)
	defer ct.Close()
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.0.0/24"), IfIndex: 0}); err != nil {
		t.Fatal(err)
	}
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("0.0.0.0/0"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()
	collector := stats.NewCollector()
	e, err := New(config.Config{}, Dependencies{
		Clock:     clk,
		Conntrack: ct,
		NAT:       n,
		Routes:    routes,
		Stats:     collector,
		Trace:     tr,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(context.Background()) }()
	dev0 := newMemDevice("tun0")
	dev1 := newMemDevice("tun1")
	for _, iface := range []Interface{
		{ID: 0, Device: dev0, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true},
		{ID: 1, Device: dev1, Addrs: []netip.Prefix{netip.MustParsePrefix("203.0.113.1/24")}, Forward: true},
	} {
		if err := e.AddInterface(iface); err != nil {
			t.Fatal(err)
		}
	}

	// A pure ACK with TCPLoose=false is rejected before NAT allocation or
	// table insertion.
	ack := testTCPPacket(t, netip.MustParseAddrPort("10.0.0.2:45000"), netip.MustParseAddrPort("198.51.100.20:80"), 0x10, 64)
	if v := e.Ingest(0, packetBuffer(ack), 500); v != VerdictDrop {
		t.Fatalf("invalid TCP ACK verdict = %v, want VerdictDrop", v)
	}
	if st := ct.Stats(); st.Entries != 0 || st.Invalid != 1 {
		t.Fatalf("conntrack after invalid ACK = %+v", st)
	}
	if st := n.Stats(); st.SNATAllocs != 0 || st.PortExhausted != 0 {
		t.Fatalf("NAT after invalid ACK = %+v, want no allocation", st)
	}

	// TTL expired packet is dropped without creating an entry or mapping.
	ttlPkt := testUDPPacketTTL(t, "10.0.0.2:45000", "198.51.100.20:53", []byte("ttl"), 1)
	if v := e.Ingest(0, packetBuffer(ttlPkt), 501); v != VerdictDrop {
		t.Fatalf("TTL expired verdict = %v, want VerdictDrop", v)
	}
	if st := ct.Stats(); st.Entries != 0 {
		t.Fatalf("conntrack after TTL drop = %+v", st)
	}
	if st := n.Stats(); st.SNATAllocs != 0 {
		t.Fatalf("NAT after TTL drop = %+v, want no allocation", st)
	}

	// First valid UDP flow consumes the single configured port 45000.
	okPkt := testUDPPacketTTL(t, "10.0.0.2:45000", "198.51.100.20:53", []byte("ok"), 64)
	if v := e.Ingest(0, packetBuffer(okPkt), 502); v != VerdictForward {
		t.Fatalf("valid UDP verdict = %v, want VerdictForward", v)
	}
	// Second flow needs a port but the range is exhausted.
	exhaust := testUDPPacketTTL(t, "10.0.0.2:45001", "198.51.100.20:53", []byte("no-port"), 64)
	if v := e.Ingest(0, packetBuffer(exhaust), 503); v != VerdictDrop {
		t.Fatalf("exhausted UDP verdict = %v, want VerdictDrop", v)
	}
	if st := n.Stats(); st.PortExhausted != 1 || st.SNATFailures != 1 || st.SNATAllocs != 1 {
		t.Fatalf("NAT stats after exhaustion = %+v", st)
	}
	if st := ct.Stats(); st.Entries != 1 {
		t.Fatalf("conntrack entries after exhaustion = %d, want 1", st.Entries)
	}

	reasons := forwardDropEvents(tr)
	want := []string{"ct_invalid", "ttl", "nat_exhausted"}
	if fmt.Sprint(reasons) != fmt.Sprint(want) {
		t.Fatalf("forward.drop reasons = %v, want %v", reasons, want)
	}
	if snap := collector.Snapshot(); snap.Global.Drops != 3 {
		t.Fatalf("global drops = %d, want 3", snap.Global.Drops)
	}

	// Removing the existing flow releases port 45000 for the next flow.
	entries := ct.Stats().Entries
	if entries != 1 {
		t.Fatalf("entries = %d", entries)
	}
	key := conntrack.Tuple{
		Src: netip.MustParseAddr("10.0.0.2"), Dst: netip.MustParseAddr("198.51.100.20"),
		SPort: 45000, DPort: 53, Proto: 17,
	}
	entry, hit := ct.Lookup(key)
	if !hit {
		t.Fatal("valid UDP entry missing")
	}
	ct.Delete(entry)
	if v := e.Ingest(0, packetBuffer(exhaust), 504); v != VerdictForward {
		t.Fatalf("reused-port UDP verdict = %v, want VerdictForward", v)
	}
	if st := n.Stats(); st.SNATAllocs != 2 || st.PortExhausted != 1 {
		t.Fatalf("NAT stats after port reuse = %+v", st)
	}
}

func TestRunConntrackGCExpiresFlowAndReleasesNATPort(t *testing.T) {
	clk := clock.NewVirtualClock(1000)
	n := nat.New(nat.Config{
		Enabled: true,
		SNAT: []nat.SNATRule{{
			OutIf:  1,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     netip.MustParseAddr("203.0.113.1"),
		}},
		PortMin: 46000,
		PortMax: 46000,
	}, clk)
	ct := conntrack.New(conntrack.Config{
		MaxEntries: 4,
		GCInterval: time.Second,
		OnDelete:   n.Release,
	}, clk)
	defer ct.Close()
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.0.0/24"), IfIndex: 0}); err != nil {
		t.Fatal(err)
	}
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("0.0.0.0/0"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Clock: clk, Conntrack: ct, NAT: n, Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	dev0 := newMemDevice("tun0")
	dev1 := newMemDevice("tun1")
	for _, iface := range []Interface{
		{ID: 0, Device: dev0, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true},
		{ID: 1, Device: dev1, Addrs: []netip.Prefix{netip.MustParsePrefix("203.0.113.1/24")}, Forward: true},
	} {
		if err := e.AddInterface(iface); err != nil {
			t.Fatal(err)
		}
	}
	runCtx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- e.Run(runCtx) }()
	defer func() {
		cancel()
		_ = dev0.Close()
		_ = dev1.Close()
		_ = e.Close(context.Background())
		<-runDone
	}()
	// Let Run start its loops and register the first GC timer on the virtual
	// clock before the test jumps time forward.
	time.Sleep(20 * time.Millisecond)

	raw := testUDPPacketTTL(t, "10.0.0.2:46000", "198.51.100.20:53", []byte("gc"), 64)
	if v := e.Ingest(0, packetBuffer(raw), 1000); v != VerdictForward {
		t.Fatalf("verdict = %v", v)
	}
	if st := ct.Stats(); st.Entries != 1 || n.Stats().SNATAllocs != 1 {
		t.Fatalf("after ingest ct=%+v nat=%+v", st, n.Stats())
	}
	// UDP timeout is 30s; advancing past it lets the Engine GC goroutine
	// expire the entry and invoke OnDelete -> NAT port release.
	clk.Advance(31 * time.Second)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if ct.Stats().Entries == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("conntrack entry not expired by Run GC: %+v", ct.Stats())
		}
		time.Sleep(5 * time.Millisecond)
	}
	fresh := mustUDPPacket(t, "10.0.0.2:46000", "198.51.100.21:53", []byte("reuse"))
	if v := e.Ingest(0, packetBuffer(fresh), clk.Now()); v != VerdictForward {
		t.Fatalf("fresh verdict = %v", v)
	}
	if st := n.Stats(); st.SNATAllocs != 2 || st.PortExhausted != 0 {
		t.Fatalf("NAT after GC/reuse = %+v", st)
	}
}

func TestIngestConntrackNATTCPSession(t *testing.T) {
	clk := clock.NewVirtualClock(2000)
	n := nat.New(nat.Config{
		Enabled: true,
		SNAT: []nat.SNATRule{{
			OutIf:  1,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     netip.MustParseAddr("203.0.113.1"),
		}},
	}, clk)
	ct := conntrack.New(conntrack.Config{
		MaxEntries: 8,
		TCPLoose:   false,
		OnDelete:   n.Release,
	}, clk)
	defer ct.Close()
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.0.0/24"), IfIndex: 0}); err != nil {
		t.Fatal(err)
	}
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("0.0.0.0/0"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Clock: clk, Conntrack: ct, NAT: n, Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(context.Background()) }()
	dev0 := newMemDevice("tun0")
	dev1 := newMemDevice("tun1")
	for _, iface := range []Interface{
		{ID: 0, Device: dev0, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true},
		{ID: 1, Device: dev1, Addrs: []netip.Prefix{netip.MustParsePrefix("203.0.113.1/24")}, Forward: true},
	} {
		if err := e.AddInterface(iface); err != nil {
			t.Fatal(err)
		}
	}
	client := netip.MustParseAddrPort("10.0.0.2:50000")
	remote := netip.MustParseAddrPort("198.51.100.20:80")
	natClient := netip.MustParseAddrPort("203.0.113.1:50000")

	checkOut := func(dev *memDevice, idx int, wantSrc, wantDst netip.AddrPort) {
		t.Helper()
		out := dev.written()
		if len(out) != idx+1 {
			t.Fatalf("device writes = %d, want %d", len(out), idx+1)
		}
		raw := out[idx]
		info, perr := ip.Parse(raw)
		if perr != nil {
			t.Fatal(perr)
		}
		sp, dp := netip.AddrPortFrom(info.Src, binary.BigEndian.Uint16(raw[info.L4Off:info.L4Off+2])),
			netip.AddrPortFrom(info.Dst, binary.BigEndian.Uint16(raw[info.L4Off+2:info.L4Off+4]))
		if sp != wantSrc || dp != wantDst || info.TTL != 63 {
			t.Fatalf("out tuple = %v -> %v ttl=%d, want %v -> %v", sp, dp, info.TTL, wantSrc, wantDst)
		}
		if !ip.ValidateChecksum(raw, info) {
			t.Fatal("IPv4 header checksum invalid")
		}
		l4 := raw[info.L4Off : info.L4Off+info.L4Len]
		if ip.L4Checksum(info.Src, info.Dst, 6, l4) != 0 {
			t.Fatal("TCP checksum invalid")
		}
	}

	// SYN from internal client: SNAT forward, entry SYN_SENT.
	if v := e.Ingest(0, packetBuffer(testTCPPacket(t, client, remote, 0x02, 64)), 2000); v != VerdictForward {
		t.Fatalf("SYN verdict = %v", v)
	}
	checkOut(dev1, 0, natClient, remote)
	key := conntrack.Tuple{Src: client.Addr(), Dst: remote.Addr(), SPort: client.Port(), DPort: remote.Port(), Proto: 6}
	entry, hit := ct.Lookup(key)
	if !hit {
		t.Fatal("TCP entry missing after SYN")
	}
	if entry.TCP != conntrack.TCPSynSent || entry.Packets[0] != 1 || entry.Packets[1] != 0 {
		t.Fatalf("entry after SYN = tcp %v packets %v", entry.TCP, entry.Packets)
	}

	// SYN-ACK reply hits KeyReply, rewrites back to client, entry SYN_RECV.
	if v := e.Ingest(1, packetBuffer(testTCPPacket(t, remote, natClient, 0x12, 64)), 2001); v != VerdictForward {
		t.Fatalf("SYN-ACK verdict = %v", v)
	}
	checkOut(dev0, 0, remote, client)
	if entry.TCP != conntrack.TCPSynRecv || entry.Packets[1] != 1 {
		t.Fatalf("entry after SYN-ACK = tcp %v packets %v", entry.TCP, entry.Packets)
	}

	// Final ACK establishes the flow and marks it assured with the
	// configured established timeout (5 days default).
	if v := e.Ingest(0, packetBuffer(testTCPPacket(t, client, remote, 0x10, 64)), 2002); v != VerdictForward {
		t.Fatalf("ACK verdict = %v", v)
	}
	checkOut(dev1, 1, natClient, remote)
	if entry.TCP != conntrack.TCPEstablished || entry.State != conntrack.StateEstablished ||
		entry.Status&conntrack.StatusAssured == 0 {
		t.Fatalf("entry after ACK = tcp %v state %v status %v", entry.TCP, entry.State, entry.Status)
	}
	if entry.Timeout != 432000*time.Second {
		t.Fatalf("established timeout = %v", entry.Timeout)
	}

	// RST releases nothing immediately (entry stays until GC timeout), but
	// moves the TCP state to CLOSE.
	if v := e.Ingest(0, packetBuffer(testTCPPacket(t, client, remote, 0x14, 64)), 2003); v != VerdictForward {
		t.Fatalf("RST verdict = %v", v)
	}
	checkOut(dev1, 2, natClient, remote)
	if entry.TCP != conntrack.TCPClose {
		t.Fatalf("entry after RST = tcp %v, want TCPClose", entry.TCP)
	}
}
