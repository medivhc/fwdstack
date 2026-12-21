package main

import (
	"bytes"
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// p65SyncBuffer is a mutex-guarded bytes.Buffer for runDataplane's stdout and
// stderr. The daemon goroutine writes them while the test goroutine may read
// them from a timeout or exit-code failure path, so a bare bytes.Buffer would
// trip -race exactly when a test fails (or is slow under -race).
type p65SyncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *p65SyncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *p65SyncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *p65SyncBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
}

func (b *p65SyncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

func (b *p65SyncBuffer) Contains(sub []byte) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bytes.Contains(b.buf.Bytes(), sub)
}

// p65CLIRunIPv6AQM mounts a single AQM queue on tun1 for an IPv6 topology and
// streams the given packets into tun0. Unlike the threshold-ECN helper, AQM
// rejects traffic, so the caller states how many packets must be written; the
// helper returns those writes plus the parsed trace events once the daemon has
// stopped cleanly. It fails on any unexpected extra write, tun0 write, nonzero
// exit, stderr output, or unclosed device.
func p65CLIRunIPv6AQM(t *testing.T, kind string, limit int, raw string, wantWrites int,
	srcPorts []uint16, payloads []string, dscps []uint8) ([][]byte, []map[string]any) {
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
	for i := range srcPorts {
		dev0.readCh <- p64CLIIPv6UDP(t, netip.AddrPortFrom(src, srcPorts[i]), dst, payloads[i], dscps[i], 0)
	}

	start := time.Now()
	writes := make([][]byte, 0, wantWrites)
	for i := 0; i < wantWrites; i++ {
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
		t.Fatalf("unexpected tun0 write while AQM-dropping tun1 IPv6 egress: %d bytes", len(raw))
	default:
	}

	events := queryTraceEvents(t, dir)
	attached := false
	var drops []map[string]any
	for _, ev := range events {
		switch ev.Name {
		case "queue.attach":
			if fmt.Sprint(ev.KV["iface"]) != "tun1" ||
				fmt.Sprint(ev.KV["ifindex"]) != "1" ||
				fmt.Sprint(ev.KV["kind"]) != kind ||
				fmt.Sprint(ev.KV["limit"]) != fmt.Sprint(limit) {
				t.Fatalf("queue.attach = %+v, want kind=%s limit=%d", ev.KV, kind, limit)
			}
			attached = true
		case "forward.drop":
			drops = append(drops, ev.KV)
		}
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
	if !stdout.Contains([]byte("queues=1")) ||
		!stdout.Contains([]byte("data plane stopped (signal:terminated)")) {
		t.Fatalf("stdout = %q", stdout.String())
	}
	for _, dev := range []*scriptedDevice{dev0, dev1} {
		select {
		case <-dev.closedCh:
		default:
			t.Fatalf("device %s was not closed on shutdown", dev.name)
		}
	}
	return writes, drops
}

// p65CLIAssertAQMDrops requires exactly want Drops, all with reason=aqm,
// ifindex=1 and the 51-byte IPv6 wire size, proving the CLI recorded each
// rejected packet as an AQM drop on the tun1 egress.
func p65CLIAssertAQMDrops(t *testing.T, drops []map[string]any, want int) {
	t.Helper()
	if len(drops) != want {
		t.Fatalf("forward.drop count = %d, want %d (all: %+v)", len(drops), want, drops)
	}
	for i, kv := range drops {
		if fmt.Sprint(kv["reason"]) != "aqm" || fmt.Sprint(kv["ifindex"]) != "1" ||
			fmt.Sprint(kv["bytes"]) != "51" {
			t.Fatalf("forward.drop[%d] = %+v, want reason=aqm ifindex=1 bytes=51", i, kv)
		}
	}
}

// TestContractDataplaneFairAQMThresholdIPv6 fixes the CLI fair AQM early-drop
// datapath on IPv6: config.Parse accepts drop_threshold=3 and
// flow_drop_threshold=2 on a two-flow limit=6 fair queue. Flow A's third queued
// packet is rejected per-flow; flow B fills the shared queue to three and its
// second packet is rejected by the shared threshold. The accepted A/B packets
// drain in DRR order over the real 800 bit/s refill, each rejection yields
// forward.drop(reason=aqm, bytes=51), tun0 is never written, and shutdown is
// clean.
func TestContractDataplaneFairAQMThresholdIPv6(t *testing.T) {
	raw := `      rate: "800"
      burst: "53b"
      flows: "2"
      quantum: "51"
      flow_limit: "4"
      drop_threshold: "3"
      flow_drop_threshold: "2"
`
	writes, drops := p65CLIRunIPv6AQM(t, "fair", 6, raw, 4,
		[]uint16{40001, 40001, 40001, 40001, 40002, 40002},
		[]string{"a01", "a02", "a03", "a04", "b01", "b02"},
		[]uint8{0, 0, 0, 0, 0, 0})
	p64CLIAssertIPv6Writes(t, writes, netip.MustParseAddr("2001:db8:1::2"),
		netip.MustParseAddr("2001:db8:2::2"), []struct {
			srcPort uint16
			payload string
			dscp    uint8
			ecn     uint8
		}{
			{40001, "a01", 0, 0},
			{40001, "a02", 0, 0},
			{40002, "b01", 0, 0},
			{40001, "a03", 0, 0},
		})
	p65CLIAssertAQMDrops(t, drops, 2)
}

// TestContractDataplanePrioAQMThresholdIPv6 fixes the CLI prio AQM early-drop
// datapath on IPv6: shared drop_threshold=2 on a two-band queue rejects both
// high- and low-priority packets once two are queued, including DSCP 46 traffic
// that would otherwise preempt. Accepted low/high packets still drain in strict
// priority order over the real refill, both rejections yield
// forward.drop(reason=aqm, bytes=51), and shutdown is clean.
func TestContractDataplanePrioAQMThresholdIPv6(t *testing.T) {
	raw := `      rate: "800"
      burst: "53b"
      bands: "2"
      dscp: "46=0"
      default_band: "1"
      drop_threshold: "2"
`
	writes, drops := p65CLIRunIPv6AQM(t, "prio", 4, raw, 3,
		[]uint16{40000, 40001, 40002, 40003, 40004},
		[]string{"h01", "l01", "h02", "h03", "l02"},
		[]uint8{46, 0, 46, 46, 0})
	p64CLIAssertIPv6Writes(t, writes, netip.MustParseAddr("2001:db8:1::2"),
		netip.MustParseAddr("2001:db8:2::2"), []struct {
			srcPort uint16
			payload string
			dscp    uint8
			ecn     uint8
		}{
			{40000, "h01", 46, 0},
			{40002, "h02", 46, 0},
			{40001, "l01", 0, 0},
		})
	p65CLIAssertAQMDrops(t, drops, 2)
}
