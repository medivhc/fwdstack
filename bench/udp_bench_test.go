package bench

import (
	"fmt"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/udp"
)

// The UDP benchmarks isolate the two directions of the local UDP data path:
//
//   - deliver-read: an already-parsed inbound packet is handed to udp.Mux,
//     the checksum is validated, the payload is copied into the endpoint
//     queue and read back out by the application.
//   - egress: an application buffer is passed to Endpoint.WriteTo, copied,
//     and handed to the Tx sink.
//
// ip.Parse is outside the measured loop because it is covered by the
// forwarding benchmarks; this suite is about the mux/endpoint boundary. Both
// paths are measured with IPv4 and IPv6, across the payload sizes used by the
// existing data-plane suite.
var udpBenchSizes = []int{64, 512, 1200}

func udpBenchAddrs(v6 bool) (local, remote netip.AddrPort) {
	if v6 {
		return netip.MustParseAddrPort("[2001:db8::1]:5353"),
			netip.MustParseAddrPort("[2001:db8:ffff::10]:12345")
	}
	return netip.MustParseAddrPort("192.0.2.1:5353"),
		netip.MustParseAddrPort("198.51.100.10:12345")
}

// udpBenchIngress builds one parsed packet addressed at the bound endpoint.
// The same buffer is reused across iterations; Deliver must copy the payload
// before queueing it, so the fixture stays valid.
func udpBenchIngress(tb testing.TB, v6 bool, size int) (udp.Mux, udp.Endpoint, *pkt.Buffer, ip.Info) {
	tb.Helper()
	local, remote := udpBenchAddrs(v6)
	m := udp.NewMux(udp.Config{}, discardUDPTx{})
	ep, err := m.Bind(local)
	if err != nil {
		m.Close()
		tb.Fatalf("Bind(%v): %v", local, err)
	}

	payload := fill(size, 0x3c)
	var in *pkt.Buffer
	if v6 {
		in = buildIPv6(remote.Addr(), local.Addr(), 17, udpSegment(remote, local, payload))
	} else {
		in = buildIPv4(remote.Addr(), local.Addr(), 17, udpSegment(remote, local, payload))
	}
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		m.Close()
		tb.Fatalf("Parse: %v", err)
	}
	return m, ep, in, info
}

func benchmarkUDPDeliverRead(b *testing.B, v6 bool, size int) {
	m, ep, in, info := udpBenchIngress(b, v6, size)
	defer m.Close()

	out := make([]byte, size)
	b.SetBytes(int64(size))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		handled, err := m.Deliver(in, info)
		if err != nil || !handled {
			b.Fatalf("Deliver = %v, %v", handled, err)
		}
		n, _, err := ep.ReadFrom(out)
		if err != nil || n != size {
			b.Fatalf("ReadFrom = %d, %v; want %d", n, err, size)
		}
	}
}

func benchmarkUDPEgress(b *testing.B, v6 bool, size int) {
	local, remote := udpBenchAddrs(v6)
	m := udp.NewMux(udp.Config{}, discardUDPTx{})
	defer m.Close()
	ep, err := m.Bind(local)
	if err != nil {
		b.Fatalf("Bind(%v): %v", local, err)
	}

	payload := fill(size, 0x4d)
	b.SetBytes(int64(size))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n, err := ep.WriteTo(payload, remote)
		if err != nil || n != size {
			b.Fatalf("WriteTo = %d, %v; want %d", n, err, size)
		}
	}
}

// BenchmarkUDPDataPath measures steady-state throughput for local delivery
// (deliver + application read) and egress (WriteTo + Tx), for both address
// families and three payload sizes. Run it pinned to one CPU with
// GOMAXPROCS=1 for comparable numbers.
func BenchmarkUDPDataPath(b *testing.B) {
	for _, size := range udpBenchSizes {
		size := size
		b.Run(fmt.Sprintf("deliver-read/ipv4/payload=%d", size), func(b *testing.B) {
			benchmarkUDPDeliverRead(b, false, size)
		})
		b.Run(fmt.Sprintf("deliver-read/ipv6/payload=%d", size), func(b *testing.B) {
			benchmarkUDPDeliverRead(b, true, size)
		})
	}
	for _, size := range udpBenchSizes {
		size := size
		b.Run(fmt.Sprintf("egress/ipv4/payload=%d", size), func(b *testing.B) {
			benchmarkUDPEgress(b, false, size)
		})
		b.Run(fmt.Sprintf("egress/ipv6/payload=%d", size), func(b *testing.B) {
			benchmarkUDPEgress(b, true, size)
		})
	}
}

func benchUDPDeliverReadLatency(b *testing.B, v6 bool, size int) {
	m, ep, in, info := udpBenchIngress(b, v6, size)
	defer m.Close()

	out := make([]byte, size)
	runLatency(b, 4, size, func() {
		handled, err := m.Deliver(in, info)
		if err != nil || !handled {
			b.Fatalf("Deliver = %v, %v", handled, err)
		}
		n, _, err := ep.ReadFrom(out)
		if err != nil || n != size {
			b.Fatalf("ReadFrom = %d, %v; want %d", n, err, size)
		}
	})
}

func benchUDPEgressLatency(b *testing.B, v6 bool, size int) {
	local, remote := udpBenchAddrs(v6)
	m := udp.NewMux(udp.Config{}, discardUDPTx{})
	defer m.Close()
	ep, err := m.Bind(local)
	if err != nil {
		b.Fatalf("Bind(%v): %v", local, err)
	}

	payload := fill(size, 0x4d)
	runLatency(b, 64, size, func() {
		n, err := ep.WriteTo(payload, remote)
		if err != nil || n != size {
			b.Fatalf("WriteTo = %d, %v; want %d", n, err, size)
		}
	})
}

// BenchmarkUDPDataPathLatency reports p50/p90/p99/p99.9/max for the same
// deliver-read and egress paths at a small and a full-MTU payload size. The
// batch sizes match the existing data-plane latency suite: 4 for the
// allocation-heavy local delivery path and 64 for egress.
func BenchmarkUDPDataPathLatency(b *testing.B) {
	for _, size := range []int{64, 512, 1200} {
		size := size
		b.Run(fmt.Sprintf("deliver-read/ipv4/payload=%d", size), func(b *testing.B) {
			benchUDPDeliverReadLatency(b, false, size)
		})
		b.Run(fmt.Sprintf("deliver-read/ipv6/payload=%d", size), func(b *testing.B) {
			benchUDPDeliverReadLatency(b, true, size)
		})
		b.Run(fmt.Sprintf("egress/ipv4/payload=%d", size), func(b *testing.B) {
			benchUDPEgressLatency(b, false, size)
		})
		b.Run(fmt.Sprintf("egress/ipv6/payload=%d", size), func(b *testing.B) {
			benchUDPEgressLatency(b, true, size)
		})
	}
}
