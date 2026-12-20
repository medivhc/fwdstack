package main

// CLI queue wiring contract tests.
//
// P53 wires configuration queues[] (and the ifaces[].queue shorthand) into the
// daemon's forwarding engine. These tests pin the externally visible behavior:
// each configured FIFO is created once and attached to its interface with the
// effective limit (default 10240 when omitted), trace records queue.attach,
// unsupported queue kinds fail startup at stage=queue before any TUN device is
// opened, and the lifecycle still flushes trace.stop.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/tunio"
)

func parseDaemonConfig(t *testing.T, tracePath, body string) config.Config {
	t.Helper()
	doc := fmt.Sprintf("trace: true\ntrace_path: %q\n%s", tracePath, body)
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse: %v\n%s", err, doc)
	}
	return cfg
}

// TestRunDataplaneMountsConfiguredQueues checks both queue configuration
// paths: a queues[] entry with an explicit limit is authoritative for its
// interface, and an interface without a queues[] entry falls back to the
// ifaces[].queue shorthand with the default limit. Each FIFO is attached once,
// emitted as queue.attach, and closed cleanly with the engine on shutdown.
func TestRunDataplaneMountsConfiguredQueues(t *testing.T) {
	dir := t.TempDir()
	tracePath := filepath.Join(dir, "trace.ndjson")
	cfg := parseDaemonConfig(t, tracePath, `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: [10.0.0.1/24]
    forward: true
    queue: fifo
  - name: tun1
    mtu: 1500
    addrs: [10.0.1.1/24]
    forward: true
    queue: fifo
queues:
  - iface: 0
    kind: FIFO
    limit: 3
    raw:
      ecn_threshold: 2
      drop_threshold: 1
`)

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
	for _, want := range []string{
		"data plane started",
		"ifaces=2",
		"queues=2",
		"forwarding=udp",
		"data plane stopped (signal:terminated)",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("stdout = %q, want %q", stdout.String(), want)
		}
	}

	events := queryTraceEvents(t, dir)
	counts := eventNames(events)
	if counts["queue.attach"] != 2 {
		t.Fatalf("queue.attach count = %d, want 2 (all events: %v)", counts["queue.attach"], counts)
	}
	type attachKey struct {
		iface string
		index string
		kind  string
		limit string
	}
	got := make(map[string]attachKey)
	for _, ev := range events {
		if ev.Name != "queue.attach" {
			continue
		}
		key := fmt.Sprint(ev.KV["iface"])
		got[key] = attachKey{
			iface: key,
			index: fmt.Sprint(ev.KV["ifindex"]),
			kind:  fmt.Sprint(ev.KV["kind"]),
			limit: fmt.Sprint(ev.KV["limit"]),
		}
	}
	want := map[string]attachKey{
		"tun0": {iface: "tun0", index: "0", kind: "fifo", limit: "3"},
		"tun1": {iface: "tun1", index: "1", kind: "fifo", limit: fmt.Sprint(config.DefaultQueueLimit)},
	}
	for name, w := range want {
		if got[name] != w {
			t.Fatalf("queue.attach %s = %+v, want %+v", name, got[name], w)
		}
	}
}

func TestRunDataplaneFIFOInvalidRawFailsBeforeDeviceOpen(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"negative ecn threshold", "    raw:\n      ecn_threshold: -1\n", "ecn_threshold"},
		{"non-integer ecn threshold", "    raw:\n      ecn_threshold: half\n", "ecn_threshold"},
		{"ecn threshold above limit", "    raw:\n      ecn_threshold: 20000\n", "ecn_threshold"},
		{"empty ecn threshold", "    raw:\n      ecn_threshold: \"  \"\n", "ecn_threshold"},
		{"negative drop threshold", "    raw:\n      drop_threshold: -1\n", "drop_threshold"},
		{"non-integer drop threshold", "    raw:\n      drop_threshold: half\n", "drop_threshold"},
		{"drop threshold above limit", "    raw:\n      drop_threshold: 20000\n", "drop_threshold"},
		{"empty drop threshold", "    raw:\n      drop_threshold: \"\"\n", "drop_threshold"},
		{"unknown raw key", "    raw:\n      rate: 1000\n", "unknown raw parameter"},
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
			if !strings.Contains(stderr.String(), "fifo") || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("stderr = %q, want fifo %q detail", stderr.String(), tc.want)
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

// TestRunDataplaneQueueFailureBeforeDeviceOpen pins the failure boundary for a
// config-valid but runtime-unavailable queue kind (tuncake is still a stub):
// startup fails at stage=queue with exit 1 before any TUN device is opened, no
// queue.attach event is emitted, and trace.stop is still flushed.
func TestRunDataplaneQueueFailureBeforeDeviceOpen(t *testing.T) {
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
    kind: tuncake
`)

	openCalls := 0
	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
		Signals: make(chan os.Signal, 1),
		OpenDevice: func(tunio.Config) (tunio.Device, error) {
			openCalls++
			return nil, fmt.Errorf("device must not be opened before queues build")
		},
	})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	if openCalls != 0 {
		t.Fatalf("OpenDevice calls = %d, want 0", openCalls)
	}
	if !strings.Contains(stderr.String(), "create queue 0 for interface 0") ||
		!strings.Contains(stderr.String(), "tuncake") {
		t.Fatalf("stderr = %q, want queue creation failure for tuncake", stderr.String())
	}
	if strings.Contains(stdout.String(), "data plane started") {
		t.Fatalf("stdout = %q, must not print start line on queue failure", stdout.String())
	}
	if !strings.Contains(stdout.String(), "data plane stopped (startup_error)") {
		t.Fatalf("stdout = %q, want startup_error stop line", stdout.String())
	}

	events := queryTraceEvents(t, dir)
	counts := eventNames(events)
	for _, want := range []string{"dataplane.start", "dataplane.start.error", "dataplane.stop", "trace.stop"} {
		if counts[want] != 1 {
			t.Fatalf("%s count = %d, want 1 (all events: %v)", want, counts[want], counts)
		}
	}
	if counts["iface.open"] != 0 || counts["queue.attach"] != 0 {
		t.Fatalf("unexpected iface.open/queue.attach events: %v", counts)
	}
	for _, ev := range events {
		switch ev.Name {
		case "dataplane.start.error":
			if ev.KV["stage"] != "queue" {
				t.Fatalf("startup error stage = %v, want queue", ev.KV["stage"])
			}
			if msg, _ := ev.KV["error"].(string); !strings.Contains(msg, "tuncake") {
				t.Fatalf("startup error = %v, want tuncake detail", ev.KV["error"])
			}
		case "dataplane.stop":
			if ev.KV["reason"] != "startup_error" {
				t.Fatalf("stop reason = %v, want startup_error", ev.KV["reason"])
			}
		}
	}
}

// TestRunDataplaneMountsShaperQueue pins the shaper queue wiring: the CLI
// registers the shaper factory, parses raw rate/burst parameters from queues[],
// attaches the shaping queue with its configured limit and records the
// queue.attach event with kind=shaper.
func TestRunDataplaneMountsShaperQueue(t *testing.T) {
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
    kind: shaper
    limit: 12
    raw:
      rate: 8mbit
      burst: 64kb
      ecn_threshold: 4
      drop_threshold: 3
`)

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
	for _, want := range []string{"queues=1", "data plane stopped (signal:terminated)"} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("stdout = %q, want %q", stdout.String(), want)
		}
	}
	events := queryTraceEvents(t, dir)
	var attach tracekitEvent
	found := false
	for _, ev := range events {
		if ev.Name == "queue.attach" {
			if found {
				t.Fatal("duplicate queue.attach event")
			}
			found = true
			attach = tracekitEvent{Name: ev.Name, KV: ev.KV}
		}
	}
	if !found {
		t.Fatalf("missing queue.attach event (all: %v)", eventNames(events))
	}
	if fmt.Sprint(attach.KV["iface"]) != "tun0" || fmt.Sprint(attach.KV["ifindex"]) != "0" ||
		fmt.Sprint(attach.KV["kind"]) != "shaper" || fmt.Sprint(attach.KV["limit"]) != "12" {
		t.Fatalf("queue.attach = %+v", attach.KV)
	}
}

type tracekitEvent struct {
	Name string
	KV   map[string]any
}

// TestRunDataplaneShaperInvalidRawFailsBeforeDeviceOpen covers invalid shaper
// parameters (missing rate and an unparsable rate): config validation is
// queue-generic, so the runtime factory rejects the queue at stage=queue
// before any TUN device is opened and still flushes trace.stop.
func TestRunDataplaneShaperInvalidRawFailsBeforeDeviceOpen(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"missing rate", "", "rate"},
		{"bad rate", "    raw:\n      rate: fast\n", "invalid rate"},
		{"negative ecn threshold", "    raw:\n      rate: 8mbit\n      ecn_threshold: -1\n", "ecn_threshold"},
		{"non-integer ecn threshold", "    raw:\n      rate: 8mbit\n      ecn_threshold: half\n", "ecn_threshold"},
		{"ecn threshold above limit", "    raw:\n      rate: 8mbit\n      ecn_threshold: 20000\n", "ecn_threshold"},
		{"negative drop threshold", "    raw:\n      rate: 8mbit\n      drop_threshold: -1\n", "drop_threshold"},
		{"non-integer drop threshold", "    raw:\n      rate: 8mbit\n      drop_threshold: half\n", "drop_threshold"},
		{"drop threshold above limit", "    raw:\n      rate: 8mbit\n      drop_threshold: 20000\n", "drop_threshold"},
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
    kind: shaper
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
			if !strings.Contains(stderr.String(), "shaper") || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("stderr = %q, want shaper %q detail", stderr.String(), tc.want)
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

// TestRunDataplaneMountsFairQueue pins the flow-fair queue wiring: the CLI
// registers the fair factory, parses rate/burst and scheduler parameters, and
// attaches it with the configured limit and a kind=fair queue.attach event.
func TestRunDataplaneMountsFairQueue(t *testing.T) {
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
    kind: fair
    limit: 12
    raw:
      rate: 8mbit
      burst: 64kb
      flows: 8
      quantum: 1500
      flow_limit: 4
      ecn_threshold: 4
      flow_ecn_threshold: 2
      drop_threshold: 6
      flow_drop_threshold: 3
`)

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
	for _, want := range []string{"queues=1", "data plane stopped (signal:terminated)"} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("stdout = %q, want %q", stdout.String(), want)
		}
	}
	events := queryTraceEvents(t, dir)
	var attach tracekitEvent
	found := false
	for _, ev := range events {
		if ev.Name == "queue.attach" {
			if found {
				t.Fatal("duplicate queue.attach event")
			}
			found = true
			attach = tracekitEvent{Name: ev.Name, KV: ev.KV}
		}
	}
	if !found {
		t.Fatalf("missing queue.attach event (all: %v)", eventNames(events))
	}
	if fmt.Sprint(attach.KV["iface"]) != "tun0" || fmt.Sprint(attach.KV["ifindex"]) != "0" ||
		fmt.Sprint(attach.KV["kind"]) != "fair" || fmt.Sprint(attach.KV["limit"]) != "12" {
		t.Fatalf("queue.attach = %+v", attach.KV)
	}
}

func TestRunDataplaneFairInvalidRawFailsBeforeDeviceOpen(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"missing rate", "", "rate"},
		{"bad rate", "    raw:\n      rate: fast\n", "invalid rate"},
		{"bad flows", "    raw:\n      rate: 8mbit\n      flows: 0\n", "flows"},
		{"bad ecn threshold", "    raw:\n      rate: 8mbit\n      ecn_threshold: -1\n", "ecn_threshold"},
		{"ecn threshold above limit", "    raw:\n      rate: 8mbit\n      ecn_threshold: 20000\n", "ecn_threshold"},
		{"bad flow ecn threshold", "    raw:\n      rate: 8mbit\n      flow_ecn_threshold: -1\n", "flow_ecn_threshold"},
		{"flow ecn threshold above limit", "    raw:\n      rate: 8mbit\n      flow_ecn_threshold: 20000\n", "flow_ecn_threshold"},
		{"bad drop threshold", "    raw:\n      rate: 8mbit\n      drop_threshold: -1\n", "drop_threshold"},
		{"non-integer drop threshold", "    raw:\n      rate: 8mbit\n      drop_threshold: half\n", "drop_threshold"},
		{"drop threshold above limit", "    raw:\n      rate: 8mbit\n      drop_threshold: 20000\n", "drop_threshold"},
		{"bad flow drop threshold", "    raw:\n      rate: 8mbit\n      flow_drop_threshold: -1\n", "flow_drop_threshold"},
		{"non-integer flow drop threshold", "    raw:\n      rate: 8mbit\n      flow_drop_threshold: half\n", "flow_drop_threshold"},
		{"flow drop threshold above limit", "    raw:\n      rate: 8mbit\n      flow_drop_threshold: 20000\n", "flow_drop_threshold"},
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
    kind: fair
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
			if !strings.Contains(stderr.String(), "fair") || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("stderr = %q, want fair %q detail", stderr.String(), tc.want)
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

// TestRunDataplaneMountsPrioQueue pins the strict-priority shaping queue
// wiring: the CLI registers the prio factory, parses rate/burst and band
// classification parameters, and attaches it with the configured limit and a
// kind=prio queue.attach event.
func TestRunDataplaneMountsPrioQueue(t *testing.T) {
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
    kind: prio
    limit: 12
    raw:
      rate: 8mbit
      burst: 64kb
      bands: 3
      dscp: "46=0,34=1"
      default_band: 2
      ecn_threshold: 4
      drop_threshold: 5
`)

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
	for _, want := range []string{"queues=1", "data plane stopped (signal:terminated)"} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("stdout = %q, want %q", stdout.String(), want)
		}
	}
	events := queryTraceEvents(t, dir)
	var attach tracekitEvent
	found := false
	for _, ev := range events {
		if ev.Name == "queue.attach" {
			if found {
				t.Fatal("duplicate queue.attach event")
			}
			found = true
			attach = tracekitEvent{Name: ev.Name, KV: ev.KV}
		}
	}
	if !found {
		t.Fatalf("missing queue.attach event (all: %v)", eventNames(events))
	}
	if fmt.Sprint(attach.KV["iface"]) != "tun0" || fmt.Sprint(attach.KV["ifindex"]) != "0" ||
		fmt.Sprint(attach.KV["kind"]) != "prio" || fmt.Sprint(attach.KV["limit"]) != "12" {
		t.Fatalf("queue.attach = %+v", attach.KV)
	}
}

func TestRunDataplanePrioInvalidRawFailsBeforeDeviceOpen(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"missing rate", "", "rate"},
		{"bad rate", "    raw:\n      rate: fast\n", "invalid rate"},
		{"bad bands", "    raw:\n      rate: 8mbit\n      bands: 0\n", "bands"},
		{"bad dscp", "    raw:\n      rate: 8mbit\n      dscp: \"64=0\"\n", "dscp"},
		{"bad ecn threshold", "    raw:\n      rate: 8mbit\n      ecn_threshold: -1\n", "ecn_threshold"},
		{"ecn threshold above limit", "    raw:\n      rate: 8mbit\n      ecn_threshold: 20000\n", "ecn_threshold"},
		{"bad drop threshold", "    raw:\n      rate: 8mbit\n      drop_threshold: -1\n", "drop_threshold"},
		{"non-integer drop threshold", "    raw:\n      rate: 8mbit\n      drop_threshold: half\n", "drop_threshold"},
		{"drop threshold above limit", "    raw:\n      rate: 8mbit\n      drop_threshold: 20000\n", "drop_threshold"},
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
    kind: prio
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
			if !strings.Contains(stderr.String(), "prio") || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("stderr = %q, want prio %q detail", stderr.String(), tc.want)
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
