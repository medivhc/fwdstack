// Package trace defines an optional event observer for diagnostics and tests.
package trace

// Event is one diagnostic event.
type Event struct {
	Name   string
	Time   int64
	Fields map[string]string
}

// Observer receives trace events.
type Observer interface {
	Observe(Event)
}

// Noop discards all events.
type Noop struct{}

// Observe implements Observer.
func (Noop) Observe(Event) {}

// NewNoop returns a no-op observer.
func NewNoop() Observer { return Noop{} }
