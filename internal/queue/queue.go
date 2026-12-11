// Package queue defines the pluggable egress queue interface.
package queue

import (
	"time"

	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/pkt"
)

// Result is the outcome of an enqueue.
type Result uint8

const (
	ResultQueued Result = iota
	ResultDropped
	ResultClosed
)

// Stats is a queue snapshot.
type Stats struct {
	Packets, Bytes, Drops, ECNMarks uint64
	BacklogPackets, BacklogBytes    int
	DelayP50, DelayP99              time.Duration
	Reason                          map[string]uint64
}

// Discipline is a non-concurrent-safe egress queue. Enqueue, Dequeue and
// NextDeadline must be called serially by the same owner.
type Discipline interface {
	// Enqueue always consumes b, including on drop or close.
	Enqueue(b *pkt.Buffer, now int64) Result
	// Dequeue returns nil when no packet is currently sendable.
	Dequeue(now int64) *pkt.Buffer
	// NextDeadline returns the next absolute monotonic deadline, if any.
	NextDeadline(now int64) (deadline int64, ok bool)
	Stats() Stats
	Close() error
}

// BatchDequeuer is an optional batch dequeue optimization.
type BatchDequeuer interface {
	DequeueBatch(dst []*pkt.Buffer, max int, now int64) int
}

// Config selects and configures a queue implementation.
type Config struct {
	Kind  string // "fifo" | "tuncake" | ...
	Limit int    // hard packet limit
	Raw   map[string]string
}

// Factory creates queue disciplines of one kind.
type Factory interface {
	Kind() string
	New(cfg Config) (Discipline, error)
}

// Registry resolves a queue kind to a factory.
type Registry interface {
	Register(Factory) error
	New(cfg Config) (Discipline, error)
}

// registry is the default queue registry.
type registry struct{}

// NewRegistry returns an empty queue registry.
func NewRegistry() Registry { return &registry{} }

// Register adds a factory to the registry.
func (r *registry) Register(f Factory) error { return errs.ErrNotImplemented }

// New constructs a queue by kind.
func (r *registry) New(cfg Config) (Discipline, error) {
	return nil, errs.ErrNotImplemented
}
