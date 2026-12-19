package ip

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"sync"
	"time"

	"github.com/medivhc/fwdstack/internal/pkt"
)

const (
	defaultFragMaxKeys  = 1024
	defaultFragMaxBytes = 4 << 20
	defaultFragTimeout  = 30 * time.Second
	maxIPv4PacketLen    = 65535
	// IPv6 packets can carry a 65535-byte payload after the fixed header.
	maxIPv6PacketLen = minIPv6Header + 0xffff
)

// ErrReassemblyLimit reports that a fragment datagram exceeded the configured
// resource limit and was dropped.
var ErrReassemblyLimit = errors.New("ip: fragment reassembly limit exceeded")

// ReassemblerConfig bounds the IPv4/IPv6 reassembly table.
type ReassemblerConfig struct {
	MaxKeys  int
	MaxBytes int
	Timeout  time.Duration
}

// DefaultReassemblerConfig returns the bounded defaults from the design.
func DefaultReassemblerConfig() ReassemblerConfig {
	return ReassemblerConfig{
		MaxKeys:  defaultFragMaxKeys,
		MaxBytes: defaultFragMaxBytes,
		Timeout:  defaultFragTimeout,
	}
}

type fragKey struct {
	version Version
	src     netip.Addr
	dst     netip.Addr
	id      uint32
	proto   uint8
}

type fragEntry struct {
	key fragKey

	version     Version
	header      []byte
	headerLen   int
	meta        pkt.Meta
	first       bool
	prevNextOff int
	fragNext    uint8

	data     []byte
	present  []bool
	size     int // high-water payload end in bytes, used for accounting
	final    int // -1 until the last fragment establishes total payload length
	lastSeen int64
	seq      uint64
}

type reassembler struct {
	mu      sync.Mutex
	cfg     ReassemblerConfig
	pool    *pkt.Pool
	entries map[fragKey]*fragEntry
	bytes   int
	nextSeq uint64
	stats   FragStats
}

// NewReassembler returns a bounded IPv4/IPv6 reassembler with the default
// limits.
func NewReassembler() Reassembler {
	return NewReassemblerWithConfig(nil, DefaultReassemblerConfig())
}

// NewReassemblerWithPool is NewReassembler with recycled output buffers.
func NewReassemblerWithPool(pool *pkt.Pool) Reassembler {
	return NewReassemblerWithConfig(pool, DefaultReassemblerConfig())
}

// NewReassemblerWithConfig returns an IPv4/IPv6 reassembler with explicit
// limits. A nil pool makes the reassembler allocate returned buffers directly.
func NewReassemblerWithConfig(pool *pkt.Pool, cfg ReassemblerConfig) Reassembler {
	if cfg.MaxKeys <= 0 {
		cfg.MaxKeys = defaultFragMaxKeys
	}
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = defaultFragMaxBytes
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultFragTimeout
	}
	return &reassembler{
		cfg:     cfg,
		pool:    pool,
		entries: make(map[fragKey]*fragEntry),
	}
}

func (r *reassembler) Feed(info Info, b *pkt.Buffer, now int64) (out *pkt.Buffer, complete bool, err error) {
	if b == nil {
		r.mu.Lock()
		r.stats.Dropped++
		r.mu.Unlock()
		return nil, false, ErrMalformed
	}

	// Non-fragmented packets pass through untouched. The caller keeps
	// ownership of b in this case.
	if !info.IsFrag {
		return b, true, nil
	}
	if info.Version != V4 && info.Version != V6 {
		r.release(b)
		r.mu.Lock()
		r.stats.Dropped++
		r.mu.Unlock()
		return nil, false, ErrMalformed
	}
	malformed := func() (*pkt.Buffer, bool, error) {
		r.release(b)
		r.mu.Lock()
		r.stats.Dropped++
		r.mu.Unlock()
		return nil, false, ErrMalformed
	}

	body := b.Bytes()
	var (
		payload     []byte
		firstHeader []byte
		payloadEnd  int
		fragNext    uint8
		prevNextOff int
	)
	if info.Version == V4 {
		if info.FragOff < 0 || info.FragOff > maxIPv4PacketLen || info.FragOff%8 != 0 ||
			info.L4Off < minIPv4Header || info.L4Off > len(body) ||
			info.L4Len < 0 || info.L4Len > len(body)-info.L4Off ||
			(info.MoreFrag && info.L4Len%8 != 0) {
			return malformed()
		}
		payloadEnd = info.FragOff + info.L4Len
		if payloadEnd+minIPv4Header > maxIPv4PacketLen {
			return malformed()
		}
		payload = append([]byte(nil), body[info.L4Off:info.L4Off+info.L4Len]...)
		if info.FragOff == 0 {
			if info.IHL < minIPv4Header || info.IHL > maxIPv4Header || info.IHL > len(body) {
				return malformed()
			}
			firstHeader = append([]byte(nil), body[:info.IHL]...)
		}
	} else {
		if info.FragOff < 0 || info.FragOff%8 != 0 ||
			info.FragHdrOff < minIPv6Header ||
			info.FragPrevOff < 6 || info.FragPrevOff >= info.FragHdrOff ||
			info.FragHdrOff+8 > len(body) {
			return malformed()
		}
		total := minIPv6Header + int(binary.BigEndian.Uint16(body[4:6]))
		if total > len(body) || total < info.FragHdrOff+8 {
			return malformed()
		}
		payloadOff := info.FragHdrOff + 8
		fragLen := total - payloadOff
		if fragLen < 0 || (info.MoreFrag && fragLen%8 != 0) {
			return malformed()
		}
		payloadEnd = info.FragOff + fragLen
		// The Fragment header itself is removed when reassembling, so the
		// resulting IPv6 total length is unfragmentable headers + payload.
		if info.FragHdrOff+payloadEnd > maxIPv6PacketLen {
			return malformed()
		}
		payload = append([]byte(nil), body[payloadOff:total]...)
		if info.FragOff == 0 {
			firstHeader = append([]byte(nil), body[:info.FragHdrOff]...)
			fragNext = info.FragNext
			prevNextOff = info.FragPrevOff
		}
	}
	meta := b.Meta
	r.release(b)

	// For IPv6 the Fragment header's Next Header identifies the first header
	// of the fragmentable part on every fragment; Info.Proto instead walks to
	// the transport protocol only on the first fragment.
	proto := info.Proto
	if info.Version == V6 {
		proto = info.FragNext
	}
	key := fragKey{version: info.Version, src: info.Src, dst: info.Dst, id: info.FragID, proto: proto}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.expireLocked(now)

	e := r.entries[key]
	if e == nil {
		if !r.evictForKeyLocked() {
			r.stats.Dropped++
			return nil, false, ErrReassemblyLimit
		}
		if !r.ensureCapacityLocked(payloadEnd, nil) {
			r.stats.Dropped++
			return nil, false, ErrReassemblyLimit
		}
		e = &fragEntry{
			key:      key,
			version:  info.Version,
			final:    -1,
			lastSeen: now,
			seq:      r.nextSeq,
		}
		r.nextSeq++
		r.entries[key] = e
		r.bytes += payloadEnd
		e.size = payloadEnd
	}

	if info.FragOff == 0 {
		if e.first {
			if len(e.header) != len(firstHeader) || !equalBytes(e.header, firstHeader) ||
				(info.Version == V6 && (e.fragNext != fragNext || e.prevNextOff != prevNextOff)) {
				r.dropEntryLocked(e)
				r.stats.Dropped++
				return nil, false, ErrMalformed
			}
		} else {
			e.header = firstHeader
			e.headerLen = len(firstHeader)
			e.meta = meta
			e.first = true
			e.prevNextOff = prevNextOff
			e.fragNext = fragNext
		}
	}
	e.lastSeen = now

	if !info.MoreFrag {
		if (e.final >= 0 && e.final != payloadEnd) || payloadEnd < e.size {
			r.dropEntryLocked(e)
			r.stats.Dropped++
			return nil, false, ErrMalformed
		}
		e.final = payloadEnd
	}
	if e.final >= 0 && payloadEnd > e.final {
		r.dropEntryLocked(e)
		r.stats.Dropped++
		return nil, false, ErrMalformed
	}

	if payloadEnd > e.size {
		add := payloadEnd - e.size
		if !r.ensureCapacityLocked(add, e) {
			r.dropEntryLocked(e)
			r.stats.Dropped++
			return nil, false, ErrReassemblyLimit
		}
		r.bytes += add
		e.size = payloadEnd
	}
	if payloadEnd > len(e.data) {
		grow := payloadEnd - len(e.data)
		e.data = append(e.data, make([]byte, grow)...)
		e.present = append(e.present, make([]bool, grow)...)
	}

	for i, v := range payload {
		idx := info.FragOff + i
		if e.present[idx] && e.data[idx] != v {
			r.dropEntryLocked(e)
			r.stats.Dropped++
			return nil, false, ErrMalformed
		}
	}
	copy(e.data[info.FragOff:payloadEnd], payload)
	for i := info.FragOff; i < payloadEnd; i++ {
		e.present[i] = true
	}
	e.lastSeen = now

	maxPacketLen := maxIPv4PacketLen
	if e.version == V6 {
		maxPacketLen = maxIPv6PacketLen
	}
	if e.first && e.final >= 0 && e.headerLen+e.final > maxPacketLen {
		r.dropEntryLocked(e)
		r.stats.Dropped++
		return nil, false, ErrMalformed
	}
	if !e.first || e.final < 0 || e.final > len(e.data) {
		return nil, false, nil
	}
	for i := 0; i < e.final; i++ {
		if !e.present[i] {
			return nil, false, nil
		}
	}

	out = r.assembleLocked(e)
	return out, true, nil
}

func (r *reassembler) assembleLocked(e *fragEntry) *pkt.Buffer {
	total := e.headerLen + e.final
	var out *pkt.Buffer
	if r.pool != nil {
		out = r.pool.Get()
	} else {
		out = &pkt.Buffer{}
	}
	if cap(out.B) < total {
		out.B = make([]byte, total)
	} else {
		out.B = out.B[:total]
	}
	out.Off = 0
	out.Len = total
	out.Meta = e.meta

	copy(out.B[:e.headerLen], e.header[:e.headerLen])
	copy(out.B[e.headerLen:], e.data[:e.final])

	if e.version == V6 {
		// Drop the Fragment header, point the preceding Next Header at the
		// fragmentable part and install the reassembled IPv6 payload length.
		binary.BigEndian.PutUint16(out.B[4:6], uint16(total-minIPv6Header))
		if e.prevNextOff >= 0 && e.prevNextOff < e.headerLen {
			out.B[e.prevNextOff] = e.fragNext
		}
	} else {
		// Strip the fragment flags/offset, install the final length, and
		// refresh the header checksum. Preserve DF from the first fragment.
		binary.BigEndian.PutUint16(out.B[2:4], uint16(total))
		flags := binary.BigEndian.Uint16(out.B[6:8])
		flags &= 0x4000
		binary.BigEndian.PutUint16(out.B[6:8], flags)
		out.B[10], out.B[11] = 0, 0
		UpdateChecksum(out.B[:e.headerLen], Info{Version: V4, IHL: e.headerLen})
	}

	r.dropEntryLocked(e)
	r.stats.Reassembled++
	return out
}

// GC expires incomplete datagrams older than the configured timeout.
func (r *reassembler) GC(now int64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.expireLocked(now)
}

// Stats returns a snapshot of reassembly counters.
func (r *reassembler) Stats() FragStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

func (r *reassembler) expireLocked(now int64) int {
	timeout := int64(r.cfg.Timeout / time.Nanosecond)
	if timeout <= 0 {
		timeout = int64(defaultFragTimeout)
	}
	n := 0
	for _, e := range r.entries {
		age := now - e.lastSeen
		if age > timeout {
			r.dropEntryLocked(e)
			n++
		}
	}
	r.stats.Timeouts += uint64(n)
	return n
}

func (r *reassembler) evictForKeyLocked() bool {
	for len(r.entries) >= r.cfg.MaxKeys {
		victim := r.oldestLocked(nil)
		if victim == nil {
			return false
		}
		r.dropEntryLocked(victim)
		r.stats.Dropped++
	}
	return true
}

func (r *reassembler) ensureCapacityLocked(add int, exclude *fragEntry) bool {
	if add < 0 {
		add = 0
	}
	if add > r.cfg.MaxBytes {
		return false
	}
	for r.bytes+add > r.cfg.MaxBytes {
		victim := r.oldestLocked(exclude)
		if victim == nil {
			return false
		}
		r.dropEntryLocked(victim)
		r.stats.Dropped++
	}
	return true
}

func (r *reassembler) oldestLocked(exclude *fragEntry) *fragEntry {
	var oldest *fragEntry
	for _, e := range r.entries {
		if e == exclude {
			continue
		}
		if oldest == nil || e.lastSeen < oldest.lastSeen ||
			(e.lastSeen == oldest.lastSeen && e.seq < oldest.seq) {
			oldest = e
		}
	}
	return oldest
}

func (r *reassembler) dropEntryLocked(e *fragEntry) {
	if e == nil {
		return
	}
	if cur, ok := r.entries[e.key]; ok && cur == e {
		delete(r.entries, e.key)
		r.bytes -= e.size
		if r.bytes < 0 {
			r.bytes = 0
		}
	}
}

func (r *reassembler) release(b *pkt.Buffer) {
	if r.pool != nil {
		r.pool.Put(b)
	}
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
