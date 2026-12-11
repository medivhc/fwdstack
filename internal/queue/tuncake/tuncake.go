// Package tuncake adapts the tun-cake engine to the queue.Discipline interface.
package tuncake

import (
	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

// Kind is the registry name of the tun-cake queue.
const Kind = "tuncake"

// Adapter wraps a tun-cake engine. W-15 fills in the engine once tun-cake
// exposes a public facade.
type Adapter struct{}

// New returns a tun-cake-backed queue.
func New(cfg queue.Config) (*Adapter, error) {
	return nil, errs.ErrNotImplemented
}

// Enqueue hands b to the tun-cake engine.
func (a *Adapter) Enqueue(b *pkt.Buffer, now int64) queue.Result {
	panic(errs.ErrNotImplemented)
}

// Dequeue pulls the next packet from tun-cake.
func (a *Adapter) Dequeue(now int64) *pkt.Buffer { panic(errs.ErrNotImplemented) }

// NextDeadline returns tun-cake's next deadline.
func (a *Adapter) NextDeadline(now int64) (int64, bool) {
	panic(errs.ErrNotImplemented)
}

// Stats returns a queue snapshot.
func (a *Adapter) Stats() queue.Stats { panic(errs.ErrNotImplemented) }

// Close drains and closes the adapter.
func (a *Adapter) Close() error { return errs.ErrNotImplemented }

// DequeueBatch removes up to max packets.
func (a *Adapter) DequeueBatch(dst []*pkt.Buffer, max int, now int64) int {
	panic(errs.ErrNotImplemented)
}
