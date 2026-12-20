package forward

import (
	"bytes"
	"context"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/route"
)

// newFIFOAQMIntervalBenchEngine builds an Engine whose egress interface 1 owns
// a FIFO configured with the P62 deterministic `drop_interval` sampler. The
// returned queue is the same instance the engine enqueues into, so the
// benchmark can inspect occupancy and drop reasons directly.
func newFIFOAQMIntervalBenchEngine(b *testing.B, raw map[string]string, tmpl []byte) (*Engine, *pkt.Pool, *fifo.FIFO, []byte) {
	b.Helper()
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		b.Fatalf("routes.Add: %v", err)
	}
	pool := pkt.NewPool(65535)
	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		b.Fatalf("fifo.Register: %v", err)
	}
	q, err := reg.New(queue.Config{Kind: fifo.Kind, Limit: 64, Raw: raw, Pool: pool})
	if err != nil {
		b.Fatalf("queue.New: %v", err)
	}
	fq, ok := q.(*fifo.FIFO)
	if !ok {
		b.Fatalf("registry New(fifo) = %T, want *fifo.FIFO", q)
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
		Queue: fq, Forward: true,
	}); err != nil {
		b.Fatalf("AddInterface 1: %v", err)
	}
	b.Cleanup(func() { _ = eng.Close(context.Background()) })
	return eng, pool, fq, tmpl
}

// fifoAQMBenchPacket builds a 64-byte IPv4/UDP packet with the given DSCP/ECN
// and copies it into a pooled buffer.
func fifoAQMBenchPacket(b *testing.B, pool *pkt.Pool, srcPort uint16, dscp, ecn uint8) *pkt.Buffer {
	b.Helper()
	raw, err := buildUDPPacket(
		netip.MustParseAddrPort(netip.AddrPortFrom(netip.MustParseAddr("10.0.0.2"), srcPort).String()),
		netip.MustParseAddrPort("10.0.1.2:5353"),
		bytes.Repeat([]byte("f"), 36),
	)
	if err != nil {
		b.Fatalf("buildUDPPacket: %v", err)
	}
	raw[1] = dscp<<2 | ecn
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	return pooledBenchBuffer(pool, raw)
}

// BenchmarkForwardFIFOAQMDropIntervalReject measures the engine reject path of
// the P62 FIFO sampler. drop_threshold=1 is pre-filled so the queue always sits
// at the threshold, and drop_interval=1 makes every candidate an AQM drop: each
// iteration covers Ingest parse/checksum/stats/route/TTL decrement, the
// Enqueue threshold check plus counter/modulo sampling, the aqm_drop accounting
// and buffer release, with no device write. The benchmark asserts every
// iteration returns VerdictDrop and that the final queue stats attribute
// exactly b.N drops to aqm_drop with zero ECN marks.
func BenchmarkForwardFIFOAQMDropIntervalReject(b *testing.B) {
	eng, pool, q, _ := newFIFOAQMIntervalBenchEngine(b, map[string]string{
		"drop_threshold": "1",
		"drop_interval":  "1",
	}, nil)
	if got := q.Enqueue(fifoAQMBenchPacket(b, pool, 40000, 46, 2), 0); got != queue.ResultQueued {
		b.Fatalf("prefill Enqueue = %v, want ResultQueued", got)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if v := eng.Ingest(0, fifoAQMBenchPacket(b, pool, uint16(40001+i%1024), 46, 2), int64(i+1)); v != VerdictDrop {
			b.Fatalf("Ingest verdict = %v, want VerdictDrop", v)
		}
	}
	b.StopTimer()
	st := q.Stats()
	if st.Packets != 1 || st.Drops != uint64(b.N) || st.Reason["aqm_drop"] != uint64(b.N) ||
		st.ECNMarks != 0 || st.BacklogPackets != 1 {
		b.Fatalf("queue stats after benchmark = %+v, want 1 packet/%d aqm drops/1 backlog/0 marks", st, b.N)
	}
}

// BenchmarkForwardFIFOAQMDropIntervalSampled measures the mixed sampled path of
// the P62 FIFO sampler through Engine.Ingest. drop_threshold=1 with
// drop_interval=4 makes the deterministic sequence drop on candidate 1, 5, 9...
// and admit the rest. After every admitted candidate the engine drains the queue
// (FIFO has no pacing), so the benchmark re-fills one 64 B packet to restore the
// threshold; that refill is inside the timed region and its Enqueue is real
// work. Each iteration therefore covers either the full reject path or the
// admit + drain + device write + refill path, and the benchmark asserts the
// exact 1-in-4 drop count, total enqueues, ECN marks and pool cleanliness.
func BenchmarkForwardFIFOAQMDropIntervalSampled(b *testing.B) {
	eng, pool, q, _ := newFIFOAQMIntervalBenchEngine(b, map[string]string{
		"ecn_threshold":  "1",
		"drop_threshold": "1",
		"drop_interval":  "4",
	}, nil)
	fill := func() {
		if got := q.Enqueue(fifoAQMBenchPacket(b, pool, 40000, 46, 2), 0); got != queue.ResultQueued {
			b.Fatalf("refill Enqueue = %v, want ResultQueued", got)
		}
	}
	fill()
	b.ReportAllocs()
	b.ResetTimer()
	admitted := 0
	for i := 0; i < b.N; i++ {
		switch v := eng.Ingest(0, fifoAQMBenchPacket(b, pool, uint16(40001+i%1024), 46, 2), int64(i+1)); v {
		case VerdictDrop:
			// AQM rejected the candidate; occupancy is unchanged.
		case VerdictForward:
			// Admitted and fully drained; restore the threshold for the next
			// candidate so the sampler keeps seeing queue pressure.
			admitted++
			fill()
		default:
			b.Fatalf("Ingest verdict = %v, want VerdictDrop or VerdictForward", v)
		}
	}
	b.StopTimer()
	wantDrops := uint64((b.N + 3) / 4)
	st := q.Stats()
	if st.Drops != wantDrops || st.Reason["aqm_drop"] != wantDrops ||
		st.Reason["queue_full"] != 0 || len(st.Reason) != 1 {
		b.Fatalf("queue stats after benchmark = %+v, want %d aqm drops only", st, wantDrops)
	}
	// Accepted enqueues are the initial fill, each admitted candidate and each
	// refill that restores the threshold: 1 + 2*admitted. Each admitted
	// iteration drains two ECT packets at count>=1, so marks = 2*admitted and
	// the single refill left queued at the end stays unmarked.
	wantPackets := uint64(1 + 2*admitted)
	wantMarks := uint64(2 * admitted)
	if st.Packets != wantPackets || st.ECNMarks != wantMarks {
		b.Fatalf("queue packets/marks = %d/%d, want %d/%d", st.Packets, st.ECNMarks,
			wantPackets, wantMarks)
	}
	if st.BacklogPackets != 1 {
		b.Fatalf("backlog after benchmark = %d, want 1", st.BacklogPackets)
	}
	_ = q.Close()
	if got := pool.Outstanding(); got != 0 {
		b.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}
