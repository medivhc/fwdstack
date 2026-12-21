package livestats

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/medivhc/fwdstack/internal/portmap"
	"github.com/medivhc/fwdstack/internal/stats"
)

func TestPrometheusPortmapMappingOrderLabelsAndEscaping(t *testing.T) {
	snap := stats.Snapshot{
		Portmap: portmap.Stats{Active: -5},
		PortmapMappings: []portmap.Status{
			{Spec: portmap.Spec{
				ID: "z\"one", Direction: portmap.RemoteForward, Proto: "tcp",
				Bind: netip.MustParseAddrPort("0.0.0.0:9000"), Target: "127.0.0.1:22",
			}, LastError: "line\nbreak"},
			{Spec: portmap.Spec{
				ID: "alpha", Direction: portmap.LocalForward, Proto: "tcp",
				Bind: netip.MustParseAddrPort("10.0.0.1:8080"), Target: "10.0.0.2:80", Enabled: true,
			}, Listening: true, Active: -2},
		},
	}
	body := string(PrometheusText(snap))
	if !strings.Contains(body, "fwdstack_portmap_active 0\n") {
		t.Fatalf("negative active gauge not clamped:\n%s", body)
	}
	alpha := `fwdstack_portmap_mapping_listening{id="alpha",direction="L",proto="tcp",bind="10.0.0.1:8080"} 1`
	zeta := `fwdstack_portmap_mapping_listening{id="z\"one",direction="R",proto="tcp",bind="0.0.0.0:9000"} 0`
	if !strings.Contains(body, alpha) {
		t.Fatalf("missing alpha mapping metric:\n%s", body)
	}
	if !strings.Contains(body, zeta) {
		t.Fatalf("missing escaped zeta mapping metric:\n%s", body)
	}
	if strings.Index(body, alpha) > strings.Index(body, zeta) {
		t.Fatalf("portmap mappings are not sorted by id:\n%s", body)
	}
	if !strings.Contains(body, `fwdstack_portmap_mapping_active{id="alpha",direction="L",proto="tcp",bind="10.0.0.1:8080"} 0`) {
		t.Fatalf("negative per-mapping active gauge not clamped:\n%s", body)
	}
	if !strings.Contains(body, `fwdstack_portmap_mapping_info{id="z\"one",direction="R",proto="tcp",bind="0.0.0.0:9000",target="127.0.0.1:22",enabled="false"} 1`) {
		t.Fatalf("missing zeta info metric:\n%s", body)
	}
	if strings.Contains(body, `line`+"\n"+`break`) {
		t.Fatalf("last_error leaked into Prometheus labels:\n%s", body)
	}
}

func TestFwdStatsEndpointIncludesPortmapProjection(t *testing.T) {
	snap := testSnapshot()
	h := NewHandler(staticSource{snap: snap})
	req := httptest.NewRequest(http.MethodGet, PathFwdStats, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	body := strings.TrimSpace(rec.Body.String())
	if !strings.Contains(body, `"portmap":{`) || !strings.Contains(body, `"portmap_mappings":[`) {
		t.Fatalf("fwdstats missing portmap fields: %s", body)
	}
	if !strings.Contains(body, `"id":"web"`) || !strings.Contains(body, `"direction":"L"`) || !strings.Contains(body, `"listening":true`) {
		t.Fatalf("fwdstats missing mapping status: %s", body)
	}
}
