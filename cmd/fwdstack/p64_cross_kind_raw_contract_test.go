package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/medivhc/fwdstack/internal/tunio"
)

// TestContractDataplaneCrossKindRawParamsFailBeforeDeviceOpen fixes the CLI
// boundary for raw parameters that belong to a different queue kind. The
// document parses, but runDataplane must reject the unknown raw key at
// stage=queue with exit 1 before any device is opened or queue attached, and
// still flush trace.stop. This pins that the per-kind raw allow-lists do not
// silently accept each other's knobs:
//
//	drop_interval          fifo/shaper/fair/prio (P63 extended it beyond fifo)
//	flow_drop_interval     only fair
//	flow_drop_threshold    only fair
//	flow_ecn_threshold     only fair
//	drop_threshold         shaper/fair/prio/fifo but not tuncake
type crossKindCase struct {
	name string
	kind string
	raw  string
	key  string
}

func TestContractDataplaneCrossKindRawParamsFailBeforeDeviceOpen(t *testing.T) {
	cases := []crossKindCase{
		{"fifo rejects flow_drop_interval", "fifo", "      flow_drop_interval: \"2\"\n", "flow_drop_interval"},
		{"shaper rejects flow_drop_interval", "shaper", "      rate: 8mbit\n      flow_drop_interval: \"2\"\n", "flow_drop_interval"},
		{"prio rejects flow_drop_interval", "prio", "      rate: 8mbit\n      flow_drop_interval: \"2\"\n", "flow_drop_interval"},
		{"fifo rejects flow_drop_threshold", "fifo", "      flow_drop_threshold: \"2\"\n", "flow_drop_threshold"},
		{"shaper rejects flow_drop_threshold", "shaper", "      rate: 8mbit\n      flow_drop_threshold: \"2\"\n", "flow_drop_threshold"},
		{"prio rejects flow_drop_threshold", "prio", "      rate: 8mbit\n      flow_drop_threshold: \"2\"\n", "flow_drop_threshold"},
		{"fifo rejects flow_ecn_threshold", "fifo", "      flow_ecn_threshold: \"2\"\n", "flow_ecn_threshold"},
		{"shaper rejects flow_ecn_threshold", "shaper", "      rate: 8mbit\n      flow_ecn_threshold: \"2\"\n", "flow_ecn_threshold"},
		{"prio rejects flow_ecn_threshold", "prio", "      rate: 8mbit\n      flow_ecn_threshold: \"2\"\n", "flow_ecn_threshold"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tracePath := filepath.Join(dir, "trace.ndjson")
			cfg := parseDaemonConfig(t, tracePath, fmt.Sprintf(`
ifaces:
  - name: tun0
    mtu: 1500
    addrs: [10.0.0.1/24]
    forward: false
queues:
  - iface: 0
    kind: %s
    raw:
%s`, tc.kind, tc.raw))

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
			if !strings.Contains(stderr.String(), tc.kind) || !strings.Contains(stderr.String(), tc.key) {
				t.Fatalf("stderr = %q, want %s and %q detail", stderr.String(), tc.kind, tc.key)
			}
			events := queryTraceEvents(t, dir)
			counts := eventNames(events)
			if counts["dataplane.start.error"] != 1 || counts["dataplane.stop"] != 1 ||
				counts["trace.stop"] != 1 || counts["iface.open"] != 0 || counts["queue.attach"] != 0 {
				t.Fatalf("unexpected event counts: %v", counts)
			}
			for _, ev := range events {
				if ev.Name == "dataplane.start.error" {
					if ev.KV["stage"] != "queue" {
						t.Fatalf("startup error stage = %v, want queue", ev.KV["stage"])
					}
					if msg, _ := ev.KV["error"].(string); !strings.Contains(msg, tc.key) {
						t.Fatalf("startup error = %q, want %q detail", msg, tc.key)
					}
				}
			}
		})
	}
}

// TestContractDataplaneAcceptedRawPerKind is the positive control for the
// cross-kind rejection above: every kind accepts its own documented raw set and
// still mounts, so the rejection test cannot pass by refusing everything.
func TestContractDataplaneAcceptedRawPerKind(t *testing.T) {
	cases := []struct {
		name string
		kind string
		raw  string
	}{
		{"fifo", "fifo", "      ecn_threshold: \"2\"\n      drop_threshold: \"1\"\n      drop_interval: \"3\"\n"},
		{"shaper", "shaper", "      rate: 8mbit\n      burst: 64kb\n      ecn_threshold: \"2\"\n      drop_threshold: \"1\"\n      drop_interval: \"2\"\n"},
		{"fair", "fair", "      rate: 8mbit\n      burst: 64kb\n      flows: \"2\"\n      quantum: \"31\"\n      flow_limit: \"3\"\n      ecn_threshold: \"2\"\n      flow_ecn_threshold: \"1\"\n      drop_threshold: \"2\"\n      flow_drop_threshold: \"1\"\n      drop_interval: \"2\"\n      flow_drop_interval: \"3\"\n"},
		{"prio", "prio", "      rate: 8mbit\n      burst: 64kb\n      bands: \"2\"\n      dscp: \"46=0\"\n      default_band: \"1\"\n      ecn_threshold: \"2\"\n      drop_threshold: \"1\"\n      drop_interval: \"2\"\n"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tracePath := filepath.Join(dir, "trace.ndjson")
			cfg := parseDaemonConfig(t, tracePath, fmt.Sprintf(`
ifaces:
  - name: tun0
    mtu: 1500
    addrs: [10.0.0.1/24]
    forward: false
queues:
  - iface: 0
    kind: %s
    limit: 4
    raw:
%s`, tc.kind, tc.raw))

			signals := make(chan os.Signal, 1)
			signals <- syscall.SIGTERM
			var stdout, stderr bytes.Buffer
			code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
				Signals: signals,
				OpenDevice: func(c tunio.Config) (tunio.Device, error) {
					return newScriptedDevice(c.Name), nil
				},
			})
			if code != 0 {
				t.Fatalf("exit code = %d, want 0 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("stderr = %q, want empty", stderr.String())
			}
			if !strings.Contains(stdout.String(), "queues=1") {
				t.Fatalf("stdout = %q, want queues=1", stdout.String())
			}
			events := queryTraceEvents(t, dir)
			counts := eventNames(events)
			if counts["queue.attach"] != 1 || counts["iface.open"] != 1 ||
				counts["dataplane.start.error"] != 0 {
				t.Fatalf("unexpected event counts: %v", counts)
			}
			for _, ev := range events {
				if ev.Name == "queue.attach" &&
					(fmt.Sprint(ev.KV["kind"]) != tc.kind || fmt.Sprint(ev.KV["limit"]) != "4") {
					t.Fatalf("queue.attach = %+v, want kind=%s limit=4", ev.KV, tc.kind)
				}
			}
		})
	}
}
