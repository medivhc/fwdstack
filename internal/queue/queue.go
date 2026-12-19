// Package queue defines the pluggable egress queue interface and registry.
package queue

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/medivhc/fwdstack/internal/pkt"
)

// DefaultLimit is the packet limit used when Config.Limit is zero.
const DefaultLimit = 10240

// Result is the outcome of an enqueue.
type Result uint8

const (
	ResultQueued Result = iota
	ResultDropped
	ResultClosed
	// ResultAQMDropped reports an early drop at a configured AQM
	// (active queue management) threshold. The packet was consumed and
	// released exactly like ResultDropped, but the drop is attributable to
	// queue occupancy rather than the hard packet limit.
	ResultAQMDropped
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
	// DequeueBatch moves up to max packets into the backing array of dst and
	// returns how many were written to dst[:n]. Ordering matches Dequeue.
	DequeueBatch(dst []*pkt.Buffer, max int, now int64) int
}

// Config selects and configures a queue implementation.
type Config struct {
	Kind  string // "fifo" | "tuncake" | ...
	Limit int    // hard packet limit; zero means DefaultLimit
	Raw   map[string]string
	// Pool receives buffers dropped by a full/closed queue or discarded on
	// Close. Nil disables recycling; those buffers are reset and left to GC.
	Pool *pkt.Pool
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

var (
	// ErrInvalidFactory reports a nil factory or an empty kind.
	ErrInvalidFactory = errors.New("queue: invalid factory")
	// ErrDuplicateKind reports a kind registered more than once.
	ErrDuplicateKind = errors.New("queue: duplicate kind")
	// ErrUnknownKind reports a kind with no registered factory.
	ErrUnknownKind = errors.New("queue: unknown kind")
	// ErrInvalidConfig reports a queue configuration a factory cannot accept.
	ErrInvalidConfig = errors.New("queue: invalid config")
)

// registry is the default queue registry.
type registry struct {
	mu        sync.RWMutex
	factories map[string]Factory
}

// NewRegistry returns an empty queue registry.
func NewRegistry() Registry { return &registry{factories: make(map[string]Factory)} }

func normalizeKind(kind string) string {
	return strings.ToLower(strings.TrimSpace(kind))
}

// Register adds a factory to the registry. Kind names are matched
// case-insensitively with surrounding whitespace trimmed.
func (r *registry) Register(f Factory) error {
	if f == nil {
		return fmt.Errorf("%w: nil factory", ErrInvalidFactory)
	}
	kind := normalizeKind(f.Kind())
	if kind == "" {
		return fmt.Errorf("%w: empty kind", ErrInvalidFactory)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.factories[kind]; exists {
		return fmt.Errorf("%w: %q", ErrDuplicateKind, kind)
	}
	r.factories[kind] = f
	return nil
}

// New constructs a queue by kind.
func (r *registry) New(cfg Config) (Discipline, error) {
	kind := normalizeKind(cfg.Kind)
	if kind == "" {
		return nil, fmt.Errorf("%w: empty kind", ErrUnknownKind)
	}
	r.mu.RLock()
	f := r.factories[kind]
	r.mu.RUnlock()
	if f == nil {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKind, cfg.Kind)
	}
	cfg.Kind = kind
	return f.New(cfg)
}
