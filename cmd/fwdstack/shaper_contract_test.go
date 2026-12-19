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

// TestContractDataplaneShaperDelaysSecondForwardedUDP fixes the CLI shaper
// datapath beyond queue attach: config.Parse accepts a shaper queue on tun1,
// runDataplane registers the factory and mounts it, the first 31-byte IPv4/UDP
// packet is forwarded immediately through the 35-byte bucket, and the second
// waits for the real egress timer until the 800 bit/s token bucket refills
// (~270 ms). Both packets keep TTL=63 and valid checksums, tun0 is never
// written, and shutdown closes both devices with empty stderr.
func TestContractDataplaneShaperDelaysSecondForwardedUDP(t *testing.T) {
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
    limit: 8
    raw:
      rate: "800"
      burst: "35b"
`
	tracePath := filepath.Join(t.TempDir(), "trace.ndjson")
	cfg, err := config.Parse([]byte(fmt.Sprintf("trace: true\ntrace_path: %q\n%s", tracePath, doc)))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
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

	waitWrite := func(dev *scriptedDevice, what string, timeout time.Duration) []byte {
		t.Helper()
		select {
		case raw := <-dev.writeCh:
			return raw
		case <-time.After(timeout):
			t.Fatalf("timed out waiting for %s (stdout=%q stderr=%q)", what, stdout.String(), stderr.String())
			return nil
		}
	}

	dev0.readCh <- testUDPIPv4(t,
		netip.MustParseAddrPort("10.0.0.2:40000"),
		netip.MustParseAddrPort("10.0.1.2:5353"), []byte("abc"))
	first := waitWrite(dev1, "first shaped UDP packet", 3*time.Second)
	if got := len(first); got != 31 {
		t.Fatalf("first forwarded packet length = %d, want 31 (20 IPv4 + 8 UDP + 3 payload)", got)
	}

	t0 := time.Now()
	dev0.readCh <- testUDPIPv4(t,
		netip.MustParseAddrPort("10.0.0.2:40001"),
		netip.MustParseAddrPort("10.0.1.2:5354"), []byte("def"))
	second := waitWrite(dev1, "second shaped UDP packet", 3*time.Second)
	elapsed := time.Since(t0)
	if elapsed < 180*time.Millisecond {
		t.Fatalf("second shaped packet arrived after %v, want >=180ms (270ms token refill minus scheduling slack)", elapsed)
	}
	time.Sleep(5 * time.Millisecond)
	select {
	case extra := <-dev1.writeCh:
		t.Fatalf("unexpected extra tun1 write: %d bytes", len(extra))
	default:
	}

	for i, tc := range []struct {
		raw     []byte
		port    uint16
		payload string
	}{
		{first, 5353, "abc"},
		{second, 5354, "def"},
	} {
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
		if binary.BigEndian.Uint16(l4[2:4]) != tc.port ||
			ip.L4Checksum(info.Src, info.Dst, 17, l4) != 0 ||
			string(l4[8:]) != tc.payload {
			t.Fatalf("write[%d] udp port=%d payload=%q", i,
				binary.BigEndian.Uint16(l4[2:4]), l4[8:])
		}
	}
	select {
	case raw := <-dev0.writeCh:
		t.Fatalf("unexpected tun0 write while shaping tun1 egress: %d bytes", len(raw))
	default:
	}

	// The 31-byte packets leave 4 bytes in the 35-byte bucket; the second
	// packet needed 27 bytes = 216 bits at 800 bits/s = 270 ms, so elapsed
	// above already proves the real egress timer delayed it. Verify the CLI
	// attach event recorded kind=shaper and the configured limit.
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
