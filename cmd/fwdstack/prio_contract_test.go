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

func testPrioUDPIPv4(t testing.TB, src, dst netip.AddrPort, payload []byte, dscp, ecn uint8) []byte {
	t.Helper()
	raw := testUDPIPv4(t, src, dst, payload)
	raw[1] = dscp<<2 | ecn
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	return raw
}

// TestContractDataplanePrioStrictPriorityForward fixes the CLI prio-queue
// datapath beyond queue attach: config.Parse accepts a two-band prio queue on
// tun1 (DSCP 46=band 0, default=band 1), runDataplane registers and mounts it,
// the first 31-byte IPv4/UDP packet forwards immediately through the 35-byte
// shared bucket, and three queued packets enqueued as low, high, high leave in
// strict-priority order high, high, low rather than FIFO low, high, high. The
// first delayed packet waits for the real 800 bit/s token refill (~270 ms),
// every packet keeps TTL=63, DSCP/ECN, valid checksums and payload, tun0 is
// never written, and SIGTERM closes both devices cleanly.
func TestContractDataplanePrioStrictPriorityForward(t *testing.T) {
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
    limit: 8
    raw:
      rate: "800"
      burst: "35b"
      bands: "2"
      dscp: "46=0"
      default_band: "1"
`
	tracePath := filepath.Join(t.TempDir(), "trace.ndjson")
	cfg, err := config.Parse([]byte(fmt.Sprintf("trace: true\ntrace_path: %q\n%s", tracePath, doc)))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != "prio" {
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

	dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40000), dst, []byte("l01"), 0, 2)
	first := waitWrite("first immediate low-priority packet", 3*time.Second)
	if len(first) != 31 {
		t.Fatalf("first packet length = %d, want 31", len(first))
	}

	// Enqueue a low-priority packet first, then two high-priority packets.
	// Strict priority must send both DSCP 46 packets before the earlier low
	// packet, so output order is L1 (immediate), H1, H2, L2; FIFO would be
	// L1, L2, H1, H2.
	t0 := time.Now()
	dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("l02"), 0, 1)
	dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40002), dst, []byte("h01"), 46, 3)
	dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40003), dst, []byte("h02"), 46, 2)
	second := waitWrite("H1 packet after real token refill", 3*time.Second)
	elapsed := time.Since(t0)
	if elapsed < 180*time.Millisecond {
		t.Fatalf("first delayed prio packet arrived after %v, want >=180ms (270ms token refill minus scheduling slack)", elapsed)
	}
	third := waitWrite("H2 strict-priority packet before L2", 3*time.Second)
	fourth := waitWrite("L2 packet after both H packets", 3*time.Second)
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
		{first, 40000, "l01", 0, 2},
		{second, 40002, "h01", 46, 3},
		{third, 40003, "h02", 46, 2},
		{fourth, 40001, "l02", 0, 1},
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
				fmt.Sprint(ev.KV["kind"]) != "prio" ||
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
