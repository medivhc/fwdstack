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

// TestContractDataplaneFairECNThresholdMarking fixes the CLI fair queue
// threshold-ECN datapath: config.Parse accepts ecn_threshold=5 and
// flow_ecn_threshold=2 on a two-flow fair queue with quantum 31 mounted on
// tun1, runDataplane forwards an immediate ECT(0) flow-C packet untouched,
// then five queued packets (flow A three, flow B two) drain by DRR in
// A1/B1/A2/B2/A3 order. A1 is marked by both thresholds, B1 and A2 by the
// per-flow threshold after the shared count drops below 5, and B2/A3 drain
// below both thresholds unchanged. The first delayed write waits for the real
// 800 bit/s refill (>=180ms of the 270ms theoretical delay), tun0 is never
// written, and SIGTERM closes both devices cleanly.
func TestContractDataplaneFairECNThresholdMarking(t *testing.T) {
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
      ecn_threshold: "5"
      flow_ecn_threshold: "2"
`
	tracePath := filepath.Join(t.TempDir(), "trace.ndjson")
	cfg, err := config.Parse([]byte(fmt.Sprintf("trace: true\ntrace_path: %q\n%s", tracePath, doc)))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != "fair" ||
		cfg.Queues[0].Limit != 6 || cfg.Queues[0].Raw["ecn_threshold"] != "5" ||
		cfg.Queues[0].Raw["flow_ecn_threshold"] != "2" {
		t.Fatalf("parsed queues = %+v", cfg.Queues)
	}

	dev0 := newScriptedDevice("tun0")
	dev1 := newScriptedDevice("tun1")
	devs := map[string]*scriptedDevice{"tun0": dev0, "tun1": dev1}
	signals := make(chan os.Signal, 1)
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
			Signals: signals,
			OpenDevice: func(c tunio.Config) (tunio.Device, error) {
				return devs[c.Name], nil
			},
		})
	}()

	waitWrite := func(what string, timeout time.Duration) []byte {
		t.Helper()
		select {
		case raw := <-dev1.writeCh:
			return raw
		case <-time.After(timeout):
			t.Fatalf("timed out waiting for %s (stdout=%q stderr=%q)", what, stdout.String(), stderr.String())
			return nil
		}
	}
	src := netip.MustParseAddr("10.0.0.2")
	dst := netip.MustParseAddrPort("10.0.1.2:5353")

	// The empty queue gives the immediate flow-C packet counts 1/1 below the
	// shared threshold 5 and per-flow threshold 2, so ECT(0) stays unchanged.
	dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40000), dst, []byte("i01"), 46, 2)
	first := waitWrite("first immediate ECN packet", 3*time.Second)

	// Interleave flow A (port 40001) and flow B (port 40002): A gets three
	// packets, B two. Quantum 31 sends one 31-byte packet per flow per visit,
	// so DRR must emit A1, B1, A2, B2, A3 rather than FIFO arrival order.
	t0 := time.Now()
	dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("a01"), 10, 2)
	dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40002), dst, []byte("b01"), 46, 1)
	dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("a02"), 34, 1)
	dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40002), dst, []byte("b02"), 46, 2)
	dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("a03"), 0, 0)
	second := waitWrite("A1 ECT(0) packet after real token refill", 3*time.Second)
	elapsed := time.Since(t0)
	if elapsed < 180*time.Millisecond {
		t.Fatalf("first delayed fair packet arrived after %v, want >=180ms (270ms token refill minus scheduling slack)", elapsed)
	}
	third := waitWrite("B1 ECT(1) flow-threshold packet", 3*time.Second)
	fourth := waitWrite("A2 ECT(1) flow-threshold packet", 3*time.Second)
	fifth := waitWrite("B2 ECT(0) below-threshold packet", 3*time.Second)
	sixth := waitWrite("A3 Not-ECT below-threshold packet", 3*time.Second)
	time.Sleep(5 * time.Millisecond)
	select {
	case extra := <-dev1.writeCh:
		t.Fatalf("unexpected extra tun1 write: %d bytes", len(extra))
	default:
	}

	for i, tc := range []struct {
		raw     []byte
		srcPort uint16
		payload string
		dscp    uint8
		ecn     uint8
	}{
		{first, 40000, "i01", 46, 2},
		{second, 40001, "a01", 10, 3},
		{third, 40002, "b01", 46, 3},
		{fourth, 40001, "a02", 34, 3},
		{fifth, 40002, "b02", 46, 2},
		{sixth, 40001, "a03", 0, 0},
	} {
		if len(tc.raw) != 31 {
			t.Fatalf("write[%d] length = %d, want 31", i, len(tc.raw))
		}
		info, err := ip.Parse(tc.raw)
		if err != nil {
			t.Fatalf("parse write[%d]: %v", i, err)
		}
		if info.Version != ip.V4 || info.Proto != 17 || info.TTL != 63 ||
			info.Src.String() != "10.0.0.2" || info.Dst.String() != "10.0.1.2" ||
			info.DSCP != tc.dscp || info.ECN != tc.ecn {
			t.Fatalf("write[%d] header = %+v, want dscp=%d ecn=%d", i, info, tc.dscp, tc.ecn)
		}
		if !ip.ValidateChecksum(tc.raw, info) {
			t.Fatalf("write[%d] IPv4 checksum invalid", i)
		}
		l4 := tc.raw[info.L4Off : info.L4Off+info.L4Len]
		if binary.BigEndian.Uint16(l4[0:2]) != tc.srcPort ||
			binary.BigEndian.Uint16(l4[2:4]) != dst.Port() ||
			ip.L4Checksum(info.Src, info.Dst, 17, l4) != 0 ||
			string(l4[8:]) != tc.payload {
			t.Fatalf("write[%d] udp src=%d dst=%d payload=%q, want src=%d payload=%q", i,
				binary.BigEndian.Uint16(l4[0:2]), binary.BigEndian.Uint16(l4[2:4]),
				l4[8:], tc.srcPort, tc.payload)
		}
	}
	select {
	case raw := <-dev0.writeCh:
		t.Fatalf("unexpected tun0 write while shaping tun1 egress: %d bytes", len(raw))
	default:
	}

	events := queryTraceEvents(t, filepath.Dir(tracePath))
	attached := false
	for _, ev := range events {
		if ev.Name == "queue.attach" {
			if fmt.Sprint(ev.KV["iface"]) != "tun1" ||
				fmt.Sprint(ev.KV["ifindex"]) != "1" ||
				fmt.Sprint(ev.KV["kind"]) != "fair" ||
				fmt.Sprint(ev.KV["limit"]) != "6" {
				t.Fatalf("queue.attach = %+v", ev.KV)
			}
			attached = true
		}
	}
	if !attached {
		t.Fatalf("missing queue.attach event (all: %v)", eventNames(events))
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
	if !bytes.Contains(stdout.Bytes(), []byte("queues=1")) ||
		!bytes.Contains(stdout.Bytes(), []byte("data plane stopped (signal:terminated)")) {
		t.Fatalf("stdout = %q", stdout.String())
	}
	for _, dev := range []*scriptedDevice{dev0, dev1} {
		select {
		case <-dev.closedCh:
		default:
			t.Fatalf("device %s was not closed on shutdown", dev.name)
		}
	}
}
