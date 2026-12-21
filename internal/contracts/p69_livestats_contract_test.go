package contracts_test

// Cross-package contract for the P69 resident observation endpoint: validated
// metrics config values reach the handler, and the same stats.Collector drives
// both /debug/fwdstats (stable JSON Report) and /metrics (Prometheus text) live
// while counters change.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/livestats"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/stats"
)

type p69QueueSource struct{ st queue.Stats }

func (p p69QueueSource) Stats() queue.Stats { return p.st }

func p69Get(t *testing.T, h http.Handler, path string) (int, http.Header, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Header(), rec.Body.String()
}

func TestContractMetricsConfigToLiveEndpoints(t *testing.T) {
	cfg, err := config.Parse([]byte(`
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
    forward: true
metrics:
  enabled: true
  listen: " 127.0.0.1:9200 "
`))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if !cfg.Metrics.Enabled || cfg.Metrics.Listen != "127.0.0.1:9200" {
		t.Fatalf("cfg.Metrics = %+v, want enabled 127.0.0.1:9200", cfg.Metrics)
	}

	col := stats.NewCollector()
	col.SetQueue(0, p69QueueSource{st: queue.Stats{
		Packets: 4, Bytes: 256, Drops: 1, ECNMarks: 1,
		BacklogPackets: 2, BacklogBytes: 128,
		DelayP50: 1500 * time.Microsecond, DelayP99: 4 * time.Millisecond,
		Reason: map[string]uint64{"queue_full": 1},
	}})
	col.AddGlobal(stats.Counters{Packets: 4, Bytes: 256, Drops: 1, ECNMarks: 1})
	col.AddIface(0, stats.Counters{Packets: 4, Bytes: 256, Drops: 1, ECNMarks: 1})

	h := livestats.NewHandler(col)

	// First live scrape: JSON report matches the collector snapshot shape.
	code, hdr, body := p69Get(t, h, livestats.PathFwdStats)
	if code != http.StatusOK {
		t.Fatalf("GET %s status = %d body = %q", livestats.PathFwdStats, code, body)
	}
	if hdr.Get("Content-Type") != livestats.JSONContentType || hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("fwdstats headers = %v, want JSON and no-store", hdr)
	}
	var report stats.Report
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatalf("fwdstats JSON: %v\n%s", err, body)
	}
	if report.Global.Packets != 4 || report.Global.Bytes != 256 || report.Global.Drops != 1 || report.Global.ECNMarks != 1 {
		t.Fatalf("report global = %+v", report.Global)
	}
	if report.Ifaces["0"].Packets != 4 || report.Ifaces["0"].Bytes != 256 {
		t.Fatalf("report ifaces = %+v", report.Ifaces)
	}
	q := report.Queues["0"]
	if q.Packets != 4 || q.Bytes != 256 || q.Drops != 1 || q.BacklogPacket != 2 || q.BacklogBytes != 128 ||
		q.Reason["queue_full"] != 1 || q.DelayP50MS != 1.5 || q.DelayP99MS != 4 {
		t.Fatalf("report queue = %+v", q)
	}

	// Prometheus scrape reports the exact same values in text format.
	code, hdr, prom := p69Get(t, h, livestats.PathMetrics)
	if code != http.StatusOK {
		t.Fatalf("GET %s status = %d body = %q", livestats.PathMetrics, code, prom)
	}
	if hdr.Get("Content-Type") != livestats.PrometheusContentType || hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("metrics headers = %v, want Prometheus and no-store", hdr)
	}
	for _, want := range []string{
		"fwdstack_packets_total " + strconv.FormatUint(report.Global.Packets, 10) + "\n",
		"fwdstack_bytes_total " + strconv.FormatUint(report.Global.Bytes, 10) + "\n",
		"fwdstack_drops_total " + strconv.FormatUint(report.Global.Drops, 10) + "\n",
		"fwdstack_ecn_marks_total " + strconv.FormatUint(report.Global.ECNMarks, 10) + "\n",
		`fwdstack_iface_packets_total{iface="0"} ` + strconv.FormatUint(report.Ifaces["0"].Packets, 10) + "\n",
		`fwdstack_queue_packets_total{iface="0"} ` + strconv.FormatUint(q.Packets, 10) + "\n",
		`fwdstack_queue_bytes_total{iface="0"} ` + strconv.FormatUint(q.Bytes, 10) + "\n",
		`fwdstack_queue_drops_by_reason_total{iface="0",reason="queue_full"} ` + strconv.FormatUint(q.Reason["queue_full"], 10) + "\n",
	} {
		if !strings.Contains(prom, want) {
			t.Errorf("prometheus output missing %q:\n%s", want, prom)
		}
	}

	// Second scrape reflects live counter changes without restarting.
	col.AddGlobal(stats.Counters{Packets: 3, Bytes: 192})
	col.AddIface(0, stats.Counters{Packets: 3, Bytes: 192})
	code, _, body = p69Get(t, h, livestats.PathFwdStats)
	if code != http.StatusOK {
		t.Fatalf("second GET %s status = %d", livestats.PathFwdStats, code)
	}
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatalf("second fwdstats JSON: %v", err)
	}
	if report.Global.Packets != 7 || report.Global.Bytes != 448 {
		t.Fatalf("second report global = %+v, want 7 packets / 448 bytes", report.Global)
	}
	_, _, prom = p69Get(t, h, livestats.PathMetrics)
	if !strings.Contains(prom, "fwdstack_packets_total 7\n") || !strings.Contains(prom, "fwdstack_bytes_total 448\n") {
		t.Fatalf("second prometheus scrape did not reflect live counters:\n%s", prom)
	}
}
