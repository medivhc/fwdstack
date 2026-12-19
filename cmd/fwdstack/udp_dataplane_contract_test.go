package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/netip"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/tunio"
)

func testICMPv4EchoRequest(t *testing.T, src, dst netip.Addr, id, seq uint16, payload []byte) []byte {
	t.Helper()
	msg := make([]byte, 8+len(payload))
	msg[0] = 8
	binary.BigEndian.PutUint16(msg[4:6], id)
	binary.BigEndian.PutUint16(msg[6:8], seq)
	copy(msg[8:], payload)
	binary.BigEndian.PutUint16(msg[2:4], ip.Checksum(msg))

	raw := make([]byte, 20+len(msg))
	raw[0] = 0x45
	binary.BigEndian.PutUint16(raw[2:4], uint16(len(raw)))
	raw[8] = 64
	raw[9] = 1
	s4, d4 := src.As4(), dst.As4()
	copy(raw[12:16], s4[:])
	copy(raw[16:20], d4[:])
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	copy(raw[20:], msg)
	return raw
}

// TestContractDataplaneMultiIfaceForwardAndICMP fixes the CLI UDP datapath
// beyond the single-interface local echo path: configured routes and two
// scripted TUN devices must forward an IPv4/UDP packet between interfaces with
// TTL decrement and untouched payload, a bound local UDP endpoint must still
// echo through SendUDP, and a local ICMP echo request must be answered through
// Engine.Send. Teardown must close both devices and leave stderr empty.
func TestContractDataplaneMultiIfaceForwardAndICMP(t *testing.T) {
	cfg := config.Default()
	cfg.Ifaces = []config.IfaceConfig{
		{Name: "tun0", MTU: config.DefaultMTU, Addrs: []string{"10.0.0.1/24"}, Forward: true},
		{Name: "tun1", MTU: config.DefaultMTU, Addrs: []string{"10.0.1.1/24"}, Forward: true},
	}
	cfg.Routes = []config.RouteConfig{
		{Dst: "10.0.0.0/24", Iface: "tun0"},
		{Dst: "10.0.1.0/24", Iface: "tun1"},
	}

	dev0 := newScriptedDevice("tun0")
	dev1 := newScriptedDevice("tun1")
	devs := map[string]*scriptedDevice{"tun0": dev0, "tun1": dev1}
	localEcho := netip.MustParseAddrPort("10.0.0.1:5353")

	signals := make(chan os.Signal, 1)
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
			Signals: signals,
			OpenDevice: func(c tunio.Config) (tunio.Device, error) {
				return devs[c.Name], nil
			},
			BindUDP: []netip.AddrPort{localEcho},
		})
	}()

	waitWrite := func(dev *scriptedDevice, what string) []byte {
		t.Helper()
		select {
		case raw := <-dev.writeCh:
			return raw
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for %s", what)
			return nil
		}
	}

	// 1. Local UDP echo on tun0 (also proves the dataplane is running).
	dev0.readCh <- testUDPIPv4(t,
		netip.MustParseAddrPort("10.0.0.2:41000"), localEcho, []byte("cli-local-echo"))
	echoReply := waitWrite(dev0, "local UDP echo reply")
	echoInfo, err := ip.Parse(echoReply)
	if err != nil {
		t.Fatalf("parse echo reply: %v", err)
	}
	if echoInfo.Proto != 17 || echoInfo.Src.String() != "10.0.0.1" ||
		echoInfo.Dst.String() != "10.0.0.2" || echoInfo.TTL != 64 {
		t.Fatalf("echo reply header = %+v", echoInfo)
	}
	echoL4 := echoReply[echoInfo.L4Off : echoInfo.L4Off+echoInfo.L4Len]
	if ip.L4Checksum(echoInfo.Src, echoInfo.Dst, 17, echoL4) != 0 ||
		string(echoL4[8:]) != "cli-local-echo" {
		t.Fatalf("echo reply payload/checksum invalid: %q", echoL4[8:])
	}

	// 2. Routed UDP forwarding tun0 -> tun1, TTL decremented, no tun0 write.
	dev0.readCh <- testUDPIPv4(t,
		netip.MustParseAddrPort("10.0.0.2:42000"),
		netip.MustParseAddrPort("10.0.1.9:5353"),
		[]byte("cli-forward"))
	fwdReply := waitWrite(dev1, "forwarded UDP packet on tun1")
	fwdInfo, err := ip.Parse(fwdReply)
	if err != nil {
		t.Fatalf("parse forwarded packet: %v", err)
	}
	if fwdInfo.Proto != 17 || fwdInfo.Src.String() != "10.0.0.2" ||
		fwdInfo.Dst.String() != "10.0.1.9" || fwdInfo.TTL != 63 {
		t.Fatalf("forwarded header = %+v", fwdInfo)
	}
	if !ip.ValidateChecksum(fwdReply, fwdInfo) {
		t.Fatal("forwarded IPv4 checksum invalid")
	}
	fwdL4 := fwdReply[fwdInfo.L4Off : fwdInfo.L4Off+fwdInfo.L4Len]
	if ip.L4Checksum(fwdInfo.Src, fwdInfo.Dst, 17, fwdL4) != 0 ||
		string(fwdL4[8:]) != "cli-forward" {
		t.Fatalf("forwarded payload/checksum invalid: %q", fwdL4[8:])
	}
	select {
	case raw := <-dev0.writeCh:
		t.Fatalf("unexpected tun0 write while forwarding to tun1: %d bytes", len(raw))
	default:
	}

	// 3. Local ICMP echo on tun0 answered via the same routed egress.
	dev0.readCh <- testICMPv4EchoRequest(t,
		netip.MustParseAddr("10.0.0.2"), netip.MustParseAddr("10.0.0.1"),
		0xbeef, 3, []byte("cli-icmp"))
	icmpReply := waitWrite(dev0, "ICMP echo reply on tun0")
	icmpInfo, err := ip.Parse(icmpReply)
	if err != nil {
		t.Fatalf("parse ICMP reply: %v", err)
	}
	if icmpInfo.Proto != 1 || icmpInfo.Src.String() != "10.0.0.1" ||
		icmpInfo.Dst.String() != "10.0.0.2" || icmpInfo.TTL != 64 {
		t.Fatalf("ICMP reply header = %+v", icmpInfo)
	}
	if !ip.ValidateChecksum(icmpReply, icmpInfo) {
		t.Fatal("ICMP reply IPv4 checksum invalid")
	}
	icmpMsg := icmpReply[icmpInfo.L4Off : icmpInfo.L4Off+icmpInfo.L4Len]
	if icmpMsg[0] != 0 || icmpMsg[1] != 0 || ip.Checksum(icmpMsg) != 0 ||
		binary.BigEndian.Uint16(icmpMsg[4:6]) != 0xbeef ||
		binary.BigEndian.Uint16(icmpMsg[6:8]) != 3 || string(icmpMsg[8:]) != "cli-icmp" {
		t.Fatalf("ICMP reply invalid: type=%d code=%d sum=0x%04x id=%x seq=%x payload=%q",
			icmpMsg[0], icmpMsg[1], ip.Checksum(icmpMsg),
			binary.BigEndian.Uint16(icmpMsg[4:6]), binary.BigEndian.Uint16(icmpMsg[6:8]), icmpMsg[8:])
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
	if !bytes.Contains(stdout.Bytes(), []byte("forwarding=udp")) ||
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
