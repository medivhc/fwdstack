package shaper

import (
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

func BenchmarkPrioEnqueueDequeue(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewPrio(queue.Config{
		Kind:  PrioKind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"rate":         "1gbit",
			"burst":        "64kb",
			"bands":        "4",
			"dscp":         "46=0,34=1,8=2",
			"default_band": "3",
		},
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
		buf.Meta.DSCP = 0 // unlisted DSCP maps to default band 3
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

func BenchmarkPrioStrictPriority(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewPrio(queue.Config{
		Kind:  PrioKind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"rate":         "1gbit",
			"burst":        "64kb",
			"bands":        "2",
			"dscp":         "46=0",
			"default_band": "1",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	payload := make([]byte, 64)
	const perCycle = 4
	// Enqueue order is low, high, low, high. Strict priority must dequeue
	// high, high, low, low (FIFO would be low, high, low, high).
	inputDSCP := [perCycle]uint8{0, 46, 0, 46}
	wantDSCP := [perCycle]uint8{46, 46, 0, 0}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now := int64(i) * 1_000_000
		for j := 0; j < perCycle; j++ {
			buf := pool.Get()
			copy(buf.B, payload)
			buf.Len = len(payload)
			buf.Meta.DSCP = inputDSCP[j]
			if got := q.Enqueue(buf, now); got != queue.ResultQueued {
				b.Fatalf("Enqueue = %v, want ResultQueued", got)
			}
		}
		for j := 0; j < perCycle; j++ {
			out := q.Dequeue(now)
			if out == nil {
				b.Fatal("Dequeue returned nil with full tokens")
			}
			if out.Meta.DSCP != wantDSCP[j] {
				b.Fatalf("Dequeue[%d] DSCP = %d, want %d", j, out.Meta.DSCP, wantDSCP[j])
			}
			pool.Put(out)
		}
	}
}

func BenchmarkPrioBlockedDequeue(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewPrio(queue.Config{
		Kind:  PrioKind,
		Limit: 8,
		Pool:  pool,
		Raw: map[string]string{
			"rate":         "800",
			"burst":        "64b",
			"bands":        "2",
			"dscp":         "46=0",
			"default_band": "1",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	first := pool.Get()
	first.Len = 64
	first.Meta.DSCP = 46
	if q.Enqueue(first, 0) != queue.ResultQueued {
		b.Fatal("initial Enqueue failed")
	}
	if out := q.Dequeue(0); out != first {
		b.Fatal("initial Dequeue did not pass with full bucket")
	}
	pool.Put(first)
	blocked := pool.Get()
	blocked.Len = 64
	blocked.Meta.DSCP = 0 // default band 1; headBand scans band 0 then selects band 1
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

func BenchmarkPrioNextDeadline(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewPrio(queue.Config{
		Kind:  PrioKind,
		Limit: 8,
		Pool:  pool,
		Raw: map[string]string{
			"rate":         "800",
			"burst":        "64b",
			"bands":        "2",
			"dscp":         "46=0",
			"default_band": "1",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	first := pool.Get()
	first.Len = 64
	first.Meta.DSCP = 46
	if q.Enqueue(first, 0) != queue.ResultQueued {
		b.Fatal("initial Enqueue failed")
	}
	if out := q.Dequeue(0); out != first {
		b.Fatal("initial Dequeue did not pass with full bucket")
	}
	pool.Put(first)
	blocked := pool.Get()
	blocked.Len = 64
	blocked.Meta.DSCP = 0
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
