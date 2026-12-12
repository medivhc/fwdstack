// Package icmp implements ICMPv4/ICMPv6 local replies, error generation and
// rate limiting.
package icmp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"time"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/trace"
)

// ErrorKind selects the ICMP error to generate.
type ErrorKind uint8

const (
	ErrDestUnreach ErrorKind = iota
	ErrTimeExceeded
	ErrFragNeeded
	ErrParamProblem
)

const (
	defaultRate  = 100
	defaultBurst = 100

	icmpv4EchoRequest = 8
	icmpv4EchoReply   = 0
	icmpv6EchoRequest = 128
	icmpv6EchoReply   = 129

	icmpv6MinMTU = 1280
	icmpv4MaxLen = 576

	protoICMPv4 = 1
	protoICMPv6 = 58
)

var (
	// ErrChecksum reports an ICMP checksum mismatch.
	ErrChecksum = errors.New("icmp: bad checksum")
	// ErrMalformed reports a truncated or structurally invalid ICMP packet.
	ErrMalformed = fmt.Errorf("icmp: %w", ip.ErrMalformed)
	// ErrRateLimited reports that the token bucket denied an error packet.
	ErrRateLimited = errors.New("icmp: rate limited")
	// ErrSuppressed reports that RFC 792/4443 rules forbid an error reply.
	ErrSuppressed = errors.New("icmp: error suppressed")
	// ErrInvalidKind reports an unknown ErrorKind.
	ErrInvalidKind = errors.New("icmp: invalid error kind")
	// ErrNoTx reports that the handler has no egress path.
	ErrNoTx = errors.New("icmp: no tx")
)

// Config configures ICMP rate limiting.
type Config struct {
	Rate  int
	Burst int
	// Now is an optional clock (monotonic nanoseconds) for deterministic
	// tests. A nil Now uses time.Now.
	Now func() int64
	// Trace is optional; nil disables event emission.
	Trace *trace.Tracer
}

// String returns the wire name of an error kind.
func (k ErrorKind) String() string {
	switch k {
	case ErrDestUnreach:
		return "dest_unreach"
	case ErrTimeExceeded:
		return "time_exceeded"
	case ErrFragNeeded:
		return "frag_needed"
	case ErrParamProblem:
		return "param_problem"
	default:
		return "unknown"
	}
}

// Tx delivers locally generated packets to the egress path.
type Tx interface {
	Send(b *pkt.Buffer) error
}

// Handler processes locally destined ICMP and generates errors.
type Handler interface {
	// Handle handles ICMP destined to the local stack.
	Handle(b *pkt.Buffer, info ip.Info, now int64) (handled bool, err error)
	// SendError generates an ICMP error quoting orig and hands it to egress.
	SendError(kind ErrorKind, orig *pkt.Buffer, info ip.Info, mtu int) error
}

type bucket struct {
	tokens float64
	last   int64
}

type limitKey struct {
	dst  netip.Addr
	kind ErrorKind
}

// Limiter is a token-bucket rate limiter keyed by destination address and
// error kind.
type Limiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	buckets map[limitKey]*bucket
}

// NewLimiter returns an ICMP rate limiter.
func NewLimiter(cfg Config) *Limiter {
	rate := float64(cfg.Rate)
	if rate <= 0 {
		rate = defaultRate
	}
	burst := float64(cfg.Burst)
	if burst <= 0 {
		burst = defaultBurst
	}
	return &Limiter{
		rate:    rate,
		burst:   burst,
		buckets: make(map[limitKey]*bucket),
	}
}

// Allow consumes one token for dst/kind at now (monotonic nanoseconds). It
// reports whether the packet may be sent.
func (l *Limiter) Allow(dst netip.Addr, kind ErrorKind, now int64) bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	key := limitKey{dst: dst.Unmap(), kind: kind}
	b := l.buckets[key]
	if b == nil {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	} else if now > b.last {
		b.tokens += float64(now-b.last) * l.rate / float64(time.Second)
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
		b.last = now
	} else if now < b.last {
		b.last = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// handler is the default ICMP handler.
type handler struct {
	tx      Tx
	trace   *trace.Tracer
	limiter *Limiter
	now     func() int64
}

// NewHandler returns an ICMP handler.
func NewHandler(cfg Config, tx Tx) Handler {
	now := cfg.Now
	if now == nil {
		now = func() int64 { return time.Now().UnixNano() }
	}
	return &handler{tx: tx, trace: cfg.Trace, limiter: NewLimiter(cfg), now: now}
}

// Handle processes an ICMP packet destined to the local stack.
func (h *handler) Handle(b *pkt.Buffer, info ip.Info, now int64) (bool, error) {
	// Fragments must be reassembled before any transport handler inspects the
	// L4 header. Report "not handled" so the forwarder can feed the datagram to
	// its reassembler instead of consuming a partial ICMP message here.
	if info.IsFrag {
		return false, nil
	}
	switch info.Proto {
	case protoICMPv4:
		if info.Version != ip.V4 {
			h.familyMismatch(info, "icmpv4")
			return true, ErrMalformed
		}
		return h.handleV4(b, info)
	case protoICMPv6:
		if info.Version != ip.V6 {
			h.familyMismatch(info, "icmpv6")
			return true, ErrMalformed
		}
		return h.handleV6(b, info)
	default:
		return false, nil
	}
}

// familyMismatch records a protocol/version mismatch. Reply builders call the
// netip As4/As16 accessors, which panic on the wrong address family, so a
// mismatched packet must be rejected before any reply is constructed.
func (h *handler) familyMismatch(info ip.Info, protocol string) {
	if h.trace == nil {
		return
	}
	family := "ipv4"
	if info.Version == ip.V6 {
		family = "ipv6"
	}
	h.observe(trace.LevelWarn, "icmp.handle.error",
		trace.Str("reason", "family_mismatch"),
		trace.Str("family", family),
		trace.Str("protocol", protocol),
		trace.Str("src", info.Src.String()),
		trace.Str("dst", info.Dst.String()),
	)
}

func (h *handler) handleV4(b *pkt.Buffer, info ip.Info) (bool, error) {
	msg, ok := l4(b, info)
	if !ok || len(msg) < 8 {
		if h.trace != nil {
			h.observe(trace.LevelWarn, "icmp.handle.error",
				trace.Str("reason", "malformed"),
				trace.Str("family", "ipv4"),
				trace.Str("src", info.Src.String()),
				trace.Str("dst", info.Dst.String()),
			)
		}
		return true, ErrMalformed
	}
	if ip.Checksum(msg) != 0 {
		if h.trace != nil {
			h.observe(trace.LevelWarn, "icmp.handle.error",
				trace.Str("reason", "checksum"),
				trace.Str("family", "ipv4"),
				trace.Str("src", info.Src.String()),
				trace.Str("dst", info.Dst.String()),
			)
		}
		return true, ErrChecksum
	}
	if msg[0] != icmpv4EchoRequest {
		// Echo replies, errors and unsupported types are consumed locally.
		return true, nil
	}
	err := h.send(h.replyV4(msg, info))
	h.traceEcho("ipv4", msg, info, err)
	return true, err
}

func (h *handler) handleV6(b *pkt.Buffer, info ip.Info) (bool, error) {
	msg, ok := l4(b, info)
	if !ok || len(msg) < 8 {
		if h.trace != nil {
			h.observe(trace.LevelWarn, "icmp.handle.error",
				trace.Str("reason", "malformed"),
				trace.Str("family", "ipv6"),
				trace.Str("src", info.Src.String()),
				trace.Str("dst", info.Dst.String()),
			)
		}
		return true, ErrMalformed
	}
	if ip.L4Checksum(info.Src, info.Dst, protoICMPv6, msg) != 0 {
		if h.trace != nil {
			h.observe(trace.LevelWarn, "icmp.handle.error",
				trace.Str("reason", "checksum"),
				trace.Str("family", "ipv6"),
				trace.Str("src", info.Src.String()),
				trace.Str("dst", info.Dst.String()),
			)
		}
		return true, ErrChecksum
	}
	if msg[0] != icmpv6EchoRequest {
		return true, nil
	}
	err := h.send(h.replyV6(msg, info))
	h.traceEcho("ipv6", msg, info, err)
	return true, err
}

func (h *handler) observe(level trace.Level, event string, kv ...trace.Field) {
	if h.trace == nil {
		return
	}
	h.trace.EmitRoot(level, event, kv...)
}

func (h *handler) traceEcho(family string, msg []byte, info ip.Info, err error) {
	if h.trace == nil {
		return
	}
	level := trace.LevelInfo
	if err != nil {
		level = trace.LevelError
	}
	h.trace.EmitRoot(level, "icmp.echo",
		trace.Str("family", family),
		trace.Str("src", info.Src.String()),
		trace.Str("dst", info.Dst.String()),
		trace.Int("bytes", int64(len(msg))),
		trace.Bool("ok", err == nil),
	)
	if err != nil {
		h.trace.EmitRoot(trace.LevelError, "icmp.tx_error",
			trace.Str("event", "icmp.echo"),
			trace.Str("dst", info.Src.String()),
			trace.Str("err", err.Error()),
		)
	}
}

func (h *handler) send(b *pkt.Buffer) error {
	if h.tx == nil {
		return ErrNoTx
	}
	return h.tx.Send(b)
}

func (h *handler) replyV4(msg []byte, info ip.Info) *pkt.Buffer {
	l4 := append([]byte(nil), msg...)
	l4[0], l4[1] = icmpv4EchoReply, 0
	l4[2], l4[3] = 0, 0
	binary.BigEndian.PutUint16(l4[2:4], ip.Checksum(l4))

	total := 20 + len(l4)
	out := make([]byte, total)
	out[0] = 0x45
	out[1] = info.DSCP<<2 | info.ECN&0x03
	binary.BigEndian.PutUint16(out[2:4], uint16(total))
	out[8] = 64
	out[9] = protoICMPv4
	src, dst := info.Dst.Unmap().As4(), info.Src.Unmap().As4()
	copy(out[12:16], src[:])
	copy(out[16:20], dst[:])
	copy(out[20:], l4)
	ip.UpdateChecksum(out, ip.Info{Version: ip.V4, IHL: 20})
	return &pkt.Buffer{B: out, Len: total}
}

func (h *handler) replyV6(msg []byte, info ip.Info) *pkt.Buffer {
	l4 := append([]byte(nil), msg...)
	l4[0], l4[1] = icmpv6EchoReply, 0
	l4[2], l4[3] = 0, 0
	binary.BigEndian.PutUint16(l4[2:4], ip.L4Checksum(info.Dst, info.Src, protoICMPv6, l4))

	total := 40 + len(l4)
	out := make([]byte, total)
	tc := info.DSCP<<2 | info.ECN&0x03
	out[0] = 0x60 | tc>>4
	out[1] = (tc & 0x0f) << 4
	binary.BigEndian.PutUint16(out[4:6], uint16(len(l4)))
	out[6] = protoICMPv6
	out[7] = 64
	src, dst := info.Dst.As16(), info.Src.As16()
	copy(out[8:24], src[:])
	copy(out[24:40], dst[:])
	copy(out[40:], l4)
	return &pkt.Buffer{B: out, Len: total}
}

// SendError generates an ICMP error and hands it to egress.
func (h *handler) SendError(kind ErrorKind, orig *pkt.Buffer, info ip.Info, mtu int) error {
	var span trace.Span
	if h.trace != nil {
		span = h.trace.Child(h.trace.Root(), "icmp.error")
		defer h.trace.End(span)
	}

	if orig == nil {
		h.emitSpan(span, trace.LevelWarn, "icmp.error.invalid",
			trace.Str("reason", "nil_packet"),
			trace.Str("kind", kind.String()),
		)
		return ErrMalformed
	}
	if kind > ErrParamProblem {
		h.emitSpan(span, trace.LevelWarn, "icmp.error.invalid",
			trace.Str("reason", "kind"),
			trace.Str("kind", kind.String()),
		)
		return ErrInvalidKind
	}
	// The reply builders select As4/As16 from info.Version. Reject an Info
	// whose addresses do not belong to that family instead of panicking.
	if (info.Version == ip.V4 && (!info.Src.Is4() || !info.Dst.Is4())) ||
		(info.Version == ip.V6 && (!info.Src.Is6() || !info.Dst.Is6())) {
		h.emitSpan(span, trace.LevelWarn, "icmp.error.invalid",
			trace.Str("reason", "family_mismatch"),
			trace.Str("src", info.Src.String()),
			trace.Str("dst", info.Dst.String()),
		)
		return ErrMalformed
	}
	if h.suppressed(orig, info) {
		h.emitSpan(span, trace.LevelWarn, "icmp.error_suppressed",
			trace.Str("kind", kind.String()),
			trace.Str("src", info.Src.String()),
			trace.Str("dst", info.Dst.String()),
		)
		return ErrSuppressed
	}
	if !h.limiter.Allow(info.Src, kind, h.now()) {
		h.emitSpan(span, trace.LevelWarn, "icmp.rate_limited",
			trace.Str("kind", kind.String()),
			trace.Str("dst", info.Src.String()),
		)
		return ErrRateLimited
	}

	var err error
	switch info.Version {
	case ip.V4:
		err = h.sendErrorV4(kind, orig, info, mtu)
	case ip.V6:
		err = h.sendErrorV6(kind, orig, info, mtu)
	default:
		err = ErrMalformed
	}
	if err != nil {
		h.emitSpan(span, trace.LevelError, "icmp.tx_error",
			trace.Str("event", "icmp.error"),
			trace.Str("kind", kind.String()),
			trace.Str("dst", info.Src.String()),
			trace.Str("err", err.Error()),
		)
		return err
	}
	h.emitSpan(span, trace.LevelInfo, "icmp.error",
		trace.Str("kind", kind.String()),
		trace.Str("src", info.Dst.String()),
		trace.Str("dst", info.Src.String()),
		trace.Int("mtu", int64(mtu)),
	)
	return nil
}

func (h *handler) emitSpan(span trace.Span, level trace.Level, event string, kv ...trace.Field) {
	if h.trace == nil {
		return
	}
	h.trace.Emit(span, level, event, kv...)
}

// suppressed implements the RFC 792/4443 rules that forbid generating an ICMP
// error for a packet.
func (h *handler) suppressed(orig *pkt.Buffer, info ip.Info) bool {
	src := info.Src.Unmap()
	dst := info.Dst.Unmap()
	if !src.IsValid() || src.IsUnspecified() || src.IsMulticast() {
		return true
	}
	if !dst.IsValid() || dst.IsMulticast() {
		return true
	}
	if src.Is4() && src == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return true
	}
	if dst.Is4() && dst == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return true
	}
	if info.IsFrag {
		return true
	}
	msg, ok := l4(orig, info)
	if !ok || len(msg) == 0 {
		return true
	}
	switch info.Proto {
	case protoICMPv4:
		switch msg[0] {
		case 3, 4, 5, 11, 12:
			return true
		}
	case protoICMPv6:
		// Types below 128 are ICMPv6 error messages.
		if msg[0] < 128 {
			return true
		}
	}
	return false
}

func (h *handler) sendErrorV4(kind ErrorKind, orig *pkt.Buffer, info ip.Info, mtu int) error {
	typ, code := uint8(3), uint8(3)
	switch kind {
	case ErrDestUnreach:
		typ, code = 3, 3
	case ErrTimeExceeded:
		typ, code = 11, 0
	case ErrFragNeeded:
		typ, code = 3, 4
	case ErrParamProblem:
		typ, code = 12, 0
	}

	raw := orig.Bytes()
	quoteLen := info.IHL + 8
	if quoteLen > len(raw) {
		quoteLen = len(raw)
	}
	if max := icmpv4MaxLen - 20 - 8; quoteLen > max {
		quoteLen = max
	}

	msg := make([]byte, 8+quoteLen)
	msg[0], msg[1] = typ, code
	if kind == ErrFragNeeded {
		if mtu < 0 {
			mtu = 0
		}
		if mtu > 0xffff {
			mtu = 0xffff
		}
		binary.BigEndian.PutUint16(msg[6:8], uint16(mtu))
	}
	copy(msg[8:], raw[:quoteLen])
	binary.BigEndian.PutUint16(msg[2:4], ip.Checksum(msg))

	total := 20 + len(msg)
	out := make([]byte, total)
	out[0] = 0x45
	binary.BigEndian.PutUint16(out[2:4], uint16(total))
	out[8] = 64
	out[9] = protoICMPv4
	src, dst := info.Dst.Unmap().As4(), info.Src.Unmap().As4()
	copy(out[12:16], src[:])
	copy(out[16:20], dst[:])
	copy(out[20:], msg)
	ip.UpdateChecksum(out, ip.Info{Version: ip.V4, IHL: 20})
	return h.send(&pkt.Buffer{B: out, Len: total})
}

func (h *handler) sendErrorV6(kind ErrorKind, orig *pkt.Buffer, info ip.Info, mtu int) error {
	typ, code := uint8(1), uint8(4)
	switch kind {
	case ErrDestUnreach:
		typ, code = 1, 4
	case ErrTimeExceeded:
		typ, code = 3, 0
	case ErrFragNeeded:
		typ, code = 2, 0
	case ErrParamProblem:
		typ, code = 4, 0
	}

	raw := orig.Bytes()
	quoteLen := info.IHL + 8
	if quoteLen > len(raw) {
		quoteLen = len(raw)
	}
	if max := icmpv6MinMTU - 40 - 8; quoteLen > max {
		quoteLen = max
	}

	msg := make([]byte, 8+quoteLen)
	msg[0], msg[1] = typ, code
	if kind == ErrFragNeeded {
		if mtu < icmpv6MinMTU {
			mtu = icmpv6MinMTU
		}
		binary.BigEndian.PutUint32(msg[4:8], uint32(mtu))
	}
	copy(msg[8:], raw[:quoteLen])
	binary.BigEndian.PutUint16(msg[2:4], ip.L4Checksum(info.Dst, info.Src, protoICMPv6, msg))

	total := 40 + len(msg)
	out := make([]byte, total)
	out[0] = 0x60
	binary.BigEndian.PutUint16(out[4:6], uint16(len(msg)))
	out[6] = protoICMPv6
	out[7] = 64
	src, dst := info.Dst.As16(), info.Src.As16()
	copy(out[8:24], src[:])
	copy(out[24:40], dst[:])
	copy(out[40:], msg)
	return h.send(&pkt.Buffer{B: out, Len: total})
}

func l4(b *pkt.Buffer, info ip.Info) ([]byte, bool) {
	if b == nil || info.L4Off < 0 || info.L4Len < 0 {
		return nil, false
	}
	raw := b.Bytes()
	if info.L4Off > len(raw) || info.L4Len > len(raw)-info.L4Off {
		return nil, false
	}
	return raw[info.L4Off : info.L4Off+info.L4Len], true
}
