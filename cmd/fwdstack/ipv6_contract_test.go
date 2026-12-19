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

func testUDPIPv6(t testing.TB, src, dst netip.AddrPort, payload []byte) []byte {
	t.Helper()
	if !src.Addr().Is6() || !dst.Addr().Is6() {
		t.Fatal("IPv6 helper requires IPv6 addresses")
	}
	l4 := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(l4[0:2], src.Port())
	binary.BigEndian.PutUint16(l4[2:4], dst.Port())
	binary.BigEndian.PutUint16(l4[4:6], uint16(len(l4)))
	copy(l4[8:], payload)
	sum := ip.L4Checksum(src.Addr(), dst.Addr(), 17, l4)
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(l4[6:8], sum)

	raw := make([]byte, 40+len(l4))
	raw[0] = 0x60
	binary.BigEndian.PutUint16(raw[4:6], uint16(len(l4)))
	raw[6] = 17
	raw[7] = 64
	s16, d16 := src.Addr().As16(), dst.Addr().As16()
	copy(raw[8:24], s16[:])
	copy(raw[24:40], d16[:])
	copy(raw[40:], l4)
	return raw
}

func testICMPv6EchoRequest(t *testing.T, src, dst netip.Addr, id, seq uint16, payload []byte) []byte {
	t.Helper()
	msg := make([]byte, 8+len(payload))
	msg[0] = 128 // echo request
	binary.BigEndian.PutUint16(msg[4:6], id)
	binary.BigEndian.PutUint16(msg[6:8], seq)
	copy(msg[8:], payload)
	binary.BigEndian.PutUint16(msg[2:4], ip.L4Checksum(src, dst, 58, msg))

	raw := make([]byte, 40+len(msg))
	raw[0] = 0x60
	binary.BigEndian.PutUint16(raw[4:6], uint16(len(msg)))
	raw[6] = 58
	raw[7] = 64
	s16, d16 := src.As16(), dst.As16()
	copy(raw[8:24], s16[:])
	copy(raw[24:40], d16[:])
	copy(raw[40:], msg)
	return raw
}

// TestContractDataplaneIPv6ForwardAndLocalEcho fixes the CLI IPv6 data-plane
// boundary: config-parsed IPv6 interface addresses and routes feed the daemon's
// forward.Engine, a local UDPv6 endpoint echoes through Engine.SendUDP, a routed
// UDPv6 packet leaves tun1 with hop limit 63 and valid checksum/payload, and a
// local ICMPv6 echo request is answered with type 129 through Engine.Send.
func TestContractDataplaneIPv6ForwardAndLocalEcho(t *testing.T) {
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
`
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	dev0 := newScriptedDevice("tun0")
	dev1 := newScriptedDevice("tun1")
	devs := map[string]*scriptedDevice{"tun0": dev0, "tun1": dev1}
	localEcho := netip.MustParseAddrPort("[2001:db8:1::1]:5353")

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
			t.Fatalf("timed out waiting for %s (stdout=%q stderr=%q)", what, stdout.String(), stderr.String())
			return nil
		}
	}

	// 1. Local UDPv6 echo on tun0 (also proves the dataplane is running).
	dev0.readCh <- testUDPIPv6(t,
		netip.MustParseAddrPort("[2001:db8:1::2]:41000"), localEcho, []byte("cli-udp6-echo"))
	echoReply := waitWrite(dev0, "local UDPv6 echo reply")
	echoInfo, err := ip.Parse(echoReply)
	if err != nil {
		t.Fatalf("parse UDPv6 echo reply: %v", err)
	}
	if echoInfo.Version != ip.V6 || echoInfo.Proto != 17 || echoInfo.TTL != 64 ||
		echoInfo.Src != localEcho.Addr() || echoInfo.Dst.String() != "2001:db8:1::2" {
		t.Fatalf("UDPv6 echo reply header = %+v", echoInfo)
	}
	echoL4 := echoReply[echoInfo.L4Off : echoInfo.L4Off+echoInfo.L4Len]
	if ip.L4Checksum(echoInfo.Src, echoInfo.Dst, 17, echoL4) != 0 ||
		string(echoL4[8:]) != "cli-udp6-echo" {
		t.Fatalf("UDPv6 echo reply payload/checksum invalid: %q", echoL4[8:])
	}

	// 2. Routed UDPv6 forwarding tun0 -> tun1, hop limit decremented.
	dev0.readCh <- testUDPIPv6(t,
		netip.MustParseAddrPort("[2001:db8:1::2]:42000"),
		netip.MustParseAddrPort("[2001:db8:2::9]:5353"),
		[]byte("cli-forward-ipv6"))
	fwdReply := waitWrite(dev1, "forwarded UDPv6 packet on tun1")
	fwdInfo, err := ip.Parse(fwdReply)
	if err != nil {
		t.Fatalf("parse forwarded UDPv6 packet: %v", err)
	}
	if fwdInfo.Version != ip.V6 || fwdInfo.Proto != 17 || fwdInfo.TTL != 63 ||
		fwdInfo.Src.String() != "2001:db8:1::2" || fwdInfo.Dst.String() != "2001:db8:2::9" {
		t.Fatalf("forwarded UDPv6 header = %+v", fwdInfo)
	}
	fwdL4 := fwdReply[fwdInfo.L4Off : fwdInfo.L4Off+fwdInfo.L4Len]
	if ip.L4Checksum(fwdInfo.Src, fwdInfo.Dst, 17, fwdL4) != 0 ||
		string(fwdL4[8:]) != "cli-forward-ipv6" {
		t.Fatalf("forwarded UDPv6 payload/checksum invalid: %q", fwdL4[8:])
	}
	select {
	case raw := <-dev0.writeCh:
		t.Fatalf("unexpected tun0 write while forwarding IPv6 to tun1: %d bytes", len(raw))
	default:
	}

	// 3. Local ICMPv6 echo on tun0 answered via the same routed egress.
	dev0.readCh <- testICMPv6EchoRequest(t,
		netip.MustParseAddr("2001:db8:1::2"), netip.MustParseAddr("2001:db8:1::1"),
		0xbeef, 3, []byte("cli-icmp6"))
	icmpReply := waitWrite(dev0, "ICMPv6 echo reply on tun0")
	icmpInfo, err := ip.Parse(icmpReply)
	if err != nil {
		t.Fatalf("parse ICMPv6 reply: %v", err)
	}
	if icmpInfo.Version != ip.V6 || icmpInfo.Proto != 58 || icmpInfo.TTL != 64 ||
		icmpInfo.Src.String() != "2001:db8:1::1" || icmpInfo.Dst.String() != "2001:db8:1::2" {
		t.Fatalf("ICMPv6 reply header = %+v", icmpInfo)
	}
	icmpMsg := icmpReply[icmpInfo.L4Off : icmpInfo.L4Off+icmpInfo.L4Len]
	if icmpMsg[0] != 129 || icmpMsg[1] != 0 ||
		ip.L4Checksum(icmpInfo.Src, icmpInfo.Dst, 58, icmpMsg) != 0 ||
		binary.BigEndian.Uint16(icmpMsg[4:6]) != 0xbeef ||
		binary.BigEndian.Uint16(icmpMsg[6:8]) != 3 || string(icmpMsg[8:]) != "cli-icmp6" {
		t.Fatalf("ICMPv6 reply invalid: type=%d code=%d sum=%x id=%x seq=%x payload=%q",
			icmpMsg[0], icmpMsg[1], ip.L4Checksum(icmpInfo.Src, icmpInfo.Dst, 58, icmpMsg),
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
