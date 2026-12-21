package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/hostpath"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/portmap"
	"github.com/medivhc/fwdstack/internal/tunio"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func writeReloadConfig(t *testing.T, path, doc string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func reloadConfigDoc(ifaceMTU int, portMap string) string {
	return fmt.Sprintf(`
ifaces:
  - name: tun0
    mtu: %d
    addrs: [10.0.0.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
%s`, ifaceMTU, portMap)
}

func waitForOutput(t *testing.T, buf *lockedBuffer, want string, done <-chan int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if strings.Contains(buf.String(), want) {
			return
		}
		select {
		case code := <-done:
			t.Fatalf("runDataplane exited with code %d before output %q (stdout/stderr=%q)", code, want, buf.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for output %q, got %q", want, buf.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForSynAck(t *testing.T, dev *scriptedDevice, client, server netip.AddrPort, timeout time.Duration) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case raw := <-dev.writeCh:
			info, err := ip.Parse(raw)
			if err != nil || info.Version != ip.V4 || info.Proto != 6 {
				continue
			}
			if info.Src != server.Addr() || info.Dst != client.Addr() {
				continue
			}
			tcp := raw[info.L4Off : info.L4Off+info.L4Len]
			if len(tcp) < 20 {
				continue
			}
			sport := binary.BigEndian.Uint16(tcp[0:2])
			dport := binary.BigEndian.Uint16(tcp[2:4])
			if sport != server.Port() || dport != client.Port() {
				continue
			}
			if tcp[13]&0x12 != 0x12 {
				continue
			}
			if !ip.ValidateChecksum(raw, info) || ip.L4Checksum(info.Src, info.Dst, 6, tcp) != 0 {
				t.Fatal("SYN-ACK checksum invalid")
			}
			return
		case <-timer.C:
			t.Fatalf("timed out waiting for SYN-ACK from %s to %s", server, client)
		}
	}
}

func expectNoSynAck(t *testing.T, dev *scriptedDevice, client, server netip.AddrPort, window time.Duration) {
	t.Helper()
	timer := time.NewTimer(window)
	defer timer.Stop()
	for {
		select {
		case raw := <-dev.writeCh:
			info, err := ip.Parse(raw)
			if err != nil || info.Version != ip.V4 || info.Proto != 6 {
				continue
			}
			if info.Src != server.Addr() || info.Dst != client.Addr() {
				continue
			}
			tcp := raw[info.L4Off : info.L4Off+info.L4Len]
			if len(tcp) < 20 {
				continue
			}
			if binary.BigEndian.Uint16(tcp[0:2]) != server.Port() || binary.BigEndian.Uint16(tcp[2:4]) != client.Port() {
				continue
			}
			if tcp[13]&0x12 == 0x12 {
				t.Fatalf("removed mapping still answered SYN with SYN-ACK from %s to %s", server, client)
			}
		case <-timer.C:
			return
		}
	}
}

func TestReloadDataplaneConfigGuardsAndValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fwdstack.yaml")
	writeReloadConfig(t, path, reloadConfigDoc(config.DefaultMTU, ""))
	current, err := config.Load(path)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	ctx := context.Background()
	active := make(map[netip.AddrPort]struct{})

	// Immutable sections (everything except port_map) are rejected.
	writeReloadConfig(t, path, reloadConfigDoc(1400, ""))
	if _, err := reloadDataplaneConfig(ctx, path, current, nil, nil, active); err == nil || !strings.Contains(err.Error(), "only port_map") {
		t.Fatalf("immutable change err = %v, want only port_map rejection", err)
	}

	// Malformed YAML is rejected before touching mappings.
	writeReloadConfig(t, path, "ifaces: [not-valid")
	if _, err := reloadDataplaneConfig(ctx, path, current, nil, nil, active); err == nil || !strings.Contains(err.Error(), "config reload:") {
		t.Fatalf("malformed reload err = %v, want config reload error", err)
	}

	// A first local mapping cannot be added when startup created no manager.
	writeReloadConfig(t, path, reloadConfigDoc(config.DefaultMTU, `port_map:
  - id: web
    direction: L
    bind: 10.0.0.1:8080
    target: 127.0.0.1:1
    enabled: true
`))
	current, err = config.Load(path)
	if err != nil {
		t.Fatalf("config.Load local: %v", err)
	}
	if _, err := reloadDataplaneConfig(ctx, path, current, nil, nil, active); err == nil || !strings.Contains(err.Error(), "not enabled at startup") {
		t.Fatalf("first local mapping err = %v, want startup boundary", err)
	}

	// Remote mappings still need the absent nexus transport.
	writeReloadConfig(t, path, reloadConfigDoc(config.DefaultMTU, `port_map:
  - id: ssh
    direction: R
    bind: 0.0.0.0:9000
    target: 127.0.0.1:22
    enabled: true
`))
	remoteCfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("config.Load remote: %v", err)
	}
	if _, err := reloadDataplaneConfig(ctx, path, remoteCfg, nil, nil, active); err == nil || !strings.Contains(err.Error(), "RemoteTransport") {
		t.Fatalf("remote mapping err = %v, want RemoteTransport rejection", err)
	}

	// Disabled-only declarations are accepted without a manager and update
	// the returned copy's port_map section.
	writeReloadConfig(t, path, reloadConfigDoc(config.DefaultMTU, `port_map:
  - id: web
    direction: L
    bind: 10.0.0.1:8080
    target: 127.0.0.1:1
    enabled: false
`))
	updated, err := reloadDataplaneConfig(ctx, path, current, nil, nil, active)
	if err != nil {
		t.Fatalf("disabled reload: %v", err)
	}
	if len(updated.PortMap) != 1 || updated.PortMap[0].ID != "web" || updated.PortMap[0].Enabled {
		t.Fatalf("updated port_map = %+v", updated.PortMap)
	}
}

func TestSyncHostListenersTracksListeningLocalBindsOnly(t *testing.T) {
	table := hostpath.New()
	active := make(map[netip.AddrPort]struct{})
	first := netip.MustParseAddrPort("192.0.2.10:8080")
	second := netip.MustParseAddrPort("192.0.2.10:8081")
	statuses := []portmap.Status{
		{Spec: portmap.Spec{Direction: portmap.LocalForward, Bind: first}, Listening: true},
		{Spec: portmap.Spec{Direction: portmap.RemoteForward, Bind: netip.MustParseAddrPort("192.0.2.10:9000")}, Listening: true},
		{Spec: portmap.Spec{Direction: portmap.LocalForward, Bind: netip.MustParseAddrPort("192.0.2.10:8082")}, Listening: false},
	}
	syncHostListeners(table, active, statuses)
	if len(active) != 1 {
		t.Fatalf("active listeners = %v, want only first local listener", active)
	}
	tuple := func(dst string) hostpath.Tuple {
		return hostpath.Tuple{Src: netip.MustParseAddrPort("198.51.100.2:40000"), Dst: netip.MustParseAddrPort(dst), Proto: 6}
	}
	if !table.MatchTCP(tuple(first.String())) {
		t.Fatal("first local listener was not registered")
	}
	if table.MatchTCP(tuple("192.0.2.10:9000")) || table.MatchTCP(tuple("192.0.2.10:8082")) {
		t.Fatal("remote or non-listening status leaked into hostpath")
	}
	// Moving the mapping removes the old bind and adds the new one.
	syncHostListeners(table, active, []portmap.Status{
		{Spec: portmap.Spec{Direction: portmap.LocalForward, Bind: second}, Listening: true},
	})
	if table.MatchTCP(tuple(first.String())) {
		t.Fatal("old local listener remained in hostpath after reconcile")
	}
	if !table.MatchTCP(tuple(second.String())) {
		t.Fatal("new local listener was not registered after reconcile")
	}
}

func TestRunDataplaneHotReloadPortMapReconcilesListeners(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "fwdstack.yaml")
	tracePath := filepath.Join(dir, "trace.ndjson")
	doc := func(mtu int, portMap string) string {
		return fmt.Sprintf(`
trace: true
trace_path: %s
ifaces:
  - name: tun0
    mtu: %d
    addrs: [10.0.0.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
%s`, tracePath, mtu, portMap)
	}
	initial := doc(config.DefaultMTU, `port_map:
  - id: web
    direction: L
    proto: tcp
    bind: 10.0.0.1:8080
    target: 127.0.0.1:1
    enabled: true
`)
	writeReloadConfig(t, configPath, initial)
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	dev := newScriptedDevice("tun0")
	signals := make(chan os.Signal, 2)
	var stdout, stderr lockedBuffer
	done := make(chan int, 1)
	go func() {
		done <- runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
			Signals:    signals,
			ConfigPath: configPath,
			OpenDevice: func(tunio.Config) (tunio.Device, error) { return dev, nil },
		})
	}()

	waitForOutput(t, &stdout, "data plane started", done, 3*time.Second)
	initialClient := netip.MustParseAddrPort("10.0.0.2:41000")
	initialServer := netip.MustParseAddrPort("10.0.0.1:8080")
	dev.readCh <- testTCPv4(t, initialClient, initialServer, 1000, 0x02)
	waitForSynAck(t, dev, initialClient, initialServer, 3*time.Second)

	// Remove web and add web2 via SIGHUP: web stops listening, web2 starts.
	updatedDoc := doc(config.DefaultMTU, `port_map:
  - id: web2
    direction: L
    proto: tcp
    bind: 10.0.0.1:8081
    target: 127.0.0.1:2
    enabled: true
`)
	writeReloadConfig(t, configPath, updatedDoc)
	signals <- syscall.SIGHUP
	waitForOutput(t, &stdout, "configuration reloaded (port_map=1)", done, 3*time.Second)

	addedClient := netip.MustParseAddrPort("10.0.0.2:41001")
	addedServer := netip.MustParseAddrPort("10.0.0.1:8081")
	dev.readCh <- testTCPv4(t, addedClient, addedServer, 2000, 0x02)
	waitForSynAck(t, dev, addedClient, addedServer, 3*time.Second)

	removedClient := netip.MustParseAddrPort("10.0.0.2:41002")
	removedServer := netip.MustParseAddrPort("10.0.0.1:8080")
	dev.readCh <- testTCPv4(t, removedClient, removedServer, 3000, 0x02)
	expectNoSynAck(t, dev, removedClient, removedServer, 250*time.Millisecond)

	// A reload that tries to change an immutable section fails, reports the
	// error, and leaves the running mapping active.
	writeReloadConfig(t, configPath, doc(1400, `port_map:
  - id: web2
    direction: L
    proto: tcp
    bind: 10.0.0.1:8081
    target: 127.0.0.1:2
    enabled: true
`))
	signals <- syscall.SIGHUP
	waitForOutput(t, &stderr, "only port_map", done, 3*time.Second)
	afterErrClient := netip.MustParseAddrPort("10.0.0.2:41003")
	dev.readCh <- testTCPv4(t, afterErrClient, addedServer, 4000, 0x02)
	waitForSynAck(t, dev, afterErrClient, addedServer, 3*time.Second)

	signals <- syscall.SIGTERM
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit code = %d (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runDataplane did not stop after SIGTERM")
	}
	if strings.Contains(stdout.String(), "configuration reloaded (port_map=1)\n") == false {
		t.Fatalf("stdout = %q, want reload line", stdout.String())
	}
	if !strings.Contains(stdout.String(), "data plane stopped (signal:terminated)") {
		t.Fatalf("stdout = %q, want graceful stop line", stdout.String())
	}

	events := queryTraceEvents(t, dir)
	names := eventNames(events)
	if names["config.reload"] != 1 {
		t.Fatalf("config.reload count = %d, want 1 (all: %v)", names["config.reload"], names)
	}
	if names["config.reload.error"] != 1 {
		t.Fatalf("config.reload.error count = %d, want 1 (all: %v)", names["config.reload.error"], names)
	}
	for _, ev := range events {
		if ev.Name == "config.reload" {
			if got := ev.KV["port_map"]; fmt.Sprint(got) != "1" {
				t.Fatalf("config.reload port_map = %v, want 1", got)
			}
		}
		if ev.Name == "config.reload.error" {
			if got, _ := ev.KV["error"].(string); !strings.Contains(got, "only port_map") {
				t.Fatalf("config.reload.error error = %v, want only port_map", ev.KV["error"])
			}
		}
	}
}
