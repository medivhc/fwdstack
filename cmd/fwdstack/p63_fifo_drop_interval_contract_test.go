package main

import (
	"bytes"
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/medivhc/fwdstack/internal/tunio"
)

// TestContractDataplaneFIFODropIntervalMount fixes the CLI boundary for the
// P62 FIFO `drop_interval` sampler. config.Parse accepts
// ecn_threshold=1/drop_threshold=1/drop_interval=3 on a limit=4 fifo mounted on
// tun1, runDataplane mounts it (queue.attach kind=fifo limit=4) and forwards
// four IPv4/UDP packets. Because FIFO has no pacing, every packet leaves the
// queue at the instant it is enqueued, so the sampled AQM path never rejects
// traffic on this datapath: all four packets are written in ingress order, each
// ECT packet is marked CE by ecn_threshold=1 with DSCP/checksums/payload kept,
// Not-ECT stays 0, no forward.drop(reason=aqm) event is emitted, tun0 is never
// written, and SIGTERM closes both devices cleanly.
func TestContractDataplaneFIFODropIntervalMount(t *testing.T) {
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
    kind: fifo
    limit: 4
    raw:
      ecn_threshold: "1"
      drop_threshold: "1"
      drop_interval: "3"
`
	dp := startAQMDataplane(t, doc)
	if len(dp.cfg.Queues) != 1 || dp.cfg.Queues[0].Kind != "fifo" ||
		dp.cfg.Queues[0].Raw["drop_interval"] != "3" {
		t.Fatalf("parsed queues = %+v", dp.cfg.Queues)
	}
	src := netip.MustParseAddr("10.0.0.2")
	dst := netip.MustParseAddrPort("10.0.1.2:5353")
	in := []struct {
		srcPort uint16
		payload string
		dscp    uint8
		ecn     uint8
		wantECN uint8
	}{
		{40000, "i01", 46, 2, 3},
		{40001, "i02", 10, 1, 3},
		{40002, "i03", 34, 2, 3},
		{40003, "i04", 0, 0, 0},
	}
	for i, tc := range in {
		dp.dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, tc.srcPort), dst, []byte(tc.payload), tc.dscp, tc.ecn)
		raw := dp.waitWrite(t, fmt.Sprintf("FIFO drop_interval packet %d", i))
		assertFIFOContractWrite(t, raw, tc.srcPort, tc.payload, tc.dscp, tc.wantECN)
	}
	dp.verifyShutdownAndTrace(t, "fifo", 4, 0)
	select {
	case raw := <-dp.dev0.writeCh:
		t.Fatalf("unexpected tun0 write: %d bytes", len(raw))
	default:
	}
}

// TestContractDataplaneFIFODropIntervalInvalidRawFailsBeforeDeviceOpen fixes
// the CLI validation boundary for the P62 FIFO `drop_interval` sampler:
// config.Parse accepts the raw strings, but runDataplane must reject every
// out-of-range or non-integer interval at stage=queue with exit 1 before any
// device is opened or a queue is attached, and still flush trace.stop.
func TestContractDataplaneFIFODropIntervalInvalidRawFailsBeforeDeviceOpen(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"zero interval", "      drop_interval: 0\n"},
		{"negative interval", "      drop_interval: -1\n"},
		{"interval above max", "      drop_interval: 65536\n"},
		{"non-integer interval", "      drop_interval: half\n"},
		{"empty interval", "      drop_interval: \"\"\n"},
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
    kind: fifo
    raw:
      drop_threshold: "2"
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
			if !strings.Contains(stderr.String(), "fifo") || !strings.Contains(stderr.String(), "drop_interval") {
				t.Fatalf("stderr = %q, want fifo drop_interval detail", stderr.String())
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
