package bench

import (
	"io"
	"net/netip"
	"sort"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/udp"
)

// latencySampleCap bounds how many latency samples a single benchmark run
// keeps. The benchmark framework grows b.N adaptively, so the stride is
// derived from the current b.N to keep memory flat without losing the
// beginning/middle/end of the run.
const latencySampleCap = 200_000

type latencySummary struct {
	p50, p90, p99, p999, max int64
	samples                  int
}

func summarizeLatency(samples []int64) latencySummary {
	if len(samples) == 0 {
		return latencySummary{}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	at := func(num, den int) int64 {
		idx := (len(samples) - 1) * num / den
		return samples[idx]
	}
	return latencySummary{
		p50:     at(50, 100),
		p90:     at(90, 100),
		p99:     at(99, 100),
		p999:    at(999, 1000),
		max:     samples[len(samples)-1],
		samples: len(samples),
	}
}

// runLatency times fn in batches and reports per-operation latency
// percentiles. A batch amortizes the cost of the two time.Now calls; with
// batch=64 the clock overhead is below 1 ns/op on this host. The reported
// percentile is the per-operation time within a batch, not a single-op
// timestamp, so forward/lookup/UDP tails are smoothed over the batch while
// TCP cases use batch=1 and are true single-operation samples.
func runLatency(b *testing.B, batch, bytesPerOp int, fn func()) {
	b.Helper()
	if batch < 1 {
		batch = 1
	}
	if bytesPerOp > 0 {
		b.SetBytes(int64(bytesPerOp))
	}

	batches := b.N / batch
	if batches < 1 {
		batches = 1
	}
	stride := 1
	if batches > latencySampleCap {
		stride = (batches + latencySampleCap - 1) / latencySampleCap
	}
	capacity := batches/stride + 1
	if capacity > latencySampleCap+1 {
		capacity = latencySampleCap + 1
	}
	samples := make([]int64, 0, capacity)

	b.ReportAllocs()
	b.ResetTimer()
	done, batchIdx := 0, 0
	for done < b.N {
		n := batch
		if rem := b.N - done; rem < n {
			n = rem
		}
		start := time.Now()
		for j := 0; j < n; j++ {
			fn()
		}
		elapsed := time.Since(start).Nanoseconds()
		if batchIdx%stride == 0 {
			samples = append(samples, elapsed/int64(n))
		}
		done += n
		batchIdx++
	}
	b.StopTimer()

	s := summarizeLatency(samples)
	b.ReportMetric(float64(s.p50), "p50-ns")
	b.ReportMetric(float64(s.p90), "p90-ns")
	b.ReportMetric(float64(s.p99), "p99-ns")
	b.ReportMetric(float64(s.p999), "p999-ns")
	b.ReportMetric(float64(s.max), "max-ns")
	b.ReportMetric(float64(s.samples), "samples")
	b.ReportMetric(float64(batch), "batch")
}

func benchLatencyForward(b *testing.B, v6 bool, rules int, ext bool) {
	b.Helper()
	if v6 {
		tbl, dst := forwardBenchTableV6(b, rules)
		var pkt *pkt.Buffer
		if ext {
			src := netip.MustParseAddr("2001:db8:ffff::10")
			pkt = buildIPv6WithExtensions(src, dst, 17, udpSegment(
				netip.AddrPortFrom(src, 12345),
				netip.AddrPortFrom(dst, 443),
				fill(forwardBenchPayload, 0x7c),
			))
		} else {
			pkt = forwardBenchPacketV6(b, dst)
		}
		want, ok := tbl.Lookup(dst)
		if !ok {
			b.Fatalf("Lookup(%v) failed for %d rules", dst, rules)
		}
		runLatency(b, 64, pkt.Len, func() {
			if !forwardBenchStepV6(pkt, tbl, want) {
				b.Fatal("forwarding decision failed")
			}
		})
		return
	}

	tbl, dst := forwardBenchTable(b, rules)
	pkt := forwardBenchPacket(b, dst)
	want, ok := tbl.Lookup(dst)
	if !ok {
		b.Fatalf("Lookup(%v) failed for %d rules", dst, rules)
	}
	runLatency(b, 64, pkt.Len, func() {
		if !forwardBenchStep(pkt, tbl, want) {
			b.Fatal("forwarding decision failed")
		}
	})
}

func benchLatencyLookupV6(b *testing.B, rules int) {
	tbl, dst := forwardBenchTableV6(b, rules)
	want, ok := tbl.Lookup(dst)
	if !ok {
		b.Fatalf("Lookup(%v) failed for %d rules", dst, rules)
	}
	runLatency(b, 64, 0, func() {
		got, ok := tbl.Lookup(dst)
		if !ok || got.Dst != want.Dst || got.IfIndex != want.IfIndex {
			b.Fatal("IPv6 lookup failed")
		}
	})
}

func benchLatencyUDP(b *testing.B, v6 bool) {
	b.Helper()
	var (
		local, remote netip.AddrPort
		src, dst      netip.Addr
	)
	if v6 {
		local = netip.MustParseAddrPort("[2001:db8::1]:5353")
		remote = netip.MustParseAddrPort("[2001:db8:ffff::10]:12345")
	} else {
		local = netip.MustParseAddrPort("192.0.2.1:5353")
		remote = netip.MustParseAddrPort("198.51.100.10:12345")
	}
	src, dst = remote.Addr(), local.Addr()

	payload := fill(1200, 6)
	m := udp.NewMux(udp.Config{}, discardUDPTx{})
	defer m.Close()
	ep, err := m.Bind(local)
	if err != nil {
		b.Fatalf("Bind: %v", err)
	}

	var in *pkt.Buffer
	if v6 {
		in = buildIPv6(src, dst, 17, udpSegment(remote, local, payload))
	} else {
		in = buildIPv4(src, dst, 17, udpSegment(remote, local, payload))
	}
	info, err := ip.Parse(in.Bytes())
	if err != nil {
		b.Fatalf("Parse: %v", err)
	}
	out := make([]byte, len(payload))

	runLatency(b, 4, len(payload), func() {
		handled, err := m.Deliver(in, info)
		if err != nil || !handled {
			b.Fatalf("Deliver = %v, %v", handled, err)
		}
		n, _, err := ep.ReadFrom(out)
		if err != nil {
			b.Fatalf("ReadFrom: %v", err)
		}
		if n != len(payload) {
			b.Fatalf("ReadFrom read %d bytes, want %d", n, len(payload))
		}
	})
}

func benchLatencyTCPRoundTrip(b *testing.B) {
	cli := newTCPStack(b, nil)
	srv := newTCPStack(b, nil)
	defer func() {
		b.StopTimer()
		closeTCPStack(b, cli)
		closeTCPStack(b, srv)
	}()

	cc, sc := establishTCP(b, cli, srv, clientAddr, serverAddr)
	payload := make([]byte, 1460)
	got := make([]byte, len(payload))

	runLatency(b, 1, len(payload), func() {
		n, err := cc.Write(payload)
		if err != nil || n != len(payload) {
			b.Fatalf("Write = %d, %v", n, err)
		}
		deliverPackets(b, cli.out, srv.e)
		if _, err := io.ReadFull(sc, got); err != nil {
			b.Fatalf("ReadFull: %v", err)
		}
		deliverPackets(b, srv.out, cli.e)
	})
}

func benchLatencyTCPConnect(b *testing.B) {
	cli := newTCPStack(b, func(c *native.Config) { c.Backlog = 64 })
	srv := newTCPStack(b, func(c *native.Config) { c.Backlog = 64 })
	defer func() {
		b.StopTimer()
		closeTCPStack(b, cli)
		closeTCPStack(b, srv)
	}()
	l := listenTCP(b, srv, serverAddr)

	i := 0
	runLatency(b, 1, 0, func() {
		local := netip.AddrPortFrom(clientAddr.Addr(), clientAddr.Port()+uint16(i))
		cc, sc := dialAccept(b, cli, srv, l, local, serverAddr)
		teardownPair(b, cli, srv, cc, sc)
		i++
	})
}

// BenchmarkDataPlaneLatency reports per-operation latency percentiles for the
// data-plane operators implemented in this tree, with IPv6 cases alongside the
// IPv4 baseline. It complements the *Scaling throughput benchmarks: throughput
// comes from the framework's b.N loop, while latency is sampled in batches and
// reported as p50/p90/p99/p999/max. Run it with GOMAXPROCS=1 and one pinned CPU
// to keep the numbers comparable across rounds.
func BenchmarkDataPlaneLatency(b *testing.B) {
	b.Run("forward/ipv4/rules=1024", func(b *testing.B) {
		benchLatencyForward(b, false, 1024, false)
	})
	b.Run("forward/ipv6/rules=1024", func(b *testing.B) {
		benchLatencyForward(b, true, 1024, false)
	})
	b.Run("forward/ipv6/extheaders=2", func(b *testing.B) {
		benchLatencyForward(b, true, 1024, true)
	})
	b.Run("lookup/ipv6/rules=1024", func(b *testing.B) {
		benchLatencyLookupV6(b, 1024)
	})
	b.Run("udp/ipv4/local", func(b *testing.B) {
		benchLatencyUDP(b, false)
	})
	b.Run("udp/ipv6/local", func(b *testing.B) {
		benchLatencyUDP(b, true)
	})
	b.Run("tcp/roundtrip", benchLatencyTCPRoundTrip)
	b.Run("tcp/connect", benchLatencyTCPConnect)
}
