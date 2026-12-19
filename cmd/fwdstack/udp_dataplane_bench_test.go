package main

import (
	"bytes"
	"context"
	"net/netip"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// BenchmarkDaemonUDPEchoRoundTrip measures the complete P51 CLI UDP data path:
// scripted TUN read -> forward.Engine read loop -> Ingest parse/checksum ->
// udp.Mux local delivery -> daemonUDPEcho ReadFrom/WriteTo -> daemonUDPTx
// SendUDP packet build/route -> egress owner write to the TUN device.
func BenchmarkDaemonUDPEchoRoundTrip(b *testing.B) {
	cfg := config.Default()
	cfg.Ifaces = []config.IfaceConfig{{
		Name:    "tun0",
		MTU:     config.DefaultMTU,
		Addrs:   []string{"10.0.0.1/24"},
		Forward: true,
	}}
	cfg.Routes = []config.RouteConfig{{Dst: "10.0.0.0/24", Iface: "tun0"}}

	dev := newScriptedDevice("tun0")
	local := netip.MustParseAddrPort("10.0.0.1:5353")
	req := testUDPIPv4(b,
		netip.MustParseAddrPort("10.0.0.2:41000"), local, []byte("bench-udp-echo"))

	signals := make(chan os.Signal, 1)
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
			Signals:    signals,
			OpenDevice: func(tunio.Config) (tunio.Device, error) { return dev, nil },
			BindUDP:    []netip.AddrPort{local},
		})
	}()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		signals <- syscall.SIGTERM
		select {
		case code := <-done:
			if code != 0 {
				b.Errorf("runDataplane exit code = %d (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
			}
		case <-time.After(3 * time.Second):
			b.Error("runDataplane did not stop after signal")
		}
	}
	defer stop()

	// Warm up: wait for the startup echo reply before starting the timer.
	dev.readCh <- req
	select {
	case <-dev.writeCh:
	case <-time.After(3 * time.Second):
		b.Fatalf("timed out waiting for warmup echo reply (stdout=%q stderr=%q)", stdout.String(), stderr.String())
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dev.readCh <- req
		select {
		case <-dev.writeCh:
		case <-time.After(3 * time.Second):
			b.Fatalf("timed out waiting for echo reply at iteration %d", i)
		}
	}
	b.StopTimer()
	stop()
	if stderr.Len() != 0 {
		b.Fatalf("stderr = %q, want empty", stderr.String())
	}
}
