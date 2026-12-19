package shaper

import (
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

func BenchmarkShaperEnqueueDequeue(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := New(queue.Config{
		Kind:  Kind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw:   map[string]string{"rate": "1gbit", "burst": "64kb"},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	payload := make([]byte, 64)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Advance 1 ms per iteration: at 1 Gbit/s the bucket refills 125 kB,
		// far more than one 64-byte packet, so every Dequeue succeeds.
		now := int64(i) * 1_000_000
		buf := pool.Get()
		copy(buf.B, payload)
		buf.Len = len(payload)
		if got := q.Enqueue(buf, now); got != queue.ResultQueued {
			b.Fatalf("Enqueue = %v, want ResultQueued", got)
		}
		out := q.Dequeue(now)
		if out == nil {
			b.Fatal("Dequeue returned nil with full tokens")
		}
		pool.Put(out)
	}
}

func BenchmarkShaperBlockedDequeue(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := New(queue.Config{
		Kind:  Kind,
		Limit: 8,
		Pool:  pool,
		Raw:   map[string]string{"rate": "800", "burst": "64b"},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	first := pool.Get()
	first.Len = 64
	if q.Enqueue(first, 0) != queue.ResultQueued {
		b.Fatal("initial Enqueue failed")
	}
	if out := q.Dequeue(0); out != first {
		b.Fatal("initial Dequeue did not pass with full bucket")
	}
	pool.Put(first)
	blocked := pool.Get()
	blocked.Len = 64
	if q.Enqueue(blocked, 0) != queue.ResultQueued {
		b.Fatal("blocked Enqueue failed")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := q.Dequeue(0); out != nil {
			b.Fatal("blocked Dequeue unexpectedly returned a packet")
		}
	}
}

func BenchmarkShaperNextDeadline(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := New(queue.Config{
		Kind:  Kind,
		Limit: 8,
		Pool:  pool,
		Raw:   map[string]string{"rate": "800", "burst": "64b"},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	first := pool.Get()
	first.Len = 64
	if q.Enqueue(first, 0) != queue.ResultQueued {
		b.Fatal("initial Enqueue failed")
	}
	if out := q.Dequeue(0); out != first {
		b.Fatal("initial Dequeue did not pass with full bucket")
	}
	pool.Put(first)
	blocked := pool.Get()
	blocked.Len = 64
	if q.Enqueue(blocked, 0) != queue.ResultQueued {
		b.Fatal("blocked Enqueue failed")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		deadline, ok := q.NextDeadline(0)
		if !ok || deadline != 640_000_000 {
			b.Fatalf("NextDeadline(0) = (%d, %v), want (640000000, true)", deadline, ok)
		}
	}
}
