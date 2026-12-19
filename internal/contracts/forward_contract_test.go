package contracts_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"sync"
	"testing"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/forward"
	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/testutil"
	"github.com/medivhc/fwdstack/internal/tunio"
	"github.com/medivhc/fwdstack/internal/udp"
)

// contractDevice is a minimal tunio.Device for cross-package forwarding
// contracts. Writes are retained so tests can inspect the exact wire packet.
type contractDevice struct {
	name   string
	mu     sync.Mutex
	writes [][]byte
}

func (d *contractDevice) Read([][]byte, []int, int) (int, error) { return 0, io.EOF }
func (d *contractDevice) Write(bufs [][]byte, offset int) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, raw := range bufs {
		d.writes = append(d.writes, append([]byte(nil), raw[offset:]...))
	}
	return len(bufs), nil
}
func (d *contractDevice) MTU() (int, error)          { return config.DefaultMTU, nil }
func (d *contractDevice) Name() (string, error)      { return d.name, nil }
func (d *contractDevice) Events() <-chan tunio.Event { return nil }
func (d *contractDevice) BatchSize() int             { return 1 }
func (d *contractDevice) Close() error               { return nil }
func (d *contractDevice) written() [][]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([][]byte, len(d.writes))
	for i := range d.writes {
		out[i] = append([]byte(nil), d.writes[i]...)
	}
	return out
}

type contractUDPTx struct {
	send func(payload []byte, src, dst netip.AddrPort) error
}

func (t contractUDPTx) Send(payload []byte, src, dst netip.AddrPort) error {
	if t.send == nil {
		return errors.New("contract test: nil UDP tx")
	}
	return t.send(payload, src, dst)
}

type contractICMPTx struct {
	send func(*pkt.Buffer) error
}

func (t contractICMPTx) Send(b *pkt.Buffer) error {
	if t.send == nil {
		return errors.New("contract test: nil ICMP tx")
	}
	return t.send(b)
}

func contractICMPv4Echo(t *testing.T, src, dst netip.Addr, id, seq uint16, payload []byte) *pkt.Buffer {
	t.Helper()
	msg := make([]byte, 8+len(payload))
	msg[0] = 8 // echo request
	binary.BigEndian.PutUint16(msg[4:6], id)
	binary.BigEndian.PutUint16(msg[6:8], seq)
	copy(msg[8:], payload)
	binary.BigEndian.PutUint16(msg[2:4], ip.Checksum(msg))

	raw := make([]byte, 20+len(msg))
	raw[0] = 0x45
	binary.BigEndian.PutUint16(raw[2:4], uint16(len(raw)))
	raw[8] = 64
	raw[9] = 1
	src4, dst4 := src.As4(), dst.As4()
	copy(raw[12:16], src4[:])
	copy(raw[16:20], dst4[:])
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	copy(raw[20:], msg)
	return &pkt.Buffer{B: raw, Len: len(raw)}
}

// TestContractConfigForwardDatapathAndLocalHandlers fixes the config ->
// route/forward/udp/icmp/stats boundary against the real P51 pipeline:
// configured interfaces and routes feed forward.Engine, UDP packets are
// forwarded with TTL decrement and valid checksums, a bound local UDP endpoint
// receives the datagram and its WriteTo reply leaves through Engine.SendUDP,
// and a local ICMP echo request produces a routed echo reply through
// Engine.Send.
func TestContractConfigForwardDatapathAndLocalHandlers(t *testing.T) {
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
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	// The CLI assigns interface indices by config order (0-based), matching
	// queues[].iface.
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
	for i, iface := range cfg.Ifaces {
		addrs := make([]netip.Prefix, 0, len(iface.Addrs))
		for _, raw := range iface.Addrs {
			p, err := netip.ParsePrefix(raw)
			if err != nil {
				t.Fatalf("iface %s addr %q: %v", iface.Name, raw, err)
			}
			addrs = append(addrs, p)
		}
		dev := dev0
		if i == 1 {
			dev = dev1
		}
		if err := eng.AddInterface(forward.Interface{
			ID:      i,
			Name:    iface.Name,
			Device:  dev,
			MTU:     iface.MTU,
			Addrs:   addrs,
			Forward: iface.Forward,
		}); err != nil {
			t.Fatalf("AddInterface %s: %v", iface.Name, err)
		}
	}

	// 1. Forwarded UDP packet: ingress tun0 -> egress tun1, TTL decremented.
	fwdPacket := testutil.BuildIPv4UDP(
		netip.MustParseAddrPort("10.0.0.2:40000"),
		netip.MustParseAddrPort("10.0.1.2:5353"),
		[]byte("contract-forward"),
	)
	fwdLen := fwdPacket.Len
	if v := eng.Ingest(0, fwdPacket, 10); v != forward.VerdictForward {
		t.Fatalf("forwarded UDP verdict = %v, want VerdictForward", v)
	}
	if got := len(dev0.written()); got != 0 {
		t.Fatalf("ingress writes on forwarded packet = %d, want 0", got)
	}
	fwdOut := dev1.written()
	if len(fwdOut) != 1 {
		t.Fatalf("egress writes = %d, want 1", len(fwdOut))
	}
	info, err := ip.Parse(fwdOut[0])
	if err != nil {
		t.Fatalf("parse forwarded packet: %v", err)
	}
	if info.Proto != 17 || info.Src.String() != "10.0.0.2" || info.Dst.String() != "10.0.1.2" || info.TTL != 63 {
		t.Fatalf("forwarded header = %+v", info)
	}
	if !ip.ValidateChecksum(fwdOut[0], info) {
		t.Fatal("forwarded IPv4 header checksum invalid")
	}
	l4 := fwdOut[0][info.L4Off : info.L4Off+info.L4Len]
	if ip.L4Checksum(info.Src, info.Dst, 17, l4) != 0 {
		t.Fatal("forwarded UDP checksum invalid")
	}
	if got := l4[8:]; !bytes.Equal(got, []byte("contract-forward")) {
		t.Fatalf("forwarded payload = %q", got)
	}

	// 2. Bound local UDP endpoint: delivery + reply through Engine.SendUDP.
	ep, err := udpMux.Bind(netip.MustParseAddrPort("10.0.0.1:5353"))
	if err != nil {
		t.Fatalf("udp.Bind: %v", err)
	}
	localReq := testutil.BuildIPv4UDP(
		netip.MustParseAddrPort("10.0.0.2:41000"),
		netip.MustParseAddrPort("10.0.0.1:5353"),
		[]byte("contract-local-udp"),
	)
	localLen := localReq.Len
	if v := eng.Ingest(0, localReq, 20); v != forward.VerdictLocal {
		t.Fatalf("local UDP verdict = %v, want VerdictLocal", v)
	}
	buf := make([]byte, 64)
	n, src, err := ep.ReadFrom(buf)
	if err != nil {
		t.Fatalf("endpoint ReadFrom: %v", err)
	}
	if string(buf[:n]) != "contract-local-udp" || src.String() != "10.0.0.2:41000" {
		t.Fatalf("local UDP delivered payload=%q src=%s", buf[:n], src)
	}
	if _, err := ep.WriteTo(buf[:n], src); err != nil {
		t.Fatalf("endpoint WriteTo: %v", err)
	}
	writes0 := dev0.written()
	if len(writes0) != 1 {
		t.Fatalf("tun0 writes after UDP reply = %d, want 1", len(writes0))
	}
	replyInfo, err := ip.Parse(writes0[0])
	if err != nil {
		t.Fatalf("parse UDP reply: %v", err)
	}
	if replyInfo.Proto != 17 || replyInfo.Src.String() != "10.0.0.1" ||
		replyInfo.Dst.String() != "10.0.0.2" || replyInfo.TTL != 64 {
		t.Fatalf("UDP reply header = %+v", replyInfo)
	}
	if !ip.ValidateChecksum(writes0[0], replyInfo) {
		t.Fatal("UDP reply IPv4 header checksum invalid")
	}
	replyL4 := writes0[0][replyInfo.L4Off : replyInfo.L4Off+replyInfo.L4Len]
	if binary.BigEndian.Uint16(replyL4[0:2]) != 5353 || binary.BigEndian.Uint16(replyL4[2:4]) != 41000 {
		t.Fatalf("UDP reply ports = %d -> %d", binary.BigEndian.Uint16(replyL4[0:2]), binary.BigEndian.Uint16(replyL4[2:4]))
	}
	if ip.L4Checksum(replyInfo.Src, replyInfo.Dst, 17, replyL4) != 0 {
		t.Fatal("UDP reply checksum invalid")
	}
	if got := replyL4[8:]; !bytes.Equal(got, []byte("contract-local-udp")) {
		t.Fatalf("UDP reply payload = %q", got)
	}

	// 3. Local ICMP echo: handled by icmp.Handler and routed back via
	// Engine.Send with a fresh TTL.
	icmpReq := contractICMPv4Echo(t, netip.MustParseAddr("10.0.0.2"), netip.MustParseAddr("10.0.0.1"), 0x1234, 7, []byte("contract-icmp"))
	icmpLen := icmpReq.Len
	if v := eng.Ingest(0, icmpReq, 30); v != forward.VerdictLocal {
		t.Fatalf("local ICMP verdict = %v, want VerdictLocal", v)
	}
	writes0 = dev0.written()
	if len(writes0) != 2 {
		t.Fatalf("tun0 writes after ICMP reply = %d, want 2", len(writes0))
	}
	icmpOut := writes0[1]
	icmpInfo, err := ip.Parse(icmpOut)
	if err != nil {
		t.Fatalf("parse ICMP reply: %v", err)
	}
	if icmpInfo.Proto != 1 || icmpInfo.Src.String() != "10.0.0.1" ||
		icmpInfo.Dst.String() != "10.0.0.2" || icmpInfo.TTL != 64 {
		t.Fatalf("ICMP reply header = %+v", icmpInfo)
	}
	if !ip.ValidateChecksum(icmpOut, icmpInfo) {
		t.Fatal("ICMP reply IPv4 header checksum invalid")
	}
	icmpMsg := icmpOut[icmpInfo.L4Off : icmpInfo.L4Off+icmpInfo.L4Len]
	if icmpMsg[0] != 0 || icmpMsg[1] != 0 {
		t.Fatalf("ICMP reply type/code = %d/%d, want 0/0", icmpMsg[0], icmpMsg[1])
	}
	if ip.Checksum(icmpMsg) != 0 {
		t.Fatalf("ICMP reply checksum invalid: 0x%04x", ip.Checksum(icmpMsg))
	}
	if binary.BigEndian.Uint16(icmpMsg[4:6]) != 0x1234 || binary.BigEndian.Uint16(icmpMsg[6:8]) != 7 ||
		string(icmpMsg[8:]) != "contract-icmp" {
		t.Fatalf("ICMP reply id/seq/payload = %x/%x/%q",
			binary.BigEndian.Uint16(icmpMsg[4:6]), binary.BigEndian.Uint16(icmpMsg[6:8]), icmpMsg[8:])
	}

	// 4. Stats snapshot: ingress packets counted once each, no drops, and the
	// collector is safe because no stubbed conntrack/NAT source is attached.
	snap := eng.Snapshot()
	wantBytes := uint64(fwdLen + localLen + icmpLen)
	if snap.Global.Packets != 3 || snap.Global.Bytes != wantBytes || snap.Global.Drops != 0 {
		t.Fatalf("global stats = %+v, want packets=3 bytes=%d drops=0", snap.Global, wantBytes)
	}
	if snap.Ifaces[0].Counters.Packets != 3 || snap.Ifaces[0].Counters.Bytes != wantBytes {
		t.Fatalf("iface 0 stats = %+v", snap.Ifaces[0].Counters)
	}
}

// TestContractForwardQueueMountAndStatsLifecycle fixes the config queues[] ->
// FIFO registry -> forward.Interface.Queue -> stats.Collector boundary. A full
// FIFO must surface as a forward drop (queue_full) counted once, a drained
// queue must pass the forwarded packet to the device and update queue stats,
// and RemoveInterface must detach/close the queue and remove its stats entry.
func TestContractForwardQueueMountAndStatsLifecycle(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
    forward: true
  - name: tun1
    addrs: [10.0.1.1/24]
    forward: true
queues:
  - iface: 1
    kind: fifo
    limit: 1
`
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}
	pool := pkt.NewPool(4096)
	q, err := reg.New(queue.Config{Kind: cfg.Queues[0].Kind, Limit: cfg.Queues[0].Limit, Pool: pool})
	if err != nil {
		t.Fatalf("registry.New(queue): %v", err)
	}
	clk := clock.NewVirtualClock(1_000)
	collector := stats.NewCollector()
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatalf("routes.Add: %v", err)
	}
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

	inDev := &contractDevice{name: "tun0"}
	outDev := &contractDevice{name: "tun1"}
	if err := eng.AddInterface(forward.Interface{
		ID: 0, Name: "tun0", Device: inDev,
		Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun0: %v", err)
	}
	if err := eng.AddInterface(forward.Interface{
		ID: 1, Name: "tun1", Device: outDev,
		Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Queue: q, Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun1: %v", err)
	}

	// Occupy the single FIFO slot so the next forwarded packet must drop.
	dummy := pool.Get()
	dummy.B = dummy.B[:4]
	copy(dummy.B, "fill")
	dummy.Len = 4
	if got := q.Enqueue(dummy, 1); got != queue.ResultQueued {
		t.Fatalf("pre-fill queue result = %v, want ResultQueued", got)
	}
	first := testutil.BuildIPv4UDP(
		netip.MustParseAddrPort("10.0.0.2:40000"),
		netip.MustParseAddrPort("10.0.1.2:5353"),
		[]byte("dropped-by-queue"),
	)
	if v := eng.Ingest(0, first, 10); v != forward.VerdictDrop {
		t.Fatalf("full-queue verdict = %v, want VerdictDrop", v)
	}
	if got := len(outDev.written()); got != 0 {
		t.Fatalf("writes on full-queue drop = %d, want 0", got)
	}
	snap := eng.Snapshot()
	if snap.Global.Packets != 1 || snap.Global.Drops != 1 {
		t.Fatalf("global stats on queue drop = %+v", snap.Global)
	}
	if snap.Ifaces[0].Counters.Packets != 1 || snap.Ifaces[0].Counters.Drops != 1 {
		t.Fatalf("iface 0 stats on queue drop = %+v", snap.Ifaces[0].Counters)
	}
	qStats, ok := snap.Queues[1]
	if !ok {
		t.Fatal("queue 1 missing from engine snapshot")
	}
	if qStats.Packets != 1 || qStats.Bytes != 4 || qStats.Drops != 1 ||
		qStats.BacklogPackets != 1 || qStats.BacklogBytes != 4 || qStats.Reason["queue_full"] != 1 {
		t.Fatalf("queue stats after full drop = %+v", qStats)
	}

	// Drain the pre-fill buffer and forward again: the queue must deliver the
	// packet to tun1 and leave no backlog.
	fill := q.Dequeue(11)
	if fill == nil || string(fill.Bytes()) != "fill" {
		t.Fatalf("pre-fill Dequeue = %v, want fill", fill)
	}
	pool.Put(fill)
	second := testutil.BuildIPv4UDP(
		netip.MustParseAddrPort("10.0.0.2:40001"),
		netip.MustParseAddrPort("10.0.1.3:5353"),
		[]byte("through-queue"),
	)
	if v := eng.Ingest(0, second, 20); v != forward.VerdictForward {
		t.Fatalf("drained-queue verdict = %v, want VerdictForward", v)
	}
	out := outDev.written()
	if len(out) != 1 {
		t.Fatalf("tun1 writes via queue = %d, want 1", len(out))
	}
	outInfo, err := ip.Parse(out[0])
	if err != nil {
		t.Fatalf("parse queued egress: %v", err)
	}
	if outInfo.TTL != 63 || outInfo.Dst.String() != "10.0.1.3" {
		t.Fatalf("queued egress header = %+v", outInfo)
	}
	if got := out[0][outInfo.L4Off+8 : outInfo.L4Off+outInfo.L4Len]; !bytes.Equal(got, []byte("through-queue")) {
		t.Fatalf("queued egress payload = %q", got)
	}
	snap = eng.Snapshot()
	qStats = snap.Queues[1]
	if qStats.Packets != 2 || qStats.Drops != 1 || qStats.BacklogPackets != 0 || qStats.BacklogBytes != 0 {
		t.Fatalf("queue stats after drain = %+v", qStats)
	}
	if snap.Global.Packets != 2 || snap.Global.Drops != 1 {
		t.Fatalf("global stats after drain = %+v", snap.Global)
	}

	// Removing the interface closes the FIFO and drops its stats source.
	if err := eng.RemoveInterface(1); err != nil {
		t.Fatalf("RemoveInterface(1): %v", err)
	}
	if _, ok := eng.Snapshot().Queues[1]; ok {
		t.Fatal("queue 1 still present in snapshot after RemoveInterface")
	}
	b := pool.Get()
	if got := q.Enqueue(b, 30); got != queue.ResultClosed {
		t.Fatalf("Enqueue after RemoveInterface = %v, want ResultClosed", got)
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := eng.AddInterface(forward.Interface{ID: 2, Device: inDev}); !errors.Is(err, forward.ErrClosed) {
		t.Fatalf("AddInterface after Close = %v, want ErrClosed", err)
	}
}
