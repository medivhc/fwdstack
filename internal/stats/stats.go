// Package stats aggregates runtime counters into snapshots.
package stats

import (
	"reflect"
	"sync"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/portmap"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

// Counters is a set of generic packet counters.
type Counters struct {
	Packets, Bytes, Drops, ECNMarks uint64
}

// IfaceSnapshot is one interface's counters.
type IfaceSnapshot struct {
	Counters Counters
}

// Snapshot is a consistent read-only view of all subsystems.
type Snapshot struct {
	Global  Counters
	Ifaces  map[int]IfaceSnapshot
	CT      conntrack.Stats
	NAT     nat.Stats
	Queues  map[int]queue.Stats
	TCPTerm tcpterm.Stats
	// Portmap aggregates the -L/-R port mapping counters and carries one
	// status entry per configured mapping (sorted by id in the Report).
	Portmap         portmap.Stats
	PortmapMappings []portmap.Status
	Uptime          time.Duration
}

// QueueSource is the subset of queue.Discipline used by the collector.
type QueueSource interface {
	Stats() queue.Stats
}

// ConntrackSource is the subset of conntrack.Table used by the collector.
type ConntrackSource interface {
	Stats() conntrack.Stats
}

// NATSource is the subset of nat.NAT used by the collector.
type NATSource interface {
	Stats() nat.Stats
}

// TCPTermSource is the subset of tcpterm.Stack used by the collector.
type TCPTermSource interface {
	Stats() tcpterm.Stats
}

// PortmapSource is the subset of portmap.Manager used by the collector.
type PortmapSource interface {
	Stats() portmap.Stats
	Status() []portmap.Status
}

// Collector gathers counters from the subsystems. Its zero value is usable;
// Set/Add methods and Snapshot are safe for concurrent use.
type Collector struct {
	mu      sync.RWMutex
	started clock.Timestamp
	clk     clock.Clock

	global Counters
	ifaces map[int]Counters

	queues map[int]QueueSource
	ct     ConntrackSource
	nat    NATSource
	tcp    TCPTermSource
	pm     PortmapSource
}

// NewCollector returns an empty collector whose uptime starts now.
func NewCollector() *Collector { return newCollector(clock.NewSystemClock()) }

func newCollector(clk clock.Clock) *Collector {
	if clk == nil {
		clk = clock.NewSystemClock()
	}
	return &Collector{
		started: clk.Now(),
		clk:     clk,
		ifaces:  make(map[int]Counters),
		queues:  make(map[int]QueueSource),
	}
}

func (c *Collector) initLocked() {
	if c.clk == nil {
		c.clk = clock.NewSystemClock()
		c.started = c.clk.Now()
	}
	if c.ifaces == nil {
		c.ifaces = make(map[int]Counters)
	}
	if c.queues == nil {
		c.queues = make(map[int]QueueSource)
	}
}

func isNilSource(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

// AddGlobal adds packet counters to the global totals.
func (c *Collector) AddGlobal(d Counters) {
	c.mu.Lock()
	c.initLocked()
	c.global.Packets += d.Packets
	c.global.Bytes += d.Bytes
	c.global.Drops += d.Drops
	c.global.ECNMarks += d.ECNMarks
	c.mu.Unlock()
}

// AddIface adds packet counters to one interface. The interface entry is
// created on first use.
func (c *Collector) AddIface(ifIndex int, d Counters) {
	c.mu.Lock()
	c.initLocked()
	cur := c.ifaces[ifIndex]
	cur.Packets += d.Packets
	cur.Bytes += d.Bytes
	cur.Drops += d.Drops
	cur.ECNMarks += d.ECNMarks
	c.ifaces[ifIndex] = cur
	c.mu.Unlock()
}

// RemoveIface drops one interface's counters from future snapshots.
func (c *Collector) RemoveIface(ifIndex int) {
	c.mu.Lock()
	delete(c.ifaces, ifIndex)
	c.mu.Unlock()
}

// SetQueue registers or replaces the queue source for an interface. A nil
// source removes the registration.
func (c *Collector) SetQueue(ifIndex int, src QueueSource) {
	c.mu.Lock()
	c.initLocked()
	if isNilSource(src) {
		delete(c.queues, ifIndex)
	} else {
		c.queues[ifIndex] = src
	}
	c.mu.Unlock()
}

// RemoveQueue removes the queue source for an interface.
func (c *Collector) RemoveQueue(ifIndex int) {
	c.mu.Lock()
	delete(c.queues, ifIndex)
	c.mu.Unlock()
}

// SetConntrack registers or clears the conntrack stats source.
func (c *Collector) SetConntrack(src ConntrackSource) {
	c.mu.Lock()
	if isNilSource(src) {
		c.ct = nil
	} else {
		c.ct = src
	}
	c.mu.Unlock()
}

// SetNAT registers or clears the NAT stats source.
func (c *Collector) SetNAT(src NATSource) {
	c.mu.Lock()
	if isNilSource(src) {
		c.nat = nil
	} else {
		c.nat = src
	}
	c.mu.Unlock()
}

// SetTCPTerm registers or clears the TCP termination stats source.
func (c *Collector) SetTCPTerm(src TCPTermSource) {
	c.mu.Lock()
	if isNilSource(src) {
		c.tcp = nil
	} else {
		c.tcp = src
	}
	c.mu.Unlock()
}

// SetPortmap registers or clears the port-mapping stats/status source.
func (c *Collector) SetPortmap(src PortmapSource) {
	c.mu.Lock()
	if isNilSource(src) {
		c.pm = nil
	} else {
		c.pm = src
	}
	c.mu.Unlock()
}

// Snapshot returns the current snapshot. Maps and nested Reason maps are
// copies, so callers cannot mutate collector or source state.
func (c *Collector) Snapshot() Snapshot {
	c.mu.Lock()
	c.initLocked()
	uptime := time.Duration(c.clk.Now() - c.started)
	if uptime < 0 {
		uptime = 0
	}

	out := Snapshot{
		Global: c.global,
		Ifaces: make(map[int]IfaceSnapshot, len(c.ifaces)),
		Queues: make(map[int]queue.Stats, len(c.queues)),
		Uptime: uptime,
	}
	for id, ctr := range c.ifaces {
		out.Ifaces[id] = IfaceSnapshot{Counters: ctr}
	}
	queues := make([]struct {
		id  int
		src QueueSource
	}, 0, len(c.queues))
	for id, src := range c.queues {
		queues = append(queues, struct {
			id  int
			src QueueSource
		}{id: id, src: src})
	}
	ct, natSrc, tcpSrc, pmSrc := c.ct, c.nat, c.tcp, c.pm
	c.mu.Unlock()

	if ct != nil {
		out.CT = ct.Stats()
	}
	if natSrc != nil {
		out.NAT = natSrc.Stats()
	}
	if tcpSrc != nil {
		out.TCPTerm = tcpSrc.Stats()
	}
	if pmSrc != nil {
		out.Portmap = pmSrc.Stats()
		if status := pmSrc.Status(); len(status) > 0 {
			out.PortmapMappings = append([]portmap.Status(nil), status...)
		} else {
			out.PortmapMappings = []portmap.Status{}
		}
	}
	for _, q := range queues {
		out.Queues[q.id] = cloneQueueStats(q.src.Stats())
	}
	return out
}

func cloneQueueStats(s queue.Stats) queue.Stats {
	if len(s.Reason) > 0 {
		reasons := make(map[string]uint64, len(s.Reason))
		for k, v := range s.Reason {
			reasons[k] = v
		}
		s.Reason = reasons
	} else {
		s.Reason = nil
	}
	return s
}
