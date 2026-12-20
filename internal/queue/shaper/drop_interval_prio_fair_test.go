package shaper

import (
	"errors"
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

func TestNewPrioDropIntervalValidation(t *testing.T) {
	q, err := NewPrio(queue.Config{
		Limit: 12,
		Raw: map[string]string{
			"rate":           "8mbit",
			"burst":          "64kb",
			"bands":          "2",
			"dscp":           "46=0",
			"drop_threshold": "2",
			"drop_interval":  "4",
		},
	})
	if err != nil {
		t.Fatalf("NewPrio: %v", err)
	}
	if q.dropThreshold != 2 || q.sampler.Interval() != 4 {
		t.Fatalf("prio drop threshold/interval = %d/%d, want 2/4", q.dropThreshold, q.sampler.Interval())
	}
	_ = q.Close()

	def, err := NewPrio(queue.Config{Limit: 8, Raw: map[string]string{"rate": "1000"}})
	if err != nil {
		t.Fatalf("NewPrio defaults: %v", err)
	}
	if def.sampler.Interval() != queue.DefaultDropInterval {
		t.Fatalf("prio default interval = %d, want %d", def.sampler.Interval(), queue.DefaultDropInterval)
	}
	_ = def.Close()

	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"zero", "0"},
		{"negative", "-1"},
		{"above max", "65536"},
		{"non-integer", "half"},
		{"empty", "  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewPrio(queue.Config{
				Limit: 12,
				Raw:   map[string]string{"rate": "1000", "drop_interval": tc.raw},
			})
			if !errors.Is(err, queue.ErrInvalidConfig) {
				t.Fatalf("NewPrio(drop_interval=%q) = %v, want ErrInvalidConfig", tc.raw, err)
			}
		})
	}

	reg := queue.NewRegistry()
	if err := RegisterPrio(reg); err != nil {
		t.Fatalf("RegisterPrio: %v", err)
	}
	discipline, err := reg.New(queue.Config{
		Kind:  PrioKind,
		Limit: 8,
		Raw:   map[string]string{"rate": "1000", "drop_threshold": "2", "drop_interval": "5"},
	})
	if err != nil {
		t.Fatalf("registry New: %v", err)
	}
	if got, ok := discipline.(*Prio); !ok || got.sampler.Interval() != 5 {
		t.Fatalf("registry New = %T interval %d, want *Prio interval 5", discipline, got.sampler.Interval())
	}
	_ = discipline.Close()
}

func TestPrioDropIntervalSamplesAcrossBands(t *testing.T) {
	// limit=4, drop_threshold=2, drop_interval=2, bands=2 (46=0, default 1).
	// The shared sampler counts every AQM candidate regardless of band, so
	// low/high packets alternate drop/admit without changing strict
	// priority or band bookkeeping for the admitted packets.
	pool := pkt.NewPool(64)
	q, err := NewPrio(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "100gbit",
			"burst":          "1mb",
			"bands":          "2",
			"dscp":           "46=0",
			"drop_threshold": "2",
			"drop_interval":  "2",
		},
	})
	if err != nil {
		t.Fatalf("NewPrio: %v", err)
	}
	low1 := newPrioPacket(t, pool, 2, 0, "l1")
	high1 := newPrioPacket(t, pool, 2, 46, "h1")
	low2 := newPrioPacket(t, pool, 2, 0, "l2")   // candidate 1 -> drop
	high2 := newPrioPacket(t, pool, 2, 46, "h2") // candidate 2 -> admit
	low3 := newPrioPacket(t, pool, 2, 0, "l3")   // candidate 3 -> drop
	high3 := newPrioPacket(t, pool, 2, 46, "h3") // candidate 4 -> admit, fills limit
	low4 := newPrioPacket(t, pool, 2, 0, "l4")   // hard full

	if got := q.Enqueue(low1, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue low1 = %v", got)
	}
	if got := q.Enqueue(high1, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue high1 = %v", got)
	}
	if got := q.Enqueue(low2, 0); got != queue.ResultAQMDropped {
		t.Fatalf("Enqueue low2 = %v, want ResultAQMDropped", got)
	}
	if got := q.Enqueue(high2, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue high2 = %v, want ResultQueued", got)
	}
	if got := q.Enqueue(low3, 0); got != queue.ResultAQMDropped {
		t.Fatalf("Enqueue low3 = %v, want ResultAQMDropped", got)
	}
	if got := q.Enqueue(high3, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue high3 = %v, want ResultQueued", got)
	}
	if got := q.Enqueue(low4, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue low4 = %v, want ResultDropped (hard limit)", got)
	}

	st := q.Stats()
	if st.Packets != 4 || st.Drops != 3 || st.BacklogPackets != 4 ||
		st.BacklogBytes != low1.Len+high1.Len+high2.Len+high3.Len {
		t.Fatalf("prio interval stats = %+v", st)
	}
	if st.Reason["aqm_drop"] != 2 || st.Reason["queue_full"] != 1 || len(st.Reason) != 2 {
		t.Fatalf("prio interval reasons = %#v, want aqm_drop=2 queue_full=1", st.Reason)
	}

	// Strict priority is untouched: band 0 drains before band 1.
	for i, want := range []*pkt.Buffer{high1, high2, high3, low1} {
		if got := q.Dequeue(0); got != want {
			t.Fatalf("Dequeue #%d = %v, want %v", i, got, want)
		}
	}
	for _, b := range []*pkt.Buffer{high1, high2, high3, low1} {
		pool.Put(b)
	}
	_ = q.Close()
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

func TestFairDropIntervalSharedAndPerFlow(t *testing.T) {
	// Shared sampler: limit=6, drop_threshold=2, drop_interval=2, two flows.
	pool := pkt.NewPool(64)
	q, err := NewFair(queue.Config{
		Limit: 6,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "100gbit",
			"burst":          "1mb",
			"flows":          "4",
			"drop_threshold": "2",
			"drop_interval":  "2",
		},
	})
	if err != nil {
		t.Fatalf("NewFair: %v", err)
	}
	a1 := newFairPacket(t, pool, 2, 11, "a1")
	b1 := newFairPacket(t, pool, 2, 22, "b1")
	a2 := newFairPacket(t, pool, 2, 11, "a2") // candidate 1 -> drop
	b2 := newFairPacket(t, pool, 2, 22, "b2") // candidate 2 -> admit
	if q.Enqueue(a1, 0) != queue.ResultQueued || q.Enqueue(b1, 0) != queue.ResultQueued {
		t.Fatal("shared interval: enqueue below threshold failed")
	}
	if got := q.Enqueue(a2, 0); got != queue.ResultAQMDropped {
		t.Fatalf("shared interval candidate 1 = %v, want ResultAQMDropped", got)
	}
	if got := q.Enqueue(b2, 0); got != queue.ResultQueued {
		t.Fatalf("shared interval candidate 2 = %v, want ResultQueued", got)
	}
	st := q.Stats()
	if st.Packets != 3 || st.Drops != 1 || st.Reason["aqm_drop"] != 1 ||
		st.BacklogPackets != 3 || len(q.flows) != 2 {
		t.Fatalf("fair shared interval stats = %+v flows=%d", st, len(q.flows))
	}
	for _, want := range []*pkt.Buffer{a1, b1, b2} {
		if got := q.Dequeue(0); got != want {
			t.Fatalf("Dequeue = %v, want %v", got, want)
		}
	}
	pool.Put(a1)
	pool.Put(b1)
	pool.Put(b2)
	_ = q.Close()
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("shared interval pool outstanding = %d, want 0", got)
	}

	// Per-flow sampler: flow_drop_threshold=1 with flow_drop_interval=2.
	// Flow 1 candidates alternate drop/admit on its own counter while flow 2
	// starts a fresh counter and is unaffected.
	pool = pkt.NewPool(64)
	q, err = NewFair(queue.Config{
		Limit: 8,
		Pool:  pool,
		Raw: map[string]string{
			"rate":                "100gbit",
			"burst":               "1mb",
			"flows":               "4",
			"flow_drop_threshold": "1",
			"flow_drop_interval":  "2",
		},
	})
	if err != nil {
		t.Fatalf("NewFair per-flow: %v", err)
	}
	f1a := newFairPacket(t, pool, 2, 11, "a1")
	f1b := newFairPacket(t, pool, 2, 11, "a2") // flow 1 candidate 1 -> drop
	f1c := newFairPacket(t, pool, 2, 11, "a3") // flow 1 candidate 2 -> admit
	// A brand-new flow is admitted first: the per-flow threshold only applies
	// to flows that already exist, so flow 2's first packet never reaches the
	// sampler. Its second packet is flow 2 candidate 1 (drop) and the third is
	// candidate 2 (admit), proving each flow keeps an independent counter.
	f2a := newFairPacket(t, pool, 2, 22, "b1") // new flow -> admit
	f2b := newFairPacket(t, pool, 2, 22, "b2") // flow 2 candidate 1 -> drop
	f2c := newFairPacket(t, pool, 2, 22, "b3") // flow 2 candidate 2 -> admit
	if q.Enqueue(f1a, 0) != queue.ResultQueued {
		t.Fatal("per-flow interval: first packet failed")
	}
	if got := q.Enqueue(f1b, 0); got != queue.ResultAQMDropped {
		t.Fatalf("flow 1 candidate 1 = %v, want ResultAQMDropped", got)
	}
	if got := q.Enqueue(f1c, 0); got != queue.ResultQueued {
		t.Fatalf("flow 1 candidate 2 = %v, want ResultQueued", got)
	}
	if got := q.Enqueue(f2a, 0); got != queue.ResultQueued {
		t.Fatalf("flow 2 new flow = %v, want ResultQueued", got)
	}
	if got := q.Enqueue(f2b, 0); got != queue.ResultAQMDropped {
		t.Fatalf("flow 2 candidate 1 = %v, want ResultAQMDropped", got)
	}
	if got := q.Enqueue(f2c, 0); got != queue.ResultQueued {
		t.Fatalf("flow 2 candidate 2 = %v, want ResultQueued", got)
	}
	st = q.Stats()
	if st.Packets != 4 || st.Drops != 2 || st.Reason["aqm_drop"] != 2 ||
		st.BacklogPackets != 4 || len(q.flows) != 2 {
		t.Fatalf("fair per-flow interval stats = %+v flows=%d", st, len(q.flows))
	}
	// With the default 1500-byte quantum and 2-byte packets DRR drains flow 1
	// completely before moving on, so the order stays deterministic.
	for _, want := range []*pkt.Buffer{f1a, f1c, f2a, f2c} {
		if got := q.Dequeue(0); got != want {
			t.Fatalf("Dequeue = %v, want %v", got, want)
		}
	}
	for _, b := range []*pkt.Buffer{f1a, f1c, f2a, f2c} {
		pool.Put(b)
	}
	_ = q.Close()
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("per-flow interval pool outstanding = %d, want 0", got)
	}
}

func TestNewFairDropIntervalValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  map[string]string
	}{
		{"drop_interval zero", map[string]string{"rate": "1000", "drop_interval": "0"}},
		{"drop_interval negative", map[string]string{"rate": "1000", "drop_interval": "-2"}},
		{"drop_interval above max", map[string]string{"rate": "1000", "drop_interval": "65536"}},
		{"drop_interval non-int", map[string]string{"rate": "1000", "drop_interval": "x"}},
		{"flow_drop_interval zero", map[string]string{"rate": "1000", "flow_drop_interval": "0"}},
		{"flow_drop_interval negative", map[string]string{"rate": "1000", "flow_drop_interval": "-2"}},
		{"flow_drop_interval above max", map[string]string{"rate": "1000", "flow_drop_interval": "65536"}},
		{"flow_drop_interval non-int", map[string]string{"rate": "1000", "flow_drop_interval": "x"}},
		{"flow_drop_interval empty", map[string]string{"rate": "1000", "flow_drop_interval": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewFair(queue.Config{Limit: 8, Raw: tc.raw}); !errors.Is(err, queue.ErrInvalidConfig) {
				t.Fatalf("NewFair(%v) = %v, want ErrInvalidConfig", tc.raw, err)
			}
		})
	}

	q, err := NewFair(queue.Config{
		Limit: 8,
		Raw: map[string]string{
			"rate":               "8mbit",
			"drop_interval":      "3",
			"flow_drop_interval": "7",
		},
	})
	if err != nil {
		t.Fatalf("NewFair: %v", err)
	}
	if q.sampler.Interval() != 3 || q.flowDropInterval != 7 {
		t.Fatalf("fair intervals = %d/%d, want 3/7", q.sampler.Interval(), q.flowDropInterval)
	}
	_ = q.Close()

	def, err := NewFair(queue.Config{Limit: 8, Raw: map[string]string{"rate": "1000"}})
	if err != nil {
		t.Fatalf("NewFair defaults: %v", err)
	}
	if def.sampler.Interval() != queue.DefaultDropInterval || def.flowDropInterval != queue.DefaultDropInterval {
		t.Fatalf("fair default intervals = %d/%d, want 1/1", def.sampler.Interval(), def.flowDropInterval)
	}
	_ = def.Close()
}
