package main

import (
	"bytes"
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// p65CLIAQMIPv6Case is one packet streamed into tun0 by the CLI AQM contract:
// srcPort selects the fair flow (or is irrelevant for prio), dscp/ecn set the
// traffic class, and drop marks the packets the egress queue must reject.
type p65CLIAQMIPv6Case struct {
	srcPort uint16
	payload string
	dscp    uint8
	ecn     uint8
	drop    bool
}

// p65RunDataplaneAQMIPv6 mounts one queue on tun1 in an IPv6 topology, streams
// the given packets into tun0 through the real CLI dataplane and returns the
// packets tun1 actually wrote in order. It fails when the number of writes
// differs from the number of non-drop cases, when a write arrives out of the
// expected order, when tun0 is written, or when the trace does not record
// exactly one forward.drop(reason=aqm,bytes=51) per rejected packet.
func p65RunDataplaneAQMIPv6(t *testing.T, kind string, limit int, raw string, cases []p65CLIAQMIPv6Case) [][]byte {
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
	wantWrites := 0
	for _, c := range cases {
		if !c.drop {
			wantWrites++
		}
	}

	dev0 := newScriptedDevice("tun0")
	dev1 := newScriptedDevice("tun1")
	devs := map[string]*scriptedDevice{"tun0": dev0, "tun1": dev1}
	signals := make(chan os.Signal, 1)
	var stdout, stderr p65SyncBuffer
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
	// scriptedDevice.readCh is buffered with capacity 4, while the fair case
	// streams 6 packets. Guard each hand-off with a timeout so a dataplane that
	// fails to start surfaces as a clear failure instead of a blocked send.
	for i, c := range cases {
		pkt := p64CLIIPv6UDP(t, netip.AddrPortFrom(src, c.srcPort), dst, c.payload, c.dscp, c.ecn)
		select {
		case dev0.readCh <- pkt:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out handing packet %d/%d (%q) to the %s dataplane (stdout=%q stderr=%q)",
				i+1, len(cases), c.payload, kind, stdout.String(), stderr.String())
		}
	}

	start := time.Now()
	writes := make([][]byte, 0, wantWrites)
	for i := 0; i < wantWrites; i++ {
		select {
		case raw := <-dev1.writeCh:
			if i == 1 {
				if elapsed := time.Since(start); elapsed < 300*time.Millisecond {
					t.Fatalf("first delayed %s AQM packet arrived after %v, want >=300ms (490ms token refill minus scheduling slack)",
						kind, elapsed)
				}
			}
			writes = append(writes, raw)
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for %s write %d/%d (stdout=%q stderr=%q)",
				kind, i+1, wantWrites, stdout.String(), stderr.String())
		}
	}
	time.Sleep(5 * time.Millisecond)
	select {
	case extra := <-dev1.writeCh:
		t.Fatalf("unexpected extra tun1 write on %s IPv6 AQM datapath: %d bytes", kind, len(extra))
	default:
	}
	select {
	case raw := <-dev0.writeCh:
		t.Fatalf("unexpected tun0 write while dropping on tun1 IPv6 egress: %d bytes", len(raw))
	default:
	}

	events := queryTraceEvents(t, dir)
	attached, aqmDrops := 0, 0
	for _, ev := range events {
		switch ev.Name {
		case "queue.attach":
			attached++
			if fmt.Sprint(ev.KV["iface"]) != "tun1" ||
				fmt.Sprint(ev.KV["ifindex"]) != "1" ||
				fmt.Sprint(ev.KV["kind"]) != kind ||
				fmt.Sprint(ev.KV["limit"]) != fmt.Sprint(limit) {
				t.Fatalf("queue.attach = %+v, want tun1/1/%s/%d", ev.KV, kind, limit)
			}
		case "forward.drop":
			if fmt.Sprint(ev.KV["reason"]) != "aqm" {
				t.Fatalf("forward.drop reason = %v, want aqm", ev.KV["reason"])
			}
			if fmt.Sprint(ev.KV["ifindex"]) != "1" || fmt.Sprint(ev.KV["bytes"]) != "51" {
				t.Fatalf("forward.drop fields = %+v, want ifindex=1 bytes=51", ev.KV)
			}
			aqmDrops++
		}
	}
	if attached != 1 {
		t.Fatalf("queue.attach count = %d, want 1 (all events: %v)", attached, eventNames(events))
	}
	if wantDrops := len(cases) - wantWrites; aqmDrops != wantDrops {
		t.Fatalf("forward.drop aqm count = %d, want %d (all events: %v)", aqmDrops, wantDrops, eventNames(events))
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

// TestContractDataplaneFairAQMThresholdIPv6Marking fixes the CLI fair
// early-drop datapath on IPv6, which §14 lists as uncovered (the CLI AQM
// contracts ran IPv4 only, and the IPv6 CLI contracts covered ECN marking
// only). drop_threshold=3 with flow_drop_threshold=2 and flow_limit=4 on a
// two-flow fair queue (quantum 51) mounted on tun1: runDataplane forwards an
// immediate ECT(0) flow-C packet, queues flow A twice, rejects flow A's third
// packet on the per-flow threshold, queues flow B once (shared count 3) and
// rejects flow B's second packet on the shared threshold. The three queued
// packets drain in DRR order at real 800 bit/s token refills with no ECN
// marking, DSCP/hop limit/UDP checksums preserved, and each rejection emits
// forward.drop(reason=aqm,bytes=51).
func TestContractDataplaneFairAQMThresholdIPv6Marking(t *testing.T) {
	raw := `      rate: "800"
      burst: "53b"
      flows: "2"
      quantum: "51"
      flow_limit: "4"
      drop_threshold: "3"
      flow_drop_threshold: "2"
`
	writes := p65RunDataplaneAQMIPv6(t, "fair", 6, raw, []p65CLIAQMIPv6Case{
		{40000, "i01", 46, 2, false}, // immediate, queue empty
		{40001, "a01", 10, 2, false}, // flow A count 1
		{40001, "a02", 34, 1, false}, // flow A count 2
		{40001, "a03", 46, 1, true},  // flow_drop_threshold=2 -> aqm_drop
		{40002, "b01", 46, 2, false}, // shared count 3
		{40002, "b02", 10, 1, true},  // shared drop_threshold=3 -> aqm_drop
	})
	p64CLIAssertIPv6Writes(t, writes, netip.MustParseAddr("2001:db8:1::2"),
		netip.MustParseAddr("2001:db8:2::2"), []struct {
			srcPort uint16
			payload string
			dscp    uint8
			ecn     uint8
		}{
			{40000, "i01", 46, 2}, // immediate, ECT(0) preserved
			{40001, "a01", 10, 2}, // DRR visit 1, no marking configured
			{40002, "b01", 46, 2}, // DRR visit 2
			{40001, "a02", 34, 1}, // DRR visit 3, ECT(1) preserved
		})
}

// TestContractDataplanePrioAQMThresholdIPv6Marking fixes the CLI strict-priority
// early-drop counterpart on IPv6: drop_threshold=2 on a two-band queue
// (DSCP 46 -> band 0, default band 1) mounted on tun1. runDataplane forwards an
// immediate band-0 packet, queues one band-1 and one band-0 packet up to the
// threshold, then rejects the next packet of either band with aqm_drop before
// band classification. The two accepted packets drain band 0 then band 1 at
// real token refills without ECN marking, and each rejection emits
// forward.drop(reason=aqm,bytes=51).
func TestContractDataplanePrioAQMThresholdIPv6Marking(t *testing.T) {
	raw := `      rate: "800"
      burst: "53b"
      bands: "2"
      dscp: "46=0"
      default_band: "1"
      drop_threshold: "2"
`
	writes := p65RunDataplaneAQMIPv6(t, "prio", 4, raw, []p65CLIAQMIPv6Case{
		{40000, "i01", 46, 2, false}, // immediate band 0
		{40001, "l01", 10, 2, false}, // band 1, count 1
		{40002, "h02", 46, 1, false}, // band 0, count 2
		{40003, "h03", 46, 0, true},  // count 2 >= drop_threshold -> aqm_drop
		{40004, "l02", 10, 1, true},  // low band rejected too, band state intact
	})
	p64CLIAssertIPv6Writes(t, writes, netip.MustParseAddr("2001:db8:1::2"),
		netip.MustParseAddr("2001:db8:2::2"), []struct {
			srcPort uint16
			payload string
			dscp    uint8
			ecn     uint8
		}{
			{40000, "i01", 46, 2}, // immediate, ECT(0) preserved
			{40002, "h02", 46, 1}, // band 0 first, ECT(1) preserved
			{40001, "l01", 10, 2}, // band 1 next, ECT(0) preserved
		})
}
