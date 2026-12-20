package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/portmap"
	"github.com/medivhc/fwdstack/internal/tunio"
)

func testTCPv4(t testing.TB, src, dst netip.AddrPort, seq uint32, flags uint8) []byte {
	t.Helper()
	return testTCPv4Data(t, src, dst, seq, 0, flags, nil)
}

func testTCPv4Data(t testing.TB, src, dst netip.AddrPort, seq, ack uint32, flags uint8, payload []byte) []byte {
	t.Helper()
	if !src.Addr().Is4() || !dst.Addr().Is4() {
		t.Fatal("IPv4 helper requires IPv4 addresses")
	}
	const tcpHeader = 20
	total := 20 + tcpHeader + len(payload)
	raw := make([]byte, total)
	raw[0] = 0x45
	binary.BigEndian.PutUint16(raw[2:4], uint16(total))
	raw[8] = 64
	raw[9] = 6
	s4, d4 := src.Addr().As4(), dst.Addr().As4()
	copy(raw[12:16], s4[:])
	copy(raw[16:20], d4[:])
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	tcp := raw[20:]
	binary.BigEndian.PutUint16(tcp[0:2], src.Port())
	binary.BigEndian.PutUint16(tcp[2:4], dst.Port())
	binary.BigEndian.PutUint32(tcp[4:8], seq)
	binary.BigEndian.PutUint32(tcp[8:12], ack)
	tcp[12] = 5 << 4
	tcp[13] = flags
	binary.BigEndian.PutUint16(tcp[14:16], 64240)
	copy(tcp[tcpHeader:], payload)
	sum := ip.L4Checksum(src.Addr(), dst.Addr(), 6, tcp)
	binary.BigEndian.PutUint16(tcp[16:18], sum)
	return raw
}

func TestRunDataplaneLocalPortMapHandshake(t *testing.T) {
	cfg, err := config.Parse([]byte(`
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
port_map:
  - id: web
    direction: L
    proto: tcp
    bind: 10.0.0.1:8080
    target: 127.0.0.1:1
    enabled: true
`))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	dev := newScriptedDevice("tun0")
	signals := make(chan os.Signal, 1)
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
			Signals: signals,
			OpenDevice: func(c tunio.Config) (tunio.Device, error) {
				if c.Name != "tun0" {
					return nil, os.ErrNotExist
				}
				return dev, nil
			},
		})
	}()

	client := netip.MustParseAddrPort("10.0.0.2:41000")
	server := netip.MustParseAddrPort("10.0.0.1:8080")
	dev.readCh <- testTCPv4(t, client, server, 1000, 0x02) // SYN
	var reply []byte
	select {
	case reply = <-dev.writeCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for SYN-ACK (stdout=%q stderr=%q)", stdout.String(), stderr.String())
	}
	info, err := ip.Parse(reply)
	if err != nil {
		t.Fatalf("parse reply: %v", err)
	}
	if info.Version != ip.V4 || info.Proto != 6 || info.Src != server.Addr() || info.Dst != client.Addr() {
		t.Fatalf("reply header = %+v", info)
	}
	if !ip.ValidateChecksum(reply, info) {
		t.Fatal("reply IPv4 checksum invalid")
	}
	tcp := reply[info.L4Off : info.L4Off+info.L4Len]
	if len(tcp) < 20 || tcp[13]&0x12 != 0x12 {
		t.Fatalf("reply TCP flags = %#x len=%d, want SYN|ACK", tcp[13], len(tcp))
	}
	if binary.BigEndian.Uint16(tcp[0:2]) != server.Port() || binary.BigEndian.Uint16(tcp[2:4]) != client.Port() {
		t.Fatalf("reply ports = %d/%d", binary.BigEndian.Uint16(tcp[0:2]), binary.BigEndian.Uint16(tcp[2:4]))
	}
	if ip.L4Checksum(info.Src, info.Dst, 6, tcp) != 0 {
		t.Fatal("reply TCP checksum invalid")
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
}

func TestRunDataplaneLocalPortMapRelaysBytes(t *testing.T) {
	targetLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen target: %v", err)
	}
	defer targetLn.Close()
	type targetResult struct {
		data []byte
		err  error
	}
	targetCh := make(chan targetResult, 1)
	go func() {
		conn, aerr := targetLn.Accept()
		if aerr != nil {
			targetCh <- targetResult{err: aerr}
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		buf := make([]byte, len("hello"))
		if _, rerr := io.ReadFull(conn, buf); rerr != nil {
			targetCh <- targetResult{err: rerr}
			return
		}
		_, werr := conn.Write([]byte("world"))
		targetCh <- targetResult{data: buf, err: werr}
	}()

	cfg, err := config.Parse([]byte(fmt.Sprintf(`
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
port_map:
  - id: web
    direction: L
    proto: tcp
    bind: 10.0.0.1:8080
    target: %s
    enabled: true
`, targetLn.Addr().String())))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	dev := newScriptedDevice("tun0")
	signals := make(chan os.Signal, 1)
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
			Signals:    signals,
			OpenDevice: func(tunio.Config) (tunio.Device, error) { return dev, nil },
		})
	}()

	client := netip.MustParseAddrPort("10.0.0.2:41000")
	server := netip.MustParseAddrPort("10.0.0.1:8080")
	dev.readCh <- testTCPv4(t, client, server, 1000, 0x02) // SYN
	var synAck []byte
	select {
	case synAck = <-dev.writeCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for SYN-ACK (stdout=%q stderr=%q)", stdout.String(), stderr.String())
	}
	info, err := ip.Parse(synAck)
	if err != nil {
		t.Fatalf("parse SYN-ACK: %v", err)
	}
	tcp := synAck[info.L4Off : info.L4Off+info.L4Len]
	if len(tcp) < 20 || tcp[13]&0x12 != 0x12 {
		t.Fatalf("SYN-ACK flags = %#x, want SYN|ACK", tcp[13])
	}
	serverSeq := binary.BigEndian.Uint32(tcp[4:8])
	if ack := binary.BigEndian.Uint32(tcp[8:12]); ack != 1001 {
		t.Fatalf("SYN-ACK ack = %d, want 1001", ack)
	}

	clientSeq := uint32(1001)
	clientAck := serverSeq + 1
	dev.readCh <- testTCPv4Data(t, client, server, clientSeq, clientAck, 0x10, nil)
	dev.readCh <- testTCPv4Data(t, client, server, clientSeq, clientAck, 0x18, []byte("hello"))

	select {
	case res := <-targetCh:
		if res.err != nil || string(res.data) != "hello" {
			t.Fatalf("target got %q, err=%v, want hello", res.data, res.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for target payload (stdout=%q stderr=%q)", stdout.String(), stderr.String())
	}

	var gotReply bool
	timer := time.After(3 * time.Second)
	for !gotReply {
		select {
		case raw := <-dev.writeCh:
			rinfo, perr := ip.Parse(raw)
			if perr != nil || rinfo.Proto != 6 || rinfo.Src != server.Addr() || rinfo.Dst != client.Addr() {
				continue
			}
			rtcp := raw[rinfo.L4Off : rinfo.L4Off+rinfo.L4Len]
			if len(rtcp) >= 20+len("world") && string(rtcp[20:]) == "world" {
				if !ip.ValidateChecksum(raw, rinfo) || ip.L4Checksum(rinfo.Src, rinfo.Dst, 6, rtcp) != 0 {
					t.Fatal("reply packet checksum invalid")
				}
				if binary.BigEndian.Uint16(rtcp[0:2]) != server.Port() || binary.BigEndian.Uint16(rtcp[2:4]) != client.Port() {
					t.Fatalf("reply ports = %d/%d", binary.BigEndian.Uint16(rtcp[0:2]), binary.BigEndian.Uint16(rtcp[2:4]))
				}
				gotReply = true
			}
		case <-timer:
			t.Fatalf("timed out waiting for target reply (stdout=%q stderr=%q)", stdout.String(), stderr.String())
		}
	}

	// Complete the client half-close so the relay and daemon can drain
	// gracefully instead of waiting for the shutdown deadline.
	clientAck = serverSeq + 1 + uint32(len("world"))
	dev.readCh <- testTCPv4Data(t, client, server, clientSeq+uint32(len("hello")), clientAck, 0x11, nil)
	time.Sleep(50 * time.Millisecond)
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
}

func TestRunDataplaneRemotePortMapFailsBeforeOpen(t *testing.T) {
	cfg, err := config.Parse([]byte(`
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
port_map:
  - id: ssh
    direction: R
    proto: tcp
    bind: 0.0.0.0:9000
    target: 127.0.0.1:22
    enabled: true
`))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	openCalls := 0
	var stdout, stderr bytes.Buffer
	code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
		Signals: make(chan os.Signal, 1),
		OpenDevice: func(tunio.Config) (tunio.Device, error) {
			openCalls++
			return &fakeDevice{name: "tun0"}, nil
		},
	})
	if code != 1 || openCalls != 0 {
		t.Fatalf("code=%d openCalls=%d, want 1/0 (stdout=%q stderr=%q)", code, openCalls, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "RemoteTransport") || !strings.Contains(stderr.String(), "portmap") {
		t.Fatalf("stderr = %q, want portmap RemoteTransport error", stderr.String())
	}
	if strings.Contains(stdout.String(), "data plane started") {
		t.Fatalf("stdout = %q, data plane started despite portmap failure", stdout.String())
	}
}

func TestPortMapSpecsFromConfigMapsAndRejectsInvalid(t *testing.T) {
	cfg := config.Default()
	cfg.PortMap = []config.PortMapConfig{
		{ID: " web ", Direction: "l", Proto: " TCP ", Bind: " 127.0.0.1:8080 ", Target: " 10.0.0.2:80 ", IdleTimeout: 30 * time.Second, MaxConns: 64, Enabled: true},
		{ID: "ssh", Direction: "R", Bind: "0.0.0.0:9000", Target: "127.0.0.1:22", Enabled: false},
	}
	specs, err := portMapSpecsFromConfig(cfg)
	if err != nil {
		t.Fatalf("portMapSpecsFromConfig: %v", err)
	}
	if len(specs) != 2 {
		t.Fatalf("specs = %+v", specs)
	}
	if specs[0].ID != "web" || specs[0].Direction != portmap.LocalForward || specs[0].Proto != "tcp" ||
		specs[0].Bind.String() != "127.0.0.1:8080" || specs[0].Target != "10.0.0.2:80" ||
		specs[0].IdleTimeout != 30*time.Second || specs[0].MaxConns != 64 || !specs[0].Enabled {
		t.Fatalf("local spec = %+v", specs[0])
	}
	if specs[1].ID != "ssh" || specs[1].Direction != portmap.RemoteForward || specs[1].Enabled {
		t.Fatalf("remote spec = %+v", specs[1])
	}

	badCases := []struct {
		name string
		pm   []config.PortMapConfig
	}{
		{"empty-id", []config.PortMapConfig{{ID: " ", Direction: "L", Bind: "127.0.0.1:8080", Target: "10.0.0.2:80"}}},
		{"duplicate-id", []config.PortMapConfig{
			{ID: "x", Direction: "L", Bind: "127.0.0.1:8080", Target: "10.0.0.2:80"},
			{ID: "x", Direction: "L", Bind: "127.0.0.1:8081", Target: "10.0.0.2:81"},
		}},
		{"duplicate-bind", []config.PortMapConfig{
			{ID: "x", Direction: "L", Bind: "127.0.0.1:8080", Target: "10.0.0.2:80"},
			{ID: "y", Direction: "L", Bind: "127.0.0.1:8080", Target: "10.0.0.2:81", Enabled: true},
		}},
		{"bind-parse", []config.PortMapConfig{{ID: "x", Direction: "L", Bind: "not-an-addr", Target: "10.0.0.2:80"}}},
		{"bind-port-zero", []config.PortMapConfig{{ID: "x", Direction: "L", Bind: "127.0.0.1:0", Target: "10.0.0.2:80"}}},
		{"direction", []config.PortMapConfig{{ID: "x", Direction: "X", Bind: "127.0.0.1:8080", Target: "10.0.0.2:80"}}},
		{"proto", []config.PortMapConfig{{ID: "x", Direction: "L", Proto: "udp", Bind: "127.0.0.1:8080", Target: "10.0.0.2:80"}}},
		{"target-empty", []config.PortMapConfig{{ID: "x", Direction: "L", Bind: "127.0.0.1:8080"}}},
		{"target-format", []config.PortMapConfig{{ID: "x", Direction: "L", Bind: "127.0.0.1:8080", Target: "no-port"}}},
		{"target-port", []config.PortMapConfig{{ID: "x", Direction: "L", Bind: "127.0.0.1:8080", Target: "10.0.0.2:0"}}},
		{"idle-negative", []config.PortMapConfig{{ID: "x", Direction: "L", Bind: "127.0.0.1:8080", Target: "10.0.0.2:80", IdleTimeout: -time.Second}}},
		{"maxconns-negative", []config.PortMapConfig{{ID: "x", Direction: "L", Bind: "127.0.0.1:8080", Target: "10.0.0.2:80", MaxConns: -1}}},
	}
	for _, tc := range badCases {
		c := config.Default()
		c.PortMap = tc.pm
		if _, err := portMapSpecsFromConfig(c); err == nil {
			t.Errorf("%s: portMapSpecsFromConfig err = nil, want error", tc.name)
		}
	}
}

func TestRunDataplaneInvalidPortMapFailsBeforeOpen(t *testing.T) {
	for _, tc := range []struct {
		name string
		mut  func(*config.Config)
		want string
	}{
		{"target", func(c *config.Config) { c.PortMap[0].Target = "no-port" }, "port_map[0].target"},
		{"id", func(c *config.Config) { c.PortMap[0].ID = "" }, "port_map[0].id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.Ifaces = []config.IfaceConfig{{Name: "tun0", MTU: config.DefaultMTU, Addrs: []string{"10.0.0.1/24"}, Forward: true}}
			cfg.PortMap = []config.PortMapConfig{{ID: "web", Direction: "L", Proto: "tcp", Bind: "10.0.0.1:8080", Target: "10.0.0.2:80", Enabled: true}}
			tc.mut(&cfg)
			openCalls := 0
			var stdout, stderr bytes.Buffer
			code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
				Signals: make(chan os.Signal, 1),
				OpenDevice: func(tunio.Config) (tunio.Device, error) {
					openCalls++
					return &fakeDevice{name: "tun0"}, nil
				},
			})
			if code != 1 || openCalls != 0 {
				t.Fatalf("code=%d openCalls=%d, want 1/0 (stdout=%q stderr=%q)", code, openCalls, stdout.String(), stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("stderr = %q, want %q", stderr.String(), tc.want)
			}
			if strings.Contains(stdout.String(), "data plane started") {
				t.Fatalf("stdout = %q, data plane started despite failure", stdout.String())
			}
		})
	}
}

func TestRunDataplaneDisabledRemotePortMapStarts(t *testing.T) {
	cfg, err := config.Parse([]byte(`
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
    forward: true
port_map:
  - id: ssh
    direction: R
    proto: tcp
    bind: 0.0.0.0:9000
    target: 127.0.0.1:22
    enabled: false
`))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	dev := newScriptedDevice("tun0")
	signals := make(chan os.Signal, 1)
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
			Signals:    signals,
			OpenDevice: func(tunio.Config) (tunio.Device, error) { return dev, nil },
		})
	}()
	// Wait until startup succeeds before signalling; send one packet so the
	// data plane read loop is definitely running.
	dev.readCh <- testTCPv4(t, netip.MustParseAddrPort("10.0.0.2:41000"), netip.MustParseAddrPort("10.0.0.1:8080"), 1, 0x02)
	time.Sleep(50 * time.Millisecond)
	signals <- syscall.SIGTERM
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit code = %d (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runDataplane did not stop after signal")
	}
	if !strings.Contains(stdout.String(), "data plane started") || stderr.Len() != 0 {
		t.Fatalf("stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}
