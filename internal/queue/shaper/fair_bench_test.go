package shaper

import (
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

func BenchmarkFairEnqueueDequeue(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Kind:  FairKind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw:   map[string]string{"rate": "1gbit", "burst": "64kb", "flows": "8", "quantum": "1500"},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	payload := make([]byte, 64)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now := int64(i) * 1_000_000
		buf := pool.Get()
		copy(buf.B, payload)
		buf.Len = len(payload)
		buf.Meta.FlowHash = 1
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

func BenchmarkFairDRRRoundRobin(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Kind:  FairKind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw:   map[string]string{"rate": "1gbit", "burst": "64kb", "flows": "8", "quantum": "64"},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	payload := make([]byte, 64)
	const perCycle = 4

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now := int64(i) * 1_000_000
		// Flow 1 enqueues two packets, then flow 2 enqueues two packets. DRR
		// with quantum 64 must drain them as flow 1, flow 2, flow 1, flow 2.
		for j := 0; j < perCycle; j++ {
			buf := pool.Get()
			copy(buf.B, payload)
			buf.Len = len(payload)
			if j < 2 {
				buf.Meta.FlowHash = 1
			} else {
				buf.Meta.FlowHash = 2
			}
			if got := q.Enqueue(buf, now); got != queue.ResultQueued {
				b.Fatalf("Enqueue = %v, want ResultQueued", got)
			}
		}
		for j := 0; j < perCycle; j++ {
			out := q.Dequeue(now)
			if out == nil {
				b.Fatal("Dequeue returned nil with full tokens")
			}
			wantHash := uint32(1)
			if j%2 == 1 {
				wantHash = 2
			}
			if out.Meta.FlowHash != wantHash {
				b.Fatalf("Dequeue[%d] flow hash = %d, want %d", j, out.Meta.FlowHash, wantHash)
			}
			pool.Put(out)
		}
	}
}

func BenchmarkFairBlockedDequeue(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Kind:  FairKind,
		Limit: 8,
		Pool:  pool,
		Raw:   map[string]string{"rate": "800", "burst": "64b", "flows": "4", "quantum": "64"},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	first := pool.Get()
	first.Len = 64
	first.Meta.FlowHash = 1
	if q.Enqueue(first, 0) != queue.ResultQueued {
		b.Fatal("initial Enqueue failed")
	}
	if out := q.Dequeue(0); out != first {
		b.Fatal("initial Dequeue did not pass with full bucket")
	}
	pool.Put(first)
	blocked := pool.Get()
	blocked.Len = 64
	blocked.Meta.FlowHash = 2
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

func BenchmarkFairNextDeadline(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Kind:  FairKind,
		Limit: 8,
		Pool:  pool,
		Raw:   map[string]string{"rate": "800", "burst": "64b", "flows": "4", "quantum": "64"},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	first := pool.Get()
	first.Len = 64
	first.Meta.FlowHash = 1
	if q.Enqueue(first, 0) != queue.ResultQueued {
		b.Fatal("initial Enqueue failed")
	}
	if out := q.Dequeue(0); out != first {
		b.Fatal("initial Dequeue did not pass with full bucket")
	}
	pool.Put(first)
	blocked := pool.Get()
	blocked.Len = 64
	blocked.Meta.FlowHash = 2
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
