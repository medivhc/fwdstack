package native

import (
	"time"

	"github.com/medivhc/fwdstack/internal/trace"
)

// Config configures the native TCP termination engine.
type Config struct {
	// MaxConns bounds established and in-flight connections. Default 1024.
	MaxConns int
	// RecvBuffer is the per-connection receive buffer in bytes. Default 1 MiB.
	RecvBuffer int
	// SendBuffer is the per-connection send buffer in bytes. Default 1 MiB.
	SendBuffer int
	// MSS is the maximum segment size advertised and used for sending.
	// Zero selects 1460 for IPv4 and 1440 for IPv6.
	MSS int
	// Backlog is the listener accept queue length. Default 128.
	Backlog int
	// WindowScale is the receive window scale advertised in SYN. Default 7;
	// zero disables scaling.
	WindowScale uint8

	// InitialRTO is the initial retransmission timeout. Default 1s.
	InitialRTO time.Duration
	// MinRTO and MaxRTO clamp the computed retransmission timeout.
	MinRTO time.Duration
	MaxRTO time.Duration
	// MaxRetransmits aborts a connection after this many retries. Default 8.
	MaxRetransmits int
	// TimeWait is the 2MSL interval. Default 60s.
	TimeWait time.Duration
	// TickInterval is the protocol timer period. Default 50ms.
	TickInterval time.Duration
	// MaxCwnd caps the congestion window in bytes. Default 4 MiB.
	MaxCwnd int

	// IdleTimeout closes a connection that has seen no inbound segment and no
	// application read/write for this duration. Default 10 minutes.
	IdleTimeout time.Duration
	// ShutdownGrace bounds how long Close waits for graceful FIN shutdown
	// before forcing RST. Default 5 seconds.
	ShutdownGrace time.Duration

	// ConnRate is the maximum number of new inbound connections accepted per
	// second. Zero disables connection rate limiting.
	ConnRate int
	// ConnBurst is the token bucket burst size. Zero uses ConnRate.
	ConnBurst int
	// MaxConnsPerListener caps live connections per listener. Zero means the
	// global MaxConns limit only.
	MaxConnsPerListener int

	// Now is the injectable nanosecond clock (monotonic). nil uses time.Now.
	Now func() int64
	// ISN returns initial sequence numbers. nil uses a seeded counter.
	ISN func() uint32
	// Trace is optional; nil disables event emission.
	Trace *trace.Tracer
}

// DefaultConfig returns production defaults.
func DefaultConfig() Config {
	return Config{
		MaxConns:       1024,
		RecvBuffer:     1 << 20,
		SendBuffer:     1 << 20,
		MSS:            1460,
		Backlog:        128,
		WindowScale:    7,
		InitialRTO:     time.Second,
		MinRTO:         200 * time.Millisecond,
		MaxRTO:         60 * time.Second,
		MaxRetransmits: 8,
		TimeWait:       60 * time.Second,
		TickInterval:   50 * time.Millisecond,
		MaxCwnd:        4 << 20,
		IdleTimeout:    10 * time.Minute,
		ShutdownGrace:  5 * time.Second,
	}
}

func (c Config) normalize() Config {
	d := DefaultConfig()
	if c.MaxConns <= 0 {
		c.MaxConns = d.MaxConns
	}
	if c.RecvBuffer <= 0 {
		c.RecvBuffer = d.RecvBuffer
	}
	if c.SendBuffer <= 0 {
		c.SendBuffer = d.SendBuffer
	}
	if c.MSS <= 0 {
		c.MSS = d.MSS
	}
	if c.Backlog <= 0 {
		c.Backlog = d.Backlog
	}
	if c.WindowScale > 14 {
		c.WindowScale = 14
	}
	if c.InitialRTO <= 0 {
		c.InitialRTO = d.InitialRTO
	}
	if c.MinRTO <= 0 {
		c.MinRTO = d.MinRTO
	}
	if c.MaxRTO < c.MinRTO {
		c.MaxRTO = d.MaxRTO
	}
	if c.MaxRetransmits <= 0 {
		c.MaxRetransmits = d.MaxRetransmits
	}
	if c.TimeWait < 0 {
		c.TimeWait = 0
	}
	if c.TimeWait == 0 {
		c.TimeWait = d.TimeWait
	}
	if c.TickInterval <= 0 {
		c.TickInterval = d.TickInterval
	}
	if c.MaxCwnd <= 0 {
		c.MaxCwnd = d.MaxCwnd
	}
	if c.IdleTimeout <= 0 {
		c.IdleTimeout = d.IdleTimeout
	}
	if c.ShutdownGrace <= 0 {
		c.ShutdownGrace = d.ShutdownGrace
	}
	if c.ConnRate < 0 {
		c.ConnRate = 0
	}
	if c.ConnBurst < 0 {
		c.ConnBurst = 0
	}
	if c.ConnRate > 0 && c.ConnBurst == 0 {
		c.ConnBurst = c.ConnRate
	}
	if c.MaxConnsPerListener < 0 {
		c.MaxConnsPerListener = 0
	}
	if c.Now == nil {
		c.Now = func() int64 { return time.Now().UnixNano() }
	}
	return c
}
