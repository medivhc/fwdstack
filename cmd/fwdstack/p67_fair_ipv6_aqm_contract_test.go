package main

import (
	"bytes"
	"fmt"
	"net/netip"
	"syscall"
	"testing"
	"time"
)

// TestContractDataplaneFairAQMFlowLimitIPv6 fixes the CLI fair AQM datapath on
// IPv6 with the per-flow and shared knobs combined: flow_limit=3,
// flow_drop_threshold=1 with flow_drop_interval=2, and drop_threshold=3 with
// drop_interval=2 on a limit=4 queue. After the immediate ECT(0)/ECT(1)/Not-ECT
// packets:
//   - flow A (src port 40001) drops a02 (per-flow candidate 1), admits a03
//     (candidate 2), drops a04 (candidate 3) and admits a05 (candidate 4),
//     filling flow A to flow_limit=3;
//   - flow B (src port 40002) reaches the shared threshold at b01 and is
//     rejected by shared candidate 1; b02 passes shared candidate 2 and opens
//     flow B as the fourth queued packet (limit=4), and b03 hits the hard queue
//     limit before the shared sampler.
//
// The accepted packets drain in DRR order (a01, b02, a03, a05) over the real
// 800 bit/s token refill, exactly 3 forward.drop(reason=aqm) and 1
// queue_full(51 B) events are recorded, only the four accepted queued packets
// plus the immediate one are written with valid IPv6/UDP checksums, tun0 is
// never written, and SIGTERM closes both devices cleanly.
func TestContractDataplaneFairAQMFlowLimitIPv6(t *testing.T) {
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
    kind: fair
    limit: 4
    raw:
      rate: "800"
      burst: "53b"
      flows: "2"
      quantum: "51"
      flow_limit: "3"
      drop_threshold: "3"
      drop_interval: "2"
      flow_drop_threshold: "1"
      flow_drop_interval: "2"
`
	dp := startAQMDataplane(t, doc)
	if len(dp.cfg.Queues) != 1 || dp.cfg.Queues[0].Kind != "fair" ||
		dp.cfg.Queues[0].Raw["flow_limit"] != "3" ||
		dp.cfg.Queues[0].Raw["drop_threshold"] != "3" ||
		dp.cfg.Queues[0].Raw["drop_interval"] != "2" ||
		dp.cfg.Queues[0].Raw["flow_drop_threshold"] != "1" ||
		dp.cfg.Queues[0].Raw["flow_drop_interval"] != "2" {
		t.Fatalf("parsed queues = %+v", dp.cfg.Queues)
	}
	src := netip.MustParseAddr("2001:db8:1::2")
	dst := netip.MustParseAddr("2001:db8:2::2")
	dstPort := netip.MustParseAddrPort("[2001:db8:2::2]:5353")
	send := func(srcPort uint16, payload string, dscp, ecn uint8) {
		dp.dev0.readCh <- p64CLIIPv6UDP(t, netip.AddrPortFrom(src, srcPort), dstPort, payload, dscp, ecn)
	}

	send(40000, "i01", 46, 2)
	first := dp.waitWrite(t, "immediate fair IPv6 packet")
	t0 := time.Now()
	send(40001, "a01", 10, 2) // queued, flow A 1
	send(40001, "a02", 34, 1) // flow A candidate 1 -> aqm drop
	send(40001, "a03", 46, 1) // flow A candidate 2 -> queued, flow A 2
	send(40001, "a04", 10, 2) // flow A candidate 3 -> aqm drop
	send(40001, "a05", 34, 2) // flow A candidate 4 -> queued, flow A 3 (limit)
	send(40002, "b01", 46, 1) // shared count 3, candidate 1 -> aqm drop
	send(40002, "b02", 10, 1) // shared candidate 2 -> queued, flow B 1, total 4
	send(40002, "b03", 46, 2) // total == limit 4 -> queue_full

	second := dp.waitWrite(t, "first delayed fair IPv6 packet")
	if elapsed := time.Since(t0); elapsed < 300*time.Millisecond {
		t.Fatalf("first delayed fair IPv6 packet arrived after %v, want >=300ms (490ms token refill minus scheduling slack)", elapsed)
	}
	third := dp.waitWrite(t, "second fair IPv6 DRR packet")
	fourth := dp.waitWrite(t, "third fair IPv6 DRR packet")
	fifth := dp.waitWrite(t, "fourth fair IPv6 DRR packet")
	time.Sleep(5 * time.Millisecond)
	select {
	case extra := <-dp.dev1.writeCh:
		t.Fatalf("unexpected extra tun1 write: %d bytes", len(extra))
	default:
	}
	select {
	case raw := <-dp.dev0.writeCh:
		t.Fatalf("unexpected tun0 write while forwarding IPv6: %d bytes", len(raw))
	default:
	}

	p64CLIAssertIPv6Writes(t, [][]byte{first, second, third, fourth, fifth}, src, dst, []struct {
		srcPort uint16
		payload string
		dscp    uint8
		ecn     uint8
	}{
		{40000, "i01", 46, 2}, // immediate, no ECN threshold: preserved
		{40001, "a01", 10, 2},
		{40002, "b02", 10, 1}, // DRR: A1, B1, A2, A3
		{40001, "a03", 46, 1},
		{40001, "a05", 34, 2},
	})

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
	dropReasons := map[string]int{}
	for _, ev := range events {
		switch ev.Name {
		case "queue.attach":
			attached++
			if fmt.Sprint(ev.KV["iface"]) != "tun1" ||
				fmt.Sprint(ev.KV["ifindex"]) != "1" ||
				fmt.Sprint(ev.KV["kind"]) != "fair" ||
				fmt.Sprint(ev.KV["limit"]) != "4" {
				t.Fatalf("queue.attach = %+v, want tun1/1/fair/4", ev.KV)
			}
		case "forward.drop":
			if fmt.Sprint(ev.KV["ifindex"]) != "1" || fmt.Sprint(ev.KV["bytes"]) != "51" {
				t.Fatalf("forward.drop fields = %+v, want ifindex=1 bytes=51", ev.KV)
			}
			dropReasons[fmt.Sprint(ev.KV["reason"])]++
		}
	}
	if attached != 1 {
		t.Fatalf("queue.attach count = %d, want 1 (all events: %v)", attached, eventNames(events))
	}
	if fmt.Sprint(dropReasons) != fmt.Sprint(map[string]int{"aqm": 3, "queue_full": 1}) {
		t.Fatalf("forward.drop reasons = %v, want map[aqm:3 queue_full:1]", dropReasons)
	}
}
