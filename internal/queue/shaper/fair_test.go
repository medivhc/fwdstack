package shaper

import (
	"errors"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

func newFairPacket(t *testing.T, pool *pkt.Pool, size int, hash uint32, payload string) *pkt.Buffer {
	t.Helper()
	b := newTestPacket(t, pool, size, payload)
	b.Meta.FlowHash = hash
	return b
}

func TestNewFairConfigValidation(t *testing.T) {
	f, err := NewFair(queue.Config{
		Limit: 10,
		Raw: map[string]string{
			"rate":               "8mbit",
			"burst":              "64kb",
			"flows":              "4",
			"quantum":            "100",
			"flow_limit":         "2",
			"ecn_threshold":      "5",
			"flow_ecn_threshold": "3",
		},
	})
	if err != nil {
		t.Fatalf("NewFair: %v", err)
	}
	if f.limit != 10 || f.rateBits != 8_000_000 || f.maxTokens != (64<<10)*milliBitsPerByte {
		t.Fatalf("fair limits/rate = limit %d rate %d maxTokens %d", f.limit, f.rateBits, f.maxTokens)
	}
	if f.maxFlows != 4 || f.quantum != 100 || f.flowLimit != 2 ||
		f.ecnThreshold != 5 || f.flowECNThreshold != 3 {
		t.Fatalf("fair scheduler config = flows %d quantum %d flowLimit %d ecn %d/%d, want 4/100/2/5/3",
			f.maxFlows, f.quantum, f.flowLimit, f.ecnThreshold, f.flowECNThreshold)
	}

	def, err := NewFair(queue.Config{Raw: map[string]string{"rate": "8kbit"}})
	if err != nil {
		t.Fatalf("NewFair defaults: %v", err)
	}
	if def.limit != queue.DefaultLimit || def.maxFlows != DefaultFairFlows ||
		def.quantum != DefaultFairQuantum || def.flowLimit != 0 ||
		def.ecnThreshold != 0 || def.flowECNThreshold != 0 ||
		def.maxTokens != DefaultBurst*milliBitsPerByte {
		t.Fatalf("fair defaults = %+v", def)
	}

	cases := []struct {
		name string
		cfg  queue.Config
	}{
		{"negative limit", queue.Config{Limit: -1, Raw: map[string]string{"rate": "1000"}}},
		{"missing rate", queue.Config{Raw: map[string]string{}}},
		{"bad rate", queue.Config{Raw: map[string]string{"rate": "fast"}}},
		{"bad burst", queue.Config{Raw: map[string]string{"rate": "1000", "burst": "0"}}},
		{"flows zero", queue.Config{Raw: map[string]string{"rate": "1000", "flows": "0"}}},
		{"flows too high", queue.Config{Raw: map[string]string{"rate": "1000", "flows": "4097"}}},
		{"flows not int", queue.Config{Raw: map[string]string{"rate": "1000", "flows": "many"}}},
		{"quantum zero", queue.Config{Raw: map[string]string{"rate": "1000", "quantum": "0"}}},
		{"quantum too high", queue.Config{Raw: map[string]string{"rate": "1000", "quantum": "65536"}}},
		{"flow_limit negative", queue.Config{Raw: map[string]string{"rate": "1000", "flow_limit": "-1"}}},
		{"flow_limit exceeds limit", queue.Config{Limit: 4, Raw: map[string]string{"rate": "1000", "flow_limit": "5"}}},
		{"ecn threshold negative", queue.Config{Raw: map[string]string{"rate": "1000", "ecn_threshold": "-1"}}},
		{"ecn threshold above limit", queue.Config{Limit: 4, Raw: map[string]string{"rate": "1000", "ecn_threshold": "5"}}},
		{"ecn threshold non-int", queue.Config{Raw: map[string]string{"rate": "1000", "ecn_threshold": "high"}}},
		{"flow ecn threshold negative", queue.Config{Raw: map[string]string{"rate": "1000", "flow_ecn_threshold": "-1"}}},
		{"flow ecn threshold above limit", queue.Config{Limit: 4, Raw: map[string]string{"rate": "1000", "flow_ecn_threshold": "5"}}},
		{"flow ecn threshold non-int", queue.Config{Raw: map[string]string{"rate": "1000", "flow_ecn_threshold": "high"}}},
		{"unknown key", queue.Config{Raw: map[string]string{"rate": "1000", "delay": "1ms"}}},
		{"empty key", queue.Config{Raw: map[string]string{"": "x", "rate": "1000"}}},
		{"duplicate normalized key", queue.Config{Raw: map[string]string{"Rate": "1000", "rate": "2000"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewFair(tc.cfg); !errors.Is(err, queue.ErrInvalidConfig) {
				t.Fatalf("NewFair = %v, want ErrInvalidConfig", err)
			}
		})
	}
}

func TestFairDRRRoundRobinAndBatch(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := NewFair(queue.Config{
		Limit: 8,
		Pool:  pool,
		Raw:   map[string]string{"rate": "100gbit", "burst": "1mb", "flows": "4", "quantum": "2"},
	})
	if err != nil {
		t.Fatal(err)
	}

	a1 := newFairPacket(t, pool, 2, 11, "a1")
	a2 := newFairPacket(t, pool, 2, 11, "a2")
	a3 := newFairPacket(t, pool, 2, 11, "a3")
	a4 := newFairPacket(t, pool, 2, 11, "a4")
	b1 := newFairPacket(t, pool, 2, 22, "b1")
	b2 := newFairPacket(t, pool, 2, 22, "b2")
	for _, p := range []*pkt.Buffer{a1, a2, a3, a4, b1, b2} {
		if got := q.Enqueue(p, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue %q = %v", p.Bytes(), got)
		}
	}

	// Quantum 2 bytes and 2-byte packets: A and B alternate until B empties,
	// then A drains the rest in arrival order.
	want := []*pkt.Buffer{a1, b1, a2, b2, a3, a4}
	// First batch is bounded by the caller's backing array capacity.
	dst := make([]*pkt.Buffer, 2)
	if n := q.DequeueBatch(dst, 5, 0); n != 2 || dst[0] != a1 || dst[1] != b1 {
		t.Fatalf("DequeueBatch cap=2 = %d [%v %v], want 2 [a1 b1]", n, dst[0], dst[1])
	}
	remaining := make([]*pkt.Buffer, 4)
	n := q.DequeueBatch(remaining, 5, 0)
	if n != 4 {
		t.Fatalf("DequeueBatch remaining = %d, want 4", n)
	}
	got := append([]*pkt.Buffer{dst[0], dst[1]}, remaining[:n]...)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("dequeue order[%d] = %q, want %q", i, got[i].Bytes(), want[i].Bytes())
		}
	}
	if out := q.Dequeue(0); out != nil {
		t.Fatalf("Dequeue after drain = %v, want nil", out)
	}
	if deadline, ok := q.NextDeadline(0); ok || deadline != 0 {
		t.Fatalf("empty NextDeadline = (%d, %v), want (0, false)", deadline, ok)
	}
	st := q.Stats()
	if st.Packets != 6 || st.Bytes != 12 || st.Drops != 0 || st.BacklogPackets != 0 || st.BacklogBytes != 0 {
		t.Fatalf("fair stats = %+v", st)
	}
	for _, p := range want {
		pool.Put(p)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

func TestFairDRRServesSmallFlowBeforeLargeHead(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := NewFair(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw:   map[string]string{"rate": "100gbit", "burst": "1mb", "flows": "4", "quantum": "2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	large := newFairPacket(t, pool, 5, 1, "large")
	small := newFairPacket(t, pool, 2, 2, "sm")
	if q.Enqueue(large, 0) != queue.ResultQueued || q.Enqueue(small, 0) != queue.ResultQueued {
		t.Fatal("enqueue failed")
	}
	// A's 5-byte head cannot be covered by one 2-byte quantum, so DRR moves
	// to B and sends its 2-byte packet before returning to A.
	if got := q.Dequeue(0); got != small {
		t.Fatalf("first Dequeue = %v, want small flow packet", got)
	}
	if got := q.Dequeue(0); got != large {
		t.Fatalf("second Dequeue = %v, want large flow packet", got)
	}
	pool.Put(large)
	pool.Put(small)
	_ = q.Close()
}

func TestFairSharedRateLimitAndDeadline(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := NewFair(queue.Config{
		Limit: 8,
		Pool:  pool,
		Raw:   map[string]string{"rate": "800", "burst": "30", "flows": "4"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	first := newFairPacket(t, pool, 29, 1, "first")
	second := newFairPacket(t, pool, 29, 2, "second")
	if got := q.Enqueue(first, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue first = %v", got)
	}
	if got := q.Enqueue(second, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue second = %v", got)
	}
	if got := q.Dequeue(0); got != first {
		t.Fatalf("Dequeue(0) = %v, want first packet", got)
	}
	if got := q.Dequeue(0); got != nil {
		t.Fatalf("Dequeue(0) second = %v, want nil while throttled", got)
	}
	deadline, ok := q.NextDeadline(0)
	if !ok || deadline != 280_000_000 {
		t.Fatalf("NextDeadline(0) = (%d, %v), want (280000000, true)", deadline, ok)
	}
	if got := q.Dequeue(279_999_999); got != nil {
		t.Fatalf("Dequeue before deadline = %v, want nil", got)
	}
	if got := q.Dequeue(280_000_000); got != second {
		t.Fatalf("Dequeue at deadline = %v, want second packet", got)
	}
	pool.Put(first)
	pool.Put(second)
	st := q.Stats()
	if st.Packets != 2 || st.Bytes != 58 || st.Drops != 0 || st.BacklogPackets != 0 {
		t.Fatalf("fair rate stats = %+v", st)
	}
}

func TestFairDropsOversizedFullAndNil(t *testing.T) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Limit: 1,
		Pool:  pool,
		Raw:   map[string]string{"rate": "1000", "burst": "20", "flows": "4"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	big := newFairPacket(t, pool, 21, 1, "big")
	if got := q.Enqueue(big, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue oversized = %v, want ResultDropped", got)
	}
	if got := q.Enqueue(nil, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue nil = %v, want ResultDropped", got)
	}
	first := newFairPacket(t, pool, 10, 1, "first")
	second := newFairPacket(t, pool, 10, 2, "second")
	if got := q.Enqueue(first, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue first = %v", got)
	}
	if got := q.Enqueue(second, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue full = %v, want ResultDropped", got)
	}
	if got := pool.Outstanding(); got != 1 {
		t.Fatalf("pool outstanding after drops = %d, want 1 (only queued packet)", got)
	}
	st := q.Stats()
	if st.Packets != 1 || st.Bytes != 10 || st.Drops != 3 || st.BacklogPackets != 1 || st.BacklogBytes != 10 {
		t.Fatalf("fair drop stats = %+v", st)
	}
	for _, reason := range []string{"exceeds_burst", "nil_buffer", "queue_full"} {
		if st.Reason[reason] != 1 {
			t.Fatalf("drop reason %q = %d, want 1 (all: %v)", reason, st.Reason[reason], st.Reason)
		}
	}
	_ = q.Close()
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

func TestFairFlowLimitAndFlowTableDrops(t *testing.T) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Limit: 8,
		Pool:  pool,
		Raw:   map[string]string{"rate": "100gbit", "burst": "1mb", "flows": "2", "flow_limit": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a1 := newFairPacket(t, pool, 10, 1, "a1")
	a2 := newFairPacket(t, pool, 10, 1, "a2")
	b1 := newFairPacket(t, pool, 10, 2, "b1")
	c1 := newFairPacket(t, pool, 10, 3, "c1")
	if got := q.Enqueue(a1, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue a1 = %v", got)
	}
	if got := q.Enqueue(a2, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue a2 beyond flow_limit = %v, want ResultDropped", got)
	}
	if got := q.Enqueue(b1, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue b1 = %v", got)
	}
	if got := q.Enqueue(c1, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue c1 beyond flows = %v, want ResultDropped", got)
	}
	st := q.Stats()
	if st.Packets != 2 || st.Bytes != 20 || st.Drops != 2 || st.BacklogPackets != 2 || st.BacklogBytes != 20 {
		t.Fatalf("fair flow stats = %+v", st)
	}
	if st.Reason["flow_full"] != 1 || st.Reason["flow_table_full"] != 1 {
		t.Fatalf("fair flow drop reasons = %v", st.Reason)
	}
	if got := pool.Outstanding(); got != 2 {
		t.Fatalf("pool outstanding = %d, want 2 (dropped packets recycled)", got)
	}
	_ = q.Close()
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

func TestFairCloseDrainsAndRejects(t *testing.T) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw:   map[string]string{"rate": "800", "burst": "30", "flows": "2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, hash := range []uint32{1, 2, 1, 2} {
		b := newFairPacket(t, pool, 29, hash, "p")
		if got := q.Enqueue(b, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue %d = %v", i, got)
		}
	}
	if got := pool.Outstanding(); got != 4 {
		t.Fatalf("pool outstanding before Close = %d, want 4", got)
	}
	if err := q.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := q.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
	st := q.Stats()
	if st.BacklogPackets != 0 || st.BacklogBytes != 0 {
		t.Fatalf("stats after Close = %+v", st)
	}
	if got := q.Dequeue(0); got != nil {
		t.Fatalf("Dequeue after Close = %v, want nil", got)
	}
	if deadline, ok := q.NextDeadline(0); ok || deadline != 0 {
		t.Fatalf("NextDeadline after Close = (%d, %v), want (0, false)", deadline, ok)
	}
	if n := q.DequeueBatch(make([]*pkt.Buffer, 2), 2, 0); n != 0 {
		t.Fatalf("DequeueBatch after Close = %d, want 0", n)
	}
	late := newFairPacket(t, pool, 10, 1, "late")
	if got := q.Enqueue(late, 0); got != queue.ResultClosed {
		t.Fatalf("Enqueue after Close = %v, want ResultClosed", got)
	}
	st = q.Stats()
	if st.Packets != 4 || st.Bytes != 116 || st.Drops != 1 || st.Reason["closed"] != 1 {
		t.Fatalf("stats after closed Enqueue = %+v", st)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after late Enqueue = %d, want 0", got)
	}
}

func TestFairRegistry(t *testing.T) {
	if err := RegisterFair(nil); !errors.Is(err, queue.ErrInvalidFactory) {
		t.Fatalf("RegisterFair(nil) = %v, want ErrInvalidFactory", err)
	}
	reg := queue.NewRegistry()
	if err := RegisterFair(reg); err != nil {
		t.Fatalf("RegisterFair: %v", err)
	}
	if err := RegisterFair(reg); !errors.Is(err, queue.ErrDuplicateKind) {
		t.Fatalf("second RegisterFair = %v, want ErrDuplicateKind", err)
	}
	if got := NewFairFactory().Kind(); got != FairKind {
		t.Fatalf("NewFairFactory kind = %q, want %q", got, FairKind)
	}
	pool := pkt.NewPool(64)
	q, err := reg.New(queue.Config{
		Kind:  "  FAIR ",
		Limit: 4,
		Raw:   map[string]string{"rate": "1mbit"},
		Pool:  pool,
	})
	if err != nil {
		t.Fatalf("registry New(fair): %v", err)
	}
	if _, ok := q.(*Fair); !ok {
		t.Fatalf("registry New(fair) = %T, want *Fair", q)
	}
	if _, ok := q.(queue.BatchDequeuer); !ok {
		t.Fatalf("fair queue %T does not implement BatchDequeuer", q)
	}
	_ = q.Close()
	if _, err := reg.New(queue.Config{Kind: FairKind, Raw: map[string]string{}}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("registry New(fair missing rate) = %v, want ErrInvalidConfig", err)
	}
}

func TestFairECNThresholdMarkingIPv4AndIPv6(t *testing.T) {
	q, err := NewFair(queue.Config{
		Limit: 8,
		Raw: map[string]string{
			"rate":          "100gbit",
			"burst":         "1mb",
			"flows":         "4",
			"quantum":       "1500",
			"ecn_threshold": "3",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Two packets of flow 1 plus one of flow 2 reach the shared threshold
	// of 3. The first packet is marked CE on dequeue; the remaining packets
	// fall below the threshold and keep their original ECN bits.
	f1a := newIPv4ECNPacket(t, 10, 2, "f1a")
	f1b := newIPv4ECNPacket(t, 10, 2, "f1b")
	f2a := newIPv4ECNPacket(t, 46, 1, "f2a")
	f1a.Meta.FlowHash, f1b.Meta.FlowHash, f2a.Meta.FlowHash = 11, 11, 22
	for _, p := range []*pkt.Buffer{f1a, f1b, f2a} {
		if got := q.Enqueue(p, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue = %v, want ResultQueued", got)
		}
	}
	for _, tc := range []struct {
		want *pkt.Buffer
		dscp uint8
		ecn  uint8
	}{
		{f1a, 10, 3}, {f1b, 10, 2}, {f2a, 46, 1},
	} {
		if got := q.Dequeue(0); got != tc.want {
			t.Fatalf("Dequeue = %v, want %v", got, tc.want)
		}
		assertIPv4ECN(t, tc.want, tc.dscp, tc.ecn)
	}
	if st := q.Stats(); st.ECNMarks != 1 || st.Packets != 3 || st.BacklogPackets != 0 {
		t.Fatalf("fair total-threshold ECN stats = %+v, want 3 packets, 1 mark", st)
	}
	_ = q.Close()

	// With thresholds disabled the same packets keep their ECN bits and the
	// stats report zero marks.
	q, err = NewFair(queue.Config{
		Limit: 4,
		Raw:   map[string]string{"rate": "100gbit", "burst": "1mb", "flows": "2", "ecn_threshold": "0", "flow_ecn_threshold": "0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	plain := newIPv4ECNPacket(t, 46, 2, "plain")
	if q.Enqueue(plain, 0) != queue.ResultQueued {
		t.Fatal("Enqueue plain failed")
	}
	if got := q.Dequeue(0); got != plain {
		t.Fatalf("Dequeue plain = %v, want plain", got)
	}
	assertIPv4ECN(t, plain, 46, 2)
	if st := q.Stats(); st.ECNMarks != 0 {
		t.Fatalf("disabled ECN marks = %d, want 0", st.ECNMarks)
	}
	_ = q.Close()
}

func TestFairFlowECNThresholdBlockedAndMalformed(t *testing.T) {
	// Per-flow threshold 2: only the selected flow's occupancy matters. The
	// first flow-1 packet is marked while its flow still holds two packets;
	// the second flow-1 packet and the single flow-2 packet stay unchanged
	// even though the shared queue still holds multiple packets.
	q, err := NewFair(queue.Config{
		Limit: 8,
		Raw: map[string]string{
			"rate":               "100gbit",
			"burst":              "1mb",
			"flows":              "4",
			"quantum":            "1500",
			"ecn_threshold":      "0",
			"flow_ecn_threshold": "2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := newIPv4ECNPacket(t, 10, 2, "a")
	b := newIPv4ECNPacket(t, 10, 2, "b")
	c := newIPv4ECNPacket(t, 46, 1, "c")
	a.Meta.FlowHash, b.Meta.FlowHash, c.Meta.FlowHash = 11, 11, 22
	for _, p := range []*pkt.Buffer{a, b, c} {
		if got := q.Enqueue(p, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue = %v, want ResultQueued", got)
		}
	}
	for _, tc := range []struct {
		want *pkt.Buffer
		dscp uint8
		ecn  uint8
	}{
		{a, 10, 3}, {b, 10, 2}, {c, 46, 1},
	} {
		if got := q.Dequeue(0); got != tc.want {
			t.Fatalf("Dequeue = %v, want %v", got, tc.want)
		}
		assertIPv4ECN(t, tc.want, tc.dscp, tc.ecn)
	}
	if st := q.Stats(); st.ECNMarks != 1 || st.Packets != 3 || st.BacklogPackets != 0 {
		t.Fatalf("fair flow-threshold ECN stats = %+v, want 3 packets, 1 mark", st)
	}
	_ = q.Close()

	// A token-blocked dequeue must not mark: only an actual successful send
	// of an ECT packet to CE counts. The second packet still waits for the
	// exact token deadline and is marked only when dequeued then.
	q, err = NewFair(queue.Config{
		Limit: 8,
		Raw: map[string]string{
			"rate":          "800",
			"burst":         "30",
			"flows":         "4",
			"quantum":       "1500",
			"ecn_threshold": "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	notECT := newIPv4ECNPacket(t, 46, 0, "x")
	notECT.Meta.FlowHash = 1
	ect0 := newIPv4ECNPacket(t, 46, 2, "y")
	ect0.Meta.FlowHash = 2
	if q.Enqueue(notECT, 0) != queue.ResultQueued || q.Enqueue(ect0, 0) != queue.ResultQueued {
		t.Fatal("Enqueue paced packets failed")
	}
	if got := q.Dequeue(0); got != notECT {
		t.Fatalf("Dequeue(0) = %v, want not-ECT packet", got)
	}
	assertIPv4ECN(t, notECT, 46, 0)
	if got := q.Dequeue(0); got != nil {
		t.Fatalf("blocked Dequeue(0) = %v, want nil", got)
	}
	if st := q.Stats(); st.ECNMarks != 0 {
		t.Fatalf("ECNMarks while blocked = %d, want 0", st.ECNMarks)
	}
	info, err := ip.Parse(ect0.Bytes())
	if err != nil || info.ECN != 2 || ect0.Meta.ECN != 2 {
		t.Fatalf("blocked packet changed before dequeue: info=%+v meta=%d err=%v", info, ect0.Meta.ECN, err)
	}
	if deadline, ok := q.NextDeadline(0); !ok || deadline != 280_000_000 {
		t.Fatalf("NextDeadline(0) = (%d, %v), want (280000000, true)", deadline, ok)
	}
	if got := q.Dequeue(280_000_000); got != ect0 {
		t.Fatalf("Dequeue at deadline = %v, want ECT(0) packet", got)
	}
	assertIPv4ECN(t, ect0, 46, 3)
	if st := q.Stats(); st.ECNMarks != 1 || st.Packets != 2 || st.BacklogPackets != 0 {
		t.Fatalf("fair blocked-then-marked stats = %+v, want 2 packets, 1 mark", st)
	}
	_ = q.Close()

	// IPv6 ECT(1) is marked CE while preserving DSCP; malformed packets are
	// passed through untouched and never counted as marks.
	q, err = NewFair(queue.Config{
		Limit: 4,
		Raw: map[string]string{
			"rate":               "100gbit",
			"burst":              "1mb",
			"flows":              "2",
			"flow_ecn_threshold": "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	v6 := newIPv6ECNPacket(46, 1)
	v6.Meta.FlowHash = 7
	bad := &pkt.Buffer{B: []byte{0x60}, Len: 1, Meta: pkt.Meta{ECN: 2}}
	if q.Enqueue(v6, 0) != queue.ResultQueued || q.Enqueue(bad, 0) != queue.ResultQueued {
		t.Fatal("Enqueue IPv6/malformed failed")
	}
	if got := q.Dequeue(0); got != v6 {
		t.Fatalf("Dequeue IPv6 = %v, want v6", got)
	}
	info, err = ip.Parse(v6.Bytes())
	if err != nil {
		t.Fatalf("Parse IPv6: %v", err)
	}
	if info.DSCP != 46 || info.ECN != 3 || v6.Meta.ECN != 3 {
		t.Fatalf("IPv6 after mark = DSCP %d ECN %d meta %d, want 46/3/3", info.DSCP, info.ECN, v6.Meta.ECN)
	}
	if got := q.Dequeue(0); got != bad {
		t.Fatalf("Dequeue malformed = %v, want bad", got)
	}
	if bad.Meta.ECN != 2 {
		t.Fatalf("malformed packet Meta.ECN = %d, want unchanged 2", bad.Meta.ECN)
	}
	if st := q.Stats(); st.ECNMarks != 1 || st.Packets != 2 {
		t.Fatalf("fair IPv6/malformed stats = %+v, want 2 packets, 1 mark", st)
	}
	_ = q.Close()
}
