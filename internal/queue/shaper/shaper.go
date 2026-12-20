// Package shaper provides a bounded FIFO egress queue with a token-bucket
// rate limiter. It implements the queue.Discipline pull model: Dequeue only
// returns a packet when enough tokens have accumulated for the head packet,
// and NextDeadline tells the egress owner when to try again.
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

// Kind is the registry name of the shaping queue.
const Kind = "shaper"

// DefaultBurst is the token-bucket depth in bytes when Raw["burst"] is
// omitted. It is large enough for any single IP packet.
const DefaultBurst = 64 * 1024

const (
	// maxRateBits caps the configured rate at 1 Tbit/s so all token and
	// deadline arithmetic stays bounded.
	maxRateBits = 1_000_000_000_000
	// maxBurstBytes caps the bucket depth at 1 GiB.
	maxBurstBytes = 1 << 30

	// Tokens are tracked in millibits (1/1000 bit) so refill arithmetic is
	// exact integer math. One byte costs 8000 millibits.
	milliBitsPerByte = 8 * 1000
)

// Shaper is a bounded single-owner FIFO guarded by a token bucket. When the
// queue is full it drops the newest packet; when tokens are exhausted it
// holds the head packet until NextDeadline and drops nothing.
type Shaper struct {
	limit  int
	pool   *pkt.Pool
	ring   []*pkt.Buffer
	head   int
	count  int
	closed bool

	rateBits   uint64 // bits per second
	maxTokens  uint64 // bucket depth in millibits
	tokens     uint64
	lastRefill int64
	refillRem  uint64

	ecnThreshold  int
	dropThreshold int
	sampler       queue.DropSampler
	backlogBytes  int
	packets       uint64
	bytes         uint64
	drops         uint64
	ecnMarks      uint64
	reasons       map[string]uint64
}

var (
	_ queue.Discipline    = (*Shaper)(nil)
	_ queue.BatchDequeuer = (*Shaper)(nil)
)

// New returns a bounded shaping FIFO. Raw accepts:
//
//	rate          - required link rate in bits/s, integer with optional suffix
//	                (bit/s, bps, kbit, mbit, gbit, kbps, mbps, gbps, or k/m/g)
//	burst         - optional token-bucket depth in bytes, integer with optional
//	                suffix (b, kb/kib, mb/mib, gb/gib; binary multiples)
//	ecn_threshold - optional queued-packet threshold, 0..limit (default 0,
//	                disabled). When > 0 and the queue holds at least this many
//	                packets before a successful dequeue, ECT(0)/ECT(1)
//	                packets are marked CE.
//	drop_threshold - optional early-drop threshold, 0..limit (default 0,
//	                disabled). When > 0 and the queue already holds at least
//	                this many packets, Enqueue drops the new packet with
//	                ResultAQMDropped and the aqm_drop reason. A threshold
//	                equal to limit leaves the hard queue_full drop in effect.
//	drop_interval - optional AQM drop interval, 1..65535 (default 1). When
//	                drop_threshold is active, every drop_interval-th candidate
//	                packet is dropped and the others are admitted (allowing
//	                ECN marking on dequeue when ecn_threshold is also set).
//	                1 preserves the P60 hard-drop behavior.
//
// Unknown parameters, missing/invalid rate and invalid burst or threshold are
// rejected with queue.ErrInvalidConfig.
func New(cfg queue.Config) (*Shaper, error) {
	limit := cfg.Limit
	if limit == 0 {
		limit = queue.DefaultLimit
	}
	if limit < 0 {
		return nil, fmt.Errorf("%w: shaper limit %d must be >= 0", queue.ErrInvalidConfig, cfg.Limit)
	}
	params := make(map[string]string, len(cfg.Raw))
	for rawKey, rawVal := range cfg.Raw {
		key := strings.ToLower(strings.TrimSpace(rawKey))
		if key == "" {
			return nil, fmt.Errorf("%w: shaper raw parameter name must not be empty", queue.ErrInvalidConfig)
		}
		if _, dup := params[key]; dup {
			return nil, fmt.Errorf("%w: shaper duplicate raw parameter %q", queue.ErrInvalidConfig, key)
		}
		switch key {
		case "rate", "burst", "ecn_threshold", "drop_threshold", "drop_interval":
			params[key] = rawVal
		default:
			return nil, fmt.Errorf("%w: shaper unknown raw parameter %q (want rate, burst, ecn_threshold, drop_threshold or drop_interval)", queue.ErrInvalidConfig, rawKey)
		}
	}
	rateRaw, ok := params["rate"]
	if !ok {
		return nil, fmt.Errorf("%w: shaper requires raw rate", queue.ErrInvalidConfig)
	}
	rateBits, err := parseRateBits(rateRaw)
	if err != nil {
		return nil, fmt.Errorf("%w: shaper rate: %v", queue.ErrInvalidConfig, err)
	}
	burstBytes := uint64(DefaultBurst)
	if raw, ok := params["burst"]; ok {
		burstBytes, err = parseBurstBytes(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: shaper burst: %v", queue.ErrInvalidConfig, err)
		}
	}
	ecnThreshold := 0
	if raw, ok := params["ecn_threshold"]; ok {
		ecnThreshold, err = parseRawInt(raw, "ecn_threshold", 0, limit)
		if err != nil {
			return nil, fmt.Errorf("%w: shaper %v", queue.ErrInvalidConfig, err)
		}
	}
	dropThreshold := 0
	if raw, ok := params["drop_threshold"]; ok {
		dropThreshold, err = parseRawInt(raw, "drop_threshold", 0, limit)
		if err != nil {
			return nil, fmt.Errorf("%w: shaper %v", queue.ErrInvalidConfig, err)
		}
	}
	dropInterval := queue.DefaultDropInterval
	if raw, ok := params["drop_interval"]; ok {
		dropInterval, err = parseRawInt(raw, "drop_interval", queue.DefaultDropInterval, queue.MaxDropInterval)
		if err != nil {
			return nil, fmt.Errorf("%w: shaper %v", queue.ErrInvalidConfig, err)
		}
	}
	maxTokens := burstBytes * milliBitsPerByte
	return &Shaper{
		limit:         limit,
		pool:          cfg.Pool,
		ring:          make([]*pkt.Buffer, limit),
		rateBits:      rateBits,
		maxTokens:     maxTokens,
		tokens:        maxTokens,
		ecnThreshold:  ecnThreshold,
		dropThreshold: dropThreshold,
		sampler:       queue.NewDropSampler(dropInterval),
	}, nil
}

// Enqueue appends b if the queue has room and b fits inside the bucket. The
// queue always consumes b.
func (s *Shaper) Enqueue(b *pkt.Buffer, now int64) queue.Result {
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
	tail := (s.head + s.count) % s.limit
	s.ring[tail] = b
	s.count++
	s.packets++
	s.bytes += uint64(b.Len)
	s.backlogBytes += b.Len
	return queue.ResultQueued
}

// Dequeue returns the head packet when tokens cover its size, otherwise nil.
func (s *Shaper) Dequeue(now int64) *pkt.Buffer {
	if s.count == 0 {
		return nil
	}
	s.refill(now)
	b := s.ring[s.head]
	if s.tokens < milliBits(b.Len) {
		return nil
	}
	s.tokens -= milliBits(b.Len)
	if s.ecnThreshold > 0 && s.count >= s.ecnThreshold && markECN(b) {
		s.ecnMarks++
	}
	s.ring[s.head] = nil
	s.head = (s.head + 1) % s.limit
	s.count--
	s.backlogBytes -= b.Len
	return b
}

// NextDeadline reports when the currently blocked head packet will have
// enough tokens, or ok=false when the queue is empty or can send right now.
func (s *Shaper) NextDeadline(now int64) (int64, bool) {
	if s.count == 0 {
		return 0, false
	}
	s.refill(now)
	cost := milliBits(s.ring[s.head].Len)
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
func (s *Shaper) Stats() queue.Stats {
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

// Close discards every queued packet back to the pool, regardless of tokens,
// and rejects later enqueues with ResultClosed. Close is idempotent.
func (s *Shaper) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	for s.count > 0 {
		b := s.ring[s.head]
		s.ring[s.head] = nil
		s.head = (s.head + 1) % s.limit
		s.count--
		s.backlogBytes -= b.Len
		s.release(b)
	}
	s.backlogBytes = 0
	return nil
}

// DequeueBatch moves up to max currently sendable packets into dst[:n].
func (s *Shaper) DequeueBatch(dst []*pkt.Buffer, max int, now int64) int {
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

func (s *Shaper) refill(now int64) {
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
// carrying the sub-millibit remainder between calls so frequent polls do not
// lose precision. The result saturates instead of overflowing.
func (s *Shaper) refillTokens(elapsedNs uint64) uint64 {
	hi, lo := bits.Mul64(elapsedNs, s.rateBits)
	// millibits = elapsedNs * rateBits / 1e6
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

// ceilDivMul returns ceil(value * mul / den) for den > 0.
func ceilDivMul(value, mul, den uint64) uint64 {
	hi, lo := bits.Mul64(value, mul)
	if hi >= den {
		return math.MaxUint64
	}
	q, r := bits.Div64(hi, lo, den)
	if r != 0 && q != math.MaxUint64 {
		q++
	}
	return q
}

func milliBits(n int) uint64 {
	if n <= 0 {
		return 0
	}
	return uint64(n) * milliBitsPerByte
}

func (s *Shaper) recordDrop(reason string) {
	s.drops++
	if s.reasons == nil {
		s.reasons = make(map[string]uint64)
	}
	s.reasons[reason]++
}

func (s *Shaper) release(b *pkt.Buffer) {
	if b == nil {
		return
	}
	if s.pool != nil {
		s.pool.Put(b)
		return
	}
	b.Reset()
}

// NewFactory returns the queue.Factory for the shaping queue.
func NewFactory() queue.Factory { return factory{} }

// Register adds the shaping queue factory to r.
func Register(r queue.Registry) error {
	if r == nil {
		return fmt.Errorf("%w: nil registry", queue.ErrInvalidFactory)
	}
	return r.Register(NewFactory())
}

type factory struct{}

func (factory) Kind() string { return Kind }

func (factory) New(cfg queue.Config) (queue.Discipline, error) { return New(cfg) }

func parseRateBits(raw string) (uint64, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, fmt.Errorf("must not be empty")
	}
	type unit struct {
		suffix string
		mult   uint64
	}
	// Longest suffixes first so "mbit/s" is not consumed as "mbit"/"s".
	units := []unit{
		{"gbit/s", 1_000_000_000}, {"gbps", 1_000_000_000}, {"gbit", 1_000_000_000},
		{"mbit/s", 1_000_000}, {"mbps", 1_000_000}, {"mbit", 1_000_000},
		{"kbit/s", 1_000}, {"kbps", 1_000}, {"kbit", 1_000},
		{"bits/s", 1}, {"bit/s", 1}, {"bits", 1}, {"bit", 1}, {"bps", 1},
		{"g", 1_000_000_000}, {"m", 1_000_000}, {"k", 1_000},
	}
	mult := uint64(1)
	for _, u := range units {
		if strings.HasSuffix(s, u.suffix) {
			prefix := strings.TrimSpace(strings.TrimSuffix(s, u.suffix))
			if prefix == "" {
				return 0, fmt.Errorf("invalid rate %q", raw)
			}
			s = prefix
			mult = u.mult
			break
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid rate %q (want positive integer bits/s)", raw)
	}
	if n == 0 {
		return 0, fmt.Errorf("rate must be > 0")
	}
	if n > maxRateBits/mult {
		return 0, fmt.Errorf("rate %q exceeds maximum %d bits/s", raw, maxRateBits)
	}
	return n * mult, nil
}

func parseBurstBytes(raw string) (uint64, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, fmt.Errorf("must not be empty")
	}
	type unit struct {
		suffix string
		mult   uint64
	}
	units := []unit{
		{"gib", 1 << 30}, {"gb", 1 << 30}, {"g", 1 << 30},
		{"mib", 1 << 20}, {"mb", 1 << 20}, {"m", 1 << 20},
		{"kib", 1 << 10}, {"kb", 1 << 10}, {"k", 1 << 10},
		{"b", 1},
	}
	mult := uint64(1)
	for _, u := range units {
		if strings.HasSuffix(s, u.suffix) {
			prefix := strings.TrimSpace(strings.TrimSuffix(s, u.suffix))
			if prefix == "" {
				return 0, fmt.Errorf("invalid burst %q", raw)
			}
			s = prefix
			mult = u.mult
			break
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid burst %q (want positive integer bytes)", raw)
	}
	if n == 0 {
		return 0, fmt.Errorf("burst must be > 0")
	}
	if n > maxBurstBytes/mult {
		return 0, fmt.Errorf("burst %q exceeds maximum %d bytes", raw, maxBurstBytes)
	}
	return n * mult, nil
}
