// Package fifo provides the default bounded FIFO queue.
package fifo

import (
	"fmt"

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

	backlogBytes int
	packets      uint64
	bytes        uint64
	drops        uint64
	reasons      map[string]uint64
}

var (
	_ queue.Discipline    = (*FIFO)(nil)
	_ queue.BatchDequeuer = (*FIFO)(nil)
)

// New returns a bounded FIFO. A zero Limit selects queue.DefaultLimit; a
// negative Limit is rejected.
func New(cfg queue.Config) (*FIFO, error) {
	limit := cfg.Limit
	if limit == 0 {
		limit = queue.DefaultLimit
	}
	if limit < 0 {
		return nil, fmt.Errorf("%w: fifo limit %d must be >= 0", queue.ErrInvalidConfig, cfg.Limit)
	}
	return &FIFO{
		limit: limit,
		pool:  cfg.Pool,
		ring:  make([]*pkt.Buffer, limit),
	}, nil
}

// Enqueue appends b; the queue always consumes b. It returns ResultQueued,
// ResultDropped when the queue is full or b is nil, or ResultClosed after
// Close. Rejected buffers are returned to the configured pool.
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

// Close drains and discards every queued packet back to the pool, then
// rejects further enqueues with ResultClosed. Close is idempotent.
func (f *FIFO) Close() error {
	if f.closed {
		return nil
	}
	f.closed = true
	for f.count > 0 {
		f.release(f.Dequeue(0))
	}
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
