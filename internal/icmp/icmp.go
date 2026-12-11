// Package icmp implements ICMPv4/ICMPv6 local replies, error generation and
// rate limiting.
package icmp

import (
	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
)

// ErrorKind selects the ICMP error to generate.
type ErrorKind uint8

const (
	ErrDestUnreach ErrorKind = iota
	ErrTimeExceeded
	ErrFragNeeded
	ErrParamProblem
)

// Config configures ICMP rate limiting.
type Config struct {
	Rate  int
	Burst int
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

// Limiter is a token-bucket rate limiter.
type Limiter struct {
	rate  int
	burst int
}

// NewLimiter returns an ICMP rate limiter.
func NewLimiter(cfg Config) *Limiter {
	return &Limiter{rate: cfg.Rate, burst: cfg.Burst}
}

// handler is the default ICMP handler.
type handler struct {
	cfg Config
	tx  Tx
}

// NewHandler returns an ICMP handler.
func NewHandler(cfg Config, tx Tx) Handler {
	return &handler{cfg: cfg, tx: tx}
}

// Handle processes an ICMP packet destined to the local stack.
func (h *handler) Handle(b *pkt.Buffer, info ip.Info, now int64) (bool, error) {
	return false, errs.ErrNotImplemented
}

// SendError generates an ICMP error and hands it to egress.
func (h *handler) SendError(kind ErrorKind, orig *pkt.Buffer, info ip.Info, mtu int) error {
	return errs.ErrNotImplemented
}
