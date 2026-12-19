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
