package shaper

import (
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

func benchmarkP61AQMPrefill(b *testing.B, pool *pkt.Pool, q queue.Discipline, tmpl []byte, flow uint32, dscp uint8) {
	b.Helper()
	buf := pool.Get()
	if buf == nil {
		b.Fatal("pool.Get returned nil for prefill")
	}
	copy(buf.B, tmpl)
	buf.Len = len(tmpl)
	buf.Meta.FlowHash = flow
	buf.Meta.DSCP = dscp
	if got := q.Enqueue(buf, 0); got != queue.ResultQueued {
		b.Fatalf("prefill Enqueue = %v, want ResultQueued", got)
	}
}

func benchmarkP61AQMStats(b *testing.B, pool *pkt.Pool, q queue.Discipline, backlogBytes int) {
	b.Helper()
	b.StopTimer()
	st := q.Stats()
	if st.Packets != 1 || st.Bytes != uint64(backlogBytes) || st.Drops != uint64(b.N) ||
		st.ECNMarks != 0 || st.BacklogPackets != 1 || st.BacklogBytes != backlogBytes ||
		st.Reason["aqm_drop"] != uint64(b.N) || len(st.Reason) != 1 {
		b.Fatalf("AQM stats = %+v, want 1 prefilled packet, %d aqm_drop only", st, b.N)
	}
	if err := q.Close(); err != nil {
		b.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		b.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

// BenchmarkShaperAQMDropThreshold measures the shaper early-drop reject path
// once the shared queue already meets drop_threshold=1. Each iteration takes a
// pooled 64-byte buffer, copies the fixed template and calls Enqueue, which
// records aqm_drop and returns ResultAQMDropped without enqueuing or marking
// ECN. The prefilled 64-byte packet stays queued for the whole benchmark and
// is released by Close.
func BenchmarkShaperAQMDropThreshold(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := New(queue.Config{
		Kind:  Kind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "1gbit",
			"burst":          "64kb",
			"drop_threshold": "1",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	tmpl := make([]byte, 64)
	benchmarkP61AQMPrefill(b, pool, q, tmpl, 1, 46)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get()
		copy(buf.B, tmpl)
		buf.Len = len(tmpl)
		buf.Meta.FlowHash = 1
		buf.Meta.DSCP = 46
		if got := q.Enqueue(buf, 0); got != queue.ResultAQMDropped {
			b.Fatalf("Enqueue = %v, want ResultAQMDropped", got)
		}
	}
	benchmarkP61AQMStats(b, pool, q, len(tmpl))
}

// BenchmarkFairAQMSharedDropThreshold measures the fair queue shared AQM
// reject path with drop_threshold=1. A prefilled flow 1 packet brings the
// shared count to the threshold; every iteration submits a new flow hash 2
// packet with the fixed 64-byte template. Enqueue rejects before flow lookup
// or creation, so the flow table remains at one flow and no accepted/dequeued
// work or ECN marking occurs.
func BenchmarkFairAQMSharedDropThreshold(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Kind:  FairKind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"rate":                "1gbit",
			"burst":               "64kb",
			"flows":               "8",
			"quantum":             "1500",
			"drop_threshold":      "1",
			"flow_drop_threshold": "1",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	tmpl := make([]byte, 64)
	benchmarkP61AQMPrefill(b, pool, q, tmpl, 1, 46)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get()
		copy(buf.B, tmpl)
		buf.Len = len(tmpl)
		buf.Meta.FlowHash = 2
		buf.Meta.DSCP = 46
		if got := q.Enqueue(buf, 0); got != queue.ResultAQMDropped {
			b.Fatalf("Enqueue = %v, want ResultAQMDropped", got)
		}
	}
	b.StopTimer()
	if got := len(q.flows); got != 1 {
		b.Fatalf("fair flow table len = %d, want 1 (shared AQM must reject before flow creation)", got)
	}
	b.StartTimer()
	benchmarkP61AQMStats(b, pool, q, len(tmpl))
}

// BenchmarkFairAQMFlowDropThreshold measures the fair queue per-flow AQM
// reject path with the shared threshold disabled and flow_drop_threshold=1.
// A prefilled flow 1 packet makes its existing flow meet the threshold; each
// iteration submits another flow 1 packet, which Enqueue rejects with
// aqm_drop after existing-flow lookup and after passing flow_limit. The flow
// table and queued flow packet remain unchanged.
func BenchmarkFairAQMFlowDropThreshold(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Kind:  FairKind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"rate":                "1gbit",
			"burst":               "64kb",
			"flows":               "8",
			"quantum":             "1500",
			"flow_limit":          "4",
			"flow_drop_threshold": "1",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	tmpl := make([]byte, 64)
	benchmarkP61AQMPrefill(b, pool, q, tmpl, 1, 46)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get()
		copy(buf.B, tmpl)
		buf.Len = len(tmpl)
		buf.Meta.FlowHash = 1
		buf.Meta.DSCP = 46
		if got := q.Enqueue(buf, 0); got != queue.ResultAQMDropped {
			b.Fatalf("Enqueue = %v, want ResultAQMDropped", got)
		}
	}
	b.StopTimer()
	if got := len(q.flows); got != 1 {
		b.Fatalf("fair flow table len = %d, want 1", got)
	}
	if f := q.flows[1]; f == nil || f.count != 1 {
		b.Fatalf("flow 1 = %+v, want one queued packet", f)
	}
	b.StartTimer()
	benchmarkP61AQMStats(b, pool, q, len(tmpl))
}

// BenchmarkPrioAQMDropThreshold measures the prio queue shared AQM reject path
// with drop_threshold=1. A prefilled low-priority packet (default band 1)
// brings the shared count to the threshold; every iteration submits a
// high-priority DSCP 46 packet with the fixed 64-byte template. Enqueue
// rejects before band classification, leaving band counts unchanged and
// recording only aqm_drop.
func BenchmarkPrioAQMDropThreshold(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewPrio(queue.Config{
		Kind:  PrioKind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "1gbit",
			"burst":          "64kb",
			"bands":          "2",
			"dscp":           "46=0",
			"default_band":   "1",
			"drop_threshold": "1",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	tmpl := make([]byte, 64)
	benchmarkP61AQMPrefill(b, pool, q, tmpl, 1, 0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get()
		copy(buf.B, tmpl)
		buf.Len = len(tmpl)
		buf.Meta.FlowHash = 1
		buf.Meta.DSCP = 46
		if got := q.Enqueue(buf, 0); got != queue.ResultAQMDropped {
			b.Fatalf("Enqueue = %v, want ResultAQMDropped", got)
		}
	}
	b.StopTimer()
	if q.bands[0].count != 0 || q.bands[1].count != 1 {
		b.Fatalf("prio band counts = %d/%d, want 0/1", q.bands[0].count, q.bands[1].count)
	}
	b.StartTimer()
	benchmarkP61AQMStats(b, pool, q, len(tmpl))
}
