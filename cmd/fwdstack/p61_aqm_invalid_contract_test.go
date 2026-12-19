package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/medivhc/fwdstack/internal/tunio"
)

// TestContractDataplaneAQMEmptyThresholdsFailBeforeDeviceOpen fixes the CLI
// contract for explicitly empty AQM raw fields on all three queue kinds:
// shaper/fair/prio drop_threshold and fair flow_drop_threshold. config.Parse
// accepts the document, but runDataplane must reject the empty parameter at
// stage=queue with exit 1 before opening any device or attaching a queue, and
// still flush trace.stop.
func TestContractDataplaneAQMEmptyThresholdsFailBeforeDeviceOpen(t *testing.T) {
	cases := []struct {
		name string
		kind string
		raw  string
		want string
	}{
		{"shaper drop_threshold", "shaper", "      drop_threshold: \"\"\n", "drop_threshold"},
		{"fair drop_threshold", "fair", "      drop_threshold: \"\"\n", "drop_threshold"},
		{"fair flow_drop_threshold", "fair", "      flow_drop_threshold: \"\"\n", "flow_drop_threshold"},
		{"prio drop_threshold", "prio", "      drop_threshold: \"\"\n", "drop_threshold"},
	}
	for _, tc := range cases {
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
      rate: 8mbit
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
