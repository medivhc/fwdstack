package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/tunio"
)

type aqmDataplane struct {
	cfg      config.Config
	traceDir string
	dev0     *scriptedDevice
	dev1     *scriptedDevice
	signals  chan os.Signal
	stdout   bytes.Buffer
	stderr   bytes.Buffer
	done     chan int
}

func startAQMDataplane(t *testing.T, doc string) *aqmDataplane {
	t.Helper()
	dir := t.TempDir()
	tracePath := filepath.Join(dir, "trace.ndjson")
	cfg, err := config.Parse([]byte(fmt.Sprintf("trace: true\ntrace_path: %q\n%s", tracePath, doc)))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	dp := &aqmDataplane{
		cfg:      cfg,
		traceDir: dir,
		dev0:     newScriptedDevice("tun0"),
		dev1:     newScriptedDevice("tun1"),
		signals:  make(chan os.Signal, 1),
		done:     make(chan int, 1),
	}
	devs := map[string]*scriptedDevice{"tun0": dp.dev0, "tun1": dp.dev1}
	go func() {
		dp.done <- runDataplane(context.Background(), cfg, 0, &dp.stdout, &dp.stderr, daemonOptions{
			Signals: dp.signals,
			OpenDevice: func(c tunio.Config) (tunio.Device, error) {
				return devs[c.Name], nil
			},
		})
	}()
	return dp
}

func (dp *aqmDataplane) waitWrite(t *testing.T, what string) []byte {
	t.Helper()
	select {
	case raw := <-dp.dev1.writeCh:
		return raw
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s (stdout=%q stderr=%q)", what, dp.stdout.String(), dp.stderr.String())
		return nil
	}
}

func (dp *aqmDataplane) verifyShutdownAndTrace(t *testing.T, wantKind string, wantLimit int, wantDrops int) {
	t.Helper()
	select {
	case extra := <-dp.dev1.writeCh:
		t.Fatalf("unexpected extra tun1 write: %d bytes", len(extra))
	default:
	}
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
	if !bytes.Contains(dp.stdout.Bytes(), []byte("queues=1")) ||
		!bytes.Contains(dp.stdout.Bytes(), []byte("data plane stopped (signal:terminated)")) {
		t.Fatalf("stdout = %q", dp.stdout.String())
	}
	for _, dev := range []*scriptedDevice{dp.dev0, dp.dev1} {
		select {
		case <-dev.closedCh:
		default:
			t.Fatalf("device %s was not closed on shutdown", dev.name)
		}
	}
	events := queryTraceEvents(t, dp.traceDir)
	attached := 0
	aqmDrops := 0
	for _, ev := range events {
		switch ev.Name {
		case "queue.attach":
			attached++
			if fmt.Sprint(ev.KV["iface"]) != "tun1" ||
				fmt.Sprint(ev.KV["ifindex"]) != "1" ||
				fmt.Sprint(ev.KV["kind"]) != wantKind ||
				fmt.Sprint(ev.KV["limit"]) != fmt.Sprint(wantLimit) {
				t.Fatalf("queue.attach = %+v, want tun1/1/%s/%d", ev.KV, wantKind, wantLimit)
			}
		case "forward.drop":
			if fmt.Sprint(ev.KV["reason"]) != "aqm" {
				t.Fatalf("forward.drop reason = %v, want aqm", ev.KV["reason"])
			}
			if fmt.Sprint(ev.KV["ifindex"]) != "1" || fmt.Sprint(ev.KV["bytes"]) != "31" {
				t.Fatalf("forward.drop fields = %+v, want ifindex=1 bytes=31", ev.KV)
			}
			aqmDrops++
		}
	}
	if attached != 1 {
		t.Fatalf("queue.attach count = %d, want 1 (all events: %v)", attached, eventNames(events))
	}
	if aqmDrops != wantDrops {
		t.Fatalf("forward.drop aqm count = %d, want %d (all events: %v)", aqmDrops, wantDrops, eventNames(events))
	}
}

func assertAQMWrite(t *testing.T, raw []byte, srcPort uint16, payload string, dscp uint8) {
	t.Helper()
	if len(raw) != 31 {
		t.Fatalf("write length = %d, want 31", len(raw))
	}
	info, err := ip.Parse(raw)
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	if info.Version != ip.V4 || info.Proto != 17 || info.TTL != 63 ||
		info.Src.String() != "10.0.0.2" || info.Dst.String() != "10.0.1.2" || info.DSCP != dscp {
		t.Fatalf("write header = %+v, want dscp=%d", info, dscp)
	}
	if !ip.ValidateChecksum(raw, info) {
		t.Fatal("IPv4 checksum invalid")
	}
	l4 := raw[info.L4Off : info.L4Off+info.L4Len]
	if binary.BigEndian.Uint16(l4[0:2]) != srcPort ||
		binary.BigEndian.Uint16(l4[2:4]) != 5353 ||
		ip.L4Checksum(info.Src, info.Dst, 17, l4) != 0 ||
		string(l4[8:]) != payload {
		t.Fatalf("udp src=%d dst=%d payload=%q, want src=%d payload=%q",
			binary.BigEndian.Uint16(l4[0:2]), binary.BigEndian.Uint16(l4[2:4]), l4[8:], srcPort, payload)
	}
}

// TestContractDataplaneShaperAQMDropThreshold fixes the CLI shaper early-drop
// datapath: config.Parse accepts drop_threshold=2 on a limit=4 shaper mounted
// on tun1 with rate=800/burst=35b. An immediate first packet writes at once; a
// second and third packet fill the queue below the hard limit; the fourth hits
// the AQM threshold and is dropped before reaching tun1, emitting one
// forward.drop(reason=aqm,ifindex=1,bytes=31) trace event. The two queued
// packets drain at the real shaper deadlines (~270ms then ~310ms), tun0 is
// never written, and SIGTERM closes both devices cleanly with queue.attach.
func TestContractDataplaneShaperAQMDropThreshold(t *testing.T) {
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
`
	dp := startAQMDataplane(t, doc)
	if len(dp.cfg.Queues) != 1 || dp.cfg.Queues[0].Raw["drop_threshold"] != "2" {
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
	second := dp.waitWrite(t, "second shaper packet after token refill")
	if elapsed := time.Since(t0); elapsed < 180*time.Millisecond {
		t.Fatalf("first delayed shaper packet arrived after %v, want >=180ms", elapsed)
	}
	third := dp.waitWrite(t, "third shaper packet after second refill")
	assertAQMWrite(t, first, 40000, "p01", 0)
	assertAQMWrite(t, second, 40001, "p02", 0)
	assertAQMWrite(t, third, 40002, "p03", 0)
	dp.verifyShutdownAndTrace(t, "shaper", 4, 1)
	select {
	case raw := <-dp.dev0.writeCh:
		t.Fatalf("unexpected tun0 write: %d bytes", len(raw))
	default:
	}
}

// TestContractDataplaneFairAQMDropThreshold fixes the CLI fair early-drop
// datapath: config.Parse accepts drop_threshold=3 and flow_drop_threshold=2.
// Flow A's third queued packet is dropped per-flow; flow B fills the shared
// queue to three and its second packet is dropped by the shared threshold.
// The accepted A/B packets drain in DRR order at real token refills, each
// rejected packet yields forward.drop(reason=aqm), and shutdown is clean.
func TestContractDataplaneFairAQMDropThreshold(t *testing.T) {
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
    kind: fair
    limit: 6
    raw:
      rate: "800"
      burst: "35b"
      flows: "2"
      quantum: "31"
      flow_limit: "4"
      drop_threshold: "3"
      flow_drop_threshold: "2"
`
	dp := startAQMDataplane(t, doc)
	if len(dp.cfg.Queues) != 1 || dp.cfg.Queues[0].Raw["drop_threshold"] != "3" ||
		dp.cfg.Queues[0].Raw["flow_drop_threshold"] != "2" {
		t.Fatalf("parsed queues = %+v", dp.cfg.Queues)
	}
	src := netip.MustParseAddr("10.0.0.2")
	dst := netip.MustParseAddrPort("10.0.1.2:5353")
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("a01"))
	first := dp.waitWrite(t, "first immediate fair packet")
	t0 := time.Now()
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("a02"))
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("a03"))
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("a04"))
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40002), dst, []byte("b01"))
	dp.dev0.readCh <- testUDPIPv4(t, netip.AddrPortFrom(src, 40002), dst, []byte("b02"))
	second := dp.waitWrite(t, "second fair packet after token refill")
	if elapsed := time.Since(t0); elapsed < 180*time.Millisecond {
		t.Fatalf("first delayed fair packet arrived after %v, want >=180ms", elapsed)
	}
	third := dp.waitWrite(t, "third fair packet in DRR order")
	fourth := dp.waitWrite(t, "fourth fair packet in DRR order")
	assertAQMWrite(t, first, 40001, "a01", 0)
	assertAQMWrite(t, second, 40001, "a02", 0)
	assertAQMWrite(t, third, 40002, "b01", 0)
	assertAQMWrite(t, fourth, 40001, "a03", 0)
	dp.verifyShutdownAndTrace(t, "fair", 6, 2)
}

// TestContractDataplanePrioAQMDropThreshold fixes the CLI prio early-drop
// datapath: config.Parse accepts drop_threshold=2 on a two-band prio queue and
// both high- and low-priority packets are dropped once two packets are queued.
// Accepted low/high packets still drain in strict-priority order at real token
// refills, each AQM drop emits forward.drop(reason=aqm), and shutdown is clean.
func TestContractDataplanePrioAQMDropThreshold(t *testing.T) {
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
`
	dp := startAQMDataplane(t, doc)
	if len(dp.cfg.Queues) != 1 || dp.cfg.Queues[0].Raw["drop_threshold"] != "2" {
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
	second := dp.waitWrite(t, "second prio packet after token refill")
	if elapsed := time.Since(t0); elapsed < 180*time.Millisecond {
		t.Fatalf("first delayed prio packet arrived after %v, want >=180ms", elapsed)
	}
	third := dp.waitWrite(t, "third prio packet after second refill")
	assertAQMWrite(t, first, 40000, "h01", 46)
	assertAQMWrite(t, second, 40002, "h02", 46)
	assertAQMWrite(t, third, 40001, "l01", 0)
	dp.verifyShutdownAndTrace(t, "prio", 4, 2)
}
