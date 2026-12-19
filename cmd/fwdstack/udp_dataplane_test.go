package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"medivhc/tracekit"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// scriptedDevice is a controllable TUN stand-in: Read blocks until a test
// injects an IP packet or Close unblocks it, and every Write is captured so a
// test can assert the real reply packet produced by the data plane.
type scriptedDevice struct {
	name      string
	readCh    chan []byte
	writeCh   chan []byte
	closedCh  chan struct{}
	closeOnce sync.Once
}

func newScriptedDevice(name string) *scriptedDevice {
	return &scriptedDevice{
		name:     name,
		readCh:   make(chan []byte, 4),
		writeCh:  make(chan []byte, 4),
		closedCh: make(chan struct{}),
	}
}

func (d *scriptedDevice) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	if len(bufs) == 0 {
		return 0, nil
	}
	select {
	case <-d.closedCh:
		return 0, io.EOF
	case p := <-d.readCh:
		if len(p) > len(bufs[0])-offset {
			return 0, io.ErrShortBuffer
		}
		copy(bufs[0][offset:], p)
		sizes[0] = len(p)
		return 1, nil
	}
}

func (d *scriptedDevice) Write(bufs [][]byte, offset int) (int, error) {
	for _, raw := range bufs {
		p := append([]byte(nil), raw[offset:]...)
		select {
		case d.writeCh <- p:
		default:
		}
	}
	return len(bufs), nil
}

func (d *scriptedDevice) MTU() (int, error)          { return config.DefaultMTU, nil }
func (d *scriptedDevice) Name() (string, error)      { return d.name, nil }
func (d *scriptedDevice) Events() <-chan tunio.Event { return nil }
func (d *scriptedDevice) BatchSize() int             { return 1 }
func (d *scriptedDevice) Close() error {
	d.closeOnce.Do(func() { close(d.closedCh) })
	return nil
}

func testUDPIPv4(t testing.TB, src, dst netip.AddrPort, payload []byte) []byte {
	t.Helper()
	if !src.Addr().Is4() || !dst.Addr().Is4() {
		t.Fatal("IPv4 helper requires IPv4 addresses")
	}
	total := 20 + 8 + len(payload)
	raw := make([]byte, total)
	raw[0] = 0x45
	binary.BigEndian.PutUint16(raw[2:4], uint16(total))
	raw[8] = 64
	raw[9] = 17
	s4, d4 := src.Addr().As4(), dst.Addr().As4()
	copy(raw[12:16], s4[:])
	copy(raw[16:20], d4[:])
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	binary.BigEndian.PutUint16(raw[20:22], src.Port())
	binary.BigEndian.PutUint16(raw[22:24], dst.Port())
	binary.BigEndian.PutUint16(raw[24:26], uint16(8+len(payload)))
	copy(raw[28:], payload)
	sum := ip.L4Checksum(src.Addr(), dst.Addr(), 17, raw[20:])
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(raw[26:28], sum)
	return raw
}

// TestRunDataplaneUDPBusinessPathPersistsTrace is the issue #5 end-to-end
// business path: the CLI daemon reads a real IPv4/UDP packet from its link,
// delivers it to a bound local endpoint, the echo responder writes a reply
// through the routed egress, and tracekit.Query finds both udp.deliver and
// udp.write in the NDJSON segments using the same "udp.*" filter as the CLI.
func TestRunDataplaneUDPBusinessPathPersistsTrace(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Trace = true
	cfg.TracePath = filepath.Join(dir, "trace.ndjson")
	cfg.Ifaces = []config.IfaceConfig{{
		Name:    "tun0",
		MTU:     config.DefaultMTU,
		Addrs:   []string{"10.0.0.1/24"},
		Forward: true,
	}}
	cfg.Routes = []config.RouteConfig{{Dst: "10.0.0.0/24", Iface: "tun0"}}
	cfg.Queues = []config.QueueConfig{{Iface: 0, Kind: "fifo", Limit: 64}}

	dev := newScriptedDevice("tun0")
	reqSrc := netip.MustParseAddrPort("10.0.0.2:41000")
	reqDst := netip.MustParseAddrPort("10.0.0.1:5353")
	dev.readCh <- testUDPIPv4(t, reqSrc, reqDst, []byte("issue-5-udp"))

	signals := make(chan os.Signal, 1)
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
			Signals:    signals,
			OpenDevice: func(tunio.Config) (tunio.Device, error) { return dev, nil },
			BindUDP:    []netip.AddrPort{reqDst},
		})
	}()

	var reply []byte
	select {
	case reply = <-dev.writeCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for UDP echo reply (stdout=%q stderr=%q)", stdout.String(), stderr.String())
	}
	info, err := ip.Parse(reply)
	if err != nil {
		t.Fatalf("parse reply: %v", err)
	}
	if info.Src.String() != "10.0.0.1" || info.Dst.String() != "10.0.0.2" ||
		info.Proto != 17 || info.TTL != 64 {
		t.Fatalf("reply header = %+v", info)
	}
	if !ip.ValidateChecksum(reply, info) {
		t.Fatal("reply IPv4 header checksum invalid")
	}
	l4 := reply[info.L4Off : info.L4Off+info.L4Len]
	if binary.BigEndian.Uint16(l4[0:2]) != 5353 || binary.BigEndian.Uint16(l4[2:4]) != 41000 {
		t.Fatalf("reply ports = %d -> %d, want 5353 -> 41000",
			binary.BigEndian.Uint16(l4[0:2]), binary.BigEndian.Uint16(l4[2:4]))
	}
	if ip.L4Checksum(info.Src, info.Dst, 17, l4) != 0 {
		t.Fatal("reply UDP checksum invalid")
	}
	if string(l4[8:]) != "issue-5-udp" {
		t.Fatalf("reply payload = %q", l4[8:])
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
	if got := stdout.String(); !bytes.Contains([]byte(got), []byte("forwarding=udp")) ||
		!bytes.Contains([]byte(got), []byte("queues=1")) ||
		!bytes.Contains([]byte(got), []byte("data plane stopped (signal:terminated)")) {
		t.Fatalf("stdout = %q", got)
	}

	udpEvents, err := tracekit.Query(tracekit.QueryFilter{Dir: dir, Event: "udp.*"})
	if err != nil {
		t.Fatalf("tracekit.Query: %v", err)
	}
	names := make(map[string]int)
	for _, ev := range udpEvents {
		names[ev.Name]++
	}
	for _, want := range []string{"udp.mux.open", "udp.endpoint.bind", "udp.deliver", "udp.write", "udp.endpoint.close", "udp.mux.close"} {
		if names[want] == 0 {
			t.Fatalf("missing %s in udp.* query (events=%v)", want, names)
		}
	}
	all, err := tracekit.Query(tracekit.QueryFilter{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	allNames := eventNames(all)
	if allNames["dataplane.start"] != 1 || allNames["dataplane.stop"] != 1 || allNames["trace.stop"] != 1 {
		t.Fatalf("lifecycle events = %v", allNames)
	}
	if allNames["iface.close"] != 1 {
		t.Fatalf("iface.close = %d, want 1", allNames["iface.close"])
	}
	if allNames["queue.attach"] != 1 {
		t.Fatalf("queue.attach = %d, want 1", allNames["queue.attach"])
	}
}
