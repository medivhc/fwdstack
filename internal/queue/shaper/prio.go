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

// PrioKind is the registry name of the multi-band strict-priority shaping
// queue.
const PrioKind = "prio"

const (
	// DefaultPrioBands is the number of priority bands when Raw["bands"] is
	// omitted. Band 0 is the highest priority.
	DefaultPrioBands = 4
	// MaxPrioBands is the largest accepted Raw["bands"] value.
	MaxPrioBands = 8
	// MaxDSCP is the largest 6-bit Differentiated Services Code Point.
	MaxDSCP = 63
)

// Prio is a bounded multi-band egress queue with strict priority between
// bands and a shared byte token bucket. Packets are classified by their
// DSCP annotation (pkt.Buffer.Meta.DSCP) into bands 0..bands-1, where lower
// band numbers have strictly higher priority; within a band packets stay in
// FIFO order. Like the FIFO, Shaper and Fair queues it is single-owner and not
// safe for concurrent use.
type Prio struct {
	limit         int
	pool          *pkt.Pool
	bands         []prioBand
	bandOf        [MaxDSCP + 1]int
	defaultBand   int
	ecnThreshold  int
	dropThreshold int
	sampler       queue.DropSampler
	closed        bool

	count        int
	backlogBytes int

	rateBits   uint64
	maxTokens  uint64
	tokens     uint64
	lastRefill int64
	refillRem  uint64

	packets  uint64
	bytes    uint64
	drops    uint64
	ecnMarks uint64
	reasons  map[string]uint64
}

type prioBand struct {
	pkts  []*pkt.Buffer
	head  int
	count int
}

var (
	_ queue.Discipline    = (*Prio)(nil)
	_ queue.BatchDequeuer = (*Prio)(nil)
)

// NewPrio returns a multi-band strict-priority shaping queue. Raw accepts:
//
//	rate         - required overall rate in bits/s (same syntax as shaper)
//	burst        - optional token-bucket depth in bytes (default 64 KiB)
//	bands        - optional number of priority bands, 1..8 (default 4),
//	               with band 0 highest priority
//	dscp          - optional comma-separated DSCP-to-band map such as
//	                "46=0,34=1,8=2" (DSCP 0..63, band 0..bands-1)
//	default_band  - optional band for unlisted DSCP values, 0..bands-1
//	                (default bands-1, the lowest priority)
//	ecn_threshold - optional total queued-packet threshold, 0..limit
//	                (default 0, disabled). When > 0 and the shared queue
//	                holds at least this many packets, dequeued ECT(0)/ECT(1)
//	                packets are marked CE in the IP header (and IPv4
//	                checksum) before being returned.
//	drop_threshold - optional shared early-drop threshold, 0..limit
//	                (default 0, disabled). When > 0 and the shared queue
//	                already holds at least this many packets, Enqueue drops
//	                the new packet with ResultAQMDropped and the aqm_drop
//	                reason. A threshold equal to limit leaves the hard
//	                queue_full drop in effect.
//	drop_interval - optional AQM drop interval, 1..65535 (default 1). When
//	                drop_threshold is active, every drop_interval-th candidate
//	                packet is dropped and the others are admitted (allowing
//	                ECN marking on dequeue when ecn_threshold is also set).
//	                1 preserves the P60 hard-drop behavior.
//
// Unknown parameters, missing/invalid rate and invalid values are rejected
// with queue.ErrInvalidConfig.
func NewPrio(cfg queue.Config) (*Prio, error) {
	limit := cfg.Limit
	if limit == 0 {
		limit = queue.DefaultLimit
	}
	if limit < 0 {
		return nil, fmt.Errorf("%w: prio limit %d must be >= 0", queue.ErrInvalidConfig, cfg.Limit)
	}
	params := make(map[string]string, len(cfg.Raw))
	for rawKey, rawVal := range cfg.Raw {
		key := strings.ToLower(strings.TrimSpace(rawKey))
		if key == "" {
			return nil, fmt.Errorf("%w: prio raw parameter name must not be empty", queue.ErrInvalidConfig)
		}
		if _, dup := params[key]; dup {
			return nil, fmt.Errorf("%w: prio duplicate raw parameter %q", queue.ErrInvalidConfig, key)
		}
		switch key {
		case "rate", "burst", "bands", "dscp", "default_band", "ecn_threshold", "drop_threshold", "drop_interval":
			params[key] = rawVal
		default:
			return nil, fmt.Errorf("%w: prio unknown raw parameter %q (want rate, burst, bands, dscp, default_band, ecn_threshold, drop_threshold or drop_interval)", queue.ErrInvalidConfig, rawKey)
		}
	}
	rateRaw, ok := params["rate"]
	if !ok {
		return nil, fmt.Errorf("%w: prio requires raw rate", queue.ErrInvalidConfig)
	}
	rateBits, err := parseRateBits(rateRaw)
	if err != nil {
		return nil, fmt.Errorf("%w: prio rate: %v", queue.ErrInvalidConfig, err)
	}
	burstBytes := uint64(DefaultBurst)
	if raw, ok := params["burst"]; ok {
		burstBytes, err = parseBurstBytes(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: prio burst: %v", queue.ErrInvalidConfig, err)
		}
	}
	bandCount := DefaultPrioBands
	if raw, ok := params["bands"]; ok {
		bandCount, err = parseRawInt(raw, "bands", 1, MaxPrioBands)
		if err != nil {
			return nil, fmt.Errorf("%w: prio %v", queue.ErrInvalidConfig, err)
		}
	}
	defaultBand := bandCount - 1
	if raw, ok := params["default_band"]; ok {
		defaultBand, err = parseRawInt(raw, "default_band", 0, bandCount-1)
		if err != nil {
			return nil, fmt.Errorf("%w: prio %v", queue.ErrInvalidConfig, err)
		}
	}
	bandOf := [MaxDSCP + 1]int{}
	for i := range bandOf {
		bandOf[i] = defaultBand
	}
	if raw, ok := params["dscp"]; ok {
		if err := parsePrioDSCP(raw, bandOf[:], bandCount); err != nil {
			return nil, fmt.Errorf("%w: prio dscp: %v", queue.ErrInvalidConfig, err)
		}
	}
	ecnThreshold := 0
	if raw, ok := params["ecn_threshold"]; ok {
		ecnThreshold, err = parseRawInt(raw, "ecn_threshold", 0, limit)
		if err != nil {
			return nil, fmt.Errorf("%w: prio %v", queue.ErrInvalidConfig, err)
		}
	}
	dropThreshold := 0
	if raw, ok := params["drop_threshold"]; ok {
		dropThreshold, err = parseRawInt(raw, "drop_threshold", 0, limit)
		if err != nil {
			return nil, fmt.Errorf("%w: prio %v", queue.ErrInvalidConfig, err)
		}
	}
	dropInterval := queue.DefaultDropInterval
	if raw, ok := params["drop_interval"]; ok {
		dropInterval, err = parseRawInt(raw, "drop_interval", queue.DefaultDropInterval, queue.MaxDropInterval)
		if err != nil {
			return nil, fmt.Errorf("%w: prio %v", queue.ErrInvalidConfig, err)
		}
	}
	maxTokens := burstBytes * milliBitsPerByte
	return &Prio{
		limit:         limit,
		pool:          cfg.Pool,
		bands:         make([]prioBand, bandCount),
		bandOf:        bandOf,
		defaultBand:   defaultBand,
		ecnThreshold:  ecnThreshold,
		dropThreshold: dropThreshold,
		sampler:       queue.NewDropSampler(dropInterval),
		rateBits:      rateBits,
		maxTokens:     maxTokens,
		tokens:        maxTokens,
	}, nil
}

func parsePrioDSCP(raw string, bandOf []int, bandCount int) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("mapping must not be empty")
	}
	seen := make(map[int]bool)
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return fmt.Errorf("empty mapping entry in %q", raw)
		}
		parts := strings.SplitN(entry, "=", 2)
		if len(parts) != 2 {
			return fmt.Errorf("invalid mapping %q (want dscp=band)", entry)
		}
		dscpRaw := strings.TrimSpace(parts[0])
		bandRaw := strings.TrimSpace(parts[1])
		dscp, err := strconv.Atoi(dscpRaw)
		if err != nil || dscp < 0 || dscp > MaxDSCP {
			return fmt.Errorf("invalid dscp %q (want 0..%d)", dscpRaw, MaxDSCP)
		}
		band, err := strconv.Atoi(bandRaw)
		if err != nil || band < 0 || band >= bandCount {
			return fmt.Errorf("invalid band %q for dscp %d (want 0..%d)", bandRaw, dscp, bandCount-1)
		}
		if seen[dscp] {
			return fmt.Errorf("duplicate dscp %d", dscp)
		}
		seen[dscp] = true
		bandOf[dscp] = band
	}
	return nil
}

func (s *Prio) bandFor(dscp uint8) int {
	if int(dscp) >= len(s.bandOf) {
		return s.defaultBand
	}
	return s.bandOf[dscp]
}

// Enqueue appends b to the FIFO of its DSCP-selected band when the shared
// queue has room and the packet fits the bucket. The queue always consumes b.
func (s *Prio) Enqueue(b *pkt.Buffer, now int64) queue.Result {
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
	pb := &s.bands[s.bandFor(b.Meta.DSCP)]
	pb.pkts = append(pb.pkts, b)
	pb.count++
	s.count++
	s.packets++
	s.bytes += uint64(b.Len)
	s.backlogBytes += b.Len
	return queue.ResultQueued
}

// Dequeue returns the head packet of the highest-priority non-empty band when
// the shared token bucket covers it, otherwise nil. Lower-priority bands never
// bypass a blocked higher-priority head packet.
func (s *Prio) Dequeue(now int64) *pkt.Buffer {
	if s.count == 0 {
		return nil
	}
	s.refill(now)
	pb := s.headBand()
	if pb == nil {
		return nil
	}
	b := pb.pkts[pb.head]
	if s.tokens < milliBits(b.Len) {
		return nil
	}
	s.tokens -= milliBits(b.Len)
	if s.ecnThreshold > 0 && s.count >= s.ecnThreshold && markECN(b) {
		s.ecnMarks++
	}
	s.popHead(pb)
	return b
}

// NextDeadline reports when the selected highest-priority head packet will
// have enough tokens, or ok=false when the queue is empty or can send now.
func (s *Prio) NextDeadline(now int64) (int64, bool) {
	if s.count == 0 {
		return 0, false
	}
	s.refill(now)
	pb := s.headBand()
	if pb == nil {
		return 0, false
	}
	cost := milliBits(pb.pkts[pb.head].Len)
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

// Stats returns an owner-serialized snapshot across all bands.
func (s *Prio) Stats() queue.Stats {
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

// Close discards every queued packet from every band back to the pool,
// regardless of tokens, and rejects later enqueues with ResultClosed. Close
// is idempotent.
func (s *Prio) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	for i := range s.bands {
		pb := &s.bands[i]
		for j := pb.head; j < len(pb.pkts); j++ {
			if b := pb.pkts[j]; b != nil {
				s.release(b)
			}
			pb.pkts[j] = nil
		}
		pb.pkts = nil
		pb.head = 0
		pb.count = 0
	}
	s.count = 0
	s.backlogBytes = 0
	return nil
}

// DequeueBatch moves up to max currently sendable packets into dst[:n] in
// strict-priority/FIFO order.
func (s *Prio) DequeueBatch(dst []*pkt.Buffer, max int, now int64) int {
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

func (s *Prio) headBand() *prioBand {
	for i := range s.bands {
		if s.bands[i].count > 0 {
			return &s.bands[i]
		}
	}
	return nil
}

func (s *Prio) popHead(pb *prioBand) {
	b := pb.pkts[pb.head]
	s.count--
	pb.count--
	s.backlogBytes -= b.Len
	pb.pkts[pb.head] = nil
	pb.head++
	if pb.count == 0 {
		pb.pkts = nil
		pb.head = 0
		return
	}
	if pb.head >= 64 && pb.head*2 >= len(pb.pkts) {
		remaining := pb.count
		copy(pb.pkts[:remaining], pb.pkts[pb.head:])
		for i := remaining; i < len(pb.pkts); i++ {
			pb.pkts[i] = nil
		}
		pb.pkts = pb.pkts[:remaining]
		pb.head = 0
	}
}

func (s *Prio) refill(now int64) {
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

func (s *Prio) refillTokens(elapsedNs uint64) uint64 {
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

func (s *Prio) recordDrop(reason string) {
	s.drops++
	if s.reasons == nil {
		s.reasons = make(map[string]uint64)
	}
	s.reasons[reason]++
}

func (s *Prio) release(b *pkt.Buffer) {
	if b == nil {
		return
	}
	if s.pool != nil {
		s.pool.Put(b)
		return
	}
	b.Reset()
}

// NewPrioFactory returns the queue.Factory for the multi-band strict-priority
// shaping queue.
func NewPrioFactory() queue.Factory { return prioFactory{} }

// RegisterPrio adds the multi-band strict-priority shaping queue factory to r.
func RegisterPrio(r queue.Registry) error {
	if r == nil {
		return fmt.Errorf("%w: nil registry", queue.ErrInvalidFactory)
	}
	return r.Register(NewPrioFactory())
}

type prioFactory struct{}

func (prioFactory) Kind() string { return PrioKind }

func (prioFactory) New(cfg queue.Config) (queue.Discipline, error) { return NewPrio(cfg) }
