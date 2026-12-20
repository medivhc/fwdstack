package contracts_test

import (
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/queue/shaper"
)

// p64BatchUDP builds a pooled 31-byte IPv4/UDP packet (20 IPv4 + 8 UDP + 3
// payload) with the requested DSCP/ECN and flow hash so it can be fed to any
// threshold-configured egress queue.
func p64BatchUDP(t *testing.T, pool *pkt.Pool, srcPort uint16, payload string, dscp, ecn uint8, flow uint32) *pkt.Buffer {
	t.Helper()
	b := p60PooledUDP(t, pool, srcPort, 5353, payload, dscp, ecn)
	if b.Len != 31 {
		t.Fatalf("packet length = %d, want 31", b.Len)
	}
	b.Meta.FlowHash = flow
	b.Meta.DSCP = dscp
	b.Meta.ECN = ecn
	return b
}

// p64AssertBatchECN checks one batched packet's DSCP/ECN in both the parsed
// header and the metadata, plus the IPv4 header checksum after any CE rewrite.
func p64AssertBatchECN(t *testing.T, idx int, b *pkt.Buffer, wantDSCP, wantECN uint8) {
	t.Helper()
	if b == nil {
		t.Fatalf("batch[%d] is nil", idx)
	}
	info, err := ip.Parse(b.Bytes())
	if err != nil {
		t.Fatalf("parse batch[%d]: %v", idx, err)
	}
	if info.Version != ip.V4 || info.DSCP != wantDSCP || info.ECN != wantECN ||
		b.Meta.DSCP != wantDSCP || b.Meta.ECN != wantECN {
		t.Fatalf("batch[%d] DSCP/ECN = header %d/%d meta %d/%d, want %d/%d",
			idx, info.DSCP, info.ECN, b.Meta.DSCP, b.Meta.ECN, wantDSCP, wantECN)
	}
	if !ip.ValidateChecksum(b.Bytes(), info) {
		t.Fatalf("batch[%d] IPv4 checksum invalid after batched dequeue", idx)
	}
}

// p64BatchConfig parses a document that mounts one queue kind per interface and
// returns the parsed queue configuration for the requested interface.
func p64BatchConfig(t *testing.T, kind string, limit int, raw string) config.QueueConfig {
	t.Helper()
	doc := `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: [10.0.0.1/24]
    forward: true
  - name: tun1
    mtu: 1500
    addrs: [10.0.1.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
  - dst: 10.0.1.0/24
    iface: tun1
queues:
  - iface: 1
    kind: ` + kind + `
    limit: ` + itoa(limit) + `
    raw:
` + raw
	cfg, _ := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != kind || cfg.Queues[0].Limit != limit {
		t.Fatalf("parsed %s queue config = %+v", kind, cfg.Queues)
	}
	return cfg.Queues[0]
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// p64NewQueue builds a queue through the production registry so the contract
// covers config -> registry -> implementation, not just the constructor.
func p64NewQueue(t *testing.T, reg queue.Registry, qc config.QueueConfig, pool *pkt.Pool) queue.Discipline {
	t.Helper()
	discipline, err := reg.New(queue.Config{Kind: qc.Kind, Limit: qc.Limit, Raw: qc.Raw, Pool: pool})
	if err != nil {
		t.Fatalf("registry New(%s): %v", qc.Kind, err)
	}
	if _, ok := discipline.(queue.BatchDequeuer); !ok {
		t.Fatalf("registry New(%s) = %T does not implement BatchDequeuer", qc.Kind, discipline)
	}
	return discipline
}

// TestContractFIFODequeueBatchThresholdECN fixes the interaction between
// DequeueBatch and FIFO threshold ECN marking: the batch honours max and
// cap(dst), applies the same per-packet count>=ecn_threshold marking as
// Dequeue, and never marks a packet dequeued below the threshold.
func TestContractFIFODequeueBatchThresholdECN(t *testing.T) {
	pool := pkt.NewPool(65535)
	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}
	qc := p64BatchConfig(t, fifo.Kind, 6, `      ecn_threshold: "2"
`)
	q := p64NewQueue(t, reg, qc, pool)
	t.Cleanup(func() { _ = q.Close() })

	for i, want := range []struct {
		payload string
		dscp    uint8
		ecn     uint8
	}{
		{"b01", 46, 2},
		{"b02", 10, 1},
		{"b03", 34, 0},
	} {
		if got := q.Enqueue(p64BatchUDP(t, pool, uint16(40000+i), want.payload, want.dscp, want.ecn, 1), 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue %s = %v, want ResultQueued", want.payload, got)
		}
	}

	// max=3 but cap(dst)=2: the batch must be bounded by the caller's array.
	dst := make([]*pkt.Buffer, 2)
	n := q.(queue.BatchDequeuer).DequeueBatch(dst, 3, 0)
	if n != 2 {
		t.Fatalf("DequeueBatch(max=3, cap=2) = %d, want 2", n)
	}
	// count was 3 then 2, so both batched packets meet ecn_threshold=2.
	p64AssertBatchECN(t, 0, dst[0], 46, 3)
	p64AssertBatchECN(t, 1, dst[1], 10, 3)
	if st := q.Stats(); st.ECNMarks != 2 || st.BacklogPackets != 1 {
		t.Fatalf("stats after batch = %+v, want 2 marks/1 backlog", st)
	}
	pool.Put(dst[0])
	pool.Put(dst[1])

	// The final packet leaves at count 1 < 2, so it must stay Not-ECT.
	last := q.(queue.BatchDequeuer).DequeueBatch(dst, 2, 0)
	if last != 1 {
		t.Fatalf("final DequeueBatch = %d, want 1", last)
	}
	p64AssertBatchECN(t, 0, dst[0], 34, 0)
	pool.Put(dst[0])
	if st := q.Stats(); st.ECNMarks != 2 || st.BacklogPackets != 0 || st.Drops != 0 {
		t.Fatalf("final stats = %+v, want 2 marks/0 backlog/0 drops", st)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

// TestContractShaperDequeueBatchTokenBound fixes DequeueBatch on the token
// bucket shaper: a single batch call stops at the token limit instead of
// returning the whole backlog, NextDeadline still reports the exact refill for
// the blocked head, and the ECN threshold applies to the packets that actually
// leave in the batch.
func TestContractShaperDequeueBatchTokenBound(t *testing.T) {
	pool := pkt.NewPool(65535)
	reg := queue.NewRegistry()
	if err := shaper.Register(reg); err != nil {
		t.Fatalf("shaper.Register: %v", err)
	}
	qc := p64BatchConfig(t, shaper.Kind, 6, `      rate: "800"
      burst: "35b"
      ecn_threshold: "2"
`)
	q := p64NewQueue(t, reg, qc, pool)
	t.Cleanup(func() { _ = q.Close() })

	for i := 0; i < 3; i++ {
		if got := q.Enqueue(p64BatchUDP(t, pool, uint16(41000+i), []string{"s01", "s02", "s03"}[i], 46, 2, 1), 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue[%d] = %v, want ResultQueued", i, got)
		}
	}

	// The 35-byte bucket covers exactly one 31-byte packet at now=0.
	dst := make([]*pkt.Buffer, 3)
	n := q.(queue.BatchDequeuer).DequeueBatch(dst, 3, 0)
	if n != 1 {
		t.Fatalf("DequeueBatch at now=0 = %d, want 1 (token bound)", n)
	}
	// count was 3 at the time of that dequeue, so ECT(0) must become CE.
	p64AssertBatchECN(t, 0, dst[0], 46, 3)
	pool.Put(dst[0])

	// 4 B left in the bucket; the next 31 B packet needs 27 B = 216 bits at
	// 800 bit/s = 270 ms.
	deadline, ok := q.NextDeadline(0)
	if !ok || deadline != 270_000_000 {
		t.Fatalf("NextDeadline(0) = (%d, %v), want (270000000, true)", deadline, ok)
	}
	if n := q.(queue.BatchDequeuer).DequeueBatch(dst, 3, 269_999_999); n != 0 {
		t.Fatalf("DequeueBatch 1ns before deadline = %d, want 0", n)
	}
	n = q.(queue.BatchDequeuer).DequeueBatch(dst, 3, 270_000_000)
	if n != 1 {
		t.Fatalf("DequeueBatch at deadline = %d, want 1", n)
	}
	p64AssertBatchECN(t, 0, dst[0], 46, 3)
	pool.Put(dst[0])

	// The final packet needs a full 31 B = 248 bits = 310 ms after 270 ms.
	// Only one packet is left, so count=1 is below ecn_threshold=2 and the
	// ECT(0) codepoint must survive the batch untouched.
	n = q.(queue.BatchDequeuer).DequeueBatch(dst, 3, 580_000_000)
	if n != 1 {
		t.Fatalf("DequeueBatch at 580ms = %d, want 1", n)
	}
	p64AssertBatchECN(t, 0, dst[0], 46, 2)
	pool.Put(dst[0])

	st := q.Stats()
	if st.Packets != 3 || st.Bytes != 93 || st.ECNMarks != 2 || st.Drops != 0 ||
		st.BacklogPackets != 0 || st.BacklogBytes != 0 || len(st.Reason) != 0 {
		t.Fatalf("shaper stats = %+v, want 3 packets/93B/2 marks/0 backlog", st)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

// TestContractFairDequeueBatchKeepsDRRAndFlowECN fixes DequeueBatch on the
// flow-fair queue: one batch call preserves DRR order across flows, applies the
// shared and per-flow ECN thresholds to each selected packet, and stops at the
// token limit.
func TestContractFairDequeueBatchKeepsDRRAndFlowECN(t *testing.T) {
	pool := pkt.NewPool(65535)
	reg := queue.NewRegistry()
	if err := shaper.RegisterFair(reg); err != nil {
		t.Fatalf("shaper.RegisterFair: %v", err)
	}
	qc := p64BatchConfig(t, shaper.FairKind, 6, `      rate: "1000000"
      burst: "64kb"
      flows: "2"
      quantum: "31"
      ecn_threshold: "3"
      flow_ecn_threshold: "2"
`)
	q := p64NewQueue(t, reg, qc, pool)
	t.Cleanup(func() { _ = q.Close() })

	// Flow 11 gets three packets, flow 22 two, interleaved so the DRR ring is
	// A then B. Quantum 31 sends one 31-byte packet per flow per visit.
	order := []struct {
		flow    uint32
		srcPort uint16
		payload string
		dscp    uint8
		ecn     uint8
	}{
		{11, 42000, "a01", 10, 2},
		{22, 42100, "b01", 46, 1},
		{11, 42001, "a02", 34, 1},
		{22, 42101, "b02", 46, 2},
		{11, 42002, "a03", 0, 0},
	}
	for _, p := range order {
		if got := q.Enqueue(p64BatchUDP(t, pool, p.srcPort, p.payload, p.dscp, p.ecn, p.flow), 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue %s = %v, want ResultQueued", p.payload, got)
		}
	}

	dst := make([]*pkt.Buffer, 5)
	n := q.(queue.BatchDequeuer).DequeueBatch(dst, 5, 0)
	if n != 5 {
		t.Fatalf("DequeueBatch = %d, want 5", n)
	}
	// Counts at each dequeue are (total, selected flow): (5,3), (4,2), (3,2),
	// (2,1), (1,1). The shared threshold 3 marks the first two, the per-flow
	// threshold 2 marks the third, and the last two stay below both.
	wantOrder := []struct {
		payload string
		dscp    uint8
		ecn     uint8
	}{
		{"a01", 10, 3},
		{"b01", 46, 3},
		{"a02", 34, 3},
		{"b02", 46, 2},
		{"a03", 0, 0},
	}
	for i, want := range wantOrder {
		if got := p60Payload(t, dst[i]); got != want.payload {
			t.Fatalf("batch order[%d] = %q, want %q", i, got, want.payload)
		}
		p64AssertBatchECN(t, i, dst[i], want.dscp, want.ecn)
		pool.Put(dst[i])
	}
	st := q.Stats()
	if st.Packets != 5 || st.Bytes != 155 || st.ECNMarks != 3 || st.Drops != 0 ||
		st.BacklogPackets != 0 || st.BacklogBytes != 0 || len(st.Reason) != 0 {
		t.Fatalf("fair stats = %+v, want 5 packets/155B/3 marks/0 backlog", st)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

// TestContractPrioDequeueBatchKeepsStrictPriority fixes DequeueBatch on the
// strict-priority queue: one batch call returns band 0 packets before band 1
// regardless of arrival order, and the shared ECN threshold marks only the
// packets that leave while the queue count meets the threshold.
func TestContractPrioDequeueBatchKeepsStrictPriority(t *testing.T) {
	pool := pkt.NewPool(65535)
	reg := queue.NewRegistry()
	if err := shaper.RegisterPrio(reg); err != nil {
		t.Fatalf("shaper.RegisterPrio: %v", err)
	}
	qc := p64BatchConfig(t, shaper.PrioKind, 4, `      rate: "1000000"
      burst: "64kb"
      bands: "2"
      dscp: "46=0"
      default_band: "1"
      ecn_threshold: "2"
`)
	q := p64NewQueue(t, reg, qc, pool)
	t.Cleanup(func() { _ = q.Close() })

	// Arrival order is high, low, high, low; strict priority must emit
	// high, high, low, low.
	arrival := []struct {
		srcPort uint16
		payload string
		dscp    uint8
		ecn     uint8
	}{
		{43000, "h01", 46, 2},
		{43100, "l01", 10, 1},
		{43001, "h02", 46, 0},
		{43101, "l02", 34, 1},
	}
	for _, p := range arrival {
		if got := q.Enqueue(p64BatchUDP(t, pool, p.srcPort, p.payload, p.dscp, p.ecn, 1), 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue %s = %v, want ResultQueued", p.payload, got)
		}
	}

	dst := make([]*pkt.Buffer, 4)
	n := q.(queue.BatchDequeuer).DequeueBatch(dst, 4, 0)
	if n != 4 {
		t.Fatalf("DequeueBatch = %d, want 4", n)
	}
	// Counts at each dequeue are 4, 3, 2, 1 with ecn_threshold=2.
	wantOrder := []struct {
		payload string
		dscp    uint8
		ecn     uint8
	}{
		{"h01", 46, 3},
		{"h02", 46, 0},
		{"l01", 10, 3},
		{"l02", 34, 1},
	}
	for i, want := range wantOrder {
		if got := p60Payload(t, dst[i]); got != want.payload {
			t.Fatalf("batch order[%d] = %q, want %q", i, got, want.payload)
		}
		p64AssertBatchECN(t, i, dst[i], want.dscp, want.ecn)
		pool.Put(dst[i])
	}
	st := q.Stats()
	if st.Packets != 4 || st.Bytes != 124 || st.ECNMarks != 2 || st.Drops != 0 ||
		st.BacklogPackets != 0 || st.BacklogBytes != 0 || len(st.Reason) != 0 {
		t.Fatalf("prio stats = %+v, want 4 packets/124B/2 marks/0 backlog", st)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

// p60Payload extracts the UDP payload of an IPv4 packet.
func p60Payload(t *testing.T, b *pkt.Buffer) string {
	t.Helper()
	if b == nil {
		t.Fatal("packet is nil")
	}
	info, err := ip.Parse(b.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	return string(b.Bytes()[info.L4Off+8 : info.L4Off+info.L4Len])
}
