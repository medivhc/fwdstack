package shaper

import (
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

// FairKind is the registry name of the flow-fair shaping queue.
const FairKind = "fair"

const (
	// DefaultFairFlows bounds concurrently active flows when Raw["flows"] is
	// omitted.
	DefaultFairFlows = 256
	// MaxFairFlows is the largest accepted Raw["flows"] value.
	MaxFairFlows = 4096
	// DefaultFairQuantum is the DRR quantum in bytes when Raw["quantum"] is
	// omitted. It matches a typical Ethernet MTU so each flow can send one
	// full-sized packet per visit.
	DefaultFairQuantum = 1500
	// MaxFairQuantum is the largest accepted Raw["quantum"] value.
	MaxFairQuantum = 65535
)

// Fair is a bounded, flow-aware token-bucket shaping queue. Packets are
// classified into per-flow FIFOs by pkt.Buffer.Meta.FlowHash and scheduled
// with deficit round robin (DRR), so one bulk flow cannot starve the others,
// while a shared byte token bucket enforces the overall egress rate. Like the
// FIFO and Shaper queues it is single-owner and not safe for concurrent use.
type Fair struct {
	limit             int
	pool              *pkt.Pool
	maxFlows          int
	quantum           int
	flowLimit         int
	ecnThreshold      int
	flowECNThreshold  int
	dropThreshold     int
	flowDropThreshold int
	sampler           queue.DropSampler
	flowDropInterval  int
	closed            bool
	flows             map[uint32]*fairFlow
	active            *fairFlow
	count             int
	rateBits          uint64
	maxTokens         uint64
	tokens            uint64
	lastRefill        int64
	refillRem         uint64

	backlogBytes int
	packets      uint64
	bytes        uint64
	drops        uint64
	ecnMarks     uint64
	reasons      map[string]uint64
}

// fairFlow is one active flow in the DRR scheduler. Active flows form a
// circular doubly-linked list; packets are kept in arrival order.
type fairFlow struct {
	hash      uint32
	pkts      []*pkt.Buffer
	head      int
	count     int
	deficit   int64
	sampler   queue.DropSampler
	prev, nxt *fairFlow
}

var (
	_ queue.Discipline    = (*Fair)(nil)
	_ queue.BatchDequeuer = (*Fair)(nil)
)

// NewFair returns a flow-fair shaping queue. Raw accepts:
//
//	rate       - required overall rate in bits/s (same syntax as shaper)
//	burst      - optional token-bucket depth in bytes (default 64 KiB)
//	flows      - optional maximum concurrently active flows, 1..4096
//	             (default 256)
//	quantum    - optional DRR quantum in bytes, 1..65535 (default 1500)
//	flow_limit - optional per-flow queued packet cap, 0..limit (default 0,
//	             meaning only the queue-wide limit applies)
//	ecn_threshold - optional total queued-packet threshold, 0..limit
//	                (default 0, disabled). When > 0 and the shared queue
//	                holds at least this many packets before a successful
//	                dequeue, ECT(0)/ECT(1) packets are marked CE.
//	flow_ecn_threshold - optional selected-flow queued-packet threshold,
//	                     0..limit (default 0, disabled). When > 0 and the
//	                     DRR-selected flow holds at least this many packets,
//	                     ECT(0)/ECT(1) packets are marked CE.
//	drop_threshold - optional shared early-drop threshold, 0..limit
//	                (default 0, disabled). When > 0 and the shared queue
//	                already holds at least this many packets, a newly
//	                enqueued packet is dropped with ResultAQMDropped and the
//	                aqm_drop reason.
//	flow_drop_threshold - optional per-flow early-drop threshold, 0..limit
//	                     (default 0, disabled). When > 0 and the packet's
//	                     existing flow already holds at least this many
//	                     packets, the new packet is dropped with
//	                     ResultAQMDropped.
//	drop_interval - optional shared AQM drop interval, 1..65535 (default 1).
//	                When drop_threshold is active, every drop_interval-th
//	                shared candidate is dropped and the others are admitted.
//	                1 preserves the P60 hard-drop behavior.
//	flow_drop_interval - optional per-flow AQM drop interval, 1..65535
//	                     (default 1). Applies independently to each flow's
//	                     flow_drop_threshold candidates.
//
// Unknown parameters, missing/invalid rate and out-of-range values are
// rejected with queue.ErrInvalidConfig.
func NewFair(cfg queue.Config) (*Fair, error) {
	limit := cfg.Limit
	if limit == 0 {
		limit = queue.DefaultLimit
	}
	if limit < 0 {
		return nil, fmt.Errorf("%w: fair limit %d must be >= 0", queue.ErrInvalidConfig, cfg.Limit)
	}
	params := make(map[string]string, len(cfg.Raw))
	for rawKey, rawVal := range cfg.Raw {
		key := strings.ToLower(strings.TrimSpace(rawKey))
		if key == "" {
			return nil, fmt.Errorf("%w: fair raw parameter name must not be empty", queue.ErrInvalidConfig)
		}
		if _, dup := params[key]; dup {
			return nil, fmt.Errorf("%w: fair duplicate raw parameter %q", queue.ErrInvalidConfig, key)
		}
		switch key {
		case "rate", "burst", "flows", "quantum", "flow_limit", "ecn_threshold", "flow_ecn_threshold", "drop_threshold", "flow_drop_threshold", "drop_interval", "flow_drop_interval":
			params[key] = rawVal
		default:
			return nil, fmt.Errorf("%w: fair unknown raw parameter %q (want rate, burst, flows, quantum, flow_limit, ecn_threshold, flow_ecn_threshold, drop_threshold, flow_drop_threshold, drop_interval or flow_drop_interval)", queue.ErrInvalidConfig, rawKey)
		}
	}
	rateRaw, ok := params["rate"]
	if !ok {
		return nil, fmt.Errorf("%w: fair requires raw rate", queue.ErrInvalidConfig)
	}
	rateBits, err := parseRateBits(rateRaw)
	if err != nil {
		return nil, fmt.Errorf("%w: fair rate: %v", queue.ErrInvalidConfig, err)
	}
	burstBytes := uint64(DefaultBurst)
	if raw, ok := params["burst"]; ok {
		burstBytes, err = parseBurstBytes(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: fair burst: %v", queue.ErrInvalidConfig, err)
		}
	}
	maxFlows := DefaultFairFlows
	if raw, ok := params["flows"]; ok {
		maxFlows, err = parseRawInt(raw, "flows", 1, MaxFairFlows)
		if err != nil {
			return nil, fmt.Errorf("%w: fair %v", queue.ErrInvalidConfig, err)
		}
	}
	quantum := DefaultFairQuantum
	if raw, ok := params["quantum"]; ok {
		quantum, err = parseRawInt(raw, "quantum", 1, MaxFairQuantum)
		if err != nil {
			return nil, fmt.Errorf("%w: fair %v", queue.ErrInvalidConfig, err)
		}
	}
	flowLimit := 0
	if raw, ok := params["flow_limit"]; ok {
		flowLimit, err = parseRawInt(raw, "flow_limit", 0, limit)
		if err != nil {
			return nil, fmt.Errorf("%w: fair %v", queue.ErrInvalidConfig, err)
		}
	}
	ecnThreshold := 0
	if raw, ok := params["ecn_threshold"]; ok {
		ecnThreshold, err = parseRawInt(raw, "ecn_threshold", 0, limit)
		if err != nil {
			return nil, fmt.Errorf("%w: fair %v", queue.ErrInvalidConfig, err)
		}
	}
	flowECNThreshold := 0
	if raw, ok := params["flow_ecn_threshold"]; ok {
		flowECNThreshold, err = parseRawInt(raw, "flow_ecn_threshold", 0, limit)
		if err != nil {
			return nil, fmt.Errorf("%w: fair %v", queue.ErrInvalidConfig, err)
		}
	}
	dropThreshold := 0
	if raw, ok := params["drop_threshold"]; ok {
		dropThreshold, err = parseRawInt(raw, "drop_threshold", 0, limit)
		if err != nil {
			return nil, fmt.Errorf("%w: fair %v", queue.ErrInvalidConfig, err)
		}
	}
	flowDropThreshold := 0
	if raw, ok := params["flow_drop_threshold"]; ok {
		flowDropThreshold, err = parseRawInt(raw, "flow_drop_threshold", 0, limit)
		if err != nil {
			return nil, fmt.Errorf("%w: fair %v", queue.ErrInvalidConfig, err)
		}
	}
	dropInterval := queue.DefaultDropInterval
	if raw, ok := params["drop_interval"]; ok {
		dropInterval, err = parseRawInt(raw, "drop_interval", queue.DefaultDropInterval, queue.MaxDropInterval)
		if err != nil {
			return nil, fmt.Errorf("%w: fair %v", queue.ErrInvalidConfig, err)
		}
	}
	flowDropInterval := queue.DefaultDropInterval
	if raw, ok := params["flow_drop_interval"]; ok {
		flowDropInterval, err = parseRawInt(raw, "flow_drop_interval", queue.DefaultDropInterval, queue.MaxDropInterval)
		if err != nil {
			return nil, fmt.Errorf("%w: fair %v", queue.ErrInvalidConfig, err)
		}
	}
	maxTokens := burstBytes * milliBitsPerByte
	return &Fair{
		limit:             limit,
		pool:              cfg.Pool,
		maxFlows:          maxFlows,
		quantum:           quantum,
		flowLimit:         flowLimit,
		ecnThreshold:      ecnThreshold,
		flowECNThreshold:  flowECNThreshold,
		dropThreshold:     dropThreshold,
		flowDropThreshold: flowDropThreshold,
		sampler:           queue.NewDropSampler(dropInterval),
		flowDropInterval:  flowDropInterval,
		flows:             make(map[uint32]*fairFlow),
		rateBits:          rateBits,
		maxTokens:         maxTokens,
		tokens:            maxTokens,
	}, nil
}

// Enqueue appends b to its flow FIFO when the queue has room, the packet fits
// the bucket, the flow table accepts the flow and the per-flow limit allows
// it. The queue always consumes b.
func (s *Fair) Enqueue(b *pkt.Buffer, now int64) queue.Result {
	if s.closed {
		s.recordDrop("closed")
		s.release(b)
		return queue.ResultClosed
	}
	if b == nil {
		s.recordDrop("nil_buffer")
		return queue.ResultDropped
	}
	if s.count == s.limit {
		s.recordDrop("queue_full")
		s.release(b)
		return queue.ResultDropped
	}
	if cost := milliBits(b.Len); cost > s.maxTokens {
		s.recordDrop("exceeds_burst")
		s.release(b)
		return queue.ResultDropped
	}
	if s.dropThreshold > 0 && s.count >= s.dropThreshold && s.sampler.Drop() {
		s.recordDrop("aqm_drop")
		s.release(b)
		return queue.ResultAQMDropped
	}
	f := s.flows[b.Meta.FlowHash]
	if f == nil {
		if len(s.flows) >= s.maxFlows {
			s.recordDrop("flow_table_full")
			s.release(b)
			return queue.ResultDropped
		}
		f = &fairFlow{hash: b.Meta.FlowHash, sampler: queue.NewDropSampler(s.flowDropInterval)}
		s.flows[f.hash] = f
		s.linkFlow(f)
	} else if s.flowLimit > 0 && f.count >= s.flowLimit {
		s.recordDrop("flow_full")
		s.release(b)
		return queue.ResultDropped
	} else if s.flowDropThreshold > 0 && f.count >= s.flowDropThreshold && f.sampler.Drop() {
		s.recordDrop("aqm_drop")
		s.release(b)
		return queue.ResultAQMDropped
	}
	f.pkts = append(f.pkts, b)
	f.count++
	s.count++
	s.packets++
	s.bytes += uint64(b.Len)
	s.backlogBytes += b.Len
	return queue.ResultQueued
}

// Dequeue returns the next DRR-scheduled packet when the shared token bucket
// covers it, otherwise nil. Per-flow and round-robin state are preserved
// across token stalls.
func (s *Fair) Dequeue(now int64) *pkt.Buffer {
	if s.count == 0 {
		return nil
	}
	s.refill(now)
	f := s.candidate()
	if f == nil {
		return nil
	}
	b := f.pkts[f.head]
	cost := milliBits(b.Len)
	if s.tokens < cost {
		return nil
	}
	s.tokens -= cost
	if s.shouldMarkECN(f) && markECN(b) {
		s.ecnMarks++
	}
	return s.popFlowHead(f)
}

// shouldMarkECN reports whether the packet selected for a successful dequeue
// is over the shared queue threshold or over the selected flow's threshold.
// Both thresholds count queued packets including the packet about to leave.
func (s *Fair) shouldMarkECN(f *fairFlow) bool {
	return (s.ecnThreshold > 0 && s.count >= s.ecnThreshold) ||
		(s.flowECNThreshold > 0 && f.count >= s.flowECNThreshold)
}

// NextDeadline reports when the DRR-selected head packet will have enough
// tokens, or ok=false when the queue is empty or can send now.
func (s *Fair) NextDeadline(now int64) (int64, bool) {
	if s.count == 0 {
		return 0, false
	}
	s.refill(now)
	f := s.candidate()
	if f == nil {
		return 0, false
	}
	cost := milliBits(f.pkts[f.head].Len)
	if s.tokens >= cost {
		return 0, false
	}
	delay := ceilDivMul(cost-s.tokens, 1_000_000, s.rateBits)
	if delay > math.MaxInt64 {
		return math.MaxInt64, true
	}
	deadline := now + int64(delay)
	if deadline < now {
		deadline = math.MaxInt64
	}
	return deadline, true
}

// Stats returns an owner-serialized snapshot. Packets and Bytes count
// accepted enqueues; Drops breaks rejected enqueues down by Reason.
func (s *Fair) Stats() queue.Stats {
	st := queue.Stats{
		Packets:        s.packets,
		Bytes:          s.bytes,
		Drops:          s.drops,
		ECNMarks:       s.ecnMarks,
		BacklogPackets: s.count,
		BacklogBytes:   s.backlogBytes,
	}
	if len(s.reasons) > 0 {
		st.Reason = make(map[string]uint64, len(s.reasons))
		for k, v := range s.reasons {
			st.Reason[k] = v
		}
	}
	return st
}

// Close discards every queued packet from every flow back to the pool,
// regardless of tokens, and rejects later enqueues with ResultClosed. Close
// is idempotent.
func (s *Fair) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	for _, f := range s.flows {
		for i := f.head; i < len(f.pkts); i++ {
			if b := f.pkts[i]; b != nil {
				s.release(b)
			}
			f.pkts[i] = nil
		}
		f.pkts = nil
		f.count = 0
		f.head = 0
		f.prev = nil
		f.nxt = nil
	}
	s.flows = nil
	s.active = nil
	s.count = 0
	s.backlogBytes = 0
	return nil
}

// DequeueBatch moves up to max currently sendable packets into dst[:n].
func (s *Fair) DequeueBatch(dst []*pkt.Buffer, max int, now int64) int {
	if max <= 0 || s.count == 0 {
		return 0
	}
	n := max
	if n > s.count {
		n = s.count
	}
	if n > cap(dst) {
		n = cap(dst)
	}
	dst = dst[:n]
	written := 0
	for i := 0; i < n; i++ {
		b := s.Dequeue(now)
		if b == nil {
			break
		}
		dst[i] = b
		written++
	}
	return written
}

// candidate advances the DRR cursor until a flow has enough deficit for its
// head packet and returns it. The selected flow stays at s.active, so calling
// candidate again without a dequeue is idempotent and NextDeadline does not
// disturb scheduling state.
func (s *Fair) candidate() *fairFlow {
	f := s.active
	if f == nil {
		return nil
	}
	for {
		need := int64(f.pkts[f.head].Len)
		if f.deficit >= need {
			s.active = f
			return f
		}
		f.deficit += int64(s.quantum)
		if f.deficit >= need {
			s.active = f
			return f
		}
		f = f.nxt
	}
}

// popFlowHead removes the head packet of f, updates the active flow ring and
// advances the DRR cursor according to the flow's remaining deficit.
func (s *Fair) popFlowHead(f *fairFlow) *pkt.Buffer {
	b := f.pkts[f.head]
	s.count--
	s.backlogBytes -= b.Len
	f.pkts[f.head] = nil
	f.head++
	f.count--
	if f.count == 0 {
		// Release the flow slot so a later packet can start a fresh flow.
		f.pkts = nil
		f.head = 0
		f.deficit = 0
		s.unlinkFlow(f)
		delete(s.flows, f.hash)
		return b
	}
	if f.head >= 64 && f.head*2 >= len(f.pkts) {
		remaining := f.count
		copy(f.pkts[:remaining], f.pkts[f.head:])
		for i := remaining; i < len(f.pkts); i++ {
			f.pkts[i] = nil
		}
		f.pkts = f.pkts[:remaining]
		f.head = 0
	}
	f.deficit -= int64(b.Len)
	if f.deficit < 0 {
		f.deficit = 0
	}
	if f.deficit >= int64(f.pkts[f.head].Len) {
		s.active = f
	} else {
		s.active = f.nxt
	}
	return b
}

func (s *Fair) linkFlow(f *fairFlow) {
	if s.active == nil {
		f.prev, f.nxt = f, f
		s.active = f
		return
	}
	tail := s.active.prev
	tail.nxt = f
	f.prev = tail
	f.nxt = s.active
	s.active.prev = f
}

func (s *Fair) unlinkFlow(f *fairFlow) {
	if s.active == nil {
		return
	}
	if f.nxt == f {
		s.active = nil
	} else {
		f.prev.nxt = f.nxt
		f.nxt.prev = f.prev
		if s.active == f {
			s.active = f.nxt
		}
	}
	f.prev, f.nxt = nil, nil
}

func (s *Fair) refill(now int64) {
	if now <= s.lastRefill {
		return
	}
	elapsed := uint64(now - s.lastRefill)
	s.lastRefill = now
	if s.tokens >= s.maxTokens {
		s.refillRem = 0
		return
	}
	add := s.refillTokens(elapsed)
	if add >= s.maxTokens-s.tokens {
		s.tokens = s.maxTokens
		s.refillRem = 0
		return
	}
	s.tokens += add
}

// refillTokens converts elapsed nanoseconds at rate bits/s into millibits,
// carrying the sub-millibit remainder across calls. It saturates instead of
// overflowing.
func (s *Fair) refillTokens(elapsedNs uint64) uint64 {
	hi, lo := bits.Mul64(elapsedNs, s.rateBits)
	const divisor = 1_000_000
	lo, carry := bits.Add64(lo, s.refillRem, 0)
	if carry != 0 {
		hi++
		if hi == 0 {
			s.refillRem = 0
			return math.MaxUint64
		}
	}
	if hi >= divisor {
		s.refillRem = 0
		return math.MaxUint64
	}
	q, r := bits.Div64(hi, lo, divisor)
	s.refillRem = r
	return q
}

func (s *Fair) recordDrop(reason string) {
	s.drops++
	if s.reasons == nil {
		s.reasons = make(map[string]uint64)
	}
	s.reasons[reason]++
}

func (s *Fair) release(b *pkt.Buffer) {
	if b == nil {
		return
	}
	if s.pool != nil {
		s.pool.Put(b)
		return
	}
	b.Reset()
}

func parseRawInt(raw, name string, min, max int) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q (want integer)", name, raw)
	}
	if n < min || n > max {
		return 0, fmt.Errorf("%s %d out of range %d..%d", name, n, min, max)
	}
	return n, nil
}

// NewFairFactory returns the queue.Factory for the flow-fair shaping queue.
func NewFairFactory() queue.Factory { return fairFactory{} }

// RegisterFair adds the flow-fair shaping queue factory to r.
func RegisterFair(r queue.Registry) error {
	if r == nil {
		return fmt.Errorf("%w: nil registry", queue.ErrInvalidFactory)
	}
	return r.Register(NewFairFactory())
}

type fairFactory struct{}

func (fairFactory) Kind() string { return FairKind }

func (fairFactory) New(cfg queue.Config) (queue.Discipline, error) { return NewFair(cfg) }
