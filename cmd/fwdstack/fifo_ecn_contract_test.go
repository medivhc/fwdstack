package main

import (
	"encoding/binary"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
)

func assertFIFOContractWrite(t *testing.T, raw []byte, srcPort uint16, payload string, dscp, ecn uint8) {
	t.Helper()
	if len(raw) != 31 {
		t.Fatalf("write length = %d, want 31", len(raw))
	}
	info, err := ip.Parse(raw)
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	if info.Version != ip.V4 || info.Proto != 17 || info.TTL != 63 ||
		info.Src.String() != "10.0.0.2" || info.Dst.String() != "10.0.1.2" ||
		info.DSCP != dscp || info.ECN != ecn {
		t.Fatalf("write header = %+v, want dscp=%d ecn=%d", info, dscp, ecn)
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
			binary.BigEndian.Uint16(l4[0:2]), binary.BigEndian.Uint16(l4[2:4]),
			l4[8:], srcPort, payload)
	}
}

// TestContractDataplaneFIFOECNThreshold fixes the CLI FIFO threshold datapath:
// config.Parse accepts ecn_threshold=1/drop_threshold=1 on a limit=4 fifo
// mounted on tun1. Because FIFO drains immediate packets without pacing, the
// AQM threshold of 1 must never reject a packet entering an empty queue; each
// ECT(0)/ECT(1) packet is marked CE on dequeue (with DSCP and IPv4/UDP
// checksums preserved), while Not-ECT stays 0. queue.attach reports kind=fifo,
// no forward.drop is emitted, tun0 is never written, and SIGTERM closes both
// devices cleanly.
func TestContractDataplaneFIFOECNThreshold(t *testing.T) {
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
    kind: fifo
    limit: 4
    raw:
      ecn_threshold: "1"
      drop_threshold: "1"
`
	dp := startAQMDataplane(t, doc)
	if len(dp.cfg.Queues) != 1 || dp.cfg.Queues[0].Kind != "fifo" ||
		dp.cfg.Queues[0].Raw["ecn_threshold"] != "1" ||
		dp.cfg.Queues[0].Raw["drop_threshold"] != "1" {
		t.Fatalf("parsed queues = %+v", dp.cfg.Queues)
	}
	src := netip.MustParseAddr("10.0.0.2")
	dst := netip.MustParseAddrPort("10.0.1.2:5353")
	dp.dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40000), dst, []byte("e01"), 46, 2)
	first := dp.waitWrite(t, "FIFO ECT(0) packet")
	dp.dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40001), dst, []byte("e02"), 10, 1)
	second := dp.waitWrite(t, "FIFO ECT(1) packet")
	dp.dev0.readCh <- testPrioUDPIPv4(t, netip.AddrPortFrom(src, 40002), dst, []byte("e03"), 0, 0)
	third := dp.waitWrite(t, "FIFO Not-ECT packet")
	assertFIFOContractWrite(t, first, 40000, "e01", 46, 3)
	assertFIFOContractWrite(t, second, 40001, "e02", 10, 3)
	assertFIFOContractWrite(t, third, 40002, "e03", 0, 0)
	dp.verifyShutdownAndTrace(t, "fifo", 4, 0)
	select {
	case raw := <-dp.dev0.writeCh:
		t.Fatalf("unexpected tun0 write: %d bytes", len(raw))
	default:
	}
}
