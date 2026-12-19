package config

import (
	"bytes"
	"io"
	"testing"
)

// benchConfig is representative of a production-shaped configuration: two
// interfaces, routes, NAT, TCP limits and two port mappings. It intentionally
// stays in the package so the benchmark measures parsing/validation rather
// than disk I/O.
const benchConfig = `
log_level: info
trace: true
trace_path: ./out/trace.ndjson
ifaces:
  - name: tun0
    mtu: 1500
    addrs: [10.0.0.1/24]
    forward: true
    queue: fifo
  - name: tun1
    mtu: 1500
    addrs: [203.0.113.1/24]
    forward: true
    queue: fifo
routes:
  - dst: 10.0.0.0/24
    iface: tun0
  - dst: 0.0.0.0/0
    gateway: 203.0.113.254
    iface: tun1
    metric: 100
conntrack:
  max_entries: 65536
  buckets: 16384
  gc_interval: 1s
  established_timeout: 120h
nat:
  enabled: true
  mode: endpoint-dependent
  port_min: 1024
  port_max: 65535
  snat:
    - iface: tun1
      source: 10.0.0.0/24
  dnat:
    - iface: tun1
      proto: tcp
      dest: 203.0.113.1:8080
      to: 10.0.0.2:80
      enabled: true
icmp:
  rate: 100
  burst: 100
tcp:
  max_conns: 1024
  recv_buffer: 1048576
  send_buffer: 1048576
  congestion: cubic
  idle_timeout: 10m
  shutdown_grace: 5s
  max_conns_per_listener: 256
  conn_rate: 100
  conn_burst: 200
queues:
  - iface: 0
    kind: fifo
    limit: 10240
  - iface: 1
    kind: fifo
    limit: 10240
port_map:
  - id: local-web
    direction: L
    proto: tcp
    bind: 127.0.0.1:8080
    target: 10.0.0.2:80
    idle_timeout: 5m
    max_conns: 128
    enabled: true
  - id: reverse-ssh
    direction: R
    proto: tcp
    bind: 0.0.0.0:9000
    target: 127.0.0.1:22
    idle_timeout: 10m
    max_conns: 32
    enabled: false
`

func BenchmarkParse(b *testing.B) {
	data := []byte(benchConfig)
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	for i := 0; i < b.N; i++ {
		if _, err := Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkValidate(b *testing.B) {
	cfg, err := Parse([]byte(benchConfig))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := cfg.Validate(); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkWrite measures the effective-config serializer behind
// -print-config and config.Write. The benchmark reuses one io.Discard sink so
// the number covers YAML encoding, not buffer growth.
func BenchmarkWrite(b *testing.B) {
	cfg, err := Parse([]byte(benchConfig))
	if err != nil {
		b.Fatal(err)
	}
	var size bytes.Buffer
	if err := Write(&size, cfg); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(size.Len()))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := Write(io.Discard, cfg); err != nil {
			b.Fatal(err)
		}
	}
}
