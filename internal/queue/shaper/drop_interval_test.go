package shaper

import (
	"errors"
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

func TestNewShaperDropIntervalValidation(t *testing.T) {
	q, err := New(queue.Config{
		Limit: 8,
		Raw:   map[string]string{"rate": "1000", "drop_threshold": "2", "drop_interval": "3"},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if q.dropThreshold != 2 || q.sampler.Interval() != 3 {
		t.Fatalf("shaper drop threshold/interval = %d/%d, want 2/3", q.dropThreshold, q.sampler.Interval())
	}
	_ = q.Close()

	q, err = New(queue.Config{Limit: 8, Raw: map[string]string{"rate": "1000", "drop_interval": "1"}})
	if err != nil {
		t.Fatalf("New interval=1: %v", err)
	}
	if q.sampler.Interval() != queue.DefaultDropInterval {
		t.Fatalf("default interval = %d, want %d", q.sampler.Interval(), queue.DefaultDropInterval)
	}
	_ = q.Close()

	q, err = New(queue.Config{Limit: 8, Raw: map[string]string{"rate": "1000", "drop_interval": "65535"}})
	if err != nil {
		t.Fatalf("New max interval: %v", err)
	}
	if q.sampler.Interval() != queue.MaxDropInterval {
		t.Fatalf("max interval = %d, want %d", q.sampler.Interval(), queue.MaxDropInterval)
	}
	_ = q.Close()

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
			_, err := New(queue.Config{
				Limit: 8,
				Raw:   map[string]string{"rate": "1000", "drop_interval": tc.raw},
			})
			if !errors.Is(err, queue.ErrInvalidConfig) {
				t.Fatalf("New(drop_interval=%q) = %v, want ErrInvalidConfig", tc.raw, err)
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
		Raw:   map[string]string{"rate": "1000", "drop_threshold": "2", "drop_interval": "4"},
	})
	if err != nil {
		t.Fatalf("registry New: %v", err)
	}
	if got, ok := discipline.(*Shaper); !ok || got.sampler.Interval() != 4 {
		t.Fatalf("registry New = %T interval %d, want *Shaper interval 4", discipline, got.sampler.Interval())
	}
	_ = discipline.Close()
}

func TestShaperDropIntervalDeterministicAQM(t *testing.T) {
	// limit=4, drop_threshold=2, drop_interval=2, ecn_threshold=1.
	// Once the queue holds 2 packets every further enqueue is an AQM
	// candidate: candidates 1,3,5 are dropped and 2,4 are admitted, so the
	// hard limit still rejects once the queue fills.
	pool := pkt.NewPool(256)
	q, err := New(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "100gbit",
			"burst":          "1mb",
			"ecn_threshold":  "1",
			"drop_threshold": "2",
			"drop_interval":  "2",
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	p1 := newIPv4ECNPacket(t, 46, 1, "p1")
	p2 := newIPv4ECNPacket(t, 10, 2, "p2")
	p3 := newIPv4ECNPacket(t, 34, 1, "p3")
	p4 := newIPv4ECNPacket(t, 46, 2, "p4")
	p5 := newIPv4ECNPacket(t, 8, 1, "p5")
	p6 := newIPv4ECNPacket(t, 10, 2, "p6")
	p7 := newIPv4ECNPacket(t, 0, 1, "p7")

	for i, tc := range []struct {
		name string
		buf  *pkt.Buffer
		want queue.Result
	}{
		{"p1 queued", p1, queue.ResultQueued},
		{"p2 queued fills to threshold", p2, queue.ResultQueued},
		{"p3 dropped by interval", p3, queue.ResultAQMDropped},
		{"p4 admitted by interval", p4, queue.ResultQueued},
		{"p5 dropped by interval", p5, queue.ResultAQMDropped},
		{"p6 admitted by interval", p6, queue.ResultQueued},
		{"p7 hard full", p7, queue.ResultDropped},
	} {
		if got := q.Enqueue(tc.buf, 0); got != tc.want {
			t.Fatalf("step %d %s: Enqueue = %v, want %v", i, tc.name, got, tc.want)
		}
	}

	st := q.Stats()
	if st.Packets != 4 || st.Drops != 3 || st.BacklogPackets != 4 ||
		st.BacklogBytes != p1.Len+p2.Len+p4.Len+p6.Len {
		t.Fatalf("stats after enqueues = %+v", st)
	}
	if st.Reason["aqm_drop"] != 2 || st.Reason["queue_full"] != 1 || len(st.Reason) != 2 {
		t.Fatalf("drop reasons = %#v, want aqm_drop=2 queue_full=1", st.Reason)
	}
	if st.ECNMarks != 0 {
		t.Fatalf("ECNMarks before dequeue = %d, want 0", st.ECNMarks)
	}

	// The admitted packets drain in FIFO order and ecn_threshold=1 marks
	// every ECT packet CE because the queue still holds >= 1 packet.
	for i, w := range []struct {
		buf  *pkt.Buffer
		dscp uint8
	}{
		{p1, 46},
		{p2, 10},
		{p4, 46},
		{p6, 10},
	} {
		got := q.Dequeue(0)
		if got != w.buf {
			t.Fatalf("Dequeue #%d = %v, want %v", i, got, w.buf)
		}
		assertIPv4ECN(t, got, w.dscp, 3)
	}
	if got := q.Dequeue(0); got != nil {
		t.Fatalf("Dequeue empty = %v, want nil", got)
	}
	st = q.Stats()
	if st.ECNMarks != 4 || st.BacklogPackets != 0 || st.BacklogBytes != 0 || st.Drops != 3 {
		t.Fatalf("stats after dequeue = %+v", st)
	}
	_ = q.Close()
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

func TestShaperDropIntervalDefaultPreservesP60(t *testing.T) {
	// Without drop_interval every AQM candidate is dropped, matching P60.
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{
		Limit: 3,
		Pool:  pool,
		Raw:   map[string]string{"rate": "100gbit", "burst": "1mb", "drop_threshold": "1"},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if q.sampler.Interval() != queue.DefaultDropInterval {
		t.Fatalf("default interval = %d, want %d", q.sampler.Interval(), queue.DefaultDropInterval)
	}
	a := newTestPacket(t, pool, 2, "aa")
	b := newTestPacket(t, pool, 2, "bb")
	c := newTestPacket(t, pool, 2, "cc")
	if got := q.Enqueue(a, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue a = %v, want ResultQueued", got)
	}
	for i, p := range []*pkt.Buffer{b, c} {
		if got := q.Enqueue(p, 0); got != queue.ResultAQMDropped {
			t.Fatalf("candidate #%d = %v, want ResultAQMDropped", i+1, got)
		}
	}
	st := q.Stats()
	if st.Packets != 1 || st.Drops != 2 || st.Reason["aqm_drop"] != 2 {
		t.Fatalf("default-interval stats = %+v, want 1 packet/2 aqm_drop", st)
	}
	_ = q.Close()
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}
