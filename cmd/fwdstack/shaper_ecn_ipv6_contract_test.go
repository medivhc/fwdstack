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

// TestContractDataplaneShaperECNThresholdIPv6Marking fixes the CLI shaper
// threshold-ECN datapath on IPv6: config.Parse mounts a shaper queue on tun1
// with ecn_threshold=2, rate 800 bit/s and a 53-byte burst, runDataplane
// forwards an immediate 49-byte IPv6/UDP ECT(0) packet untouched, then four
// FIFO-queued IPv6/UDP packets drain in order while the count crosses the
// threshold. The first queued ECT(0) and third queued ECT(1) become CE in the
// IPv6 traffic class with preserved DSCP/UDP checksums, a Not-ECT packet above
// threshold stays 0, and the final ECT(1) below threshold stays 1. The first
// delayed write waits for the real 800 bit/s refill (>=300ms of the 450ms
// theoretical delay), tun0 is never written, and SIGTERM closes both devices.
func TestContractDataplaneShaperECNThresholdIPv6Marking(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: ["2001:db8:1::1/64"]
    forward: true
  - name: tun1
    mtu: 1500
    addrs: ["2001:db8:2::1/64"]
    forward: true
routes:
  - dst: "2001:db8:1::/64"
    iface: tun0
  - dst: "2001:db8:2::/64"
    iface: tun1
queues:
  - iface: 1
    kind: shaper
    limit: 8
    raw:
      rate: "800"
      burst: "53b"
      ecn_threshold: "2"
`
	tracePath := filepath.Join(t.TempDir(), "trace.ndjson")
	cfg, err := config.Parse([]byte(fmt.Sprintf("trace: true\ntrace_path: %q\n%s", tracePath, doc)))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != "shaper" ||
		cfg.Queues[0].Limit != 8 || cfg.Queues[0].Raw["ecn_threshold"] != "2" {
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
	src := netip.MustParseAddr("2001:db8:1::2")
	dst := netip.MustParseAddrPort("[2001:db8:2::2]:5353")
	packet := func(srcPort uint16, payload string, dscp, ecn uint8) []byte {
		t.Helper()
		raw := testUDPIPv6(t, netip.AddrPortFrom(src, srcPort), dst, []byte(payload))
		if len(raw) != 49 {
			t.Fatalf("IPv6/UDP packet length = %d, want 49", len(raw))
		}
		tc := dscp<<2 | ecn
		raw[0] = (raw[0] & 0xf0) | tc>>4
		raw[1] = tc<<4 | (raw[1] & 0x0f)
		return raw
	}

	// Immediate first packet finds an empty queue (count 1 < 2), so its
	// ECT(0) codepoint must stay unchanged.
	dev0.readCh <- packet(40000, "i", 46, 2)
	first := waitWrite("first immediate IPv6 ECN packet", 3*time.Second)

	// Enqueue four FIFO packets. The first three dequeues observe count >= 2
	// and mark ECT packets CE; the final packet drains below threshold.
	t0 := time.Now()
	dev0.readCh <- packet(40001, "a", 10, 2)
	dev0.readCh <- packet(40002, "b", 0, 0)
	dev0.readCh <- packet(40003, "c", 34, 1)
	dev0.readCh <- packet(40004, "d", 34, 1)
	second := waitWrite("a01 ECT(0) IPv6 packet after real token refill", 3*time.Second)
	elapsed := time.Since(t0)
	if elapsed < 300*time.Millisecond {
		t.Fatalf("first delayed IPv6 shaper packet arrived after %v, want >=300ms (450ms token refill minus scheduling slack)", elapsed)
	}
	third := waitWrite("b01 Not-ECT IPv6 FIFO packet", 3*time.Second)
	fourth := waitWrite("c01 ECT(1) above-threshold IPv6 packet", 3*time.Second)
	fifth := waitWrite("d01 ECT(1) below-threshold IPv6 packet", 3*time.Second)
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
		{first, 40000, "i", 46, 2},
		{second, 40001, "a", 10, 3},
		{third, 40002, "b", 0, 0},
		{fourth, 40003, "c", 34, 3},
		{fifth, 40004, "d", 34, 1},
	} {
		if len(tc.raw) != 49 {
			t.Fatalf("write[%d] length = %d, want 49", i, len(tc.raw))
		}
		info, err := ip.Parse(tc.raw)
		if err != nil {
			t.Fatalf("parse write[%d]: %v", i, err)
		}
		if info.Version != ip.V6 || info.Proto != 17 || info.TTL != 63 ||
			info.Src != src || info.Dst != dst.Addr() ||
			info.DSCP != tc.dscp || info.ECN != tc.ecn {
			t.Fatalf("write[%d] header = %+v, want dscp=%d ecn=%d", i, info, tc.dscp, tc.ecn)
		}
		if got := (tc.raw[1] >> 4) & 0x03; got != tc.ecn {
			t.Fatalf("write[%d] IPv6 traffic-class ECN bits = %d, want %d", i, got, tc.ecn)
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
		t.Fatalf("unexpected tun0 write while shaping tun1 IPv6 egress: %d bytes", len(raw))
	default:
	}

	events := queryTraceEvents(t, filepath.Dir(tracePath))
	attached := false
	for _, ev := range events {
		if ev.Name == "queue.attach" {
			if fmt.Sprint(ev.KV["iface"]) != "tun1" ||
				fmt.Sprint(ev.KV["ifindex"]) != "1" ||
				fmt.Sprint(ev.KV["kind"]) != "shaper" ||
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
