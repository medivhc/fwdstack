package shaper

import (
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

// p63StepNS is the virtual-clock advance between iterations. At 1 Gbit/s one
// 64-byte packet costs 512 µs of bucket time, so a 1 ms step keeps the token
// bucket permanently refilled and isolates the sampler branch.
const p63StepNS = int64(1_000_000)

// benchmarkP63SampledAQM drives the P63 drop_interval sampling path in steady
// state: drop_threshold=1 with a prefilled packet keeps every iteration an AQM
// candidate, and drop_interval=2 means the sampler drops odd candidates and
// admits even ones. An admitted candidate is dequeued immediately (the virtual
// clock advances 1 ms per iteration so the token bucket never stalls) and
// returned to the pool, keeping occupancy pinned at the prefilled packet.
func benchmarkP63SampledAQM(b *testing.B, pool *pkt.Pool, q queue.Discipline, flow uint32, dscp uint8) {
	b.Helper()
	tmpl := make([]byte, 64)
	benchmarkP61AQMPrefill(b, pool, q, tmpl, flow, dscp)

	b.ReportAllocs()
	b.ResetTimer()
	drops := 0
	admitted := 0
	for i := 0; i < b.N; i++ {
		now := int64(i) * p63StepNS
		buf := pool.Get()
		copy(buf.B, tmpl)
		buf.Len = len(tmpl)
		buf.Meta.FlowHash = flow
		buf.Meta.DSCP = dscp
		switch got := q.Enqueue(buf, now); got {
		case queue.ResultAQMDropped:
			drops++
		case queue.ResultQueued:
			admitted++
			out := q.Dequeue(now)
			if out == nil {
				b.Fatalf("admitted candidate could not be dequeued at iteration %d", i)
			}
			pool.Put(out)
		default:
			b.Fatalf("Enqueue = %v, want ResultAQMDropped or ResultQueued", got)
		}
	}
	b.StopTimer()
	// Calibration runs (b.N < 4) cannot exercise both branches; only assert
	// on the measured run so the sampling pattern is still verified for real.
	if b.N < 4 {
		if err := q.Close(); err != nil {
			b.Fatalf("Close: %v", err)
		}
		return
	}
	// Every second candidate must be admitted with interval 2; allow the
	// final sample to fall on either side of the pattern.
	if drops == 0 || admitted == 0 {
		b.Fatalf("sampling produced drops=%d admitted=%d, want both > 0", drops, admitted)
	}
	if diff := drops - admitted; diff < -1 || diff > 1 {
		b.Fatalf("drops=%d admitted=%d, want a 1-in-2 split", drops, admitted)
	}
	st := q.Stats()
	if st.ECNMarks != 0 || st.Reason["aqm_drop"] != uint64(drops) ||
		st.Reason["queue_full"] != 0 || st.Reason["exceeds_burst"] != 0 ||
		st.Reason["flow_full"] != 0 || st.Reason["flow_table_full"] != 0 {
		b.Fatalf("sampled AQM stats = %+v, want only aqm_drop=%d", st, drops)
	}
	if st.BacklogPackets != 1 || st.BacklogBytes != len(tmpl) {
		b.Fatalf("backlog = %d packets/%d B, want 1/%d", st.BacklogPackets, st.BacklogBytes, len(tmpl))
	}
	if err := q.Close(); err != nil {
		b.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		b.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

// BenchmarkShaperSampledAQMDropInterval measures the shaper drop_interval=2
// path: each iteration is an AQM candidate, odd candidates are rejected with
// aqm_drop and even ones are enqueued then dequeued with the token bucket
// wide open (1 Gbit/s, 64 KiB burst) so no deadline stalls the loop.
func BenchmarkShaperSampledAQMDropInterval(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := New(queue.Config{
		Kind:  Kind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "1gbit",
			"burst":          "64kb",
			"drop_threshold": "1",
			"drop_interval":  "2",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	benchmarkP63SampledAQM(b, pool, q, 1, 46)
}

// BenchmarkFairSampledAQMDropInterval measures the fair shared drop_interval=2
// path. The prefilled flow 1 packet pins the shared count at the threshold, so
// every iteration reaches the shared sampler before flow lookup; admitted
// candidates reuse flow 1 and are dequeued immediately.
func BenchmarkFairSampledAQMDropInterval(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Kind:  FairKind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "1gbit",
			"burst":          "64kb",
			"flows":          "8",
			"quantum":        "1500",
			"drop_threshold": "1",
			"drop_interval":  "2",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	benchmarkP63SampledAQM(b, pool, q, 1, 46)
}

// BenchmarkFairFlowSampledAQMDropInterval measures the fair per-flow
// flow_drop_interval=2 path with the shared threshold disabled. The prefilled
// flow 1 packet makes its existing flow an AQM candidate on every iteration,
// so the per-flow sampler decides drop/admit after the flow lookup.
func BenchmarkFairFlowSampledAQMDropInterval(b *testing.B) {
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
			"flow_drop_interval":  "2",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	benchmarkP63SampledAQM(b, pool, q, 1, 46)
}

// BenchmarkPrioSampledAQMDropInterval measures the prio shared drop_interval=2
// path. A prefilled low-priority packet pins the shared count at the threshold;
// each iteration submits a high-priority DSCP 46 packet, so the sampler runs
// before band classification and admitted candidates are dequeued from band 0.
func BenchmarkPrioSampledAQMDropInterval(b *testing.B) {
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
			"drop_interval":  "2",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	benchmarkP63SampledAQM(b, pool, q, 1, 46)
}
