// Package fifo provides the default bounded FIFO queue.
package fifo

import (
	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

// Kind is the registry name of the FIFO queue.
const Kind = "fifo"

// FIFO is a bounded single-owner FIFO.
type FIFO struct {
	limit int
}

// New returns a bounded FIFO.
func New(cfg queue.Config) (*FIFO, error) {
	return &FIFO{limit: cfg.Limit}, nil
}

// Enqueue appends b; the queue always consumes b.
func (f *FIFO) Enqueue(b *pkt.Buffer, now int64) queue.Result {
	panic(errs.ErrNotImplemented)
}

// Dequeue removes the head packet.
func (f *FIFO) Dequeue(now int64) *pkt.Buffer { panic(errs.ErrNotImplemented) }

// NextDeadline reports that FIFO needs no timer.
func (f *FIFO) NextDeadline(now int64) (int64, bool) {
	panic(errs.ErrNotImplemented)
}

// Stats returns a queue snapshot.
func (f *FIFO) Stats() queue.Stats { panic(errs.ErrNotImplemented) }

// Close drains and closes the queue.
func (f *FIFO) Close() error { return errs.ErrNotImplemented }

// DequeueBatch removes up to max packets.
func (f *FIFO) DequeueBatch(dst []*pkt.Buffer, max int, now int64) int {
	panic(errs.ErrNotImplemented)
}
