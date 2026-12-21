// Package config defines the runtime configuration, its defaults, loading and
// validation.
package config

import "time"

// Config is the root fwdstack configuration.
type Config struct {
	Ifaces    []IfaceConfig   `yaml:"ifaces,omitempty" json:"ifaces,omitempty"`
	Routes    []RouteConfig   `yaml:"routes,omitempty" json:"routes,omitempty"`
	Conntrack ConntrackConfig `yaml:"conntrack" json:"conntrack"`
	NAT       NATConfig       `yaml:"nat" json:"nat"`
	ICMP      ICMPConfig      `yaml:"icmp" json:"icmp"`
	TCP       TCPConfig       `yaml:"tcp" json:"tcp"`
	Queues    []QueueConfig   `yaml:"queues,omitempty" json:"queues,omitempty"`
	PortMap   []PortMapConfig `yaml:"port_map,omitempty" json:"port_map,omitempty"`
	LogLevel  string          `yaml:"log_level" json:"log_level"`
	Trace     bool            `yaml:"trace" json:"trace"`
	// TracePath is the NDJSON output path for trace events. Empty means the
	// tracekit default ./out/trace.ndjson; "-" keeps events in memory only.
	TracePath string        `yaml:"trace_path" json:"trace_path"`
	Metrics   MetricsConfig `yaml:"metrics" json:"metrics"`
}

// MetricsConfig controls the resident runtime-observation HTTP endpoint. When
// Enabled is true the daemon listens on Listen and serves GET /metrics
// (Prometheus text exposition format) and GET /debug/fwdstats (the same
// stable JSON shape as -stats-json) while the data plane is running.
type MetricsConfig struct {
	Enabled bool   `yaml:"enabled" json:"enabled"`
	Listen  string `yaml:"listen" json:"listen"`
}

// IfaceConfig describes one TUN/link interface.
type IfaceConfig struct {
	Name    string   `yaml:"name" json:"name"`
	MTU     int      `yaml:"mtu" json:"mtu"`
	Addrs   []string `yaml:"addrs" json:"addrs"` // "192.0.2.1/24"
	Forward bool     `yaml:"forward" json:"forward"`
	Queue   string   `yaml:"queue" json:"queue"` // queue kind; empty means direct write
}

// RouteConfig is one routing table entry.
type RouteConfig struct {
	Dst     string `yaml:"dst" json:"dst"` // "0.0.0.0/0"
	Gateway string `yaml:"gateway" json:"gateway"`
	Iface   string `yaml:"iface" json:"iface"`
	Metric  int    `yaml:"metric" json:"metric"`
}

// ConntrackConfig configures the connection tracking table.
type ConntrackConfig struct {
	MaxEntries         int           `yaml:"max_entries" json:"max_entries"`
	Buckets            int           `yaml:"buckets" json:"buckets"`
	GCInterval         time.Duration `yaml:"gc_interval" json:"gc_interval"`
	TCPLoose           bool          `yaml:"tcp_loose" json:"tcp_loose"`
	TCPLiberal         bool          `yaml:"tcp_liberal" json:"tcp_liberal"`
	EstablishedTimeout time.Duration `yaml:"established_timeout" json:"established_timeout"`
}

// NATConfig configures NAT44.
type NATConfig struct {
	Enabled bool         `yaml:"enabled" json:"enabled"`
	Mode    string       `yaml:"mode" json:"mode"` // "endpoint-dependent" | "endpoint-independent"
	PortMin uint16       `yaml:"port_min" json:"port_min"`
	PortMax uint16       `yaml:"port_max" json:"port_max"`
	Hairpin bool         `yaml:"hairpin" json:"hairpin"`
	SNAT    []SNATConfig `yaml:"snat,omitempty" json:"snat,omitempty"`
	DNAT    []DNATConfig `yaml:"dnat,omitempty" json:"dnat,omitempty"`
}

// SNATConfig is one SNAT rule.
type SNATConfig struct {
	Iface  string `yaml:"iface" json:"iface"`
	Source string `yaml:"source" json:"source"`
	To     string `yaml:"to" json:"to"`
}

// DNATConfig is one DNAT rule.
type DNATConfig struct {
	Iface  string `yaml:"iface" json:"iface"`
	Proto  string `yaml:"proto" json:"proto"`
	Dest   string `yaml:"dest" json:"dest"` // external listen address
	To     string `yaml:"to" json:"to"`     // internal target
	Enable bool   `yaml:"enabled" json:"enabled"`
}

// ICMPConfig configures ICMP error generation and rate limiting.
type ICMPConfig struct {
	Rate  int `yaml:"rate" json:"rate"`
	Burst int `yaml:"burst" json:"burst"`
}

// TCPConfig configures the TCP termination plane.
type TCPConfig struct {
	MaxConns   int    `yaml:"max_conns" json:"max_conns"`
	RecvBuffer int    `yaml:"recv_buffer" json:"recv_buffer"`
	SendBuffer int    `yaml:"send_buffer" json:"send_buffer"`
	Congestion string `yaml:"congestion" json:"congestion"` // "cubic" | "reno"

	// IdleTimeout closes connections with no inbound traffic and no
	// application I/O for this long.
	IdleTimeout time.Duration `yaml:"idle_timeout" json:"idle_timeout"`
	// ShutdownGrace bounds how long shutdown waits for graceful FIN
	// completion before resetting the remaining connections.
	ShutdownGrace time.Duration `yaml:"shutdown_grace" json:"shutdown_grace"`
	// MaxConnsPerListener caps live connections per listener. Zero uses only
	// the global MaxConns limit.
	MaxConnsPerListener int `yaml:"max_conns_per_listener" json:"max_conns_per_listener"`
	// ConnRate is the maximum number of new inbound connections per second.
	// Zero disables rate limiting.
	ConnRate  int `yaml:"conn_rate" json:"conn_rate"`
	ConnBurst int `yaml:"conn_burst" json:"conn_burst"`
}

// QueueConfig selects and configures an egress queue.
type QueueConfig struct {
	Iface int               `yaml:"iface" json:"iface"`
	Kind  string            `yaml:"kind" json:"kind"`
	Limit int               `yaml:"limit" json:"limit"`
	Raw   map[string]string `yaml:"raw,omitempty" json:"raw,omitempty"`
}

// PortMapConfig is one -L/-R port mapping.
type PortMapConfig struct {
	ID          string        `yaml:"id" json:"id"`
	Direction   string        `yaml:"direction" json:"direction"` // "L" | "R"
	Proto       string        `yaml:"proto" json:"proto"`
	Bind        string        `yaml:"bind" json:"bind"`
	Target      string        `yaml:"target" json:"target"`
	IdleTimeout time.Duration `yaml:"idle_timeout" json:"idle_timeout"`
	MaxConns    int           `yaml:"max_conns" json:"max_conns"`
	Enabled     bool          `yaml:"enabled" json:"enabled"`
}

// DefaultMTU is applied to interfaces that omit an MTU.
const DefaultMTU = 1500

// DefaultMetricsListen is the loopback default for the resident metrics
// endpoint. It is only bound when metrics.enabled is true.
const DefaultMetricsListen = "127.0.0.1:9100"

// DefaultQueueLimit is applied to queues that omit a limit.
const DefaultQueueLimit = 10240

// MinMTU and MaxMTU bound configured interface MTUs.
const (
	MinMTU = 576
	MaxMTU = 65535
)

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
			Mode:    "endpoint-dependent",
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
		Metrics:   MetricsConfig{Listen: DefaultMetricsListen},
	}
}
