// Package conntrack implements the bidirectional connection tracking table.
package conntrack

import (
	"errors"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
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

	seenDirs uint32 // atomic bitmask of directions seen (1=orig, 2=reply)
	inTable  bool
	mu       sync.Mutex // serialises state machine transitions on this entry
}

// L4Info carries the transport fields used by TCP tracking.
type L4Info struct {
	TCPFlags uint8
	Seq, Ack uint32
	Window   uint16
	ICMPType uint8
	ICMPCode uint8
	ICMPID   uint16
	// Bytes is the on-wire packet length when known; it is added to Bytes[dir].
	Bytes int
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

const (
	tcpFin = 0x01
	tcpSyn = 0x02
	tcpRst = 0x04
	tcpAck = 0x10
)

// Update advances the TCP state machine.
func (t *TCPTracker) Update(dir Direction, p L4Info, now int64, cfg TCPConfig) (TCPState, Verdict) {
	flags := p.TCPFlags
	invalidFlags := flags == 0 || (flags&tcpSyn != 0 && flags&tcpFin != 0) ||
		(flags&tcpSyn != 0 && flags&tcpRst != 0)
	if invalidFlags {
		return t.State, DropInvalid
	}
	prev := t.State
	next := prev
	switch prev {
	case TCPNone, TCPClose:
		switch {
		case flags&tcpRst != 0:
			next = TCPClose
		case flags&tcpSyn != 0 && flags&tcpAck != 0:
			if cfg.Loose {
				next = TCPSynRecv
			} else {
				return prev, DropInvalid
			}
		case flags&tcpSyn != 0:
			next = TCPSynSent
		case flags&tcpAck != 0:
			if cfg.Loose {
				next = TCPEstablished
			} else {
				return prev, DropInvalid
			}
		default:
			return prev, DropInvalid
		}
	case TCPSynSent:
		switch {
		case flags&tcpRst != 0:
			next = TCPClose
		case flags&tcpSyn != 0 && flags&tcpAck != 0:
			next = TCPSynRecv
		case flags&tcpAck != 0:
			next = TCPEstablished
		}
	case TCPSynRecv:
		switch {
		case flags&tcpRst != 0:
			next = TCPClose
		case flags&tcpAck != 0:
			next = TCPEstablished
		}
	case TCPEstablished:
		switch {
		case flags&tcpRst != 0:
			next = TCPClose
		case flags&tcpFin != 0:
			if dir == DirOrig {
				next = TCPFinWait
			} else {
				next = TCPCloseWait
			}
		}
	case TCPFinWait:
		switch {
		case flags&tcpRst != 0:
			next = TCPClose
		case flags&tcpFin != 0:
			next = TCPTimeWait
		}
	case TCPCloseWait:
		switch {
		case flags&tcpRst != 0:
			next = TCPClose
		case flags&tcpFin != 0:
			next = TCPLastAck
		}
	case TCPLastAck:
		if flags&tcpRst != 0 || flags&tcpAck != 0 {
			next = TCPClose
		}
	case TCPTimeWait:
		if flags&tcpRst != 0 {
			next = TCPClose
		}
	}
	t.State = next
	t.LastDir = dir
	if next == prev {
		if flags&tcpAck != 0 && next != TCPNone {
			// Repeated or pure ACK in the same state is a retransmission-like
			// event; count it without advancing state or timing out the flow.
			if t.Retrans < 255 {
				t.Retrans++
			}
		}
	} else {
		t.Retrans = 0
	}
	if p.Window > 0 {
		if uint32(p.Window) > t.TD_MaxWin {
			t.TD_MaxWin = uint32(p.Window)
		}
	}
	return next, Accept
}

// Config configures a Table.
type Config struct {
	MaxEntries         int
	Buckets            int
	GCInterval         time.Duration
	TCPLoose           bool
	TCPLiberal         bool
	EstablishedTimeout time.Duration

	// OnDelete, when set, is invoked exactly once for every entry removed by
	// Delete, GC, capacity eviction or Close. NAT uses it to release ports.
	OnDelete func(*Entry)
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

var (
	// ErrClosed reports use of a closed table.
	ErrClosed = errors.New("conntrack: table closed")
	// ErrExists reports a Create conflict with a different live entry.
	ErrExists = errors.New("conntrack: tuple already tracked")
	// ErrLimit reports that the configured capacity could not evict a victim.
	ErrLimit = errors.New("conntrack: table limit reached")
)

const (
	defaultMaxEntries         = 65536
	defaultBuckets            = 256
	defaultGCInterval         = time.Second
	defaultEstablishedTimeout = 432000 * time.Second
)

// table is the default table. Key lookups take one shard read lock; inserts,
// deletes and eviction are serialised by mu. LastSeen/Packets/Bytes and all
// statistics are atomics so the packet hot path does not take mu.
type table struct {
	cfg    Config
	clk    clock.Clock
	shards []shard
	mu     sync.Mutex
	byPtr  map[*Entry]struct{}
	closed bool

	entries      atomic.Int64
	inserts      atomic.Uint64
	evictions    atomic.Uint64
	gcDeleted    atomic.Uint64
	lookupHit    atomic.Uint64
	lookupMiss   atomic.Uint64
	invalid      atomic.Uint64
	createFailed atomic.Uint64
	perProto     [256]protoCounters
}

type protoCounters struct {
	entries atomic.Uint64
	packets atomic.Uint64
	bytes   atomic.Uint64
}

type shard struct {
	mu      sync.RWMutex
	entries map[Tuple]*Entry
}

// New returns an empty connection tracking table.
func New(cfg Config, clk clock.Clock) Table {
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = defaultMaxEntries
	}
	if cfg.Buckets <= 0 {
		cfg.Buckets = defaultBuckets
	}
	buckets := 1
	for buckets < cfg.Buckets {
		buckets <<= 1
	}
	if buckets > 4096 {
		buckets = 4096
	}
	if cfg.GCInterval <= 0 {
		cfg.GCInterval = defaultGCInterval
	}
	if cfg.EstablishedTimeout <= 0 {
		cfg.EstablishedTimeout = defaultEstablishedTimeout
	}
	if clk == nil {
		clk = clock.NewSystemClock()
	}
	t := &table{
		cfg:    cfg,
		clk:    clk,
		shards: make([]shard, buckets),
		byPtr:  make(map[*Entry]struct{}),
	}
	for i := range t.shards {
		t.shards[i].entries = make(map[Tuple]*Entry)
	}
	return t
}

func hashTuple(t Tuple) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h := uint64(offset64)
	mix := func(c byte) {
		h ^= uint64(c)
		h *= prime64
	}
	mix(uint8(t.Zone >> 8))
	mix(uint8(t.Zone))
	mix(t.Proto)
	if t.Src.Is4() && t.Dst.Is4() {
		mix(4)
		s, d := t.Src.As4(), t.Dst.As4()
		for _, c := range s {
			mix(c)
		}
		for _, c := range d {
			mix(c)
		}
	} else {
		mix(6)
		s, d := t.Src.As16(), t.Dst.As16()
		for _, c := range s {
			mix(c)
		}
		for _, c := range d {
			mix(c)
		}
	}
	mix(uint8(t.SPort >> 8))
	mix(uint8(t.SPort))
	mix(uint8(t.DPort >> 8))
	mix(uint8(t.DPort))
	return h
}

func (t *table) shardFor(tp Tuple) *shard {
	return &t.shards[hashTuple(tp)&uint64(len(t.shards)-1)]
}

func (t *table) lookupRaw(tp Tuple) *Entry {
	s := t.shardFor(tp)
	s.mu.RLock()
	e := s.entries[tp]
	s.mu.RUnlock()
	return e
}

func (t *table) addKeyLocked(key Tuple, e *Entry) {
	s := t.shardFor(key)
	s.mu.Lock()
	s.entries[key] = e
	s.mu.Unlock()
}

func (t *table) removeKeyLocked(key Tuple, e *Entry) {
	s := t.shardFor(key)
	s.mu.Lock()
	if s.entries[key] == e {
		delete(s.entries, key)
	}
	s.mu.Unlock()
}

// removeKeys removes both direction keys. When the keys hash to the same shard
// they are locked together so no other goroutine can observe a half-removed
// entry.
func (t *table) removeKeys(e *Entry) {
	a, b := e.KeyOrig, e.KeyReply
	sa, sb := t.shardFor(a), t.shardFor(b)
	if sa == sb {
		sa.mu.Lock()
		if sa.entries[a] == e {
			delete(sa.entries, a)
		}
		if sa.entries[b] == e {
			delete(sa.entries, b)
		}
		sa.mu.Unlock()
		return
	}
	sa.mu.Lock()
	if sa.entries[a] == e {
		delete(sa.entries, a)
	}
	sa.mu.Unlock()
	sb.mu.Lock()
	if sb.entries[b] == e {
		delete(sb.entries, b)
	}
	sb.mu.Unlock()
}

func defaultTimeout(proto uint8, state State, tcp TCPState, cfg Config) time.Duration {
	if proto == 6 {
		switch tcp {
		case TCPSynSent:
			return 120 * time.Second
		case TCPSynRecv:
			return 60 * time.Second
		case TCPEstablished:
			if state == StateEstablished {
				return cfg.EstablishedTimeout
			}
			return 300 * time.Second
		case TCPFinWait, TCPTimeWait:
			return 120 * time.Second
		case TCPCloseWait:
			return 60 * time.Second
		case TCPLastAck:
			return 30 * time.Second
		case TCPClose:
			return 10 * time.Second
		}
		return 300 * time.Second
	}
	switch proto {
	case 17, 1, 58:
		return 30 * time.Second
	default:
		return 600 * time.Second
	}
}

// Lookup finds an entry by either direction key. The returned pointer keeps
// the entry identity for Update/Delete; LastSeen and counters are atomics.
func (t *table) Lookup(tp Tuple) (*Entry, bool) {
	if t == nil {
		return nil, false
	}
	e := t.lookupRaw(tp)
	if e == nil {
		t.lookupMiss.Add(1)
		return nil, false
	}
	t.lookupHit.Add(1)
	return e, true
}

// Create inserts an entry after NAT decisions. KeyOrig/KeyReply must already
// be populated (missing keys default to Orig/Reply). Inserting the same entry
// twice is idempotent; a conflicting live entry fails with ErrExists.
func (t *table) Create(e *Entry, now int64) error {
	if t == nil || e == nil {
		return ErrLimit
	}
	if e.KeyOrig.IsZero() {
		e.KeyOrig = e.Orig
	}
	if e.KeyReply.IsZero() {
		e.KeyReply = e.Reply
	}
	if e.KeyReply.IsZero() {
		e.KeyReply = e.KeyOrig.Reverse()
	}
	if e.Orig.IsZero() {
		e.Orig = e.KeyOrig
	}
	if e.Reply.IsZero() {
		e.Reply = e.Orig.Reverse()
	}
	if e.Proto == 0 {
		e.Proto = e.KeyOrig.Proto
	}
	if e.KeyOrig.Proto == 0 && e.Proto != 0 {
		e.KeyOrig.Proto = e.Proto
	}
	if e.KeyReply.Proto == 0 && e.Proto != 0 {
		e.KeyReply.Proto = e.Proto
	}
	if e.Zone == 0 {
		if z := e.KeyOrig.Zone; z != 0 {
			e.Zone = z
		} else {
			e.Zone = e.KeyReply.Zone
		}
	}
	if e.State == StateNew {
		e.State = StateNew
	}
	if e.Timeout <= 0 {
		e.Timeout = defaultTimeout(e.Proto, e.State, e.TCP, t.cfg)
	}
	atomic.StoreInt64(&e.LastSeen, now)

	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		t.createFailed.Add(1)
		return ErrClosed
	}
	if _, ok := t.byPtr[e]; ok {
		t.mu.Unlock()
		return nil
	}
	for _, key := range []Tuple{e.KeyOrig, e.KeyReply} {
		if existing := t.lookupRaw(key); existing != nil {
			if existing == e {
				continue
			}
			t.mu.Unlock()
			t.createFailed.Add(1)
			return ErrExists
		}
	}
	var evicted *Entry
	if len(t.byPtr) >= t.cfg.MaxEntries {
		evicted = t.evictOneLocked()
		if evicted == nil {
			t.mu.Unlock()
			t.createFailed.Add(1)
			return ErrLimit
		}
	}
	t.addKeyLocked(e.KeyOrig, e)
	if e.KeyReply != e.KeyOrig {
		t.addKeyLocked(e.KeyReply, e)
	}
	e.inTable = true
	t.byPtr[e] = struct{}{}
	t.entries.Store(int64(len(t.byPtr)))
	t.inserts.Add(1)
	if int(e.Proto) < len(t.perProto) {
		t.perProto[e.Proto].entries.Add(1)
	}
	onDelete := t.cfg.OnDelete
	t.mu.Unlock()
	if evicted != nil && onDelete != nil {
		onDelete(evicted)
	}
	return nil
}

// evictOneLocked removes the oldest non-dying entry. It is called with mu held
// and returns nil when every tracked entry is pinned/dying. The caller invokes
// OnDelete after unlocking mu so callbacks cannot invert the lock order.
func (t *table) evictOneLocked() *Entry {
	var victim *Entry
	var oldest int64
	for e := range t.byPtr {
		e.mu.Lock()
		dying := e.Status&StatusDying != 0
		e.mu.Unlock()
		if dying || atomic.LoadInt32(&e.refs) > 0 {
			continue
		}
		ls := atomic.LoadInt64(&e.LastSeen)
		if victim == nil || ls < oldest {
			victim, oldest = e, ls
		}
	}
	if victim == nil {
		return nil
	}
	delete(t.byPtr, victim)
	victim.inTable = false
	t.removeKeys(victim)
	t.entries.Store(int64(len(t.byPtr)))
	t.decrementProto(victim.Proto)
	t.evictions.Add(1)
	return victim
}

func (t *table) decrementProto(proto uint8) {
	if int(proto) < len(t.perProto) {
		t.perProto[proto].entries.Add(^uint64(0))
	}
}

// Update advances an entry and returns its verdict. It never holds the table
// mutex, so packet updates for existing flows stay on the atomic fast path.
func (t *table) Update(e *Entry, dir Direction, p L4Info, now int64) Verdict {
	if e == nil || t == nil {
		t.invalid.Add(1)
		return DropInvalid
	}
	if dir > DirReply {
		dir = DirOrig
	}
	atomic.StoreInt64(&e.LastSeen, now)
	atomic.AddUint64(&e.Packets[dir], 1)
	if p.Bytes > 0 {
		atomic.AddUint64(&e.Bytes[dir], uint64(p.Bytes))
	}
	if int(e.Proto) < len(t.perProto) {
		t.perProto[e.Proto].packets.Add(1)
		if p.Bytes > 0 {
			t.perProto[e.Proto].bytes.Add(uint64(p.Bytes))
		}
	}
	atomic.AddUint32(&e.seenDirs, uint32(1<<dir))

	e.mu.Lock()
	defer e.mu.Unlock()
	if dir == DirReply {
		e.Status |= StatusSeenReply
	}
	if atomic.LoadUint32(&e.seenDirs)&3 == 3 {
		e.Status |= StatusAssured
	}

	if e.Proto == 6 {
		cfg := TCPConfig{
			Loose:              t.cfg.TCPLoose,
			Liberal:            t.cfg.TCPLiberal,
			EstablishedTimeout: t.cfg.EstablishedTimeout,
		}
		st, verdict := e.TCPTracker.Update(dir, p, now, cfg)
		e.TCP = st
		if verdict != Accept {
			e.State = StateInvalid
			t.invalid.Add(1)
			e.Timeout = defaultTimeout(e.Proto, e.State, st, t.cfg)
			return verdict
		}
		switch st {
		case TCPEstablished, TCPFinWait, TCPCloseWait, TCPLastAck, TCPTimeWait:
			e.State = StateEstablished
		case TCPClose:
			e.State = StateEstablished
		default:
			if e.State != StateEstablished {
				e.State = StateNew
			}
		}
		if e.Status&StatusAssured != 0 && st == TCPEstablished {
			e.State = StateEstablished
		}
		e.Timeout = defaultTimeout(e.Proto, e.State, st, t.cfg)
		return Accept
	}

	if e.State == StateNew && (dir == DirReply || e.Status&StatusSeenReply != 0) {
		e.State = StateEstablished
	}
	if e.Status&StatusAssured != 0 {
		e.State = StateEstablished
	}
	e.Timeout = defaultTimeout(e.Proto, e.State, TCPNone, t.cfg)
	return Accept
}

// Delete removes an entry and invokes the optional OnDelete callback once.
func (t *table) Delete(e *Entry) {
	if t == nil || e == nil {
		return
	}
	t.mu.Lock()
	if _, ok := t.byPtr[e]; !ok {
		t.mu.Unlock()
		return
	}
	delete(t.byPtr, e)
	e.inTable = false
	t.removeKeys(e)
	t.entries.Store(int64(len(t.byPtr)))
	t.decrementProto(e.Proto)
	onDelete := t.cfg.OnDelete
	t.mu.Unlock()
	if onDelete != nil {
		onDelete(e)
	}
}

// GC expires idle entries and returns the number removed.
func (t *table) GC(now int64) int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	var expired []*Entry
	for e := range t.byPtr {
		e.mu.Lock()
		timeout := e.Timeout
		state, tcpSt := e.State, e.TCP
		dying := e.Status&StatusDying != 0
		e.mu.Unlock()
		if dying {
			continue
		}
		if timeout <= 0 {
			timeout = defaultTimeout(e.Proto, state, tcpSt, t.cfg)
		}
		last := atomic.LoadInt64(&e.LastSeen)
		if now-last > int64(timeout) {
			expired = append(expired, e)
		}
	}
	onDelete := t.cfg.OnDelete
	for _, e := range expired {
		delete(t.byPtr, e)
		e.inTable = false
		t.removeKeys(e)
		t.decrementProto(e.Proto)
	}
	if len(expired) > 0 {
		t.entries.Store(int64(len(t.byPtr)))
		t.gcDeleted.Add(uint64(len(expired)))
	}
	t.mu.Unlock()
	if onDelete != nil {
		for _, e := range expired {
			onDelete(e)
		}
	}
	return len(expired)
}

// Stats returns a table snapshot.
func (t *table) Stats() Stats {
	if t == nil {
		return Stats{}
	}
	out := Stats{
		Entries:      t.entries.Load(),
		MaxEntries:   int64(t.cfg.MaxEntries),
		Inserts:      t.inserts.Load(),
		Evictions:    t.evictions.Load(),
		GCDeleted:    t.gcDeleted.Load(),
		LookupHit:    t.lookupHit.Load(),
		LookupMiss:   t.lookupMiss.Load(),
		Invalid:      t.invalid.Load(),
		CreateFailed: t.createFailed.Load(),
	}
	for i := range t.perProto {
		out.PerProto[i] = ProtoStats{
			Entries: t.perProto[i].entries.Load(),
			Packets: t.perProto[i].packets.Load(),
			Bytes:   t.perProto[i].bytes.Load(),
		}
	}
	return out
}

// Close removes all entries and is idempotent.
func (t *table) Close() {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	removed := make([]*Entry, 0, len(t.byPtr))
	for e := range t.byPtr {
		removed = append(removed, e)
	}
	for _, e := range removed {
		e.inTable = false
		t.removeKeys(e)
		t.decrementProto(e.Proto)
		delete(t.byPtr, e)
	}
	t.entries.Store(0)
	onDelete := t.cfg.OnDelete
	t.mu.Unlock()
	if onDelete != nil {
		for _, e := range removed {
			onDelete(e)
		}
	}
}
