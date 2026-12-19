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

// TestContractDataplaneFairDRRRoundRobin fixes the CLI fair-queue datapath
// beyond queue attach: config.Parse accepts a fair queue on tun1, runDataplane
// registers and mounts it, the first 31-byte IPv4/UDP packet forwards
// immediately through the 35-byte bucket, and three queued packets from flow A
// (two packets) and flow B (one packet) leave in DRR order A2, B1, A3 rather
// than FIFO A2, A3, B1. The first delayed packet waits for the real 800 bits/s
// token refill (~270 ms), every packet keeps TTL=63 and valid checksums, tun0
// is never written, and SIGTERM closes both devices cleanly.
func TestContractDataplaneFairDRRRoundRobin(t *testing.T) {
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
    limit: 8
    raw:
      rate: "800"
      burst: "35b"
      flows: "4"
      quantum: "31"
      flow_limit: "2"
`
	tracePath := filepath.Join(t.TempDir(), "trace.ndjson")
	cfg, err := config.Parse([]byte(fmt.Sprintf("trace: true\ntrace_path: %q\n%s", tracePath, doc)))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != "fair" {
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
	srcA := netip.MustParseAddrPort("10.0.0.2:40000")
	srcB := netip.MustParseAddrPort("10.0.0.2:40001")
	dst := netip.MustParseAddrPort("10.0.1.2:5353")

	dev0.readCh <- testUDPIPv4(t, srcA, dst, []byte("a01"))
	first := waitWrite("first fair packet", 3*time.Second)
	if len(first) != 31 {
		t.Fatalf("first packet length = %d, want 31", len(first))
	}

	// Flow A first owns the DRR cursor with two queued packets (A2, A3); flow
	// B queues one packet after it. DRR with quantum 31 alternates to B before
	// returning to A, so output order is A2, B1, A3 (FIFO would be A2, A3, B1).
	t0 := time.Now()
	dev0.readCh <- testUDPIPv4(t, srcA, dst, []byte("a02"))
	dev0.readCh <- testUDPIPv4(t, srcA, dst, []byte("a03"))
	dev0.readCh <- testUDPIPv4(t, srcB, dst, []byte("b01"))
	second := waitWrite("A2 packet after real token refill", 3*time.Second)
	elapsed := time.Since(t0)
	if elapsed < 180*time.Millisecond {
		t.Fatalf("first delayed fair packet arrived after %v, want >=180ms (270ms token refill minus scheduling slack)", elapsed)
	}
	third := waitWrite("B1 DRR packet before A3", 3*time.Second)
	fourth := waitWrite("A3 packet after B1", 3*time.Second)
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
	}{
		{first, 40000, "a01"},
		{second, 40000, "a02"},
		{third, 40001, "b01"},
		{fourth, 40000, "a03"},
	} {
		if len(tc.raw) != 31 {
			t.Fatalf("write[%d] length = %d, want 31", i, len(tc.raw))
		}
		info, err := ip.Parse(tc.raw)
		if err != nil {
			t.Fatalf("parse write[%d]: %v", i, err)
		}
		if info.Version != ip.V4 || info.Proto != 17 || info.TTL != 63 ||
			info.Src.String() != "10.0.0.2" || info.Dst.String() != "10.0.1.2" {
			t.Fatalf("write[%d] header = %+v", i, info)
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
				fmt.Sprint(ev.KV["limit"]) != "8" {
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
