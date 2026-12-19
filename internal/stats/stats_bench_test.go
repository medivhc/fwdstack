package stats

import (
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
)

// BenchmarkCollectorSnapshotWithFIFO measures one stats snapshot with a live
// FIFO queue source, an accepted backlog and a drop-reason map, plus a tracked
// interface. It covers the queue -> Collector snapshot boundary that the
// forwarder's per-interface mounting path relies on.
func BenchmarkCollectorSnapshotWithFIFO(b *testing.B) {
	const backlog = 64
	pool := pkt.NewPool(128)
	q, err := fifo.New(queue.Config{Limit: backlog, Pool: pool})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	for i := 0; i < backlog; i++ {
		buf := pool.Get()
		buf.Len = 64
		if got := q.Enqueue(buf, 0); got != queue.ResultQueued {
			b.Fatalf("Enqueue[%d] = %v, want ResultQueued", i, got)
		}
	}
	// One rejected packet populates Stats.Reason with queue_full so the
	// snapshot's Reason map deep copy is included in the measurement.
	drop := pool.Get()
	drop.Len = 64
	if got := q.Enqueue(drop, 0); got != queue.ResultDropped {
		b.Fatalf("Enqueue over limit = %v, want ResultDropped", got)
	}

	collector := NewCollector()
	collector.AddGlobal(Counters{Packets: backlog, Bytes: backlog * 64})
	collector.AddIface(0, Counters{Packets: backlog, Bytes: backlog * 64})
	collector.SetQueue(0, q)

	var snap Snapshot
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap = collector.Snapshot()
	}
	b.StopTimer()
	if got := snap.Queues[0]; got.Packets != backlog || got.Drops != 1 || got.Reason["queue_full"] != 1 {
		b.Fatalf("snapshot queue = %+v", got)
	}
}
