package main

// Resident runtime-observation endpoint tests.
//
// P66 added -stats-json, but it is only printed once at shutdown. P69 adds the
// config-gated live HTTP endpoint (metrics.enabled/metrics.listen): GET
// /debug/fwdstats returns the same stable JSON Report shape while the data
// plane runs, and GET /metrics exposes the same counters in Prometheus text
// format. These tests drive real packets through runDataplane and scrape the
// live listener before shutdown.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/livestats"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tunio"
)

func getMetricsURL(t *testing.T, url string) (int, http.Header, string) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	return resp.StatusCode, resp.Header.Clone(), string(raw)
}

func TestRunDataplaneMetricsEndpointLive(t *testing.T) {
	dir := t.TempDir()
	tracePath := filepath.Join(dir, "trace.ndjson")
	cfg, err := config.Parse([]byte(fmt.Sprintf(`
trace: true
trace_path: %q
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
    limit: 8
metrics:
  enabled: true
  listen: 127.0.0.1:9100
`, tracePath)))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	dev0 := newScriptedDevice("tun0")
	dev1 := newScriptedDevice("tun1")
	devs := map[string]*scriptedDevice{"tun0": dev0, "tun1": dev1}
	signals := make(chan os.Signal, 1)
	var stdout, stderr bytes.Buffer
	addrCh := make(chan net.Addr, 1)
	requestedCh := make(chan string, 1)
	done := make(chan int, 1)
	go func() {
		done <- runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
			Signals: signals,
			OpenDevice: func(c tunio.Config) (tunio.Device, error) {
				return devs[c.Name], nil
			},
			ListenMetrics: func(addr string) (net.Listener, error) {
				requestedCh <- addr
				return net.Listen("tcp", "127.0.0.1:0")
			},
			OnMetricsAddr: func(addr net.Addr) { addrCh <- addr },
		})
	}()

	var addr net.Addr
	select {
	case addr = <-addrCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("runDataplane did not bind the metrics endpoint (stdout=%q stderr=%q)",
			stdout.String(), stderr.String())
	}
	if got := <-requestedCh; got != "127.0.0.1:9100" {
		t.Fatalf("ListenMetrics addr = %q, want configured 127.0.0.1:9100", got)
	}
	base := "http://" + addr.String()

	// Send two forwarded packets and wait until they reach the egress device.
	src := netip.MustParseAddr("10.0.0.2")
	dst := netip.MustParseAddrPort("10.0.1.2:5353")
	dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40000), dst, []byte("m01"))
	dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("m02"))
	for i := 0; i < 2; i++ {
		select {
		case <-dev1.writeCh:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for forwarded packet %d (stdout=%q stderr=%q)",
				i, stdout.String(), stderr.String())
		}
	}

	// Live JSON scrape while the data plane is still running.
	code, hdr, body := getMetricsURL(t, base+livestats.PathFwdStats)
	if code != http.StatusOK {
		t.Fatalf("GET %s status = %d body = %q", livestats.PathFwdStats, code, body)
	}
	if got := hdr.Get("Content-Type"); got != livestats.JSONContentType {
		t.Fatalf("fwdstats Content-Type = %q, want %q", got, livestats.JSONContentType)
	}
	if got := hdr.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("fwdstats Cache-Control = %q, want no-store", got)
	}
	if strings.Count(strings.TrimSuffix(body, "\n"), "\n") != 0 {
		t.Fatalf("fwdstats body is not one JSON line: %q", body)
	}
	var got stats.Report
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("fwdstats body is not valid JSON: %v\n%s", err, body)
	}
	if got.Global.Packets != 2 || got.Global.Bytes != 62 || got.Global.Drops != 0 {
		t.Fatalf("live JSON global = %+v, want 2 packets / 62 bytes / 0 drops", got.Global)
	}
	if got.Ifaces["0"].Packets != 2 || got.Ifaces["0"].Bytes != 62 {
		t.Fatalf("live JSON iface 0 = %+v, want 2 packets / 62 bytes", got.Ifaces["0"])
	}
	if q := got.Queues["1"]; q.Packets != 2 || q.Bytes != 62 || q.BacklogPacket != 0 {
		t.Fatalf("live JSON queue 1 = %+v, want 2 packets / 62 bytes / 0 backlog", q)
	}

	// Live Prometheus scrape exposes the same counters.
	code, hdr, body = getMetricsURL(t, base+livestats.PathMetrics)
	if code != http.StatusOK {
		t.Fatalf("GET %s status = %d body = %q", livestats.PathMetrics, code, body)
	}
	if got := hdr.Get("Content-Type"); got != livestats.PrometheusContentType {
		t.Fatalf("metrics Content-Type = %q, want %q", got, livestats.PrometheusContentType)
	}
	for _, want := range []string{
		"fwdstack_packets_total 2\n",
		"fwdstack_bytes_total 62\n",
		"fwdstack_drops_total 0\n",
		`fwdstack_iface_packets_total{iface="0"} 2` + "\n",
		`fwdstack_queue_packets_total{iface="1"} 2` + "\n",
		`fwdstack_queue_bytes_total{iface="1"} 62` + "\n",
		"fwdstack_uptime_seconds ",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("live metrics body missing %q:\n%s", want, body)
		}
	}
	if t.Failed() {
		t.FailNow()
	}

	// Non-GET/HEAD and unknown path boundaries hold on the live listener too.
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Post(base+livestats.PathMetrics, "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatalf("POST /metrics: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST /metrics status=%d Allow=%q, want 405 GET, HEAD", resp.StatusCode, resp.Header.Get("Allow"))
	}
	resp, err = client.Get(base + "/not-found")
	if err != nil {
		t.Fatalf("GET /not-found: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /not-found status = %d, want 404", resp.StatusCode)
	}

	signals <- syscall.SIGTERM
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit code = %d (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runDataplane did not stop after signal")
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	if line := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")[0]; !strings.Contains(line, "data plane started") ||
		!strings.Contains(line, "metrics="+addr.String()) || !strings.Contains(line, "forwarding=udp") {
		t.Fatalf("start line = %q, want metrics=%s and forwarding=udp", line, addr.String())
	}

	// The listener must be closed on shutdown, not left accepting scrapes.
	if resp, err := client.Get(base + livestats.PathFwdStats); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("metrics endpoint still answered after shutdown: status=%d", resp.StatusCode)
	}

	events := queryTraceEvents(t, dir)
	names := eventNames(events)
	if names["metrics.start"] != 1 || names["metrics.stop"] != 1 || names["metrics.serve.error"] != 0 {
		t.Fatalf("metrics trace events = %v, want start=1 stop=1 serve.error=0", names)
	}
	for _, ev := range events {
		if ev.Name == "metrics.start" || ev.Name == "metrics.stop" {
			if got := ev.KV["addr"]; got != addr.String() {
				t.Fatalf("%s addr = %v, want %s", ev.Name, got, addr.String())
			}
		}
		if ev.Name == "metrics.start" {
			if got := ev.KV["endpoints"]; got != "/metrics,/debug/fwdstats" {
				t.Fatalf("metrics.start endpoints = %v", got)
			}
		}
	}
}

func TestRunDataplaneMetricsDisabledByDefault(t *testing.T) {
	cfg := config.Default()
	cfg.Ifaces = []config.IfaceConfig{{Name: "tun0", MTU: config.DefaultMTU, Addrs: []string{"10.0.0.1/24"}, Forward: true}}
	signals := make(chan os.Signal, 1)
	signals <- syscall.SIGTERM
	listenCalls := 0
	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
		Signals: signals,
		OpenDevice: func(tunio.Config) (tunio.Device, error) {
			return &fakeDevice{name: "tun0"}, nil
		},
		ListenMetrics: func(string) (net.Listener, error) {
			listenCalls++
			return nil, errors.New("must not be called")
		},
		OnMetricsAddr: func(net.Addr) { t.Error("OnMetricsAddr called while metrics disabled") },
	})
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if listenCalls != 0 {
		t.Fatalf("ListenMetrics calls = %d, want 0", listenCalls)
	}
	if strings.Contains(stdout.String(), "metrics=") {
		t.Fatalf("stdout = %q, disabled endpoint must not change the start line", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestRunDataplaneMetricsBindErrorFailsBeforeOpen(t *testing.T) {
	dir := t.TempDir()
	tracePath := filepath.Join(dir, "trace.ndjson")
	cfg, err := config.Parse([]byte(fmt.Sprintf(`
trace: true
trace_path: %q
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
metrics:
  enabled: true
  listen: 127.0.0.1:9100
`, tracePath)))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	openCalls := 0
	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
		Signals: make(chan os.Signal, 1),
		OpenDevice: func(tunio.Config) (tunio.Device, error) {
			openCalls++
			return &fakeDevice{name: "tun0"}, nil
		},
		ListenMetrics: func(string) (net.Listener, error) {
			return nil, errors.New("bind: address already in use")
		},
	})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	if openCalls != 0 {
		t.Fatalf("OpenDevice calls = %d, want 0", openCalls)
	}
	if !strings.Contains(stderr.String(), "listen metrics 127.0.0.1:9100: bind: address already in use") {
		t.Fatalf("stderr = %q, want wrapped metrics listen error", stderr.String())
	}
	if strings.Contains(stdout.String(), "data plane started") {
		t.Fatalf("stdout = %q, must not report started", stdout.String())
	}
	events := queryTraceEvents(t, dir)
	names := eventNames(events)
	if names["dataplane.start.error"] != 1 || names["dataplane.stop"] != 1 || names["trace.stop"] != 1 ||
		names["metrics.start"] != 0 || names["metrics.stop"] != 0 {
		t.Fatalf("trace event counts = %v", names)
	}
	for _, ev := range events {
		if ev.Name == "dataplane.start.error" {
			if got := ev.KV["stage"]; got != "metrics" {
				t.Fatalf("startup error stage = %v, want metrics", got)
			}
		}
	}
}
