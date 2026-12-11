// Package conntrack implements the bidirectional connection tracking table.
package conntrack

import (
	"net/netip"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/errs"
)

// Zone isolates overlapping address spaces.
type Zone uint16

// Tuple is a directional five-tuple plus zone.
type Tuple struct {
	Src, Dst     netip.Addr
	SPort, DPort uint16
	Proto        uint8
	Zone         Zone
}

// Reverse returns the reply-direction tuple.
func (t Tuple) Reverse() Tuple {
	return Tuple{
		Src:   t.Dst,
		Dst:   t.Src,
		SPort: t.DPort,
		DPort: t.SPort,
		Proto: t.Proto,
		Zone:  t.Zone,
	}
}

// IsZero reports whether the tuple is unset.
func (t Tuple) IsZero() bool {
	return t.Proto == 0 && !t.Src.IsValid() && !t.Dst.IsValid()
}

// Direction selects the original or reply direction.
type Direction uint8

const (
	DirOrig Direction = iota
	DirReply
)

// State is the conntrack-level state.
type State uint8

const (
	StateNew State = iota
	StateEstablished
	StateRelated
	StateInvalid
)

// TCPState is the tracked TCP state.
type TCPState uint8

const (
	TCPNone TCPState = iota
	TCPSynSent
	TCPSynRecv
	TCPEstablished
	TCPFinWait
	TCPCloseWait
	TCPLastAck
	TCPTimeWait
	TCPClose
)

// Status is a bitmask of entry flags.
type Status uint32

const (
	StatusSeenReply Status = 1 << iota
	StatusAssured
	StatusConfirmed
	StatusSrcNAT
	StatusDstNAT
	StatusDying
	StatusLocal
)

// NATInfo records the address/port translation applied to an entry.
type NATInfo struct {
	SrcXlate netip.AddrPort
	DstXlate netip.AddrPort
	SrcSet   bool
	DstSet   bool
}

// Entry is one tracked connection.
type Entry struct {
	Orig     Tuple // original direction, before NAT
	Reply    Tuple // Orig.Reverse(), before NAT
	KeyOrig  Tuple // lookup key for the original direction
	KeyReply Tuple // lookup key for the reply direction, after NAT

	Proto    uint8
	Zone     Zone
	State    State
	TCP      TCPState
	Status   Status
	NAT      NATInfo
	Timeout  time.Duration
	LastSeen int64 // atomic, monotonic ns

	Packets [2]uint64 // atomic
	Bytes   [2]uint64 // atomic

	TCPTracker TCPTracker

	refs int32 // atomic; coordinates GC and in-flight lookups
}

// L4Info carries the transport fields used by TCP tracking.
type L4Info struct {
	TCPFlags uint8
	Seq, Ack uint32
	Window   uint16
	ICMPType uint8
	ICMPCode uint8
	ICMPID   uint16
}

// Verdict is the result of updating an entry.
type Verdict uint8

const (
	Accept Verdict = iota
	DropInvalid
	DropLimit
)

// TCPConfig controls TCP tracking looseness.
type TCPConfig struct {
	Loose              bool
	Liberal            bool
	EstablishedTimeout time.Duration
}

// TCPTracker holds the per-entry TCP window/sequence state.
type TCPTracker struct {
	State     TCPState
	TD_End    uint32 // right edge acknowledged in this direction
	TD_MaxEnd uint32 // largest right edge advertised by the peer
	TD_MaxWin uint32 // largest window advertised by the peer
	TD_Scale  uint8  // negotiated window scale
	Retrans   uint8
	LastDir   Direction
}

// Update advances the TCP state machine.
func (t *TCPTracker) Update(dir Direction, p L4Info, now int64, cfg TCPConfig) (TCPState, Verdict) {
	panic(errs.ErrNotImplemented)
}

// Config configures a Table.
type Config struct {
	MaxEntries         int
	Buckets            int
	GCInterval         time.Duration
	TCPLoose           bool
	TCPLiberal         bool
	EstablishedTimeout time.Duration
}

// Table is the connection tracking table.
type Table interface {
	Lookup(t Tuple) (*Entry, bool)
	Create(e *Entry, now int64) error
	Update(e *Entry, dir Direction, p L4Info, now int64) Verdict
	Delete(e *Entry)
	GC(now int64) int
	Stats() Stats
	Close()
}

// ProtoStats is per-protocol accounting.
type ProtoStats struct {
	Entries uint64
	Packets uint64
	Bytes   uint64
}

// Stats is a conntrack snapshot.
type Stats struct {
	Entries      int64
	MaxEntries   int64
	Inserts      uint64
	Evictions    uint64
	GCDeleted    uint64
	LookupHit    uint64
	LookupMiss   uint64
	Invalid      uint64
	CreateFailed uint64
	PerProto     [256]ProtoStats
}

// table is the default sharded table.
type table struct{}

// New returns an empty connection tracking table.
func New(cfg Config, clk clock.Clock) Table { return &table{} }

// Lookup finds an entry by either direction key.
func (t *table) Lookup(tp Tuple) (*Entry, bool) { panic(errs.ErrNotImplemented) }

// Create inserts an entry after NAT allocation.
func (t *table) Create(e *Entry, now int64) error { return errs.ErrNotImplemented }

// Update advances an entry and returns its verdict.
func (t *table) Update(e *Entry, dir Direction, p L4Info, now int64) Verdict {
	panic(errs.ErrNotImplemented)
}

// Delete removes an entry and releases its resources.
func (t *table) Delete(e *Entry) { panic(errs.ErrNotImplemented) }

// GC expires idle entries and returns the number removed.
func (t *table) GC(now int64) int { panic(errs.ErrNotImplemented) }

// Stats returns a table snapshot.
func (t *table) Stats() Stats { panic(errs.ErrNotImplemented) }

// Close stops the table.
func (t *table) Close() { panic(errs.ErrNotImplemented) }
