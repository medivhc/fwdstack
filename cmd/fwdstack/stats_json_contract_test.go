package main

// CLI runtime-stats contract tests.
//
// Before P66 the daemon assembled a forwarding engine without a stats
// collector, so Engine.Snapshot() always returned zeroes and no operator-facing
// path existed to read runtime counters. These tests fix the two halves of the
// fix: runDataplane must assemble a real collector (observable through
// daemonOptions.Stats) and -stats-json must print exactly one JSON snapshot
// line whose counters match the traffic that crossed the data plane.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// statsDataplane is a two-interface data plane that records the collector the
// daemon assembled so the test can read a live snapshot after shutdown.
type statsDataplane struct {
	cfg       config.Config
	traceDir  string
	dev0      *scriptedDevice
	dev1      *scriptedDevice
	signals   chan os.Signal
	stdout    bytes.Buffer
	stderr    bytes.Buffer
	done      chan int
	collector *stats.Collector
}

func startStatsDataplane(t *testing.T, doc string, statsJSON bool) *statsDataplane {
	t.Helper()
	dir := t.TempDir()
	tracePath := filepath.Join(dir, "trace.ndjson")
	cfg, err := config.Parse([]byte(fmt.Sprintf("trace: true\ntrace_path: %q\n%s", tracePath, doc)))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	dp := &statsDataplane{
		cfg:      cfg,
		traceDir: dir,
		dev0:     newScriptedDevice("tun0"),
		dev1:     newScriptedDevice("tun1"),
		signals:  make(chan os.Signal, 1),
		done:     make(chan int, 1),
	}
	devs := map[string]*scriptedDevice{"tun0": dp.dev0, "tun1": dp.dev1}
	ready := make(chan *stats.Collector, 1)
	go func() {
		dp.done <- runDataplane(context.Background(), cfg, 0, &dp.stdout, &dp.stderr, daemonOptions{
			Signals: dp.signals,
			OpenDevice: func(c tunio.Config) (tunio.Device, error) {
				return devs[c.Name], nil
			},
			OnStats: func(c *stats.Collector) {
				ready <- c
			},
			StatsJSON: statsJSON,
		})
	}()
	select {
	case dp.collector = <-ready:
	case <-time.After(3 * time.Second):
		t.Fatalf("runDataplane did not assemble a stats collector (stdout=%q stderr=%q)",
			dp.stdout.String(), dp.stderr.String())
	}
	return dp
}

// TestContractDataplaneAssemblesStatsCollector pins that the daemon wires a
// real collector into forward.Dependencies: after two forwarded packets the
// collector must show 2 packets / 62 bytes globally and on the ingress
// interface, instead of the all-zero snapshot a missing collector produces.
func TestContractDataplaneAssemblesStatsCollector(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
    forward: true
  - name: tun1
    addrs: [10.0.1.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
  - dst: 10.0.1.0/24
    iface: tun1
`
	dp := startStatsDataplane(t, doc, false)
	if dp.collector == nil {
		t.Fatal("runDataplane did not expose a stats collector")
	}
	src := netip.MustParseAddr("10.0.0.2")
	dst := netip.MustParseAddrPort("10.0.1.2:5353")
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40000), dst, []byte("s01"))
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("s02"))
	for i := 0; i < 2; i++ {
		select {
		case <-dp.dev1.writeCh:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for forwarded packet %d (stdout=%q stderr=%q)",
				i, dp.stdout.String(), dp.stderr.String())
		}
	}

	snap := dp.collector.Snapshot()
	if snap.Global.Packets != 2 || snap.Global.Bytes != 62 {
		t.Fatalf("global counters = %+v, want 2 packets / 62 bytes", snap.Global)
	}
	if got := snap.Ifaces[0].Counters; got.Packets != 2 || got.Bytes != 62 {
		t.Fatalf("iface 0 counters = %+v, want 2 packets / 62 bytes", got)
	}
	if snap.Global.Drops != 0 {
		t.Fatalf("global drops = %d, want 0", snap.Global.Drops)
	}

	dp.shutdown(t)
	// Without -stats-json stdout must not contain a JSON object at all.
	if strings.Contains(dp.stdout.String(), `"uptime_ms"`) {
		t.Fatalf("stdout without -stats-json = %q, want no JSON snapshot", dp.stdout.String())
	}
}

// TestContractDataplaneStatsJSONSnapshot pins the -stats-json wire contract:
// exactly one JSON object line between the start and stop lines, decodable by
// encoding/json, with counters that match the traffic and maps keyed by
// decimal interface index.
func TestContractDataplaneStatsJSONSnapshot(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
    forward: true
  - name: tun1
    addrs: [10.0.1.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
  - dst: 10.0.1.0/24
    iface: tun1
queues:
  - iface: 1
    kind: fifo
    limit: 4
`
	dp := startStatsDataplane(t, doc, true)
	src := netip.MustParseAddr("10.0.0.2")
	dst := netip.MustParseAddrPort("10.0.1.2:5353")
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40000), dst, []byte("j01"))
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("j02"))
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40002), dst, []byte("j03"))
	for i := 0; i < 3; i++ {
		select {
		case <-dp.dev1.writeCh:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for forwarded packet %d (stdout=%q stderr=%q)",
				i, dp.stdout.String(), dp.stderr.String())
		}
	}
	dp.shutdown(t)

	lines := strings.Split(strings.TrimRight(dp.stdout.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("stdout lines = %d (%q), want start, JSON, stop", len(lines), dp.stdout.String())
	}
	if !strings.Contains(lines[0], "data plane started") {
		t.Fatalf("first stdout line = %q, want the start line", lines[0])
	}
	if !strings.Contains(lines[2], "data plane stopped (signal:terminated)") {
		t.Fatalf("last stdout line = %q, want the stop line", lines[2])
	}

	var got stats.Report
	if err := json.Unmarshal([]byte(lines[1]), &got); err != nil {
		t.Fatalf("stats JSON line is not decodable: %v\n%s", err, lines[1])
	}
	if got.Global.Packets != 3 || got.Global.Bytes != 93 {
		t.Fatalf("JSON global = %+v, want 3 packets / 93 bytes", got.Global)
	}
	if got.Global.Drops != 0 {
		t.Fatalf("JSON global drops = %d, want 0", got.Global.Drops)
	}
	if _, ok := got.Ifaces["0"]; !ok {
		t.Fatalf("JSON ifaces keys = %v, want decimal string key \"0\"", got.Ifaces)
	}
	if got.Ifaces["0"].Packets != 3 || got.Ifaces["0"].Bytes != 93 {
		t.Fatalf("JSON iface 0 = %+v, want 3 packets / 93 bytes", got.Ifaces["0"])
	}
	q1, ok := got.Queues["1"]
	if !ok {
		t.Fatalf("JSON queues keys = %v, want \"1\" for the mounted fifo", got.Queues)
	}
	if q1.Packets != 3 || q1.Bytes != 93 || q1.BacklogPacket != 0 {
		t.Fatalf("JSON queue 1 = %+v, want 3 packets / 93 bytes / 0 backlog", q1)
	}
}

// TestContractStatsJSONRequiresDataplane fixes the usage boundary: -stats-json
// is a data-plane flag and must be rejected with the other mode flags instead
// of being silently ignored.
func TestContractStatsJSONRequiresDataplane(t *testing.T) {
	path := writeConfig(t, "ifaces:\n  - name: tun0\n")
	for _, args := range [][]string{
		{"-config", path, "-check-config", "-stats-json"},
		{"-config", path, "-print-config", "-stats-json"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 2 {
			t.Fatalf("run(%v) exit = %d, want 2", args, code)
		}
		if !strings.Contains(stderr.String(), "-stats-json is only valid when starting the data plane") {
			t.Fatalf("run(%v) stderr = %q", args, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Fatalf("run(%v) stdout = %q, want empty", args, stdout.String())
		}
	}
}

func (dp *statsDataplane) shutdown(t *testing.T) {
	t.Helper()
	dp.signals <- syscall.SIGTERM
	select {
	case code := <-dp.done:
		if code != 0 {
			t.Fatalf("exit code = %d (stdout=%q stderr=%q)", code, dp.stdout.String(), dp.stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runDataplane did not stop after signal")
	}
	if dp.stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", dp.stderr.String())
	}
	for _, dev := range []*scriptedDevice{dp.dev0, dp.dev1} {
		select {
		case <-dev.closedCh:
		default:
			t.Fatalf("device %s was not closed on shutdown", dev.name)
		}
	}
}
