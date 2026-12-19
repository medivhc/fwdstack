package forward

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/shaper"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/tunio"
	"github.com/medivhc/fwdstack/internal/udp"
)

type memDevice struct {
	name     string
	mu       sync.Mutex
	writes   [][]byte
	writeCh  chan []byte
	readCh   chan []byte
	closedCh chan struct{}
	closeOne sync.Once
}

func newMemDevice(name string) *memDevice {
	return &memDevice{
		name:     name,
		writeCh:  make(chan []byte, 16),
		readCh:   make(chan []byte, 16),
		closedCh: make(chan struct{}),
	}
}

func (d *memDevice) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	if len(bufs) == 0 {
		return 0, nil
	}
	select {
	case <-d.closedCh:
		return 0, io.EOF
	case p := <-d.readCh:
		if offset > len(bufs[0]) || len(p) > len(bufs[0])-offset {
			return 0, io.ErrShortBuffer
		}
		copy(bufs[0][offset:], p)
		sizes[0] = len(p)
		return 1, nil
	}
}

func (d *memDevice) Write(bufs [][]byte, offset int) (int, error) {
	for _, raw := range bufs {
		p := append([]byte(nil), raw[offset:]...)
		d.mu.Lock()
		d.writes = append(d.writes, p)
		d.mu.Unlock()
		select {
		case d.writeCh <- append([]byte(nil), p...):
		default:
		}
	}
	return len(bufs), nil
}

func (d *memDevice) MTU() (int, error)          { return 1500, nil }
func (d *memDevice) Name() (string, error)      { return d.name, nil }
func (d *memDevice) Events() <-chan tunio.Event { return nil }
func (d *memDevice) BatchSize() int             { return 1 }
func (d *memDevice) Close() error               { d.closeOne.Do(func() { close(d.closedCh) }); return nil }
func (d *memDevice) written() [][]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([][]byte, len(d.writes))
	for i := range d.writes {
		out[i] = append([]byte(nil), d.writes[i]...)
	}
	return out
}

func packetBuffer(raw []byte) *pkt.Buffer {
	b := append([]byte(nil), raw...)
	return &pkt.Buffer{B: b, Len: len(b)}
}

func mustUDPPacket(t *testing.T, src, dst string, payload []byte) []byte {
	t.Helper()
	raw, err := buildUDPPacket(netip.MustParseAddrPort(src), netip.MustParseAddrPort(dst), payload)
	if err != nil {
		t.Fatalf("buildUDPPacket: %v", err)
	}
	return raw
}

func TestIngestForwardsUDPPacketAndUpdatesStats(t *testing.T) {
	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Forward: true}); err != nil {
		t.Fatal(err)
	}

	raw := mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("hello-forward"))
	v := e.Ingest(0, packetBuffer(raw), 10)
	if v != VerdictForward {
		t.Fatalf("Ingest verdict = %v, want VerdictForward", v)
	}
	if got := len(inDev.written()); got != 0 {
		t.Fatalf("ingress device writes = %d, want 0", got)
	}
	out := outDev.written()
	if len(out) != 1 {
		t.Fatalf("egress writes = %d, want 1", len(out))
	}
	info, err := ip.Parse(out[0])
	if err != nil {
		t.Fatalf("Parse forwarded packet: %v", err)
	}
	if info.TTL != localTTL-1 {
		t.Fatalf("forwarded TTL = %d, want %d", info.TTL, localTTL-1)
	}
	if !ip.ValidateChecksum(out[0], info) {
		t.Fatal("forwarded IPv4 header checksum invalid")
	}
	l4 := out[0][info.L4Off : info.L4Off+info.L4Len]
	if got := binary.BigEndian.Uint16(l4[2:4]); got != 5353 {
		t.Fatalf("forwarded UDP dst port = %d, want 5353", got)
	}
	if got := l4[8:]; !bytes.Equal(got, []byte("hello-forward")) {
		t.Fatalf("forwarded payload = %q", got)
	}

	snap := e.Snapshot()
	if snap.Global.Packets != 1 || snap.Global.Bytes != uint64(len(raw)) || snap.Global.Drops != 0 {
		t.Fatalf("global stats = %+v", snap.Global)
	}
	if snap.Ifaces[0].Counters.Packets != 1 || snap.Ifaces[0].Counters.Bytes != uint64(len(raw)) {
		t.Fatalf("iface 0 stats = %+v", snap.Ifaces[0].Counters)
	}
}

type txFunc func([]byte, netip.AddrPort, netip.AddrPort) error

func (f txFunc) Send(payload []byte, src, dst netip.AddrPort) error {
	return f(payload, src, dst)
}

func TestIngestLocalUDPDeliversAndSendUDPReplies(t *testing.T) {
	dev := newMemDevice("tun0")
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.0.0/24"), IfIndex: 0}); err != nil {
		t.Fatal(err)
	}
	var eng *Engine
	mux := udp.NewMux(udp.Config{}, txFunc(func(payload []byte, src, dst netip.AddrPort) error {
		return eng.SendUDP(src, dst, payload)
	}))
	e, err := New(config.Config{}, Dependencies{Routes: routes, UDP: mux})
	if err != nil {
		t.Fatal(err)
	}
	eng = e
	t.Cleanup(func() {
		_ = mux.Close()
		_ = e.Close(context.Background())
	})
	if err := e.AddInterface(Interface{ID: 0, Device: dev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	ep, err := mux.Bind(netip.MustParseAddrPort("10.0.0.1:5353"))
	if err != nil {
		t.Fatal(err)
	}

	req := mustUDPPacket(t, "10.0.0.2:41000", "10.0.0.1:5353", []byte("ping"))
	if v := e.Ingest(0, packetBuffer(req), 1); v != VerdictLocal {
		t.Fatalf("local UDP verdict = %v, want VerdictLocal", v)
	}
	buf := make([]byte, 64)
	n, src, err := ep.ReadFrom(buf)
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if string(buf[:n]) != "ping" || src.String() != "10.0.0.2:41000" {
		t.Fatalf("delivered payload=%q src=%v", buf[:n], src)
	}
	if _, err := ep.WriteTo(buf[:n], src); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	writes := dev.written()
	if len(writes) != 1 {
		t.Fatalf("reply writes = %d, want 1", len(writes))
	}
	info, err := ip.Parse(writes[0])
	if err != nil {
		t.Fatalf("Parse reply: %v", err)
	}
	if info.Src.String() != "10.0.0.1" || info.Dst.String() != "10.0.0.2" || info.TTL != localTTL {
		t.Fatalf("reply info = src %v dst %v ttl %d", info.Src, info.Dst, info.TTL)
	}
	if !ip.ValidateChecksum(writes[0], info) {
		t.Fatal("reply IPv4 header checksum invalid")
	}
	l4 := writes[0][info.L4Off : info.L4Off+info.L4Len]
	if binary.BigEndian.Uint16(l4[0:2]) != 5353 || binary.BigEndian.Uint16(l4[2:4]) != 41000 {
		t.Fatalf("reply ports = %d -> %d", binary.BigEndian.Uint16(l4[0:2]), binary.BigEndian.Uint16(l4[2:4]))
	}
	if got := ip.L4Checksum(info.Src, info.Dst, 17, l4); got != 0 {
		t.Fatalf("reply UDP checksum invalid: 0x%04x", got)
	}
	if string(l4[8:]) != "ping" {
		t.Fatalf("reply payload = %q, want ping", l4[8:])
	}
}

func TestIngestDropReasons(t *testing.T) {
	dev := newMemDevice("tun0")
	e, err := New(config.Config{}, Dependencies{})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 0, Device: dev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	valid := mustUDPPacket(t, "10.0.0.2:1", "10.0.0.3:2", []byte("x"))
	badChecksum := append([]byte(nil), valid...)
	badChecksum[10] ^= 0xff
	ttlOne := append([]byte(nil), valid...)
	ttlOne[8] = 1
	ip.UpdateChecksum(ttlOne, ip.Info{Version: ip.V4, IHL: 20})
	noRoute := mustUDPPacket(t, "10.0.0.2:1", "192.0.2.9:2", []byte("x"))

	cases := []struct {
		name string
		raw  []byte
	}{
		{"malformed", []byte{0x45, 0x00}},
		{"checksum", badChecksum},
		{"ttl", ttlOne},
		{"no-route", noRoute},
	}
	for _, tc := range cases {
		if v := e.Ingest(0, packetBuffer(tc.raw), 1); v != VerdictDrop {
			t.Fatalf("%s verdict = %v, want VerdictDrop", tc.name, v)
		}
	}
	snap := e.Snapshot()
	if snap.Global.Drops != uint64(len(cases)) {
		t.Fatalf("drops = %d, want %d", snap.Global.Drops, len(cases))
	}
	if got := len(dev.written()); got != 0 {
		t.Fatalf("writes on dropped packets = %d, want 0", got)
	}
}

func TestRunReadsDeviceAndForwards(t *testing.T) {
	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	raw := mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("run-loop"))
	inDev.readCh <- raw

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()

	select {
	case got := <-outDev.writeCh:
		info, err := ip.Parse(got)
		if err != nil || info.Dst.String() != "10.0.1.2" {
			t.Fatalf("forwarded packet parse err=%v info=%+v", err, info)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for forwarded packet")
	}

	// Closing the devices releases the blocking reads before cancelling the
	// run context, matching the daemon teardown order.
	_ = inDev.Close()
	_ = outDev.Close()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
	if err := e.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestInterfaceValidationAndSendWithoutRoute(t *testing.T) {
	e, err := New(config.Config{}, Dependencies{})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 0}); !errors.Is(err, ErrInvalidInterface) {
		t.Fatalf("nil device err = %v, want ErrInvalidInterface", err)
	}
	dev := newMemDevice("tun0")
	if err := e.AddInterface(Interface{ID: 0, Device: dev}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 0, Device: dev}); !errors.Is(err, ErrDuplicateInterface) {
		t.Fatalf("duplicate err = %v, want ErrDuplicateInterface", err)
	}
	if err := e.SendUDP(netip.MustParseAddrPort("10.0.0.1:1"), netip.MustParseAddrPort("10.0.0.2:2"), []byte("x")); !errors.Is(err, ErrNoRoute) {
		t.Fatalf("SendUDP no route err = %v, want ErrNoRoute", err)
	}
	if err := e.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 1, Device: dev}); !errors.Is(err, ErrClosed) {
		t.Fatalf("AddInterface after Close err = %v, want ErrClosed", err)
	}
}

type failWriteDevice struct{ *memDevice }

func (d failWriteDevice) Write([][]byte, int) (int, error) {
	return 0, errors.New("write failed")
}

func TestIngestForwardDisabledDropsPolicy(t *testing.T) {
	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 0, Device: inDev, Forward: false}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 1, Device: outDev, Forward: true}); err != nil {
		t.Fatal(err)
	}
	raw := mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("blocked"))
	if v := e.Ingest(0, packetBuffer(raw), 1); v != VerdictDrop {
		t.Fatalf("policy verdict = %v, want VerdictDrop", v)
	}
	if snap := e.Snapshot(); snap.Global.Drops != 1 {
		t.Fatalf("policy drops = %d, want 1", snap.Global.Drops)
	}
	if got := len(outDev.written()); got != 0 {
		t.Fatalf("policy blocked packet writes = %d, want 0", got)
	}
}

func TestIngestWriteFailureCountsDropOnce(t *testing.T) {
	badDev := failWriteDevice{newMemDevice("tun0")}
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 0}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 0, Device: badDev, Forward: true}); err != nil {
		t.Fatal(err)
	}
	raw := mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("write-fail"))
	if v := e.Ingest(0, packetBuffer(raw), 1); v != VerdictDrop {
		t.Fatalf("write failure verdict = %v, want VerdictDrop", v)
	}
	snap := e.Snapshot()
	if snap.Global.Drops != 1 {
		t.Fatalf("write failure global drops = %d, want 1", snap.Global.Drops)
	}
	if snap.Ifaces[0].Counters.Drops != 1 {
		t.Fatalf("write failure iface drops = %d, want 1", snap.Ifaces[0].Counters.Drops)
	}
}

func TestIngestForwardsIPv6UDPAndDecrementsHopLimit(t *testing.T) {
	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("2001:db8:2::/64"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/64")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("2001:db8:2::/64")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	raw, err := buildUDPPacket(netip.MustParseAddrPort("[2001:db8:1::2]:40000"), netip.MustParseAddrPort("[2001:db8:2::2]:5353"), []byte("v6-forward"))
	if err != nil {
		t.Fatalf("buildUDPPacket: %v", err)
	}
	if v := e.Ingest(0, packetBuffer(raw), 1); v != VerdictForward {
		t.Fatalf("IPv6 verdict = %v, want VerdictForward", v)
	}
	out := outDev.written()
	if len(out) != 1 {
		t.Fatalf("IPv6 egress writes = %d, want 1", len(out))
	}
	info, err := ip.Parse(out[0])
	if err != nil {
		t.Fatalf("Parse IPv6: %v", err)
	}
	if info.Version != ip.V6 || info.TTL != localTTL-1 {
		t.Fatalf("IPv6 info = version %v hoplimit %d", info.Version, info.TTL)
	}
	l4 := out[0][info.L4Off : info.L4Off+info.L4Len]
	if got := ip.L4Checksum(info.Src, info.Dst, 17, l4); got != 0 {
		t.Fatalf("IPv6 UDP checksum invalid: 0x%04x", got)
	}
	if got := l4[8:]; !bytes.Equal(got, []byte("v6-forward")) {
		t.Fatalf("IPv6 payload = %q", got)
	}
}

func TestIngestReassemblesIPv6FragmentsAndForwards(t *testing.T) {
	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("2001:db8:2::/64"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/64")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("2001:db8:2::/64")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	raw, err := buildUDPPacket(netip.MustParseAddrPort("[2001:db8:1::2]:40000"), netip.MustParseAddrPort("[2001:db8:2::2]:5353"), []byte("fragmented-v6-forward"))
	if err != nil {
		t.Fatalf("buildUDPPacket: %v", err)
	}
	transport := raw[40:]
	fragment := func(offset, n int, more bool) []byte {
		out := make([]byte, 40+8+n)
		copy(out, raw[:40])
		out[6] = 44
		binary.BigEndian.PutUint16(out[4:6], uint16(8+n))
		out[40] = 17
		frag := uint16(offset)
		if more {
			frag |= 1
		}
		binary.BigEndian.PutUint16(out[42:44], frag)
		binary.BigEndian.PutUint32(out[44:48], 0x11223344)
		copy(out[48:], transport[offset:offset+n])
		return out
	}
	second := fragment(24, len(transport)-24, false)
	first := fragment(0, 24, true)

	// The first fragment to arrive is buffered, not counted as a malformed
	// drop, and produces no egress write.
	if v := e.Ingest(0, packetBuffer(second), 1); v != VerdictDrop {
		t.Fatalf("partial fragment verdict = %v, want VerdictDrop", v)
	}
	if snap := e.Snapshot(); snap.Global.Drops != 0 {
		t.Fatalf("partial fragment drops = %d, want 0", snap.Global.Drops)
	}
	if got := len(outDev.written()); got != 0 {
		t.Fatalf("partial fragment egress writes = %d, want 0", got)
	}

	if v := e.Ingest(0, packetBuffer(first), 2); v != VerdictForward {
		t.Fatalf("completing fragment verdict = %v, want VerdictForward", v)
	}
	out := outDev.written()
	if len(out) != 1 {
		t.Fatalf("reassembled IPv6 egress writes = %d, want 1", len(out))
	}
	info, err := ip.Parse(out[0])
	if err != nil {
		t.Fatalf("Parse reassembled forwarded IPv6: %v", err)
	}
	if info.Version != ip.V6 || info.IsFrag || info.Proto != 17 || info.IHL != 40 || info.TTL != localTTL-1 {
		t.Fatalf("reassembled forwarded info = %+v", info)
	}
	l4 := out[0][info.L4Off : info.L4Off+info.L4Len]
	if got := ip.L4Checksum(info.Src, info.Dst, 17, l4); got != 0 {
		t.Fatalf("forwarded IPv6 UDP checksum invalid: 0x%04x", got)
	}
	if got := l4[8:]; !bytes.Equal(got, []byte("fragmented-v6-forward")) {
		t.Fatalf("forwarded IPv6 payload = %q", got)
	}
	if snap := e.Snapshot(); snap.Global.Drops != 0 {
		t.Fatalf("snapshot after IPv6 reassembly = %+v", snap)
	}
	if got := e.reasm.Stats().Reassembled; got != 1 {
		t.Fatalf("reassembled IPv6 datagrams = %d, want 1", got)
	}
}

func TestFlowHashStablePerFiveTuple(t *testing.T) {
	v4a := mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("first"))
	v4b := mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("second-payload"))
	v4c := mustUDPPacket(t, "10.0.0.2:40001", "10.0.1.2:5353", []byte("first"))
	v6a := mustUDPPacket(t, "[2001:db8::1]:40000", "[2001:db8::2]:5353", []byte("first"))
	v6b := mustUDPPacket(t, "[2001:db8::1]:40000", "[2001:db8::2]:5353", []byte("other"))
	v6c := mustUDPPacket(t, "[2001:db8::1]:40000", "[2001:db8::2]:5354", []byte("first"))

	hash := func(raw []byte) uint32 {
		t.Helper()
		info, err := ip.Parse(raw)
		if err != nil {
			t.Fatalf("ip.Parse: %v", err)
		}
		h := flowHash(info, raw)
		if h == 0 {
			t.Fatal("flowHash returned reserved zero")
		}
		return h
	}
	if h := hash(v4a); h != hash(v4b) {
		t.Fatalf("IPv4 hash changed with payload: %#x vs %#x", h, hash(v4b))
	}
	if hash(v4a) == hash(v4c) {
		t.Fatal("IPv4 hash ignored source port")
	}
	if hash(v4a) == hash(v6a) {
		t.Fatal("IPv4 and IPv6 flows collided")
	}
	if h := hash(v6a); h != hash(v6b) {
		t.Fatalf("IPv6 hash changed with payload: %#x vs %#x", h, hash(v6b))
	}
	if hash(v6a) == hash(v6c) {
		t.Fatal("IPv6 hash ignored destination port")
	}
}

// flowHashQueue records the FlowHash annotated by the engine before
// delegating to a real flow-fair queue.
type flowHashQueue struct {
	queue.Discipline
	hashes []uint32
}

func (q *flowHashQueue) Enqueue(b *pkt.Buffer, now int64) queue.Result {
	if b != nil {
		q.hashes = append(q.hashes, b.Meta.FlowHash)
	}
	return q.Discipline.Enqueue(b, now)
}

func TestIngestAnnotatesFlowHashForFairQueue(t *testing.T) {
	pool := pkt.NewPool(64)
	fair, err := shaper.NewFair(queue.Config{
		Kind:  shaper.FairKind,
		Limit: 32,
		Pool:  pool,
		Raw:   map[string]string{"rate": "100gbit", "burst": "1mb"},
	})
	if err != nil {
		t.Fatalf("NewFair: %v", err)
	}
	q := &flowHashQueue{Discipline: fair}

	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Pool: pool, Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Queue: q, Forward: true}); err != nil {
		t.Fatal(err)
	}
	raws := [][]byte{
		mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("a")),
		mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("b")),
		mustUDPPacket(t, "10.0.0.2:40001", "10.0.1.2:5353", []byte("c")),
	}
	for i, raw := range raws {
		if v := e.Ingest(0, packetBuffer(raw), 10); v != VerdictForward {
			t.Fatalf("Ingest %d verdict = %v, want VerdictForward", i, v)
		}
	}
	if len(q.hashes) != 3 {
		t.Fatalf("recorded %d flow hashes, want 3", len(q.hashes))
	}
	if q.hashes[0] == 0 || q.hashes[0] != q.hashes[1] {
		t.Fatalf("same-flow hashes = [%#x %#x], want equal non-zero", q.hashes[0], q.hashes[1])
	}
	if q.hashes[0] == q.hashes[2] {
		t.Fatalf("different-port flows share hash %#x", q.hashes[0])
	}
	if got := len(outDev.written()); got != 3 {
		t.Fatalf("egress writes = %d, want 3", got)
	}
}

// trafficClassQueue records the traffic-class metadata annotated by the
// engine before delegating to a real priority shaping queue.
type trafficClassQueue struct {
	queue.Discipline
	dscp []uint8
	ecn  []uint8
}

func (q *trafficClassQueue) Enqueue(b *pkt.Buffer, now int64) queue.Result {
	if b != nil {
		q.dscp = append(q.dscp, b.Meta.DSCP)
		q.ecn = append(q.ecn, b.Meta.ECN)
	}
	return q.Discipline.Enqueue(b, now)
}

func TestIngestAndSendAnnotateTrafficClassForPrioQueue(t *testing.T) {
	pool := pkt.NewPool(64)
	prio, err := shaper.NewPrio(queue.Config{
		Kind:  shaper.PrioKind,
		Limit: 16,
		Pool:  pool,
		Raw: map[string]string{
			"rate":  "100gbit",
			"burst": "1mb",
			"bands": "3",
			"dscp":  "46=0,34=1",
		},
	})
	if err != nil {
		t.Fatalf("NewPrio: %v", err)
	}
	q := &trafficClassQueue{Discipline: prio}

	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Pool: pool, Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Queue: q, Forward: true}); err != nil {
		t.Fatal(err)
	}

	setTOS := func(raw []byte, dscp, ecn uint8) []byte {
		t.Helper()
		raw[1] = dscp<<2 | ecn
		ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
		return raw
	}
	raw1 := setTOS(mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("high")), 46, 1)
	raw2 := setTOS(mustUDPPacket(t, "10.0.0.2:40001", "10.0.1.2:5353", []byte("low")), 34, 2)
	if v := e.Ingest(0, packetBuffer(raw1), 10); v != VerdictForward {
		t.Fatalf("Ingest verdict = %v, want VerdictForward", v)
	}
	if err := e.Send(packetBuffer(raw2), 11); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(q.dscp) != 2 || q.dscp[0] != 46 || q.ecn[0] != 1 || q.dscp[1] != 34 || q.ecn[1] != 2 {
		t.Fatalf("recorded traffic class = dscp %v ecn %v, want [46 34] [1 2]", q.dscp, q.ecn)
	}
	if got := len(outDev.written()); got != 2 {
		t.Fatalf("egress writes = %d, want 2", got)
	}
	for i, raw := range outDev.written() {
		info, err := ip.Parse(raw)
		if err != nil {
			t.Fatalf("Parse egress[%d]: %v", i, err)
		}
		wantDSCP, wantECN := uint8(46), uint8(1)
		if i == 1 {
			wantDSCP, wantECN = 34, 2
		}
		if info.DSCP != wantDSCP || info.ECN != wantECN {
			t.Fatalf("egress[%d] DSCP/ECN = %d/%d, want %d/%d", i, info.DSCP, info.ECN, wantDSCP, wantECN)
		}
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

func TestForwardPrioQueueMarksECTOnCongestion(t *testing.T) {
	pool := pkt.NewPool(128)
	prio, err := shaper.NewPrio(queue.Config{
		Kind:  shaper.PrioKind,
		Limit: 8,
		Pool:  pool,
		Raw: map[string]string{
			"rate":          "100gbit",
			"burst":         "1mb",
			"bands":         "2",
			"dscp":          "46=0",
			"ecn_threshold": "1",
		},
	})
	if err != nil {
		t.Fatalf("NewPrio: %v", err)
	}

	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Pool: pool, Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Queue: prio, Forward: true}); err != nil {
		t.Fatal(err)
	}

	setClass := func(raw []byte, dscp, ecn uint8) []byte {
		t.Helper()
		raw[1] = dscp<<2 | ecn
		ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
		return raw
	}
	ingested := setClass(mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("high")), 46, 2)
	ect1 := setClass(mustUDPPacket(t, "10.0.0.2:40001", "10.0.1.2:5353", []byte("send")), 34, 1)
	notECT := setClass(mustUDPPacket(t, "10.0.0.2:40002", "10.0.1.2:5353", []byte("non")), 46, 0)
	if v := e.Ingest(0, packetBuffer(ingested), 10); v != VerdictForward {
		t.Fatalf("Ingest verdict = %v, want VerdictForward", v)
	}
	if err := e.Send(packetBuffer(ect1), 11); err != nil {
		t.Fatalf("Send ECT(1): %v", err)
	}
	if err := e.Send(packetBuffer(notECT), 12); err != nil {
		t.Fatalf("Send Not-ECT: %v", err)
	}

	writes := outDev.written()
	if len(writes) != 3 {
		t.Fatalf("egress writes = %d, want 3", len(writes))
	}
	for i, tc := range []struct {
		dscp uint8
		ecn  uint8
	}{
		{46, 3}, {34, 3}, {46, 0},
	} {
		info, err := ip.Parse(writes[i])
		if err != nil {
			t.Fatalf("Parse egress[%d]: %v", i, err)
		}
		if !ip.ValidateChecksum(writes[i], info) {
			t.Fatalf("egress[%d] IPv4 checksum invalid after ECN marking", i)
		}
		if info.DSCP != tc.dscp || info.ECN != tc.ecn {
			t.Fatalf("egress[%d] DSCP/ECN = %d/%d, want %d/%d", i, info.DSCP, info.ECN, tc.dscp, tc.ecn)
		}
	}
	st := prio.Stats()
	if st.Packets != 3 || st.ECNMarks != 2 || st.Drops != 0 || st.BacklogPackets != 0 {
		t.Fatalf("prio stats = %+v, want 3 packets, 2 ECN marks", st)
	}
	if snap := e.Snapshot(); snap.Queues[1].ECNMarks != 2 {
		t.Fatalf("snapshot queue[1] ECNMarks = %d, want 2", snap.Queues[1].ECNMarks)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

func TestForwardFairQueueMarksECTOnCongestion(t *testing.T) {
	pool := pkt.NewPool(128)
	fair, err := shaper.NewFair(queue.Config{
		Kind:  shaper.FairKind,
		Limit: 8,
		Pool:  pool,
		Raw: map[string]string{
			"rate":               "100gbit",
			"burst":              "1mb",
			"flows":              "4",
			"quantum":            "1500",
			"ecn_threshold":      "8",
			"flow_ecn_threshold": "1",
		},
	})
	if err != nil {
		t.Fatalf("NewFair: %v", err)
	}

	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Pool: pool, Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Queue: fair, Forward: true}); err != nil {
		t.Fatal(err)
	}

	setClass := func(raw []byte, dscp, ecn uint8) []byte {
		t.Helper()
		raw[1] = dscp<<2 | ecn
		ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
		return raw
	}
	// Each packet uses a distinct UDP source port, so the engine derives a
	// distinct FlowHash. The shared total threshold of 8 is never reached;
	// each selected flow reaches the per-flow threshold of 1 on dequeue.
	ingested := setClass(mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("high")), 46, 2)
	ect1 := setClass(mustUDPPacket(t, "10.0.0.2:40001", "10.0.1.2:5353", []byte("send")), 34, 1)
	notECT := setClass(mustUDPPacket(t, "10.0.0.2:40002", "10.0.1.2:5353", []byte("non")), 46, 0)
	if v := e.Ingest(0, packetBuffer(ingested), 10); v != VerdictForward {
		t.Fatalf("Ingest verdict = %v, want VerdictForward", v)
	}
	if err := e.Send(packetBuffer(ect1), 11); err != nil {
		t.Fatalf("Send ECT(1): %v", err)
	}
	if err := e.Send(packetBuffer(notECT), 12); err != nil {
		t.Fatalf("Send Not-ECT: %v", err)
	}

	writes := outDev.written()
	if len(writes) != 3 {
		t.Fatalf("egress writes = %d, want 3", len(writes))
	}
	for i, tc := range []struct {
		dscp uint8
		ecn  uint8
	}{
		{46, 3}, {34, 3}, {46, 0},
	} {
		info, err := ip.Parse(writes[i])
		if err != nil {
			t.Fatalf("Parse egress[%d]: %v", i, err)
		}
		if !ip.ValidateChecksum(writes[i], info) {
			t.Fatalf("egress[%d] IPv4 checksum invalid after ECN marking", i)
		}
		if info.DSCP != tc.dscp || info.ECN != tc.ecn {
			t.Fatalf("egress[%d] DSCP/ECN = %d/%d, want %d/%d", i, info.DSCP, info.ECN, tc.dscp, tc.ecn)
		}
	}
	st := fair.Stats()
	if st.Packets != 3 || st.ECNMarks != 2 || st.Drops != 0 || st.BacklogPackets != 0 {
		t.Fatalf("fair stats = %+v, want 3 packets, 2 ECN marks", st)
	}
	if snap := e.Snapshot(); snap.Queues[1].ECNMarks != 2 {
		t.Fatalf("snapshot queue[1] ECNMarks = %d, want 2", snap.Queues[1].ECNMarks)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

func TestRunEgressLoopHonorsFairDeadline(t *testing.T) {
	clk := clock.NewVirtualClock(1_000)
	pool := pkt.NewPool(65535)
	fair, err := shaper.NewFair(queue.Config{
		Kind:  shaper.FairKind,
		Limit: 8,
		Pool:  pool,
		Raw:   map[string]string{"rate": "800", "burst": "35b", "flows": "8", "quantum": "64"},
	})
	if err != nil {
		t.Fatalf("NewFair: %v", err)
	}
	q := &deadlineNotifyQueue{Discipline: fair, armed: make(chan struct{}, 4)}

	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Clock: clk, Pool: pool, Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Queue: q, Forward: true}); err != nil {
		t.Fatal(err)
	}
	raw1 := mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("abc"))
	raw2 := mustUDPPacket(t, "10.0.0.2:40001", "10.0.1.2:5354", []byte("def"))
	if v := e.Ingest(0, packetBuffer(raw1), 1_000); v != VerdictForward {
		t.Fatalf("first Ingest verdict = %v", v)
	}
	select {
	case <-outDev.writeCh:
	default:
		t.Fatal("first packet was not written synchronously")
	}
	if v := e.Ingest(0, packetBuffer(raw2), 1_000); v != VerdictForward {
		t.Fatalf("second Ingest verdict = %v", v)
	}
	if got := len(outDev.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()
	select {
	case <-q.armed:
	case <-time.After(2 * time.Second):
		t.Fatal("egress loop did not arm a fair deadline")
	}
	clk.Advance(270 * time.Millisecond)
	select {
	case got := <-outDev.writeCh:
		info, err := ip.Parse(got)
		if err != nil {
			t.Fatalf("parse delayed packet: %v", err)
		}
		l4 := got[info.L4Off : info.L4Off+info.L4Len]
		if info.Dst.String() != "10.0.1.2" || binary.BigEndian.Uint16(l4[2:4]) != 5354 ||
			string(l4[8:]) != "def" {
			t.Fatalf("delayed packet dst=%s port=%d payload=%q", info.Dst,
				binary.BigEndian.Uint16(l4[2:4]), l4[8:])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for fair-shaped packet after deadline")
	}
	if qStats, ok := e.Snapshot().Queues[1]; !ok || qStats.Packets != 2 || qStats.Bytes != 62 || qStats.Drops != 0 {
		t.Fatalf("fair queue stats = %+v (present=%v)", qStats, ok)
	}
	_ = inDev.Close()
	_ = outDev.Close()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
}

// deadlineNotifyQueue wraps a queue and reports when NextDeadline asks the
// egress owner to arm a timer, so the virtual-clock test can advance time
// deterministically after the timer is in use.
type deadlineNotifyQueue struct {
	queue.Discipline
	armed chan struct{}
}

func (q *deadlineNotifyQueue) NextDeadline(now int64) (int64, bool) {
	deadline, ok := q.Discipline.NextDeadline(now)
	if ok {
		select {
		case q.armed <- struct{}{}:
		default:
		}
	}
	return deadline, ok
}

func TestRunEgressLoopHonorsShaperDeadline(t *testing.T) {
	clk := clock.NewVirtualClock(1_000)
	pool := pkt.NewPool(65535)
	shaped, err := shaper.New(queue.Config{
		Kind:  shaper.Kind,
		Limit: 8,
		Pool:  pool,
		Raw:   map[string]string{"rate": "800", "burst": "35b"},
	})
	if err != nil {
		t.Fatalf("shaper.New: %v", err)
	}
	q := &deadlineNotifyQueue{Discipline: shaped, armed: make(chan struct{}, 4)}

	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Clock: clk, Pool: pool, Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Queue: q, Forward: true}); err != nil {
		t.Fatal(err)
	}

	// Each packet is 31 bytes: 20 IPv4 + 8 UDP + 3 payload. The 35-byte bucket
	// sends the first immediately and leaves 4 bytes; the second needs 27
	// bytes = 216 bits, which at 800 bits/s takes 270 ms.
	raw1 := mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("abc"))
	raw2 := mustUDPPacket(t, "10.0.0.2:40001", "10.0.1.2:5354", []byte("def"))
	if len(raw1) != 31 || len(raw2) != 31 {
		t.Fatalf("packet lengths = %d, %d, want 31", len(raw1), len(raw2))
	}
	if v := e.Ingest(0, packetBuffer(raw1), 1_000); v != VerdictForward {
		t.Fatalf("first Ingest verdict = %v, want VerdictForward", v)
	}
	select {
	case <-outDev.writeCh:
	default:
		t.Fatal("first packet was not written synchronously")
	}
	if v := e.Ingest(0, packetBuffer(raw2), 1_000); v != VerdictForward {
		t.Fatalf("second Ingest verdict = %v, want VerdictForward", v)
	}
	if got := len(outDev.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()

	select {
	case <-q.armed:
	case <-time.After(2 * time.Second):
		t.Fatal("egress loop did not arm a shaper deadline")
	}
	if got := len(outDev.written()); got != 1 {
		t.Fatalf("writes before deadline = %d, want 1", got)
	}
	clk.Advance(270 * time.Millisecond)
	select {
	case got := <-outDev.writeCh:
		info, err := ip.Parse(got)
		if err != nil {
			t.Fatalf("parse delayed packet: %v", err)
		}
		l4 := got[info.L4Off : info.L4Off+info.L4Len]
		if info.Dst.String() != "10.0.1.2" || binary.BigEndian.Uint16(l4[2:4]) != 5354 ||
			string(l4[8:]) != "def" {
			t.Fatalf("delayed packet dst=%s port=%d payload=%q", info.Dst,
				binary.BigEndian.Uint16(l4[2:4]), l4[8:])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for shaped packet after deadline")
	}
	snap := e.Snapshot()
	qStats, ok := snap.Queues[1]
	if !ok {
		t.Fatal("shaper queue missing from snapshot")
	}
	if qStats.Packets != 2 || qStats.Bytes != 62 || qStats.BacklogPackets != 0 || qStats.Drops != 0 {
		t.Fatalf("shaper stats = %+v", qStats)
	}

	_ = inDev.Close()
	_ = outDev.Close()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
}

func TestForwardShaperQueueMarksECTOnCongestion(t *testing.T) {
	pool := pkt.NewPool(128)
	shaped, err := shaper.New(queue.Config{
		Kind:  shaper.Kind,
		Limit: 8,
		Pool:  pool,
		Raw: map[string]string{
			"rate":          "100gbit",
			"burst":         "1mb",
			"ecn_threshold": "1",
		},
	})
	if err != nil {
		t.Fatalf("shaper.New: %v", err)
	}

	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	e, err := New(config.Config{}, Dependencies{Pool: pool, Routes: routes})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddInterface(Interface{ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Queue: shaped, Forward: true}); err != nil {
		t.Fatal(err)
	}

	setClass := func(raw []byte, dscp, ecn uint8) []byte {
		t.Helper()
		raw[1] = dscp<<2 | ecn
		ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
		return raw
	}
	ingested := setClass(mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("high")), 46, 2)
	ect1 := setClass(mustUDPPacket(t, "10.0.0.2:40001", "10.0.1.2:5353", []byte("send")), 34, 1)
	notECT := setClass(mustUDPPacket(t, "10.0.0.2:40002", "10.0.1.2:5353", []byte("non")), 46, 0)
	if v := e.Ingest(0, packetBuffer(ingested), 10); v != VerdictForward {
		t.Fatalf("Ingest verdict = %v, want VerdictForward", v)
	}
	if err := e.Send(packetBuffer(ect1), 11); err != nil {
		t.Fatalf("Send ECT(1): %v", err)
	}
	if err := e.Send(packetBuffer(notECT), 12); err != nil {
		t.Fatalf("Send Not-ECT: %v", err)
	}

	writes := outDev.written()
	if len(writes) != 3 {
		t.Fatalf("egress writes = %d, want 3", len(writes))
	}
	for i, tc := range []struct {
		dscp uint8
		ecn  uint8
	}{
		{46, 3}, {34, 3}, {46, 0},
	} {
		info, err := ip.Parse(writes[i])
		if err != nil {
			t.Fatalf("Parse egress[%d]: %v", i, err)
		}
		if !ip.ValidateChecksum(writes[i], info) {
			t.Fatalf("egress[%d] IPv4 checksum invalid after ECN marking", i)
		}
		if info.DSCP != tc.dscp || info.ECN != tc.ecn {
			t.Fatalf("egress[%d] DSCP/ECN = %d/%d, want %d/%d", i, info.DSCP, info.ECN, tc.dscp, tc.ecn)
		}
	}
	st := shaped.Stats()
	if st.Packets != 3 || st.ECNMarks != 2 || st.Drops != 0 || st.BacklogPackets != 0 {
		t.Fatalf("shaper stats = %+v, want 3 packets, 2 ECN marks", st)
	}
	if snap := e.Snapshot(); snap.Queues[1].ECNMarks != 2 {
		t.Fatalf("snapshot queue[1] ECNMarks = %d, want 2", snap.Queues[1].ECNMarks)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}
