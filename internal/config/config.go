// Package config defines the runtime configuration and its validation.
package config

import (
	"time"

	"github.com/medivhc/fwdstack/internal/errs"
)

// Config is the root fwdstack configuration.
type Config struct {
	Ifaces    []IfaceConfig
	Routes    []RouteConfig
	Conntrack ConntrackConfig
	NAT       NATConfig
	ICMP      ICMPConfig
	TCP       TCPConfig
	Queues    []QueueConfig
	PortMap   []PortMapConfig
	LogLevel  string
	Trace     bool
	// TracePath is the NDJSON output path for trace events. Empty means the
	// tracekit default ./out/trace.ndjson; "-" keeps events in memory only.
	TracePath string
}

// IfaceConfig describes one TUN/link interface.
type IfaceConfig struct {
	Name    string
	MTU     int
	Addrs   []string // "192.0.2.1/24"
	Forward bool
	Queue   string // queue kind; empty means direct write
}

// RouteConfig is one routing table entry.
type RouteConfig struct {
	Dst     string // "0.0.0.0/0"
	Gateway string
	Iface   string
	Metric  int
}

// ConntrackConfig configures the connection tracking table.
type ConntrackConfig struct {
	MaxEntries         int
	Buckets            int
	GCInterval         time.Duration
	TCPLoose           bool
	TCPLiberal         bool
	EstablishedTimeout time.Duration
}

// NATConfig configures NAT44.
type NATConfig struct {
	Enabled bool
	Mode    string // "endpoint-dependent" | "endpoint-independent"
	PortMin uint16
	PortMax uint16
	Hairpin bool
	SNAT    []SNATConfig
	DNAT    []DNATConfig
}

// SNATConfig is one SNAT rule.
type SNATConfig struct {
	Iface  string
	Source string
	To     string
}

// DNATConfig is one DNAT rule.
type DNATConfig struct {
	Iface  string
	Proto  string
	Dest   string // external listen address
	To     string // internal target
	Enable bool
}

// ICMPConfig configures ICMP error generation and rate limiting.
type ICMPConfig struct {
	Rate  int
	Burst int
}

// TCPConfig configures the TCP termination plane.
type TCPConfig struct {
	MaxConns   int
	RecvBuffer int
	SendBuffer int
	Congestion string // "cubic" | "reno"

	// IdleTimeout closes connections with no inbound traffic and no
	// application I/O for this long.
	IdleTimeout time.Duration
	// ShutdownGrace bounds how long shutdown waits for graceful FIN
	// completion before resetting the remaining connections.
	ShutdownGrace time.Duration
	// MaxConnsPerListener caps live connections per listener. Zero uses only
	// the global MaxConns limit.
	MaxConnsPerListener int
	// ConnRate is the maximum number of new inbound connections per second.
	// Zero disables rate limiting.
	ConnRate  int
	ConnBurst int
}

// QueueConfig selects and configures an egress queue.
type QueueConfig struct {
	Iface int
	Kind  string
	Limit int
	Raw   map[string]string
}

// PortMapConfig is one -L/-R port mapping.
type PortMapConfig struct {
	ID          string
	Direction   string // "L" | "R"
	Proto       string
	Bind        string
	Target      string
	IdleTimeout time.Duration
	MaxConns    int
	Enabled     bool
}

// Default returns the built-in defaults.
func Default() Config {
	return Config{
		Conntrack: ConntrackConfig{
			MaxEntries:         65536,
			GCInterval:         time.Second,
			TCPLoose:           true,
			TCPLiberal:         false,
			EstablishedTimeout: 432000 * time.Second,
		},
		NAT: NATConfig{
			PortMin: 1024,
			PortMax: 65535,
		},
		ICMP: ICMPConfig{Rate: 100, Burst: 100},
		TCP: TCPConfig{
			MaxConns:            1024,
			RecvBuffer:          1 << 20,
			SendBuffer:          1 << 20,
			Congestion:          "cubic",
			IdleTimeout:         10 * time.Minute,
			ShutdownGrace:       5 * time.Second,
			MaxConnsPerListener: 0,
			ConnRate:            0,
			ConnBurst:           0,
		},
		LogLevel:  "info",
		TracePath: "./out/trace.ndjson",
	}
}

// Validate checks the configuration for internal consistency.
func (c Config) Validate() error {
	return errs.ErrNotImplemented
}

// Load reads and validates a configuration file.
func Load(path string) (Config, error) {
	return Config{}, errs.ErrNotImplemented
}
