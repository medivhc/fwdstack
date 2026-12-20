package forward

// P66 egress batching benchmark.
//
// P66 lets the egress owner hand a whole dequeued batch to one Device.Write
// when the queue implements queue.BatchDequeuer and the device advertises
// BatchSize()>1. This benchmark measures that path against the single-packet
// path on the same FIFO and packet template, so the batching overhead is
// observable instead of assumed.

import (
	"context"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/route"
)

// newBatchBenchEngine builds an Engine whose egress interface 1 owns a FIFO of
// the given limit and a device that advertises batchSize. Each benchmark
// iteration fills the queue, drains it with one drainQueue call and asserts the
// queue and pool are empty afterwards.
func newBatchBenchEngine(b *testing.B, batchSize, limit int) (*Engine, *pkt.Pool, *batchDevice, []byte) {
	b.Helper()
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		b.Fatalf("routes.Add: %v", err)
	}
	pool := pkt.NewPool(65535)
	q, err := fifo.New(queue.Config{Limit: limit, Pool: pool})
	if err != nil {
		b.Fatalf("fifo.New: %v", err)
	}
	dev := newBatchDevice("tun1", batchSize)
	eng, err := New(config.Config{}, Dependencies{
		Routes: routes,
		Pool:   pool,
		Clock:  clock.NewVirtualClock(1000),
	})
	if err != nil {
		b.Fatalf("forward.New: %v", err)
	}
	if err := eng.AddInterface(Interface{ID: 1, Device: dev, Queue: q, Forward: true}); err != nil {
		b.Fatalf("AddInterface: %v", err)
	}
	b.Cleanup(func() { _ = eng.Close(context.Background()) })
	raw, err := buildUDPPacket(
		netip.MustParseAddrPort("10.0.0.2:40000"),
		netip.MustParseAddrPort("10.0.1.2:5353"),
		[]byte("p66-batch-benchmark-payload-64b"),
	)
	if err != nil {
		b.Fatalf("buildUDPPacket: %v", err)
	}
	return eng, pool, dev, raw
}

// fillAndDrain enqueues limit copies of raw and drains them once.
func fillAndDrain(b *testing.B, eng *Engine, pool *pkt.Pool, raw []byte, limit int) {
	b.Helper()
	iface := eng.lookupInterface(1)
	for i := 0; i < limit; i++ {
		buf := pool.Get()
		buf.B = append(buf.B[:0], raw...)
		buf.Len = len(raw)
		if res := iface.Queue.Enqueue(buf, 1000); res != queue.ResultQueued {
			b.Fatalf("Enqueue[%d] = %v, want ResultQueued", i, res)
		}
	}
	eng.drainQueue(iface, 1000)
	if got := iface.Queue.Stats().BacklogPackets; got != 0 {
		b.Fatalf("backlog after drain = %d, want 0", got)
	}
}

// BenchmarkEgressDrainBatch32 measures draining 32 queued packets through a
// device that advertises BatchSize()==32, so the whole backlog leaves in one
// Write call.
func BenchmarkEgressDrainBatch32(b *testing.B) {
	const limit = 32
	eng, pool, dev, raw := newBatchBenchEngine(b, limit, limit)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fillAndDrain(b, eng, pool, raw, limit)
	}
	b.StopTimer()
	if got := pool.Outstanding(); got != 0 {
		b.Fatalf("pool outstanding = %d, want 0", got)
	}
	batches, packets := dev.snapshot()
	if packets != b.N*limit {
		b.Fatalf("written packets = %d, want %d", packets, b.N*limit)
	}
	// One Write call per iteration is the whole point of the batch path.
	if len(batches) != b.N {
		b.Fatalf("Write calls = %d, want %d (one batch per drain)", len(batches), b.N)
	}
}

// BenchmarkEgressDrainPerPacket32 is the single-packet baseline: the same 32
// packets and the same FIFO, but a device that advertises BatchSize()==1, which
// forces one Write per packet.
func BenchmarkEgressDrainPerPacket32(b *testing.B) {
	const limit = 32
	eng, pool, dev, raw := newBatchBenchEngine(b, 1, limit)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fillAndDrain(b, eng, pool, raw, limit)
	}
	b.StopTimer()
	if got := pool.Outstanding(); got != 0 {
		b.Fatalf("pool outstanding = %d, want 0", got)
	}
	batches, packets := dev.snapshot()
	if packets != b.N*limit {
		b.Fatalf("written packets = %d, want %d", packets, b.N*limit)
	}
	if len(batches) != b.N*limit {
		b.Fatalf("Write calls = %d, want %d (one per packet)", len(batches), b.N*limit)
	}
}
