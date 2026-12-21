package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/livestats"
	"github.com/medivhc/fwdstack/internal/portmap"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tunio"
)

func TestRunDataplanePortmapStatsProjectionLiveAndShutdown(t *testing.T) {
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
    target: 10.0.0.2:80
    enabled: true
  - id: ssh
    direction: R
    proto: tcp
    bind: 0.0.0.0:9000
    target: 127.0.0.1:22
    enabled: false
metrics:
  enabled: true
  listen: 127.0.0.1:9100
`))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	dev := newScriptedDevice("tun0")
	signals := make(chan os.Signal, 1)
	var stdout, stderr bytes.Buffer
	addrCh := make(chan net.Addr, 1)
	done := make(chan int, 1)
	go func() {
		done <- runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
			Signals:    signals,
			StatsJSON:  true,
			OpenDevice: func(tunio.Config) (tunio.Device, error) { return dev, nil },
			ListenMetrics: func(string) (net.Listener, error) {
				return net.Listen("tcp", "127.0.0.1:0")
			},
			OnMetricsAddr: func(addr net.Addr) { addrCh <- addr },
		})
	}()

	var addr net.Addr
	select {
	case addr = <-addrCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("runDataplane did not bind metrics (stdout=%q stderr=%q)", stdout.String(), stderr.String())
	}
	base := "http://" + addr.String()

	code, _, body := getMetricsURL(t, base+livestats.PathFwdStats)
	if code != http.StatusOK {
		t.Fatalf("GET fwdstats status = %d body = %q", code, body)
	}
	var live stats.Report
	if err := json.Unmarshal([]byte(body), &live); err != nil {
		t.Fatalf("live fwdstats JSON: %v\n%s", err, body)
	}
	if len(live.PortmapMappings) != 2 {
		t.Fatalf("live portmap_mappings = %+v, want 2 mappings", live.PortmapMappings)
	}
	ssh := live.PortmapMappings[0]
	if ssh.ID != "ssh" || ssh.Direction != "R" || ssh.Enabled || ssh.Listening || ssh.LastError != "" {
		t.Fatalf("live disabled mapping = %+v", ssh)
	}
	m := live.PortmapMappings[1]
	if m.ID != "web" || m.Direction != "L" || m.Proto != "tcp" ||
		m.Bind != "10.0.0.1:8080" || m.Target != "10.0.0.2:80" ||
		!m.Enabled || !m.Listening || m.Active != 0 || m.LastError != "" {
		t.Fatalf("live mapping = %+v", m)
	}
	if live.Portmap != (stats.ReportPortmap{}) {
		t.Fatalf("live portmap counters = %+v, want zero before traffic", live.Portmap)
	}

	code, _, body = getMetricsURL(t, base+livestats.PathMetrics)
	if code != http.StatusOK {
		t.Fatalf("GET metrics status = %d body = %q", code, body)
	}
	for _, want := range []string{
		"fwdstack_portmap_accepts_total 0\n",
		"fwdstack_portmap_dialed_total 0\n",
		"fwdstack_portmap_active 0\n",
		"fwdstack_portmap_bytes_total 0\n",
		"fwdstack_portmap_errors_total 0\n",
		"fwdstack_portmap_rejected_total 0\n",
		`fwdstack_portmap_mapping_listening{id="web",direction="L",proto="tcp",bind="10.0.0.1:8080"} 1` + "\n",
		`fwdstack_portmap_mapping_active{id="web",direction="L",proto="tcp",bind="10.0.0.1:8080"} 0` + "\n",
		`fwdstack_portmap_mapping_info{id="web",direction="L",proto="tcp",bind="10.0.0.1:8080",target="10.0.0.2:80",enabled="true"} 1` + "\n",
		`fwdstack_portmap_mapping_listening{id="ssh",direction="R",proto="tcp",bind="0.0.0.0:9000"} 0` + "\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("live metrics missing %q:\n%s", want, body)
		}
	}
	if t.Failed() {
		t.FailNow()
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

	var shutdown stats.Report
	foundJSON := false
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		if !strings.HasPrefix(line, "{") {
			continue
		}
		if err := json.Unmarshal([]byte(line), &shutdown); err != nil {
			t.Fatalf("shutdown -stats-json line is invalid JSON: %v\n%s", err, line)
		}
		foundJSON = true
		break
	}
	if !foundJSON {
		t.Fatalf("stdout missing -stats-json snapshot line: %q", stdout.String())
	}
	if len(shutdown.PortmapMappings) != 2 || shutdown.PortmapMappings[0].ID != "ssh" ||
		shutdown.PortmapMappings[1].ID != "web" {
		t.Fatalf("shutdown portmap_mappings = %+v", shutdown.PortmapMappings)
	}
	if shutdown.PortmapMappings[1].Listening {
		t.Fatalf("shutdown mapping still listening after close: %+v", shutdown.PortmapMappings[1])
	}
	if shutdown.Portmap != (stats.ReportPortmap{}) {
		t.Fatalf("shutdown portmap counters = %+v, want zero without traffic", shutdown.Portmap)
	}
}

func TestRunDataplaneDisabledOnlyPortMapStatusProjected(t *testing.T) {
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
    enabled: false
`))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	dev := newScriptedDevice("tun0")
	signals := make(chan os.Signal, 1)
	signals <- syscall.SIGTERM
	var stdout, stderr bytes.Buffer
	var collector *stats.Collector
	code := runDataplane(context.Background(), cfg, 0, &stdout, &stderr, daemonOptions{
		Signals:    signals,
		OpenDevice: func(tunio.Config) (tunio.Device, error) { return dev, nil },
		Stats:      &collector,
	})
	if code != 0 {
		t.Fatalf("exit code = %d (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	if collector == nil {
		t.Fatal("Stats collector was not captured")
	}
	snap := collector.Snapshot()
	if len(snap.PortmapMappings) != 1 {
		t.Fatalf("disabled-only portmap_mappings = %+v, want 1 entry", snap.PortmapMappings)
	}
	st := snap.PortmapMappings[0]
	if st.Spec.ID != "ssh" || st.Spec.Enabled || st.Listening || st.LastError != "" {
		t.Fatalf("disabled-only mapping status = %+v", st)
	}
	if snap.Portmap != (portmap.Stats{}) {
		t.Fatalf("disabled-only portmap counters = %+v, want zero", snap.Portmap)
	}
}
