// Package alert defines the alert event model and publisher integration
// points shared by the data plane, trace fallback and chaos drills.
//
// The package deliberately stays transport-neutral: production deployments can
// fan out to trace, stderr, a metrics exporter or an on-call webhook without
// coupling the hot path to any one backend. Publishers must be non-blocking or
// internally rate-limited; alert delivery is never allowed to stall forwarding.
package alert

import (
	"sort"
	"sync"
	"time"
)

// Severity is the operational urgency of an alert.
type Severity uint8

const (
	// Info reports recovery and informational lifecycle events.
	Info Severity = iota
	// Warning reports a degraded but still-serving condition.
	Warning
	// Critical reports a condition that requires operator action.
	Critical
)

// String returns the stable log spelling.
func (s Severity) String() string {
	switch s {
	case Info:
		return "info"
	case Warning:
		return "warning"
	case Critical:
		return "critical"
	default:
		return "unknown"
	}
}

// Alert is one operator-visible event.
type Alert struct {
	// Time is the monotonic event time in nanoseconds. Zero means "not set";
	// consumers may substitute their own clock.
	Time int64
	// Name is a stable event name such as "fault.node_disconnected.raised".
	Name string
	// Severity carries the escalation level.
	Severity Severity
	// Component identifies the subsystem, for example "iface/tun0" or "trace".
	Component string
	// Message is a human-readable one-line summary.
	Message string
	// Fingerprint identifies the condition for de-duplication. A stable
	// fingerprint lets a deduper suppress a flapping condition without
	// suppressing unrelated alerts.
	Fingerprint string
	// Fields carries structured context for logs and metrics.
	Fields map[string]string
}

// Publisher receives alerts. Implementations must not block the caller for an
// unbounded time; use Deduper, a buffered channel or a background worker when
// the backend can be slow.
type Publisher interface {
	Publish(Alert)
}

// Func adapts a function to Publisher.
type Func func(Alert)

// Publish implements Publisher.
func (f Func) Publish(a Alert) {
	if f != nil {
		f(a)
	}
}

// Nop discards every alert.
type Nop struct{}

// Publish implements Publisher.
func (Nop) Publish(Alert) {}

// Fanout publishes to every non-nil child publisher in order.
type Fanout []Publisher

// Publish implements Publisher.
func (f Fanout) Publish(a Alert) {
	for _, p := range f {
		if p != nil {
			p.Publish(a)
		}
	}
}

// Recorder retains alerts for tests and diagnostics.
type Recorder struct {
	mu     sync.Mutex
	alerts []Alert
}

// NewRecorder returns an empty recorder.
func NewRecorder() *Recorder { return &Recorder{} }

// Publish implements Publisher.
func (r *Recorder) Publish(a Alert) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.alerts = append(r.alerts, cloneAlert(a))
	r.mu.Unlock()
}

// Alerts returns a copy of all recorded alerts.
func (r *Recorder) Alerts() []Alert {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Alert, len(r.alerts))
	for i, a := range r.alerts {
		out[i] = cloneAlert(a)
	}
	return out
}

// Len returns the number of recorded alerts.
func (r *Recorder) Len() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.alerts)
}

// Reset drops all recorded alerts.
func (r *Recorder) Reset() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.alerts = nil
	r.mu.Unlock()
}

// Deduper suppresses repeated alerts with the same fingerprint inside a fixed
// time window. It is safe for concurrent use. A zero or negative window makes
// it a pass-through.
type Deduper struct {
	next   Publisher
	window time.Duration
	now    func() int64

	mu         sync.Mutex
	last       map[string]int64
	suppressed uint64
}

// NewDeduper wraps next. now is an injectable monotonic clock; nil uses
// time.Now. A nil next is treated as alert.Nop.
func NewDeduper(next Publisher, window time.Duration, now func() int64) *Deduper {
	if next == nil {
		next = Nop{}
	}
	if now == nil {
		now = func() int64 { return time.Now().UnixNano() }
	}
	return &Deduper{
		next:   next,
		window: window,
		now:    now,
		last:   make(map[string]int64),
	}
}

// Publish implements Publisher.
func (d *Deduper) Publish(a Alert) {
	if d == nil {
		return
	}
	next := d.next
	if next == nil {
		next = Nop{}
	}
	if d.window <= 0 {
		next.Publish(a)
		return
	}
	// A fingerprint identifies the condition, but not the transition. Key by
	// condition *and* event name so a window that coalesces repeated "raised"
	// alerts still lets the matching "cleared" through; otherwise a recovery
	// inside the window would be invisible to operators.
	key := a.Component + "/" + a.Name
	if a.Fingerprint != "" {
		key = a.Fingerprint + "\x00" + a.Name
	}
	now := d.now
	if now == nil {
		now = func() int64 { return time.Now().UnixNano() }
	}
	timestamp := now()
	d.mu.Lock()
	if d.last == nil {
		d.last = make(map[string]int64)
	}
	last, seen := d.last[key]
	if seen && timestamp-last < int64(d.window) {
		d.suppressed++
		d.mu.Unlock()
		return
	}
	d.last[key] = timestamp
	d.mu.Unlock()
	next.Publish(a)
}

// Suppressed returns the number of alerts hidden by the window.
func (d *Deduper) Suppressed() uint64 {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.suppressed
}

func cloneAlert(a Alert) Alert {
	if a.Fields != nil {
		fields := make(map[string]string, len(a.Fields))
		for k, v := range a.Fields {
			fields[k] = v
		}
		a.Fields = fields
	}
	return a
}

// SortedFields returns the alert fields in a deterministic order. It is useful
// for trace/log publishers that want stable output in tests.
func SortedFields(a Alert) []string {
	keys := make([]string, 0, len(a.Fields))
	for k := range a.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
