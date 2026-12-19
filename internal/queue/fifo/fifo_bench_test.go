package fifo

import (
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

func BenchmarkFIFOEnqueueDequeue(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := New(queue.Config{Kind: Kind, Limit: queue.DefaultLimit, Pool: pool})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	payload := make([]byte, 64)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get()
		copy(buf.B, payload)
		buf.Len = len(payload)
		if got := q.Enqueue(buf, int64(i)); got != queue.ResultQueued {
			b.Fatalf("Enqueue = %v, want ResultQueued", got)
		}
		out := q.Dequeue(int64(i))
		if out == nil {
			b.Fatal("Dequeue returned nil")
		}
		pool.Put(out)
	}
}

func BenchmarkFIFOFullDrop(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := New(queue.Config{Kind: Kind, Limit: 1, Pool: pool})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	head := pool.Get()
	head.Len = 64
	if q.Enqueue(head, 0) != queue.ResultQueued {
		b.Fatal("initial Enqueue failed")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get()
		buf.Len = 64
		if got := q.Enqueue(buf, int64(i)); got != queue.ResultDropped {
			b.Fatalf("Enqueue full = %v, want ResultDropped", got)
		}
	}
}

// BenchmarkFIFODequeueBatch measures one full batch cycle: enqueue 32 packets,
// move them with a single DequeueBatch call, and return them to the pool. It
// complements the single-packet enqueue/dequeue and full-drop baselines.
func BenchmarkFIFODequeueBatch(b *testing.B) {
	const batch = 32
	pool := pkt.NewPool(128)
	q, err := New(queue.Config{Kind: Kind, Limit: 2 * batch, Pool: pool})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	out := make([]*pkt.Buffer, batch)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := 0; j < batch; j++ {
			buf := pool.Get()
			buf.Len = 64
			if got := q.Enqueue(buf, int64(i)); got != queue.ResultQueued {
				b.Fatalf("Enqueue[%d] = %v, want ResultQueued", j, got)
			}
		}
		n := q.DequeueBatch(out[:0], batch, int64(i))
		if n != batch {
			b.Fatalf("DequeueBatch = %d, want %d", n, batch)
		}
		for _, buf := range out {
			pool.Put(buf)
		}
	}
}
