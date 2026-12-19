package shaper

import (
	"errors"
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

func TestNewShaperAQMDropThresholdValidation(t *testing.T) {
	q, err := New(queue.Config{
		Limit: 8,
		Raw:   map[string]string{"rate": "1000", "drop_threshold": "4"},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if q.dropThreshold != 4 {
		t.Fatalf("dropThreshold = %d, want 4", q.dropThreshold)
	}
	_ = q.Close()

	q, err = New(queue.Config{
		Limit: 8,
		Raw:   map[string]string{"rate": "1000"},
	})
	if err != nil {
		t.Fatalf("New default: %v", err)
	}
	if q.dropThreshold != 0 {
		t.Fatalf("default dropThreshold = %d, want 0", q.dropThreshold)
	}
	_ = q.Close()

	q, err = New(queue.Config{
		Limit: 8,
		Raw:   map[string]string{"rate": "1000", "drop_threshold": "8"},
	})
	if err != nil {
		t.Fatalf("New threshold at limit: %v", err)
	}
	if q.dropThreshold != 8 {
		t.Fatalf("dropThreshold at limit = %d, want 8", q.dropThreshold)
	}
	_ = q.Close()

	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"negative", "-1"},
		{"above limit", "9"},
		{"non-integer", "half"},
		{"empty", "  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(queue.Config{
				Limit: 8,
				Raw:   map[string]string{"rate": "1000", "drop_threshold": tc.raw},
			})
			if !errors.Is(err, queue.ErrInvalidConfig) {
				t.Fatalf("New(drop_threshold=%q) = %v, want ErrInvalidConfig", tc.raw, err)
			}
		})
	}

	reg := queue.NewRegistry()
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}
	discipline, err := reg.New(queue.Config{
		Kind:  Kind,
		Limit: 8,
		Raw:   map[string]string{"rate": "1000", "drop_threshold": "2"},
	})
	if err != nil {
		t.Fatalf("registry New: %v", err)
	}
	if got, ok := discipline.(*Shaper); !ok || got.dropThreshold != 2 {
		t.Fatalf("registry New = %T threshold %d, want *Shaper threshold 2", discipline, got.dropThreshold)
	}
	_ = discipline.Close()
	if _, err := reg.New(queue.Config{
		Kind:  Kind,
		Limit: 8,
		Raw:   map[string]string{"rate": "1000", "drop_threshold": "9"},
	}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("registry New(drop_threshold=9) = %v, want ErrInvalidConfig", err)
	}
}

func TestShaperAQMDropThresholdEarlyDropAndHardLimit(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw:   map[string]string{"rate": "100gbit", "burst": "1mb", "drop_threshold": "2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := newTestPacket(t, pool, 2, "aa")
	b := newTestPacket(t, pool, 2, "bb")
	c := newTestPacket(t, pool, 2, "cc")
	if got := q.Enqueue(a, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue a = %v, want ResultQueued", got)
	}
	if got := q.Enqueue(b, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue b = %v, want ResultQueued", got)
	}
	// The queue already holds two packets, so the third packet is dropped
	// early with a distinct AQM result instead of waiting for the hard limit.
	if got := q.Enqueue(c, 0); got != queue.ResultAQMDropped {
		t.Fatalf("Enqueue c = %v, want ResultAQMDropped", got)
	}
	st := q.Stats()
	if st.Packets != 2 || st.Bytes != 4 || st.Drops != 1 ||
		st.BacklogPackets != 2 || st.BacklogBytes != 4 ||
		st.Reason["aqm_drop"] != 1 || len(st.Reason) != 1 {
		t.Fatalf("shaper AQM stats = %+v, want 2 packets/1 aqm_drop/2 backlog", st)
	}
	if got := q.Dequeue(0); got != a {
		t.Fatalf("Dequeue first = %v, want a", got)
	}
	if got := q.Dequeue(0); got != b {
		t.Fatalf("Dequeue second = %v, want b", got)
	}
	pool.Put(a)
	pool.Put(b)
	if got := q.Dequeue(0); got != nil {
		t.Fatalf("Dequeue empty = %v, want nil", got)
	}
	if err := q.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}

	// A threshold equal to the hard limit keeps the existing queue_full
	// classification; AQM only applies strictly below the limit.
	pool = pkt.NewPool(64)
	q, err = New(queue.Config{
		Limit: 2,
		Pool:  pool,
		Raw:   map[string]string{"rate": "100gbit", "burst": "1mb", "drop_threshold": "2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a = newTestPacket(t, pool, 2, "aa")
	b = newTestPacket(t, pool, 2, "bb")
	c = newTestPacket(t, pool, 2, "cc")
	if q.Enqueue(a, 0) != queue.ResultQueued || q.Enqueue(b, 0) != queue.ResultQueued {
		t.Fatal("Enqueue below limit failed")
	}
	if got := q.Enqueue(c, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue at hard limit = %v, want ResultDropped", got)
	}
	st = q.Stats()
	if st.Reason["queue_full"] != 1 || st.Reason["aqm_drop"] != 0 {
		t.Fatalf("hard-limit reasons = %+v, want only queue_full", st.Reason)
	}
	_ = q.Close()

	// Threshold 0 disables early drop: the hard limit remains authoritative.
	pool = pkt.NewPool(64)
	q, err = New(queue.Config{
		Limit: 1,
		Pool:  pool,
		Raw:   map[string]string{"rate": "100gbit", "burst": "1mb", "drop_threshold": "0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a = newTestPacket(t, pool, 2, "aa")
	c = newTestPacket(t, pool, 2, "cc")
	if q.Enqueue(a, 0) != queue.ResultQueued {
		t.Fatal("Enqueue with disabled AQM failed")
	}
	if got := q.Enqueue(c, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue disabled AQM = %v, want ResultDropped", got)
	}
	if st := q.Stats(); st.Reason["queue_full"] != 1 || st.Reason["aqm_drop"] != 0 {
		t.Fatalf("disabled AQM reasons = %+v, want queue_full only", st.Reason)
	}
	_ = q.Close()
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after close = %d, want 0", got)
	}
}

func TestShaperAQMAndECNThresholdInterplay(t *testing.T) {
	q, err := New(queue.Config{
		Limit: 4,
		Raw: map[string]string{
			"rate":           "100gbit",
			"burst":          "1mb",
			"ecn_threshold":  "2",
			"drop_threshold": "2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := newIPv4ECNPacket(t, 10, 2, "a")
	b := newIPv4ECNPacket(t, 34, 1, "b")
	c := newIPv4ECNPacket(t, 46, 2, "c")
	if q.Enqueue(a, 0) != queue.ResultQueued || q.Enqueue(b, 0) != queue.ResultQueued {
		t.Fatal("Enqueue below AQM threshold failed")
	}
	if got := q.Enqueue(c, 0); got != queue.ResultAQMDropped {
		t.Fatalf("Enqueue over AQM threshold = %v, want ResultAQMDropped", got)
	}
	// The ECN threshold equal to the AQM threshold marks the head packet
	// before the queue falls below the threshold; the AQM drop itself is
	// not marked and never reaches the device.
	got := q.Dequeue(0)
	if got != a {
		t.Fatalf("Dequeue = %v, want a", got)
	}
	assertIPv4ECN(t, a, 10, 3)
	if got := q.Dequeue(0); got != b {
		t.Fatalf("Dequeue = %v, want b", got)
	}
	assertIPv4ECN(t, b, 34, 1)
	st := q.Stats()
	if st.Packets != 2 || st.Drops != 1 || st.ECNMarks != 1 ||
		st.Reason["aqm_drop"] != 1 || st.BacklogPackets != 0 {
		t.Fatalf("AQM/ECN interplay stats = %+v, want 2 packets/1 aqm_drop/1 mark", st)
	}
	_ = q.Close()
}

func TestNewFairAQMDropThresholdValidation(t *testing.T) {
	f, err := NewFair(queue.Config{
		Limit: 10,
		Raw: map[string]string{
			"rate":                "8mbit",
			"burst":               "64kb",
			"flows":               "4",
			"quantum":             "100",
			"flow_limit":          "6",
			"drop_threshold":      "5",
			"flow_drop_threshold": "3",
		},
	})
	if err != nil {
		t.Fatalf("NewFair: %v", err)
	}
	if f.dropThreshold != 5 || f.flowDropThreshold != 3 {
		t.Fatalf("fair drop thresholds = %d/%d, want 5/3", f.dropThreshold, f.flowDropThreshold)
	}
	_ = f.Close()

	def, err := NewFair(queue.Config{Raw: map[string]string{"rate": "8kbit"}})
	if err != nil {
		t.Fatalf("NewFair defaults: %v", err)
	}
	if def.dropThreshold != 0 || def.flowDropThreshold != 0 {
		t.Fatalf("fair default drop thresholds = %d/%d, want 0/0", def.dropThreshold, def.flowDropThreshold)
	}
	_ = def.Close()

	cases := []struct {
		name string
		cfg  queue.Config
	}{
		{"drop negative", queue.Config{Raw: map[string]string{"rate": "1000", "drop_threshold": "-1"}}},
		{"drop above limit", queue.Config{Limit: 4, Raw: map[string]string{"rate": "1000", "drop_threshold": "5"}}},
		{"drop non-int", queue.Config{Raw: map[string]string{"rate": "1000", "drop_threshold": "high"}}},
		{"flow drop negative", queue.Config{Raw: map[string]string{"rate": "1000", "flow_drop_threshold": "-1"}}},
		{"flow drop above limit", queue.Config{Limit: 4, Raw: map[string]string{"rate": "1000", "flow_drop_threshold": "5"}}},
		{"flow drop non-int", queue.Config{Raw: map[string]string{"rate": "1000", "flow_drop_threshold": "high"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewFair(tc.cfg); !errors.Is(err, queue.ErrInvalidConfig) {
				t.Fatalf("NewFair = %v, want ErrInvalidConfig", err)
			}
		})
	}
}

func TestFairAQMSharedAndPerFlowThresholds(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := NewFair(queue.Config{
		Limit: 6,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "100gbit",
			"burst":          "1mb",
			"flows":          "4",
			"quantum":        "1500",
			"drop_threshold": "2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f1a := newFairPacket(t, pool, 2, 11, "a1")
	f2a := newFairPacket(t, pool, 2, 22, "b1")
	f1b := newFairPacket(t, pool, 2, 11, "a2")
	if q.Enqueue(f1a, 0) != queue.ResultQueued || q.Enqueue(f2a, 0) != queue.ResultQueued {
		t.Fatal("Enqueue below shared AQM threshold failed")
	}
	if got := q.Enqueue(f1b, 0); got != queue.ResultAQMDropped {
		t.Fatalf("Enqueue over shared AQM threshold = %v, want ResultAQMDropped", got)
	}
	st := q.Stats()
	if st.Packets != 2 || st.Bytes != 4 || st.Drops != 1 ||
		st.BacklogPackets != 2 || st.Reason["aqm_drop"] != 1 {
		t.Fatalf("fair shared AQM stats = %+v, want 2 packets/1 aqm_drop", st)
	}
	if got := q.Dequeue(0); got != f1a {
		t.Fatalf("Dequeue first = %v, want f1a", got)
	}
	if got := q.Dequeue(0); got != f2a {
		t.Fatalf("Dequeue second = %v, want f2a", got)
	}
	pool.Put(f1a)
	pool.Put(f2a)
	_ = q.Close()
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("shared AQM pool outstanding = %d, want 0", got)
	}

	// A per-flow threshold drops only packets of a flow that already holds
	// enough packets; a new flow is still admitted while the shared queue is
	// below its own threshold.
	pool = pkt.NewPool(64)
	q, err = NewFair(queue.Config{
		Limit: 6,
		Pool:  pool,
		Raw: map[string]string{
			"rate":                "100gbit",
			"burst":               "1mb",
			"flows":               "4",
			"quantum":             "1500",
			"flow_drop_threshold": "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f1a = newFairPacket(t, pool, 2, 11, "a1")
	f1b = newFairPacket(t, pool, 2, 11, "a2")
	f2a = newFairPacket(t, pool, 2, 22, "b1")
	if q.Enqueue(f1a, 0) != queue.ResultQueued {
		t.Fatal("Enqueue first flow packet failed")
	}
	if got := q.Enqueue(f1b, 0); got != queue.ResultAQMDropped {
		t.Fatalf("Enqueue over flow AQM threshold = %v, want ResultAQMDropped", got)
	}
	if got := q.Enqueue(f2a, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue new flow = %v, want ResultQueued", got)
	}
	st = q.Stats()
	if st.Packets != 2 || st.Bytes != 4 || st.Drops != 1 ||
		st.BacklogPackets != 2 || st.Reason["aqm_drop"] != 1 {
		t.Fatalf("fair per-flow AQM stats = %+v, want 2 packets/1 aqm_drop", st)
	}
	if got := q.Dequeue(0); got != f1a {
		t.Fatalf("Dequeue first = %v, want f1a", got)
	}
	if got := q.Dequeue(0); got != f2a {
		t.Fatalf("Dequeue second = %v, want f2a", got)
	}
	pool.Put(f1a)
	pool.Put(f2a)
	_ = q.Close()
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("per-flow AQM pool outstanding = %d, want 0", got)
	}
}

func TestNewPrioAQMDropThresholdValidation(t *testing.T) {
	q, err := NewPrio(queue.Config{
		Limit: 12,
		Raw: map[string]string{
			"rate":           "8mbit",
			"burst":          "64kb",
			"bands":          "4",
			"dscp":           "46=0, 34=1",
			"drop_threshold": "5",
		},
	})
	if err != nil {
		t.Fatalf("NewPrio: %v", err)
	}
	if q.dropThreshold != 5 {
		t.Fatalf("prio dropThreshold = %d, want 5", q.dropThreshold)
	}
	_ = q.Close()

	def, err := NewPrio(queue.Config{Raw: map[string]string{"rate": "8kbit"}})
	if err != nil {
		t.Fatalf("NewPrio defaults: %v", err)
	}
	if def.dropThreshold != 0 {
		t.Fatalf("prio default dropThreshold = %d, want 0", def.dropThreshold)
	}
	_ = def.Close()

	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"negative", "-1"},
		{"above limit", "13"},
		{"non-integer", "half"},
		{"empty", "  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewPrio(queue.Config{
				Limit: 12,
				Raw:   map[string]string{"rate": "1000", "drop_threshold": tc.raw},
			})
			if !errors.Is(err, queue.ErrInvalidConfig) {
				t.Fatalf("NewPrio(drop_threshold=%q) = %v, want ErrInvalidConfig", tc.raw, err)
			}
		})
	}
}

func TestPrioAQMDropThresholdKeepsStrictPriority(t *testing.T) {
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
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	low := newPrioPacket(t, pool, 2, 0, "lo")
	high1 := newPrioPacket(t, pool, 2, 46, "hi")
	high2 := newPrioPacket(t, pool, 2, 46, "h2")
	if q.Enqueue(low, 0) != queue.ResultQueued {
		t.Fatal("Enqueue low failed")
	}
	if q.Enqueue(high1, 0) != queue.ResultQueued {
		t.Fatal("Enqueue high1 failed")
	}
	if got := q.Enqueue(high2, 0); got != queue.ResultAQMDropped {
		t.Fatalf("Enqueue over AQM threshold = %v, want ResultAQMDropped", got)
	}
	st := q.Stats()
	if st.Packets != 2 || st.Bytes != 4 || st.Drops != 1 ||
		st.BacklogPackets != 2 || st.Reason["aqm_drop"] != 1 {
		t.Fatalf("prio AQM stats = %+v, want 2 packets/1 aqm_drop", st)
	}
	if got := q.Dequeue(0); got != high1 {
		t.Fatalf("Dequeue first = %v, want high1", got)
	}
	if got := q.Dequeue(0); got != low {
		t.Fatalf("Dequeue second = %v, want low", got)
	}
	pool.Put(high1)
	pool.Put(low)
	_ = q.Close()
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}
