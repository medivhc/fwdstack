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
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/portmap"
	"github.com/medivhc/fwdstack/internal/tunio"
)

func TestP73PortMapSpecsFromConfigUnixTarget(t *testing.T) {
	cfg := config.Default()
	cfg.PortMap = []config.PortMapConfig{
		{ID: "sock", Direction: "L", Proto: "tcp", Bind: "10.0.0.1:8080", Target: " unix:/run/fwdstack/app.sock ", IdleTimeout: 30 * time.Second, MaxConns: 8, Enabled: true},
	}
	specs, err := portMapSpecsFromConfig(cfg)
	if err != nil {
		t.Fatalf("portMapSpecsFromConfig: %v", err)
	}
	if len(specs) != 1 || specs[0].Direction != portmap.LocalForward ||
		specs[0].Target != "unix:/run/fwdstack/app.sock" || specs[0].Bind.String() != "10.0.0.1:8080" {
		t.Fatalf("specs = %+v", specs)
	}
	for _, target := range []string{"unix:", "unix:relative.sock", "unix:/tmp/a\x00b", "unix:/" + strings.Repeat("x", 107)} {
		bad := config.Default()
		bad.PortMap = []config.PortMapConfig{{ID: "sock", Direction: "L", Bind: "10.0.0.1:8080", Target: target}}
		if _, err := portMapSpecsFromConfig(bad); err == nil || !strings.Contains(err.Error(), "port_map[0].target") {
			t.Errorf("portMapSpecsFromConfig(%q) err = %v, want port_map[0].target error", target, err)
		}
	}
}

func TestP73UnixTargetCheckConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fwdstack.yaml")
	doc := `
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
port_map:
  - id: local-sock
    direction: L
    proto: tcp
    bind: 10.0.0.1:8080
    target: unix:/run/fwdstack/local.sock
    enabled: true
`
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-config", path, "-check-config"}, &stdout, &stderr); code != 0 {
		t.Fatalf("check-config valid unix target code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "configuration OK") {
		t.Fatalf("stdout = %q", stdout.String())
	}

	badPath := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(badPath, []byte(strings.Replace(doc, "unix:/run/fwdstack/local.sock", "unix:relative.sock", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"-config", badPath, "-check-config"}, &stdout, &stderr); code != 1 {
		t.Fatalf("check-config invalid unix target code=%d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "port_map[0].target") || !strings.Contains(stderr.String(), "must be absolute") {
		t.Fatalf("stderr = %q, want port_map target absolute-path error", stderr.String())
	}
}

func TestP73UnixTargetRelay(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "target.sock")
	targetLn, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix target %q: %v", sock, err)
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
  - id: local-sock
    direction: L
    proto: tcp
    bind: 10.0.0.1:8080
    target: unix:%s
    enabled: true
`, sock)))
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
			t.Fatalf("unix target got %q, err=%v, want hello", res.data, res.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for unix target payload (stdout=%q stderr=%q)", stdout.String(), stderr.String())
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
			t.Fatalf("timed out waiting for unix target reply (stdout=%q stderr=%q)", stdout.String(), stderr.String())
		}
	}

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
