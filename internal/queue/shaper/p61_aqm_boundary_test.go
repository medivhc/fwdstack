package shaper

import (
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

func p61AQMBaseRaw(name string, extra map[string]string) map[string]string {
	raw := map[string]string{"rate": "800", "burst": "35b"}
	switch name {
	case "fair":
		raw["flows"] = "2"
		raw["quantum"] = "31"
	case "prio":
		raw["bands"] = "2"
		raw["dscp"] = "46=0"
		raw["default_band"] = "1"
	}
	for k, v := range extra {
		raw[k] = v
	}
	return raw
}

func p61BuildAQMQueue(t *testing.T, name string, limit int, extra map[string]string, pool *pkt.Pool) queue.Discipline {
	t.Helper()
	cfg := queue.Config{Limit: limit, Pool: pool, Raw: p61AQMBaseRaw(name, extra)}
	var (
		q   queue.Discipline
		err error
	)
	switch name {
	case "shaper":
		q, err = New(cfg)
	case "fair":
		q, err = NewFair(cfg)
	case "prio":
		q, err = NewPrio(cfg)
	default:
		t.Fatalf("unknown queue kind %q", name)
	}
	if err != nil {
		t.Fatalf("%s New: %v", name, err)
	}
	return q
}

func p61AQMPacket(t *testing.T, pool *pkt.Pool, size int, flow uint32, dscp uint8, payload string) *pkt.Buffer {
	t.Helper()
	b := newTestPacket(t, pool, size, payload)
	b.Meta.FlowHash = flow
	b.Meta.DSCP = dscp
	return b
}

// TestP61AQMPrecedenceAllQueues fixes the ordering between AQM early drop
// and every pre-existing enqueue rejection across shaper, fair and prio:
// closed, nil buffer, exceeds_burst and the hard queue_full limit all win over
// an active drop_threshold and record only their existing reason. A disabled
// zero threshold plus a threshold equal to the hard limit both retain
// queue_full at the packet limit.
func TestP61AQMPrecedenceAllQueues(t *testing.T) {
	for _, name := range []string{"shaper", "fair", "prio"} {
		name := name
		t.Run(name, func(t *testing.T) {
			dscp := uint8(0)
			if name == "prio" {
				dscp = 46
			}

			t.Run("closed before aqm", func(t *testing.T) {
				pool := pkt.NewPool(64)
				q := p61BuildAQMQueue(t, name, 4, map[string]string{"drop_threshold": "1"}, pool)
				if got := q.Enqueue(p61AQMPacket(t, pool, 31, 1, dscp, "fill"), 0); got != queue.ResultQueued {
					t.Fatalf("fill Enqueue = %v, want ResultQueued", got)
				}
				if err := q.Close(); err != nil {
					t.Fatalf("Close: %v", err)
				}
				if got := q.Enqueue(p61AQMPacket(t, pool, 31, 1, dscp, "closed"), 0); got != queue.ResultClosed {
					t.Fatalf("closed Enqueue = %v, want ResultClosed", got)
				}
				st := q.Stats()
				if st.Packets != 1 || st.Drops != 1 || st.BacklogPackets != 0 ||
					st.Reason["closed"] != 1 || st.Reason["aqm_drop"] != 0 {
					t.Fatalf("closed stats = %+v, want 1 packet/closed drop only", st)
				}
				if got := pool.Outstanding(); got != 0 {
					t.Fatalf("pool outstanding = %d, want 0", got)
				}
			})

			t.Run("nil buffer before aqm", func(t *testing.T) {
				pool := pkt.NewPool(64)
				q := p61BuildAQMQueue(t, name, 4, map[string]string{"drop_threshold": "1"}, pool)
				if got := q.Enqueue(p61AQMPacket(t, pool, 31, 1, dscp, "fill"), 0); got != queue.ResultQueued {
					t.Fatalf("fill Enqueue = %v, want ResultQueued", got)
				}
				if got := q.Enqueue(nil, 0); got != queue.ResultDropped {
					t.Fatalf("nil Enqueue = %v, want ResultDropped", got)
				}
				st := q.Stats()
				if st.Packets != 1 || st.Drops != 1 || st.BacklogPackets != 1 ||
					st.Reason["nil_buffer"] != 1 || st.Reason["aqm_drop"] != 0 {
					t.Fatalf("nil-buffer stats = %+v, want nil_buffer drop only", st)
				}
				if err := q.Close(); err != nil {
					t.Fatalf("Close: %v", err)
				}
				if got := pool.Outstanding(); got != 0 {
					t.Fatalf("pool outstanding = %v, want 0", got)
				}
			})

			t.Run("exceeds burst before aqm", func(t *testing.T) {
				pool := pkt.NewPool(64)
				q := p61BuildAQMQueue(t, name, 4, map[string]string{"drop_threshold": "1"}, pool)
				if got := q.Enqueue(p61AQMPacket(t, pool, 31, 1, dscp, "fill"), 0); got != queue.ResultQueued {
					t.Fatalf("fill Enqueue = %v, want ResultQueued", got)
				}
				if got := q.Enqueue(p61AQMPacket(t, pool, 49, 1, dscp, "oversize"), 0); got != queue.ResultDropped {
					t.Fatalf("oversize Enqueue = %v, want ResultDropped", got)
				}
				st := q.Stats()
				if st.Packets != 1 || st.Drops != 1 || st.BacklogPackets != 1 ||
					st.Reason["exceeds_burst"] != 1 || st.Reason["aqm_drop"] != 0 {
					t.Fatalf("exceeds-burst stats = %+v, want exceeds_burst drop only", st)
				}
				if err := q.Close(); err != nil {
					t.Fatalf("Close: %v", err)
				}
				if got := pool.Outstanding(); got != 0 {
					t.Fatalf("pool outstanding = %d, want 0", got)
				}
			})

			t.Run("queue full before aqm at limit", func(t *testing.T) {
				pool := pkt.NewPool(64)
				q := p61BuildAQMQueue(t, name, 2, map[string]string{"drop_threshold": "2"}, pool)
				for i, payload := range []string{"p1", "p2"} {
					if got := q.Enqueue(p61AQMPacket(t, pool, 31, 1, dscp, payload), 0); got != queue.ResultQueued {
						t.Fatalf("fill[%d] Enqueue = %v, want ResultQueued", i, got)
					}
				}
				if got := q.Enqueue(p61AQMPacket(t, pool, 31, 1, dscp, "p3"), 0); got != queue.ResultDropped {
					t.Fatalf("full Enqueue = %v, want ResultDropped", got)
				}
				st := q.Stats()
				if st.Packets != 2 || st.Drops != 1 || st.BacklogPackets != 2 ||
					st.Reason["queue_full"] != 1 || st.Reason["aqm_drop"] != 0 {
					t.Fatalf("full stats = %+v, want queue_full drop only", st)
				}
				if err := q.Close(); err != nil {
					t.Fatalf("Close: %v", err)
				}
				if got := pool.Outstanding(); got != 0 {
					t.Fatalf("pool outstanding = %d, want 0", got)
				}
			})

			t.Run("zero threshold disabled", func(t *testing.T) {
				pool := pkt.NewPool(64)
				q := p61BuildAQMQueue(t, name, 2, map[string]string{"drop_threshold": "0"}, pool)
				for i, payload := range []string{"p1", "p2"} {
					if got := q.Enqueue(p61AQMPacket(t, pool, 31, 1, dscp, payload), 0); got != queue.ResultQueued {
						t.Fatalf("fill[%d] Enqueue = %v, want ResultQueued", i, got)
					}
				}
				if got := q.Enqueue(p61AQMPacket(t, pool, 31, 1, dscp, "p3"), 0); got != queue.ResultDropped {
					t.Fatalf("disabled Enqueue = %v, want ResultDropped", got)
				}
				st := q.Stats()
				if st.Packets != 2 || st.Drops != 1 ||
					st.Reason["queue_full"] != 1 || st.Reason["aqm_drop"] != 0 {
					t.Fatalf("disabled stats = %+v, want queue_full only", st)
				}
				if err := q.Close(); err != nil {
					t.Fatalf("Close: %v", err)
				}
				if got := pool.Outstanding(); got != 0 {
					t.Fatalf("pool outstanding = %d, want 0", got)
				}
			})
		})
	}
}

// TestP61FairAQMFlowBoundaryPrecedence fixes the fair queue's two flow-side
// precedence rules: the shared AQM threshold is checked before flow lookup or
// creation, so it wins over flow_table_full and does not allocate a new flow;
// the per-flow AQM threshold applies only to an existing flow after the
// flow_limit hard check, so a new flow is admitted and an over-limit existing
// flow records flow_full rather than aqm_drop.
func TestP61FairAQMFlowBoundaryPrecedence(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := NewFair(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw: map[string]string{
			"rate":                "100gbit",
			"burst":               "1mb",
			"flows":               "1",
			"quantum":             "1500",
			"drop_threshold":      "1",
			"flow_drop_threshold": "1",
		},
	})
	if err != nil {
		t.Fatalf("NewFair shared: %v", err)
	}
	first := p61AQMPacket(t, pool, 31, 1, 0, "f1")
	if got := q.Enqueue(first, 0); got != queue.ResultQueued {
		t.Fatalf("flow 1 Enqueue = %v, want ResultQueued", got)
	}
	if got := q.Enqueue(p61AQMPacket(t, pool, 31, 2, 0, "f2"), 0); got != queue.ResultAQMDropped {
		t.Fatalf("new flow over shared threshold = %v, want ResultAQMDropped", got)
	}
	if got := len(q.flows); got != 1 {
		t.Fatalf("flow table len = %d, want 1 (no entry created on shared AQM drop)", got)
	}
	st := q.Stats()
	if st.Packets != 1 || st.Drops != 1 || st.BacklogPackets != 1 ||
		st.Reason["aqm_drop"] != 1 || st.Reason["flow_table_full"] != 0 || len(st.Reason) != 1 {
		t.Fatalf("fair shared AQM stats = %+v", st)
	}
	if out := q.Dequeue(0); out != first {
		t.Fatalf("Dequeue = %v, want first", out)
	}
	pool.Put(first)
	if err := q.Close(); err != nil {
		t.Fatalf("Close shared: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after shared test = %d, want 0", got)
	}

	pool = pkt.NewPool(64)
	q, err = NewFair(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw: map[string]string{
			"rate":                "100gbit",
			"burst":               "1mb",
			"flows":               "2",
			"quantum":             "1500",
			"flow_limit":          "1",
			"flow_drop_threshold": "1",
		},
	})
	if err != nil {
		t.Fatalf("NewFair per-flow: %v", err)
	}
	first = p61AQMPacket(t, pool, 31, 1, 0, "f1a")
	if got := q.Enqueue(first, 0); got != queue.ResultQueued {
		t.Fatalf("flow 1 first Enqueue = %v, want ResultQueued", got)
	}
	// Both flow_limit and flow_drop_threshold are met for this existing flow;
	// the hard flow_limit check must win and record flow_full.
	if got := q.Enqueue(p61AQMPacket(t, pool, 31, 1, 0, "f1b"), 0); got != queue.ResultDropped {
		t.Fatalf("existing flow over flow_limit = %v, want ResultDropped", got)
	}
	// A brand-new flow is not subject to the per-flow drop threshold and fits
	// in both the flow table and shared queue.
	newFlow := p61AQMPacket(t, pool, 31, 2, 0, "f2a")
	if got := q.Enqueue(newFlow, 0); got != queue.ResultQueued {
		t.Fatalf("new flow Enqueue = %v, want ResultQueued", got)
	}
	st = q.Stats()
	if st.Packets != 2 || st.Drops != 1 || st.BacklogPackets != 2 ||
		st.Reason["flow_full"] != 1 || st.Reason["aqm_drop"] != 0 || len(st.Reason) != 1 {
		t.Fatalf("fair per-flow precedence stats = %+v, want flow_full only", st)
	}
	if len(q.flows) != 2 {
		t.Fatalf("flow table len = %d, want 2", len(q.flows))
	}
	if out := q.Dequeue(0); out == nil {
		t.Fatal("Dequeue first returned nil")
	} else {
		pool.Put(out)
	}
	if out := q.Dequeue(0); out == nil {
		t.Fatal("Dequeue second returned nil")
	} else {
		pool.Put(out)
	}
	if err := q.Close(); err != nil {
		t.Fatalf("Close per-flow: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after per-flow test = %d, want 0", got)
	}
}

// TestP61PrioAQMDropsBothBandsWithoutSchedulingMutation fixes that prio's
// shared AQM threshold rejects packets from both the high-priority and
// default/low band once the threshold is met, without changing band contents
// or strict-priority drain order, and without disturbing a full-token
// NextDeadline.
func TestP61PrioAQMDropsBothBandsWithoutSchedulingMutation(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := NewPrio(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw: map[string]string{
			"rate":           "100gbit",
			"burst":          "1mb",
			"bands":          "2",
			"dscp":           "46=0",
			"default_band":   "1",
			"drop_threshold": "2",
		},
	})
	if err != nil {
		t.Fatalf("NewPrio: %v", err)
	}
	low := p61AQMPacket(t, pool, 31, 1, 0, "lo0")
	high := p61AQMPacket(t, pool, 31, 1, 46, "hi0")
	if got := q.Enqueue(low, 0); got != queue.ResultQueued {
		t.Fatalf("low Enqueue = %v, want ResultQueued", got)
	}
	if got := q.Enqueue(high, 0); got != queue.ResultQueued {
		t.Fatalf("high Enqueue = %v, want ResultQueued", got)
	}
	if q.bands[0].count != 1 || q.bands[1].count != 1 {
		t.Fatalf("band counts before AQM = %d/%d, want 1/1", q.bands[0].count, q.bands[1].count)
	}
	if got := q.Enqueue(p61AQMPacket(t, pool, 31, 1, 0, "lo1"), 0); got != queue.ResultAQMDropped {
		t.Fatalf("low over threshold = %v, want ResultAQMDropped", got)
	}
	if got := q.Enqueue(p61AQMPacket(t, pool, 31, 1, 46, "hi1"), 0); got != queue.ResultAQMDropped {
		t.Fatalf("high over threshold = %v, want ResultAQMDropped", got)
	}
	if q.bands[0].count != 1 || q.bands[1].count != 1 {
		t.Fatalf("band counts after AQM = %d/%d, want 1/1", q.bands[0].count, q.bands[1].count)
	}
	if deadline, ok := q.NextDeadline(0); ok || deadline != 0 {
		t.Fatalf("NextDeadline(0) = (%d, %v), want (0, false) with full tokens", deadline, ok)
	}
	st := q.Stats()
	if st.Packets != 2 || st.Bytes != 62 || st.Drops != 2 || st.BacklogPackets != 2 ||
		st.Reason["aqm_drop"] != 2 || len(st.Reason) != 1 {
		t.Fatalf("prio AQM stats = %+v, want 2 packets/2 aqm_drop", st)
	}
	if out := q.Dequeue(0); out != high {
		t.Fatalf("Dequeue first = %v, want high", out)
	}
	if out := q.Dequeue(0); out != low {
		t.Fatalf("Dequeue second = %v, want low", out)
	}
	pool.Put(high)
	pool.Put(low)
	if err := q.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}
