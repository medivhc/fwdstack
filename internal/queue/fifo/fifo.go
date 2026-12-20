// Package fifo provides the default bounded FIFO queue.
package fifo

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

// Kind is the registry name of the FIFO queue.
const Kind = "fifo"

// FIFO is a bounded single-owner FIFO. When full it drops the newest packet
// and always consumes the buffer.
type FIFO struct {
	limit  int
	pool   *pkt.Pool
	ring   []*pkt.Buffer
	head   int
	count  int
	closed bool

	ecnThreshold  int
	dropThreshold int
	dropInterval  int
	dropCounter   uint64
	backlogBytes  int
	packets       uint64
	bytes         uint64
	drops         uint64
	ecnMarks      uint64
	reasons       map[string]uint64
}

var (
	_ queue.Discipline    = (*FIFO)(nil)
	_ queue.BatchDequeuer = (*FIFO)(nil)
)

// New returns a bounded FIFO. A zero Limit selects queue.DefaultLimit; a
// negative Limit is rejected. Raw accepts:
//
//	ecn_threshold  - optional queued-packet threshold, 0..limit (default 0,
//	                 disabled). When > 0 and the queue holds at least this
//	                 many packets before a successful dequeue, ECT(0) and
//	                 ECT(1) packets are marked CE.
//	drop_threshold - optional early-drop threshold, 0..limit (default 0,
//	                 disabled). When > 0 and the queue already holds at least
//	                 this many packets, Enqueue may drop the new packet with
//	                 ResultAQMDropped and the aqm_drop reason. A threshold
//	                 equal to limit leaves the hard queue_full drop in effect.
//	drop_interval  - optional AQM drop interval, 1..65535 (default 1). When
//	                 drop_threshold is active, every drop_interval-th candidate
//	                 packet is dropped and the others are admitted (allowing
//	                 ECN marking on dequeue when ecn_threshold is also set).
//	                 1 preserves the P61 hard-drop behavior.
//
// Unknown parameters, duplicate normalized keys, empty parameter names and
// invalid threshold values are rejected with queue.ErrInvalidConfig.
func New(cfg queue.Config) (*FIFO, error) {
	limit := cfg.Limit
	if limit == 0 {
		limit = queue.DefaultLimit
	}
	if limit < 0 {
		return nil, fmt.Errorf("%w: fifo limit %d must be >= 0", queue.ErrInvalidConfig, cfg.Limit)
	}
	params := make(map[string]string, len(cfg.Raw))
	for rawKey, rawVal := range cfg.Raw {
		key := strings.ToLower(strings.TrimSpace(rawKey))
		if key == "" {
			return nil, fmt.Errorf("%w: fifo raw parameter name must not be empty", queue.ErrInvalidConfig)
		}
		if _, dup := params[key]; dup {
			return nil, fmt.Errorf("%w: fifo duplicate raw parameter %q", queue.ErrInvalidConfig, key)
		}
		switch key {
		case "ecn_threshold", "drop_threshold", "drop_interval":
			params[key] = rawVal
		default:
			return nil, fmt.Errorf("%w: fifo unknown raw parameter %q (want ecn_threshold, drop_threshold or drop_interval)", queue.ErrInvalidConfig, rawKey)
		}
	}
	ecnThreshold := 0
	var err error
	if raw, ok := params["ecn_threshold"]; ok {
		ecnThreshold, err = parseRawInt(raw, "ecn_threshold", 0, limit)
		if err != nil {
			return nil, fmt.Errorf("%w: fifo %v", queue.ErrInvalidConfig, err)
		}
	}
	dropThreshold := 0
	if raw, ok := params["drop_threshold"]; ok {
		dropThreshold, err = parseRawInt(raw, "drop_threshold", 0, limit)
		if err != nil {
			return nil, fmt.Errorf("%w: fifo %v", queue.ErrInvalidConfig, err)
		}
	}
	dropInterval := 1
	if raw, ok := params["drop_interval"]; ok {
		dropInterval, err = parseRawInt(raw, "drop_interval", 1, 65535)
		if err != nil {
			return nil, fmt.Errorf("%w: fifo %v", queue.ErrInvalidConfig, err)
		}
	}
	return &FIFO{
		limit:         limit,
		pool:          cfg.Pool,
		ring:          make([]*pkt.Buffer, limit),
		ecnThreshold:  ecnThreshold,
		dropThreshold: dropThreshold,
		dropInterval:  dropInterval,
	}, nil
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

// Enqueue appends b; the queue always consumes b. It returns ResultQueued,
// ResultDropped when the queue is full or b is nil, ResultAQMDropped when a
// configured early-drop threshold is reached, or ResultClosed after Close.
// Rejected buffers are returned to the configured pool.
func (f *FIFO) Enqueue(b *pkt.Buffer, now int64) queue.Result {
	if f.closed {
		f.recordDrop("closed")
		f.release(b)
		return queue.ResultClosed
	}
	if b == nil {
		f.recordDrop("nil_buffer")
		return queue.ResultDropped
	}
	if f.count == f.limit {
		f.recordDrop("queue_full")
		f.release(b)
		return queue.ResultDropped
	}
	if f.dropThreshold > 0 && f.count >= f.dropThreshold {
		f.dropCounter++
		if f.dropInterval <= 1 || (f.dropCounter%uint64(f.dropInterval)) == 1 {
			f.recordDrop("aqm_drop")
			f.release(b)
			return queue.ResultAQMDropped
		}
		// AQM candidate admitted (drop_interval skips this packet); ECN
		// marking may still apply on dequeue when ecn_threshold is set.
	}
	tail := (f.head + f.count) % f.limit
	f.ring[tail] = b
	f.count++
	f.packets++
	f.bytes += uint64(b.Len)
	f.backlogBytes += b.Len
	return queue.ResultQueued
}

// Dequeue removes the head packet, or returns nil when empty or closed.
func (f *FIFO) Dequeue(now int64) *pkt.Buffer {
	if f.count == 0 {
		return nil
	}
	b := f.ring[f.head]
	if f.ecnThreshold > 0 && f.count >= f.ecnThreshold && queue.MarkECN(b) {
		f.ecnMarks++
	}
	f.ring[f.head] = nil
	f.head = (f.head + 1) % f.limit
	f.count--
	f.backlogBytes -= b.Len
	return b
}

// NextDeadline reports that FIFO needs no timer.
func (f *FIFO) NextDeadline(now int64) (int64, bool) {
	return 0, false
}

// Stats returns a queue snapshot. Packets and Bytes count accepted enqueues;
// Drops counts rejected enqueues and Reason breaks them down by cause.
func (f *FIFO) Stats() queue.Stats {
	s := queue.Stats{
		Packets:        f.packets,
		Bytes:          f.bytes,
		Drops:          f.drops,
		ECNMarks:       f.ecnMarks,
		BacklogPackets: f.count,
		BacklogBytes:   f.backlogBytes,
	}
	if len(f.reasons) > 0 {
		s.Reason = make(map[string]uint64, len(f.reasons))
		for k, v := range f.reasons {
			s.Reason[k] = v
		}
	}
	return s
}

// Close drains and discards every queued packet back to the pool without
// applying ECN marking, then rejects further enqueues with ResultClosed.
// Close is idempotent.
func (f *FIFO) Close() error {
	if f.closed {
		return nil
	}
	f.closed = true
	for f.count > 0 {
		b := f.ring[f.head]
		f.ring[f.head] = nil
		f.head = (f.head + 1) % f.limit
		f.count--
		f.backlogBytes -= b.Len
		f.release(b)
	}
	f.backlogBytes = 0
	return nil
}

// DequeueBatch moves up to max packets into dst[:n] (bounded by cap(dst)) and
// returns n. Pass a slice with enough capacity, for example batch[:0].
func (f *FIFO) DequeueBatch(dst []*pkt.Buffer, max int, now int64) int {
	if max <= 0 || f.count == 0 {
		return 0
	}
	n := max
	if n > f.count {
		n = f.count
	}
	if n > cap(dst) {
		n = cap(dst)
	}
	dst = dst[:n]
	for i := range dst {
		dst[i] = f.Dequeue(now)
	}
	return n
}

func (f *FIFO) recordDrop(reason string) {
	f.drops++
	if f.reasons == nil {
		f.reasons = make(map[string]uint64)
	}
	f.reasons[reason]++
}

func (f *FIFO) release(b *pkt.Buffer) {
	if b == nil {
		return
	}
	if f.pool != nil {
		f.pool.Put(b)
		return
	}
	b.Reset()
}

// NewFactory returns the queue.Factory for the FIFO implementation.
func NewFactory() queue.Factory { return factory{} }

// Register adds the FIFO factory to r.
func Register(r queue.Registry) error {
	if r == nil {
		return fmt.Errorf("%w: nil registry", queue.ErrInvalidFactory)
	}
	return r.Register(NewFactory())
}

type factory struct{}

func (factory) Kind() string { return Kind }

func (factory) New(cfg queue.Config) (queue.Discipline, error) { return New(cfg) }
