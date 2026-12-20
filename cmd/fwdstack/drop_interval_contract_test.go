package main

import (
	"bytes"
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/tunio"
)

// TestContractDataplaneShaperDropInterval fixes the CLI shaper AQM sampling
// datapath introduced by P63: drop_threshold=2 with drop_interval=2 on a
// limit=4/rate=800/burst=35b shaper mounted on tun1. The first packet writes
// immediately. The next two fill the queue to the threshold, then the sampler
// admits every second candidate, so p05 and p07 join the queue while p04 and
// p06 are dropped. Only two AQM drops reach forward.drop(reason=aqm); the
// admitted packets drain at real shaper deadlines in FIFO order, tun0 is never
// written, and SIGTERM closes both devices cleanly.
func TestContractDataplaneShaperDropInterval(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: [10.0.0.1/24]
    forward: true
  - name: tun1
    mtu: 1500
    addrs: [10.0.1.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
  - dst: 10.0.1.0/24
    iface: tun1
queues:
  - iface: 1
    kind: shaper
    limit: 4
    raw:
      rate: "800"
      burst: "35b"
      drop_threshold: "2"
      drop_interval: "2"
`
	dp := startAQMDataplane(t, doc)
	if len(dp.cfg.Queues) != 1 || dp.cfg.Queues[0].Raw["drop_threshold"] != "2" ||
		dp.cfg.Queues[0].Raw["drop_interval"] != "2" {
		t.Fatalf("parsed queues = %+v", dp.cfg.Queues)
	}
	src := netip.MustParseAddr("10.0.0.2")
	dst := netip.MustParseAddrPort("10.0.1.2:5353")
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40000), dst, []byte("p01"))
	first := dp.waitWrite(t, "first immediate shaper packet")
	t0 := time.Now()
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("p02"))
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40002), dst, []byte("p03"))
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40003), dst, []byte("p04"))
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40004), dst, []byte("p05"))
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40005), dst, []byte("p06"))
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40006), dst, []byte("p07"))
	second := dp.waitWrite(t, "second shaper packet after token refill")
	if elapsed := time.Since(t0); elapsed < 180*time.Millisecond {
		t.Fatalf("first delayed shaper packet arrived after %v, want >=180ms", elapsed)
	}
	third := dp.waitWrite(t, "third shaper packet after second refill")
	fourth := dp.waitWrite(t, "fourth shaper packet after third refill")
	assertAQMWrite(t, first, 40000, "p01", 0)
	assertAQMWrite(t, second, 40001, "p02", 0)
	assertAQMWrite(t, third, 40002, "p03", 0)
	assertAQMWrite(t, fourth, 40004, "p05", 0)
	// p07 was the fourth admitted candidate and reaches the hard limit; it
	// still drains once tokens refill, so the trace must show exactly the two
	// sampled AQM drops and no queue_full drop.
	dp.verifyShutdownAndTrace(t, "shaper", 4, 2)
}

// TestContractDataplanePrioDropInterval fixes the CLI prio AQM sampling
// datapath: drop_threshold=2/drop_interval=2 on a two-band prio queue. The
// shared sampler alternates drop/admit regardless of band, accepted high and
// low packets still drain in strict-priority order, and exactly two
// forward.drop(reason=aqm) events are recorded.
func TestContractDataplanePrioDropInterval(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: [10.0.0.1/24]
    forward: true
  - name: tun1
    mtu: 1500
    addrs: [10.0.1.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
  - dst: 10.0.1.0/24
    iface: tun1
queues:
  - iface: 1
    kind: prio
    limit: 4
    raw:
      rate: "800"
      burst: "35b"
      bands: "2"
      dscp: "46=0"
      default_band: "1"
      drop_threshold: "2"
      drop_interval: "2"
`
	dp := startAQMDataplane(t, doc)
	if len(dp.cfg.Queues) != 1 || dp.cfg.Queues[0].Raw["drop_interval"] != "2" {
		t.Fatalf("parsed queues = %+v", dp.cfg.Queues)
	}
	src := netip.MustParseAddr("10.0.0.2")
	dst := netip.MustParseAddrPort("10.0.1.2:5353")
	dp.dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40000), dst, []byte("h01"), 46, 0)
	first := dp.waitWrite(t, "first immediate prio packet")
	t0 := time.Now()
	dp.dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("l01"), 0, 0)
	dp.dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40002), dst, []byte("h02"), 46, 0)
	dp.dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40003), dst, []byte("h03"), 46, 0)
	dp.dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40004), dst, []byte("l02"), 0, 0)
	dp.dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40005), dst, []byte("l03"), 0, 0)
	second := dp.waitWrite(t, "second prio packet after token refill")
	if elapsed := time.Since(t0); elapsed < 180*time.Millisecond {
		t.Fatalf("first delayed prio packet arrived after %v, want >=180ms", elapsed)
	}
	third := dp.waitWrite(t, "third prio packet in strict-priority order")
	fourth := dp.waitWrite(t, "fourth prio packet in strict-priority order")
	// Queue after the first write: l01, h02 queued (threshold 2), h03 is
	// candidate 1 (drop), l02 candidate 2 (admit), l03 candidate 3 (drop).
	// Strict priority drains h02 before l01/l02.
	assertAQMWrite(t, first, 40000, "h01", 46)
	assertAQMWrite(t, second, 40002, "h02", 46)
	assertAQMWrite(t, third, 40001, "l01", 0)
	assertAQMWrite(t, fourth, 40004, "l02", 0)
	dp.verifyShutdownAndTrace(t, "prio", 4, 2)
}

// TestRunDataplaneDropIntervalInvalidRawFailsBeforeDeviceOpen pins the CLI
// rejection boundary for the new drop_interval knobs: every queue kind
// validates its interval before any device is opened, exits 1 with stage=queue
// and still flushes dataplane.start.error/dataplane.stop/trace.stop.
func TestRunDataplaneDropIntervalInvalidRawFailsBeforeDeviceOpen(t *testing.T) {
	cases := []struct {
		name string
		kind string
		raw  string
		want string
	}{
		{"fifo zero", "fifo", "    raw:\n      drop_interval: 0\n", "drop_interval"},
		{"fifo above max", "fifo", "    raw:\n      drop_interval: 65536\n", "drop_interval"},
		{"fifo non-integer", "fifo", "    raw:\n      drop_interval: half\n", "drop_interval"},
		{"shaper zero", "shaper", "    raw:\n      rate: 8mbit\n      drop_interval: 0\n", "drop_interval"},
		{"shaper negative", "shaper", "    raw:\n      rate: 8mbit\n      drop_interval: -3\n", "drop_interval"},
		{"prio above max", "prio", "    raw:\n      rate: 8mbit\n      drop_interval: 65536\n", "drop_interval"},
		{"fair flow zero", "fair", "    raw:\n      rate: 8mbit\n      flow_drop_interval: 0\n", "flow_drop_interval"},
		{"fair flow above max", "fair", "    raw:\n      rate: 8mbit\n      flow_drop_interval: 65536\n", "flow_drop_interval"},
		{"fair flow empty", "fair", "    raw:\n      rate: 8mbit\n      flow_drop_interval: \"\"\n", "flow_drop_interval"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tracePath := filepath.Join(dir, "trace.ndjson")
			cfg := parseDaemonConfig(t, tracePath, `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: [10.0.0.1/24]
    forward: false
queues:
  - iface: 0
    kind: `+tc.kind+`
`+tc.raw)

			openCalls := 0
			var stdout, stderr bytes.Buffer
			code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
				Signals: make(chan os.Signal, 1),
				OpenDevice: func(tunio.Config) (tunio.Device, error) {
					openCalls++
					return nil, fmt.Errorf("device must not be opened")
				},
			})
			if code != 1 {
				t.Fatalf("exit code = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
			}
			if openCalls != 0 {
				t.Fatalf("OpenDevice calls = %d, want 0", openCalls)
			}
			if !strings.Contains(stderr.String(), tc.kind) || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("stderr = %q, want %s %q detail", stderr.String(), tc.kind, tc.want)
			}
			events := queryTraceEvents(t, dir)
			counts := eventNames(events)
			if counts["dataplane.start.error"] != 1 || counts["dataplane.stop"] != 1 ||
				counts["trace.stop"] != 1 || counts["iface.open"] != 0 || counts["queue.attach"] != 0 {
				t.Fatalf("unexpected event counts: %v", counts)
			}
			for _, ev := range events {
				if ev.Name == "dataplane.start.error" && ev.KV["stage"] != "queue" {
					t.Fatalf("startup error stage = %v, want queue", ev.KV["stage"])
				}
			}
		})
	}
}

// TestRunDataplaneMountsDropIntervalQueues pins that a legal drop_interval /
// flow_drop_interval is accepted for every kind and still produces exactly one
// queue.attach with the configured limit.
func TestRunDataplaneMountsDropIntervalQueues(t *testing.T) {
	cases := []struct {
		name string
		kind string
		raw  string
	}{
		{"fifo", "fifo", "      drop_threshold: 2\n      drop_interval: 3\n"},
		{"shaper", "shaper", "      rate: 8mbit\n      drop_threshold: 2\n      drop_interval: 3\n"},
		{"prio", "prio", "      rate: 8mbit\n      drop_threshold: 2\n      drop_interval: 3\n"},
		{"fair", "fair", "      rate: 8mbit\n      drop_threshold: 2\n      drop_interval: 3\n      flow_drop_threshold: 2\n      flow_drop_interval: 4\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tracePath := filepath.Join(dir, "trace.ndjson")
			cfg := parseDaemonConfig(t, tracePath, `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: [10.0.0.1/24]
    forward: true
queues:
  - iface: 0
    kind: `+tc.kind+`
    limit: 8
    raw:
`+tc.raw)

			signals := make(chan os.Signal, 1)
			signals <- syscall.SIGTERM
			var stdout, stderr bytes.Buffer
			code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
				Signals: signals,
				OpenDevice: func(tc tunio.Config) (tunio.Device, error) {
					return &fakeDevice{name: tc.Name}, nil
				},
			})
			if code != 0 {
				t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("stderr = %q, want empty", stderr.String())
			}
			events := queryTraceEvents(t, dir)
			attached := 0
			for _, ev := range events {
				if ev.Name != "queue.attach" {
					continue
				}
				attached++
				if fmt.Sprint(ev.KV["kind"]) != tc.kind || fmt.Sprint(ev.KV["limit"]) != "8" {
					t.Fatalf("queue.attach = %+v, want kind=%s limit=8", ev.KV, tc.kind)
				}
			}
			if attached != 1 {
				t.Fatalf("queue.attach count = %d, want 1 (all events: %v)", attached, eventNames(events))
			}
		})
	}
}
