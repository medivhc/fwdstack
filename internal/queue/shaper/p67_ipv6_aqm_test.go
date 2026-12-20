package shaper

import (
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

// p67IPv6Packet builds a 40-byte IPv6 packet with the requested DSCP/ECN and a
// non-zero FlowHash so it can drive the fair queue's IPv6 flow bookkeeping.
func p67IPv6Packet(dscp, ecn uint8, flow uint32) *pkt.Buffer {
	b := newIPv6ECNPacket(dscp, ecn)
	b.Meta.FlowHash = flow
	return b
}

// TestP67FairIPv6FlowLimitWinsOverPerFlowAQM fixes the IPv6 flow-side
// precedence on fair: the hard flow_limit check runs before
// flow_drop_threshold, so an over-limit existing flow records flow_full without
// advancing its per-flow DropSampler; once a dequeue brings the flow back below
// the limit, the next candidate continues the deterministic
// flow_drop_interval sequence. Admitted IPv6 packets keep their traffic class
// bytes and metadata untouched when no ECN threshold is configured.
func TestP67FairIPv6FlowLimitWinsOverPerFlowAQM(t *testing.T) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw: map[string]string{
			"rate":                "100gbit",
			"burst":               "1mb",
			"flows":               "2",
			"quantum":             "1500",
			"flow_limit":          "2",
			"flow_drop_threshold": "1",
			"flow_drop_interval":  "2",
		},
	})
	if err != nil {
		t.Fatalf("NewFair: %v", err)
	}
	a1 := p67IPv6Packet(10, 2, 11) // ECT(0)
	a2 := p67IPv6Packet(34, 1, 11) // existing flow, candidate 1 -> aqm drop
	a3 := p67IPv6Packet(46, 1, 11) // existing flow, candidate 2 -> admit
	a4 := p67IPv6Packet(10, 0, 11) // flow_limit=2 wins -> flow_full, no sampler tick
	a5 := p67IPv6Packet(46, 2, 11) // candidate 3 after a1 dequeued -> aqm drop

	if got := q.Enqueue(a1, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue a1 = %v, want ResultQueued", got)
	}
	if got := q.Enqueue(a2, 0); got != queue.ResultAQMDropped {
		t.Fatalf("Enqueue a2 = %v, want ResultAQMDropped", got)
	}
	if got := q.Enqueue(a3, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue a3 = %v, want ResultQueued", got)
	}
	if got := q.Enqueue(a4, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue a4 at flow_limit = %v, want ResultDropped", got)
	}
	if st := q.Stats(); st.Reason["flow_full"] != 1 || st.Reason["aqm_drop"] != 1 || len(st.Reason) != 2 {
		t.Fatalf("stats before dequeue = %+v, want flow_full=1 aqm_drop=1", st)
	}

	out := q.Dequeue(0)
	if out != a1 {
		t.Fatalf("Dequeue = %v, want a1", out)
	}
	info, err := ip.Parse(out.Bytes())
	if err != nil {
		t.Fatalf("parse a1: %v", err)
	}
	if info.Version != ip.V6 || info.DSCP != 10 || info.ECN != 2 || out.Meta.ECN != 2 {
		t.Fatalf("a1 after queue = header %+v meta ecn %d, want IPv6 10/2/2", info, out.Meta.ECN)
	}
	pool.Put(out)

	if got := q.Enqueue(a5, 0); got != queue.ResultAQMDropped {
		t.Fatalf("Enqueue a5 after flow_limit cleared = %v, want ResultAQMDropped (candidate 3)", got)
	}
	out = q.Dequeue(0)
	if out != a3 {
		t.Fatalf("Dequeue = %v, want a3", out)
	}
	info, err = ip.Parse(out.Bytes())
	if err != nil {
		t.Fatalf("parse a3: %v", err)
	}
	if info.Version != ip.V6 || info.DSCP != 46 || info.ECN != 1 || out.Meta.ECN != 1 {
		t.Fatalf("a3 after queue = header %+v meta ecn %d, want IPv6 46/1/1", info, out.Meta.ECN)
	}
	pool.Put(out)

	st := q.Stats()
	if st.Packets != 2 || st.Bytes != 80 || st.Drops != 3 || st.ECNMarks != 0 ||
		st.BacklogPackets != 0 || st.BacklogBytes != 0 ||
		st.Reason["aqm_drop"] != 2 || st.Reason["flow_full"] != 1 || len(st.Reason) != 2 {
		t.Fatalf("final stats = %+v, want 2 packets/80B/3 drops/aqm_drop=2 flow_full=1", st)
	}
	if err := q.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

// TestP67FairIPv6SharedAQMPrecedesFlowTable fixes the shared-vs-flow precedence
// for IPv6 flow hashes: the shared drop_threshold/sampler is evaluated before
// flow lookup, so an AQM rejection must not create a flow entry and a shared
// admission still has to pass the flow table capacity check. The per-flow
// sampler remains untouched throughout because the shared sampler decides
// every candidate once the queue reaches its threshold.
func TestP67FairIPv6SharedAQMPrecedesFlowTable(t *testing.T) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw: map[string]string{
			"rate":                "100gbit",
			"burst":               "1mb",
			"flows":               "1",
			"quantum":             "1500",
			"drop_threshold":      "1",
			"drop_interval":       "2",
			"flow_drop_threshold": "1",
			"flow_drop_interval":  "2",
		},
	})
	if err != nil {
		t.Fatalf("NewFair: %v", err)
	}
	a1 := p67IPv6Packet(10, 2, 11)
	if got := q.Enqueue(a1, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue a1 = %v, want ResultQueued", got)
	}
	// Shared candidate 1 -> AQM drop before flow lookup, so flow 22 is never
	// allocated and the single flow-table slot stays occupied by flow 11.
	if got := q.Enqueue(p67IPv6Packet(46, 1, 22), 0); got != queue.ResultAQMDropped {
		t.Fatalf("Enqueue flow 22 candidate 1 = %v, want ResultAQMDropped", got)
	}
	if len(q.flows) != 1 {
		t.Fatalf("flow table len = %d, want 1", len(q.flows))
	}
	// Shared candidate 2 -> admitted by the sampler, then rejected by the
	// full flow table without creating flow 33.
	if got := q.Enqueue(p67IPv6Packet(34, 1, 33), 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue flow 33 candidate 2 = %v, want ResultDropped (flow_table_full)", got)
	}
	if len(q.flows) != 1 {
		t.Fatalf("flow table len after shared-admit/flow-table-full = %d, want 1", len(q.flows))
	}
	// Shared candidate 3 -> AQM drop again; flow 11's own sampler never moved.
	if got := q.Enqueue(p67IPv6Packet(46, 2, 11), 0); got != queue.ResultAQMDropped {
		t.Fatalf("Enqueue flow 11 candidate 3 = %v, want ResultAQMDropped", got)
	}
	st := q.Stats()
	if st.Packets != 1 || st.Drops != 3 || st.BacklogPackets != 1 ||
		st.Reason["aqm_drop"] != 2 || st.Reason["flow_table_full"] != 1 ||
		st.Reason["flow_full"] != 0 || len(st.Reason) != 2 {
		t.Fatalf("stats = %+v, want 1 packet/3 drops/aqm_drop=2 flow_table_full=1", st)
	}
	out := q.Dequeue(0)
	if out != a1 {
		t.Fatalf("Dequeue = %v, want a1", out)
	}
	pool.Put(out)
	if err := q.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}
