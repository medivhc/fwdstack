// Package resilience turns fault signals into deterministic degradation
// decisions and operator alerts.
//
// It is the policy layer between a component that observed a fault (link read
// error, jitter measurement, queue saturation, trace write failure) and the
// component that can apply a mitigation. A Controller is intentionally not a
// supervisor: it never starts goroutines and never blocks the data path.
package resilience

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/medivhc/fwdstack/internal/alert"
)

// Fault identifies a condition class. Recovery is reported with the same fault
// and Active=false so state and alert fingerprints stay stable.
type Fault uint8

const (
	// NodeDisconnected means a link, peer or TUN device disappeared.
	NodeDisconnected Fault = iota
	// NetworkJitter means measured delay/reordering crossed the operational
	// threshold.
	NetworkJitter
	// DiskFull means trace or another persistence target cannot be written.
	DiskFull
	// QueueSaturated means an egress queue reached its hard limit.
	QueueSaturated
	// TraceWriteError means the trace writer reported a persistent write error
	// even though the storage probe passed at startup.
	TraceWriteError
)

// String returns the stable configuration and alert spelling.
func (f Fault) String() string {
	switch f {
	case NodeDisconnected:
		return "node_disconnected"
	case NetworkJitter:
		return "network_jitter"
	case DiskFull:
		return "disk_full"
	case QueueSaturated:
		return "queue_saturated"
	case TraceWriteError:
		return "trace_write_error"
	default:
		return "unknown"
	}
}

// Action is the mitigation the caller should apply.
type Action uint8

const (
	// ActionNone means no change.
	ActionNone Action = iota
	// ActionFailClosed stops egress/ingress for one link while keeping the
	// process and other links serving.
	ActionFailClosed
	// ActionThrottle lowers the egress rate or increases queue delay.
	ActionThrottle
	// ActionMemoryOnly disables trace persistence but keeps the in-memory ring.
	ActionMemoryOnly
	// ActionDropNewest drops new packets instead of growing a saturated queue.
	ActionDropNewest
	// ActionRestore reverses the mitigation for a recovered fault.
	ActionRestore
)

// String returns the stable spelling.
func (a Action) String() string {
	switch a {
	case ActionNone:
		return "none"
	case ActionFailClosed:
		return "fail_closed"
	case ActionThrottle:
		return "throttle"
	case ActionMemoryOnly:
		return "memory_only"
	case ActionDropNewest:
		return "drop_newest"
	case ActionRestore:
		return "restore"
	default:
		return "unknown"
	}
}

// Signal is one observation about one component. Time is a monotonic nanosecond
// timestamp; zero lets the controller use its own clock.
type Signal struct {
	Time      int64
	Fault     Fault
	Active    bool
	Component string
	Interface int
	Message   string
	Fields    map[string]string
}

func (s Signal) key() string {
	component := s.Component
	if component == "" {
		component = "fwdstack"
	}
	return fmt.Sprintf("%d/%s/%d", s.Fault, component, s.Interface)
}

// Decision is the result of reporting a Signal.
type Decision struct {
	Signal   Signal
	Action   Action
	Changed  bool
	Degraded bool
	Alert    alert.Alert
}

// Hook applies a decision. It is called outside the controller lock and may be
// nil. Hooks must not block; move slow work to a background worker.
type Hook func(Decision)

// Policy customizes actions and severities. Missing entries use the built-in
// defaults, which are safe for the current daemon.
type Policy struct {
	Actions    map[Fault]Action
	Severities map[Fault]alert.Severity
}

// DefaultPolicy returns the production mapping:
//
//	node disconnect -> fail closed for the affected link (critical)
//	network jitter  -> throttle egress (warning)
//	disk full       -> trace memory-only (critical)
//	queue saturation-> drop newest (warning)
//	trace write err -> trace memory-only (critical)
func DefaultPolicy() Policy {
	return Policy{
		Actions: map[Fault]Action{
			NodeDisconnected: ActionFailClosed,
			NetworkJitter:    ActionThrottle,
			DiskFull:         ActionMemoryOnly,
			QueueSaturated:   ActionDropNewest,
			TraceWriteError:  ActionMemoryOnly,
		},
		Severities: map[Fault]alert.Severity{
			NodeDisconnected: alert.Critical,
			NetworkJitter:    alert.Warning,
			DiskFull:         alert.Critical,
			QueueSaturated:   alert.Warning,
			TraceWriteError:  alert.Critical,
		},
	}
}

// Snapshot is a consistent view of active faults.
type Snapshot struct {
	Degraded bool
	Faults   []Signal
}

// Controller tracks active faults and emits one alert per transition.
type Controller struct {
	policy Policy
	alerts alert.Publisher
	hook   Hook
	now    func() int64

	mu     sync.Mutex
	active map[string]Signal
}

// New returns a controller. A nil publisher is replaced with alert.Nop so
// callers never need nil checks on the reporting path.
func New(policy Policy, alerts alert.Publisher, hook Hook) *Controller {
	if alerts == nil {
		alerts = alert.Nop{}
	}
	return &Controller{
		policy: policy,
		alerts: alerts,
		hook:   hook,
		now:    func() int64 { return time.Now().UnixNano() },
		active: make(map[string]Signal),
	}
}

// Report records a raised or cleared fault. Repeated raises of the same active
// fault are idempotent: they update the stored signal but do not duplicate the
// alert or hook call. A clear for an unknown fault is a no-op.
func (c *Controller) Report(s Signal) Decision {
	if c == nil {
		return Decision{}
	}
	if s.Time == 0 {
		s.Time = c.now()
	}
	if s.Component == "" {
		s.Component = "fwdstack"
	}
	key := s.key()

	c.mu.Lock()
	previous, existed := c.active[key]
	var d Decision
	switch {
	case s.Active && !existed:
		c.active[key] = s
		d = Decision{
			Signal:   s,
			Action:   c.action(s.Fault),
			Changed:  true,
			Degraded: true,
			Alert:    c.alertFor(s, true),
		}
	case s.Active && existed:
		c.active[key] = s
		d = Decision{
			Signal:   s,
			Action:   c.action(previous.Fault),
			Changed:  false,
			Degraded: true,
		}
	case !s.Active && existed:
		delete(c.active, key)
		previous.Active = false
		previous.Time = s.Time
		if s.Message != "" {
			previous.Message = s.Message
		}
		d = Decision{
			Signal:   previous,
			Action:   ActionRestore,
			Changed:  true,
			Degraded: len(c.active) > 0,
			Alert:    c.alertFor(previous, false),
		}
	default:
		d = Decision{
			Signal:   s,
			Action:   ActionNone,
			Changed:  false,
			Degraded: len(c.active) > 0,
		}
	}
	c.mu.Unlock()

	if d.Changed {
		c.alerts.Publish(d.Alert)
		if c.hook != nil {
			c.hook(d)
		}
	}
	return d
}

// Degraded reports whether at least one fault is active.
func (c *Controller) Degraded() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.active) > 0
}

// Snapshot returns active faults sorted by their stable key.
func (c *Controller) Snapshot() Snapshot {
	if c == nil {
		return Snapshot{}
	}
	c.mu.Lock()
	keys := make([]string, 0, len(c.active))
	for key := range c.active {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := Snapshot{Degraded: len(keys) > 0, Faults: make([]Signal, 0, len(keys))}
	for _, key := range keys {
		out.Faults = append(out.Faults, c.active[key])
	}
	c.mu.Unlock()
	return out
}

func (c *Controller) action(f Fault) Action {
	if action, ok := c.policy.Actions[f]; ok {
		return action
	}
	return DefaultPolicy().Actions[f]
}

func (c *Controller) severity(f Fault) alert.Severity {
	if severity, ok := c.policy.Severities[f]; ok {
		return severity
	}
	if severity, ok := DefaultPolicy().Severities[f]; ok {
		return severity
	}
	return alert.Warning
}

func (c *Controller) alertFor(s Signal, raised bool) alert.Alert {
	fault := s.Fault.String()
	state := "cleared"
	severity := alert.Info
	if raised {
		state = "raised"
		severity = c.severity(s.Fault)
	}
	message := s.Message
	if message == "" {
		if raised {
			message = fmt.Sprintf("%s fault active", fault)
		} else {
			message = fmt.Sprintf("%s fault cleared", fault)
		}
	}
	fields := make(map[string]string, 4+len(s.Fields))
	fields["fault"] = fault
	fields["component"] = s.Component
	fields["interface"] = fmt.Sprint(s.Interface)
	for k, v := range s.Fields {
		fields[k] = v
	}
	return alert.Alert{
		Time:        s.Time,
		Name:        "fault." + fault + "." + state,
		Severity:    severity,
		Component:   s.Component,
		Message:     message,
		Fingerprint: s.key(),
		Fields:      fields,
	}
}
