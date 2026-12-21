package contracts_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/livestats"
	"github.com/medivhc/fwdstack/internal/portmap"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
)

// TestContractPortmapStatsProjection fixes the config -> portmap manager ->
// stats collector -> livestats projection chain. A config-derived disabled -R
// entry must not require a transport and a local -L entry must appear as a
// listening mapping in the live JSON/Prometheus endpoints; after Close the
// manager stays visible but reports listening=false.
func TestContractPortmapStatsProjection(t *testing.T) {
	cfg, err := config.Parse([]byte(`
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
port_map:
  - id: web
    direction: L
    proto: tcp
    bind: 10.0.0.1:8080
    target: 10.0.0.2:80
    idle_timeout: 15s
    max_conns: 8
    enabled: true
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
	specs := make([]portmap.Spec, 0, len(cfg.PortMap))
	for _, pm := range cfg.PortMap {
		specs = append(specs, portMapSpecFromConfig(t, pm))
	}

	nativeCfg := native.DefaultConfig()
	nativeCfg.TickInterval = time.Hour
	eng, err := native.New(nativeCfg)
	if err != nil {
		t.Fatalf("native.New: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	mgr := portmap.NewManager(cfg, eng, nil, nil)
	if err := mgr.Apply(ctx, specs); err != nil {
		t.Fatalf("portmap.Apply: %v", err)
	}
	defer func() {
		_ = mgr.Close(ctx)
		_ = eng.Close(ctx)
	}()

	c := stats.NewCollector()
	c.SetPortmap(mgr)
	snap := c.Snapshot()
	if snap.Portmap != (portmap.Stats{}) {
		t.Fatalf("fresh portmap stats = %+v, want zero", snap.Portmap)
	}
	if len(snap.PortmapMappings) != 2 || snap.PortmapMappings[0].Spec.ID != "ssh" || snap.PortmapMappings[1].Spec.ID != "web" {
		t.Fatalf("snapshot mappings = %+v, want ssh then web", snap.PortmapMappings)
	}

	h := livestats.NewHandler(c)
	req := httptest.NewRequest(http.MethodGet, livestats.PathFwdStats, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("fwdstats status = %d body = %q", rec.Code, rec.Body.String())
	}
	var report stats.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("fwdstats JSON: %v\n%s", err, rec.Body.String())
	}
	if len(report.PortmapMappings) != 2 {
		t.Fatalf("report portmap_mappings = %+v", report.PortmapMappings)
	}
	if report.PortmapMappings[0].ID != "ssh" || report.PortmapMappings[0].Listening ||
		report.PortmapMappings[1].ID != "web" || !report.PortmapMappings[1].Listening ||
		report.PortmapMappings[1].Direction != "L" || report.PortmapMappings[1].Proto != "tcp" ||
		report.PortmapMappings[1].Bind != "10.0.0.1:8080" || report.PortmapMappings[1].Target != "10.0.0.2:80" {
		t.Fatalf("report portmap_mappings = %+v", report.PortmapMappings)
	}
	if report.Portmap != (stats.ReportPortmap{}) {
		t.Fatalf("report portmap counters = %+v, want zero", report.Portmap)
	}

	req = httptest.NewRequest(http.MethodGet, livestats.PathMetrics, nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body := rec.Body.String()
	for _, want := range []string{
		"fwdstack_portmap_accepts_total 0\n",
		"fwdstack_portmap_active 0\n",
		`fwdstack_portmap_mapping_listening{id="ssh",direction="R",proto="tcp",bind="0.0.0.0:9000"} 0` + "\n",
		`fwdstack_portmap_mapping_listening{id="web",direction="L",proto="tcp",bind="10.0.0.1:8080"} 1` + "\n",
		`fwdstack_portmap_mapping_info{id="web",direction="L",proto="tcp",bind="10.0.0.1:8080",target="10.0.0.2:80",enabled="true"} 1` + "\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q:\n%s", want, body)
		}
	}

	if err := mgr.Close(ctx); err != nil {
		t.Fatalf("portmap.Close: %v", err)
	}
	closed := c.Snapshot()
	if len(closed.PortmapMappings) != 2 || closed.PortmapMappings[1].Listening {
		t.Fatalf("closed snapshot mappings = %+v, want web listening=false", closed.PortmapMappings)
	}
}
