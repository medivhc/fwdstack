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

// p64CLIIPv6UDP builds an IPv6/UDP packet with the requested DSCP/ECN traffic
// class. The payload is always 3 bytes so every packet is 51 bytes on the wire
// and the token-bucket deadlines stay uniform.
func p64CLIIPv6UDP(t testing.TB, src, dst netip.AddrPort, payload string, dscp, ecn uint8) []byte {
	t.Helper()
	if len(payload) != 3 {
		t.Fatalf("payload %q length = %d, want 3", payload, len(payload))
	}
	raw := testUDPIPv6(t, src, dst, []byte(payload))
	if len(raw) != 51 {
		t.Fatalf("IPv6/UDP packet length = %d, want 51", len(raw))
	}
	tc := dscp<<2 | ecn
	raw[0] = (raw[0] & 0xf0) | tc>>4
	raw[1] = tc<<4 | (raw[1] & 0x0f)
	return raw
}

// p64CLIAssertIPv6Writes verifies the exact IPv6 wire shape of the CLI fair and
// prio threshold-ECN datapaths: 51 bytes, hop limit 63, preserved addresses and
// DSCP, the expected ECN codepoint in both the parsed header and the raw
// traffic-class bits, a valid UDP pseudo-header checksum and payload.
func p64CLIAssertIPv6Writes(t *testing.T, writes [][]byte, src, dst netip.Addr, want []struct {
	srcPort uint16
	payload string
	dscp    uint8
	ecn     uint8
}) {
	t.Helper()
	if len(writes) != len(want) {
		t.Fatalf("writes = %d, want %d", len(writes), len(want))
	}
	for i, w := range want {
		raw := writes[i]
		if len(raw) != 51 {
			t.Fatalf("write[%d] length = %d, want 51", i, len(raw))
		}
		info, err := ip.Parse(raw)
		if err != nil {
			t.Fatalf("parse write[%d]: %v", i, err)
		}
		if info.Version != ip.V6 || info.Proto != 17 || info.TTL != 63 ||
			info.Src != src || info.Dst != dst ||
			info.DSCP != w.dscp || info.ECN != w.ecn {
			t.Fatalf("write[%d] header = %+v, want dscp=%d ecn=%d", i, info, w.dscp, w.ecn)
		}
		if got := (raw[1] >> 4) & 0x03; got != w.ecn {
			t.Fatalf("write[%d] IPv6 traffic-class ECN bits = %d, want %d", i, got, w.ecn)
		}
		l4 := raw[info.L4Off : info.L4Off+info.L4Len]
		if binary.BigEndian.Uint16(l4[0:2]) != w.srcPort ||
			binary.BigEndian.Uint16(l4[2:4]) != 5353 ||
			ip.L4Checksum(info.Src, info.Dst, 17, l4) != 0 ||
			string(l4[8:]) != w.payload {
			t.Fatalf("write[%d] udp src=%d payload=%q, want src=%d payload=%q", i,
				binary.BigEndian.Uint16(l4[0:2]), l4[8:], w.srcPort, w.payload)
		}
	}
}

// p64RunDataplaneIPv6 mounts a single queue on tun1 for an IPv6 topology and
// streams the given packets into tun0. It returns the packets written by tun1
// in order plus the parsed trace events once the daemon has stopped cleanly.
func p64RunDataplaneIPv6(t *testing.T, kind string, limit int, raw string, srcPorts []uint16,
	payloads []string, dscps, ecns []uint8) [][]byte {
	t.Helper()
	dir := t.TempDir()
	tracePath := filepath.Join(dir, "trace.ndjson")
	doc := fmt.Sprintf(`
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
    kind: %s
    limit: %d
    raw:
%s`, kind, limit, raw)
	cfg, err := config.Parse([]byte(fmt.Sprintf("trace: true\ntrace_path: %q\n%s", tracePath, doc)))
	if err != nil {
		t.Fatalf("config.Parse: %v\n%s", err, doc)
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

	src := netip.MustParseAddr("2001:db8:1::2")
	dst := netip.MustParseAddrPort("[2001:db8:2::2]:5353")
	for i := range srcPorts {
		dev0.readCh <- p64CLIIPv6UDP(t, netip.AddrPortFrom(src, srcPorts[i]), dst, payloads[i], dscps[i], ecns[i])
	}

	// Every packet is written eventually; the first delayed write must wait for
	// a real token refill of the 800 bit/s bucket (>=300 ms of the 490 ms
	// theoretical delay for a 51-byte packet after a 53-byte burst).
	start := time.Now()
	writes := make([][]byte, 0, len(srcPorts))
	for i := 0; i < len(srcPorts); i++ {
		select {
		case raw := <-dev1.writeCh:
			if i == 1 {
				if elapsed := time.Since(start); elapsed < 300*time.Millisecond {
					t.Fatalf("first delayed %s packet arrived after %v, want >=300ms (490ms token refill minus scheduling slack)",
						kind, elapsed)
				}
			}
			writes = append(writes, raw)
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for %s write %d/%d (stdout=%q stderr=%q)",
				kind, i+1, len(srcPorts), stdout.String(), stderr.String())
		}
	}
	time.Sleep(5 * time.Millisecond)
	select {
	case extra := <-dev1.writeCh:
		t.Fatalf("unexpected extra tun1 write on %s IPv6 datapath: %d bytes", kind, len(extra))
	default:
	}
	select {
	case raw := <-dev0.writeCh:
		t.Fatalf("unexpected tun0 write while shaping tun1 IPv6 egress: %d bytes", len(raw))
	default:
	}

	events := queryTraceEvents(t, dir)
	attached := false
	for _, ev := range events {
		if ev.Name != "queue.attach" {
			continue
		}
		if fmt.Sprint(ev.KV["iface"]) != "tun1" ||
			fmt.Sprint(ev.KV["ifindex"]) != "1" ||
			fmt.Sprint(ev.KV["kind"]) != kind ||
			fmt.Sprint(ev.KV["limit"]) != fmt.Sprint(limit) {
			t.Fatalf("queue.attach = %+v, want kind=%s limit=%d", ev.KV, kind, limit)
		}
		attached = true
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
		t.Fatalf("runDataplane did not stop after signal (%s)", kind)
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
	return writes
}

// TestContractDataplaneFairECNThresholdIPv6Marking fixes the CLI fair
// threshold-ECN datapath on IPv6: ecn_threshold=4 with flow_ecn_threshold=2 on
// a two-flow fair queue (quantum 51) mounted on tun1. runDataplane forwards an
// immediate ECT(0) flow-C packet untouched, then five queued packets drain by
// DRR in A1/B1/A2/B2/A3 order over the real 800 bit/s token refill. A1 and B1
// are marked CE by the shared threshold, A2 by the per-flow threshold after the
// shared count drops below 4, and B2/A3 drain below both thresholds unchanged.
// Only the IPv6 traffic-class ECN bits change; DSCP, hop limit and UDP
// checksums stay valid, and SIGTERM closes both devices.
func TestContractDataplaneFairECNThresholdIPv6Marking(t *testing.T) {
	raw := `      rate: "800"
      burst: "53b"
      flows: "2"
      quantum: "51"
      ecn_threshold: "4"
      flow_ecn_threshold: "2"
`
	writes := p64RunDataplaneIPv6(t, "fair", 5, raw,
		[]uint16{40000, 40001, 40002, 40001, 40002, 40001},
		[]string{"i01", "a01", "b01", "a02", "b02", "a03"},
		[]uint8{46, 10, 46, 34, 46, 0},
		[]uint8{2, 2, 1, 1, 2, 0})
	p64CLIAssertIPv6Writes(t, writes, netip.MustParseAddr("2001:db8:1::2"),
		netip.MustParseAddr("2001:db8:2::2"), []struct {
			srcPort uint16
			payload string
			dscp    uint8
			ecn     uint8
		}{
			{40000, "i01", 46, 2}, // immediate, below both thresholds
			{40001, "a01", 10, 3}, // shared threshold -> CE
			{40002, "b01", 46, 3}, // shared threshold -> CE
			{40001, "a02", 34, 3}, // per-flow threshold alone -> CE
			{40002, "b02", 46, 2}, // below both, ECT(0) preserved
			{40001, "a03", 0, 0},  // below both, Not-ECT preserved
		})
}

// TestContractDataplanePrioECNThresholdIPv6Marking fixes the CLI prio
// threshold-ECN datapath on IPv6: ecn_threshold=2 on a two-band prio queue
// (DSCP 46 -> band 0, default band 1) mounted on tun1. runDataplane forwards an
// immediate band-0 ECT(0) packet below threshold, then four queued packets
// drain strictly by priority h01/h02 before l01/l02. h01 is marked CE, h02 is
// Not-ECT and stays 0, l01 is marked CE, and l02 drains below threshold keeping
// ECT(1). DSCP, hop limit and UDP checksums are preserved, tun0 is never
// written, and SIGTERM closes both devices.
func TestContractDataplanePrioECNThresholdIPv6Marking(t *testing.T) {
	raw := `      rate: "800"
      burst: "53b"
      bands: "2"
      dscp: "46=0"
      default_band: "1"
      ecn_threshold: "2"
`
	writes := p64RunDataplaneIPv6(t, "prio", 4, raw,
		[]uint16{40000, 40001, 40002, 40003, 40004},
		[]string{"i01", "h01", "l01", "h02", "l02"},
		[]uint8{46, 46, 10, 46, 34},
		[]uint8{2, 2, 1, 0, 1})
	p64CLIAssertIPv6Writes(t, writes, netip.MustParseAddr("2001:db8:1::2"),
		netip.MustParseAddr("2001:db8:2::2"), []struct {
			srcPort uint16
			payload string
			dscp    uint8
			ecn     uint8
		}{
			{40000, "i01", 46, 2}, // immediate, count 1 < 2
			{40001, "h01", 46, 3}, // count 4 >= 2 -> CE
			{40003, "h02", 46, 0}, // Not-ECT above threshold, unchanged
			{40002, "l01", 10, 3}, // count 2 >= 2 -> CE
			{40004, "l02", 34, 1}, // count 1 < 2, ECT(1) preserved
		})
}
