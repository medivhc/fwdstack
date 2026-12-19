package forward

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// benchSinkDevice discards egress packets so the forward benchmarks measure
// the engine path without retaining an unbounded write history.
type benchSinkDevice struct {
	name string
	mtu  int
}

func (d *benchSinkDevice) Read([][]byte, []int, int) (int, error) { return 0, io.EOF }
func (d *benchSinkDevice) Write(bufs [][]byte, _ int) (int, error) {
	return len(bufs), nil
}
func (d *benchSinkDevice) MTU() (int, error)          { return d.mtu, nil }
func (d *benchSinkDevice) Name() (string, error)      { return d.name, nil }
func (d *benchSinkDevice) Events() <-chan tunio.Event { return nil }
func (d *benchSinkDevice) BatchSize() int             { return 1 }
func (d *benchSinkDevice) Close() error               { return nil }

func newIngestBenchEngine(b *testing.B, v6 bool) (*Engine, *pkt.Pool, []byte) {
	b.Helper()
	routes := route.New()
	inDev := &benchSinkDevice{name: "tun0", mtu: 1500}
	outDev := &benchSinkDevice{name: "tun1", mtu: 1500}
	var raw []byte
	var err error
	if v6 {
		if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("2001:db8:2::/64"), IfIndex: 1}); err != nil {
			b.Fatalf("routes.Add: %v", err)
		}
		raw, err = buildUDPPacket(
			netip.MustParseAddrPort("[2001:db8:1::2]:40000"),
			netip.MustParseAddrPort("[2001:db8:2::2]:5353"),
			bytes.Repeat([]byte("f"), 64),
		)
	} else {
		if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
			b.Fatalf("routes.Add: %v", err)
		}
		raw, err = buildUDPPacket(
			netip.MustParseAddrPort("10.0.0.2:40000"),
			netip.MustParseAddrPort("10.0.1.2:5353"),
			bytes.Repeat([]byte("f"), 64),
		)
	}
	if err != nil {
		b.Fatalf("buildUDPPacket: %v", err)
	}
	pool := pkt.NewPool(65535)
	eng, err := New(config.Config{}, Dependencies{Routes: routes, Pool: pool})
	if err != nil {
		b.Fatalf("forward.New: %v", err)
	}
	if v6 {
		if err := eng.AddInterface(Interface{
			ID: 0, Device: inDev,
			Addrs:   []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/64")},
			Forward: true,
		}); err != nil {
			b.Fatalf("AddInterface 0: %v", err)
		}
		if err := eng.AddInterface(Interface{
			ID: 1, Device: outDev,
			Addrs:   []netip.Prefix{netip.MustParsePrefix("2001:db8:2::/64")},
			Forward: true,
		}); err != nil {
			b.Fatalf("AddInterface 1: %v", err)
		}
	} else {
		if err := eng.AddInterface(Interface{
			ID: 0, Device: inDev,
			Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")},
			Forward: true,
		}); err != nil {
			b.Fatalf("AddInterface 0: %v", err)
		}
		if err := eng.AddInterface(Interface{
			ID: 1, Device: outDev,
			Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")},
			Forward: true,
		}); err != nil {
			b.Fatalf("AddInterface 1: %v", err)
		}
	}
	b.Cleanup(func() { _ = eng.Close(context.Background()) })
	return eng, pool, raw
}

func pooledBenchBuffer(pool *pkt.Pool, raw []byte) *pkt.Buffer {
	buf := pool.Get()
	if cap(buf.B) < len(raw) {
		buf.B = make([]byte, len(raw))
	} else {
		buf.B = buf.B[:len(raw)]
	}
	copy(buf.B, raw)
	buf.Len = len(raw)
	return buf
}

func runIngestBench(b *testing.B, eng *Engine, pool *pkt.Pool, raw []byte) {
	b.Helper()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pooledBenchBuffer(pool, raw)
		if got := eng.Ingest(0, buf, int64(i+1)); got != VerdictForward {
			b.Fatalf("Ingest verdict = %v, want VerdictForward", got)
		}
	}
}

func benchIPv4Fragments(raw []byte, firstLen int, id uint16) (first, second []byte) {
	makeFrag := func(offset, n int, more bool) []byte {
		frag := make([]byte, 20+n)
		copy(frag[:20], raw[:20])
		binary.BigEndian.PutUint16(frag[2:4], uint16(len(frag)))
		binary.BigEndian.PutUint16(frag[4:6], id)
		flags := uint16(offset / 8)
		if more {
			flags |= 0x2000
		}
		binary.BigEndian.PutUint16(frag[6:8], flags)
		ip.UpdateChecksum(frag, ip.Info{Version: ip.V4, IHL: 20})
		copy(frag[20:], raw[20+offset:20+offset+n])
		return frag
	}
	l4Len := len(raw) - 20
	return makeFrag(0, firstLen, true), makeFrag(firstLen, l4Len-firstLen, false)
}

func benchIPv6Fragments(raw []byte, firstLen int, id uint32) (first, second []byte) {
	makeFrag := func(offset, n int, more bool) []byte {
		frag := make([]byte, 40+8+n)
		copy(frag[:40], raw[:40])
		binary.BigEndian.PutUint16(frag[4:6], uint16(8+n))
		frag[6] = 44 // Fragment header
		frag[40] = raw[6]
		off := uint16(offset)
		if more {
			off |= 0x1
		}
		binary.BigEndian.PutUint16(frag[42:44], off)
		binary.BigEndian.PutUint32(frag[44:48], id)
		copy(frag[48:], raw[40+offset:40+offset+n])
		return frag
	}
	l4Len := len(raw) - 40
	return makeFrag(0, firstLen, true), makeFrag(firstLen, l4Len-firstLen, false)
}

func runFragmentIngestBench(b *testing.B, eng *Engine, pool *pkt.Pool, first, second []byte) {
	b.Helper()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := eng.Ingest(0, pooledBenchBuffer(pool, second), int64(i*2+1)); got != VerdictDrop {
			b.Fatalf("partial fragment verdict = %v, want VerdictDrop", got)
		}
		if got := eng.Ingest(0, pooledBenchBuffer(pool, first), int64(i*2+2)); got != VerdictForward {
			b.Fatalf("completing fragment verdict = %v, want VerdictForward", got)
		}
	}
	b.StopTimer()
	if got := pool.Outstanding(); got != 0 {
		b.Fatalf("pool outstanding after fragment forwarding = %d, want 0", got)
	}
}

// BenchmarkForwardIngestIPv4Fragments measures a two-fragment IPv4 UDP pair
// (second fragment first, then the first fragment) through Engine.Ingest,
// including IPv4 reassembly, route lookup, TTL decrement, synchronous egress
// write and buffer release.
func BenchmarkForwardIngestIPv4Fragments(b *testing.B) {
	eng, pool, raw := newIngestBenchEngine(b, false)
	first, second := benchIPv4Fragments(raw, 24, 0x5151)
	runFragmentIngestBench(b, eng, pool, first, second)
}

// BenchmarkForwardIngestIPv6Fragments measures the P52 IPv6 fragment
// reassembly path through Engine.Ingest for an out-of-order two-fragment pair,
// including Fragment-header removal, hop-limit decrement and synchronous
// egress write.
func BenchmarkForwardIngestIPv6Fragments(b *testing.B) {
	eng, pool, raw := newIngestBenchEngine(b, true)
	first, second := benchIPv6Fragments(raw, 24, 0x5252)
	runFragmentIngestBench(b, eng, pool, first, second)
}

// BenchmarkForwardIngestUDP measures the P51 hot forwarding path for an IPv4
// UDP datagram: pool acquisition + packet copy into the pooled buffer, parse,
// header checksum validation, stats accounting, route lookup, TTL decrement,
// synchronous egress write and buffer release.
func BenchmarkForwardIngestUDP(b *testing.B) {
	eng, pool, raw := newIngestBenchEngine(b, false)
	runIngestBench(b, eng, pool, raw)
}

// BenchmarkForwardIngestUDPIPv6 measures the same forwarding path for an IPv6
// UDP datagram (no IPv4 header checksum, IPv6 hop-limit decrement).
func BenchmarkForwardIngestUDPIPv6(b *testing.B) {
	eng, pool, raw := newIngestBenchEngine(b, true)
	runIngestBench(b, eng, pool, raw)
}

// BenchmarkForwardSendUDP measures the locally generated UDP reply path used
// by CLI UDP echo endpoints: header/UDP construction and checksum, pool
// acquisition and copy, route lookup, egress write and release.
func BenchmarkForwardSendUDP(b *testing.B) {
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.0.0/24"), IfIndex: 0}); err != nil {
		b.Fatalf("routes.Add: %v", err)
	}
	pool := pkt.NewPool(65535)
	eng, err := New(config.Config{}, Dependencies{Routes: routes, Pool: pool})
	if err != nil {
		b.Fatalf("forward.New: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 0, Device: &benchSinkDevice{name: "tun0", mtu: 1500},
		Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")},
		Forward: true,
	}); err != nil {
		b.Fatalf("AddInterface: %v", err)
	}
	b.Cleanup(func() { _ = eng.Close(context.Background()) })

	src := netip.MustParseAddrPort("10.0.0.1:5353")
	dst := netip.MustParseAddrPort("10.0.0.2:41000")
	payload := bytes.Repeat([]byte("p"), 64)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := eng.SendUDP(src, dst, payload); err != nil {
			b.Fatalf("SendUDP: %v", err)
		}
	}
}

// BenchmarkForwardSendUDPIPv6 measures the IPv6 variant of the locally
// generated UDP reply path: IPv6/UDP header build, mandatory UDPv6 checksum,
// pool acquisition/copy, IPv6 route lookup, egress write and release.
func BenchmarkForwardSendUDPIPv6(b *testing.B) {
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("2001:db8:1::/64"), IfIndex: 0}); err != nil {
		b.Fatalf("routes.Add: %v", err)
	}
	pool := pkt.NewPool(65535)
	eng, err := New(config.Config{}, Dependencies{Routes: routes, Pool: pool})
	if err != nil {
		b.Fatalf("forward.New: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 0, Device: &benchSinkDevice{name: "tun0", mtu: 1500},
		Addrs:   []netip.Prefix{netip.MustParsePrefix("2001:db8:1::1/64")},
		Forward: true,
	}); err != nil {
		b.Fatalf("AddInterface: %v", err)
	}
	b.Cleanup(func() { _ = eng.Close(context.Background()) })

	src := netip.MustParseAddrPort("[2001:db8:1::1]:5353")
	dst := netip.MustParseAddrPort("[2001:db8:1::2]:41000")
	payload := bytes.Repeat([]byte("p"), 64)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := eng.SendUDP(src, dst, payload); err != nil {
			b.Fatalf("SendUDP IPv6: %v", err)
		}
	}
}

// BenchmarkForwardIngestUDPWithQueue measures the configured FIFO egress
// boundary on the synchronous Engine.Ingest path: parse/checksum/stats/route/
// TTL decrement plus Interface.Queue Enqueue + Dequeue + device write and pool
// release for each forwarded IPv4/UDP packet.
func BenchmarkForwardIngestUDPWithQueue(b *testing.B) {
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		b.Fatalf("routes.Add: %v", err)
	}
	pool := pkt.NewPool(65535)
	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		b.Fatalf("fifo.Register: %v", err)
	}
	q, err := reg.New(queue.Config{Kind: "fifo", Limit: 64, Pool: pool})
	if err != nil {
		b.Fatalf("queue.New: %v", err)
	}
	eng, err := New(config.Config{}, Dependencies{Routes: routes, Pool: pool, Queues: reg})
	if err != nil {
		b.Fatalf("forward.New: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 0, Device: &benchSinkDevice{name: "tun0", mtu: 1500},
		Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")},
		Forward: true,
	}); err != nil {
		b.Fatalf("AddInterface 0: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 1, Device: &benchSinkDevice{name: "tun1", mtu: 1500},
		Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")},
		Queue: q, Forward: true,
	}); err != nil {
		b.Fatalf("AddInterface 1: %v", err)
	}
	b.Cleanup(func() { _ = eng.Close(context.Background()) })
	raw, err := buildUDPPacket(
		netip.MustParseAddrPort("10.0.0.2:40000"),
		netip.MustParseAddrPort("10.0.1.2:5353"),
		bytes.Repeat([]byte("f"), 64),
	)
	if err != nil {
		b.Fatalf("buildUDPPacket: %v", err)
	}
	runIngestBench(b, eng, pool, raw)
	if st := q.Stats(); st.BacklogPackets != 0 || st.Packets != uint64(b.N) {
		b.Fatalf("queue stats after benchmark = %+v, want packets=%d backlog=0", st, b.N)
	}
}

func benchICMPv4Echo(src, dst netip.Addr, payload []byte) []byte {
	msg := make([]byte, 8+len(payload))
	msg[0] = 8 // echo request
	binary.BigEndian.PutUint16(msg[4:6], 0x7777)
	binary.BigEndian.PutUint16(msg[6:8], 1)
	copy(msg[8:], payload)
	binary.BigEndian.PutUint16(msg[2:4], ip.Checksum(msg))

	raw := make([]byte, 20+len(msg))
	raw[0] = 0x45
	binary.BigEndian.PutUint16(raw[2:4], uint16(len(raw)))
	raw[8] = 64
	raw[9] = 1
	s4, d4 := src.As4(), dst.As4()
	copy(raw[12:16], s4[:])
	copy(raw[16:20], d4[:])
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	copy(raw[20:], msg)
	return raw
}

// BenchmarkForwardLocalICMPEcho measures the local ICMPv4 handler path through
// Engine.Ingest and Engine.Send: parse/checksum/stats -> local ICMP echo handler
// builds reply -> routed Engine.Send egress write and buffer release.
func BenchmarkForwardLocalICMPEcho(b *testing.B) {
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.0.0/24"), IfIndex: 0}); err != nil {
		b.Fatalf("routes.Add: %v", err)
	}
	pool := pkt.NewPool(65535)
	var eng *Engine
	handler := icmp.NewHandler(icmp.Config{Rate: 1_000_000, Burst: 1_000_000}, icmpTxFunc(func(buf *pkt.Buffer) error {
		return eng.Send(buf, 0)
	}))
	var err error
	eng, err = New(config.Config{}, Dependencies{Routes: routes, Pool: pool, ICMP: handler})
	if err != nil {
		b.Fatalf("forward.New: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 0, Device: &benchSinkDevice{name: "tun0", mtu: 1500},
		Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")},
		Forward: true,
	}); err != nil {
		b.Fatalf("AddInterface: %v", err)
	}
	b.Cleanup(func() { _ = eng.Close(context.Background()) })
	raw := benchICMPv4Echo(
		netip.MustParseAddr("10.0.0.2"),
		netip.MustParseAddr("10.0.0.1"),
		bytes.Repeat([]byte("i"), 32),
	)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pooledBenchBuffer(pool, raw)
		if got := eng.Ingest(0, buf, int64(i+1)); got != VerdictLocal {
			b.Fatalf("Ingest local ICMP verdict = %v, want VerdictLocal", got)
		}
	}
	b.StopTimer()
	if got := pool.Outstanding(); got != 0 {
		b.Fatalf("pool outstanding after local ICMP benchmark = %d, want 0", got)
	}
}

type icmpTxFunc func(*pkt.Buffer) error

func (f icmpTxFunc) Send(b *pkt.Buffer) error { return f(b) }
