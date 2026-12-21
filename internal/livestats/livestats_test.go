package livestats

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/portmap"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

type staticSource struct{ snap stats.Snapshot }

func (s staticSource) Snapshot() stats.Snapshot { return s.snap }

type fakeQueue struct{ st queue.Stats }

func (f fakeQueue) Stats() queue.Stats { return f.st }

type fakeConntrack struct{ st conntrack.Stats }

func (f fakeConntrack) Stats() conntrack.Stats { return f.st }

type fakeNAT struct{ st nat.Stats }

func (f fakeNAT) Stats() nat.Stats { return f.st }

type fakeTCP struct{ st tcpterm.Stats }

func (f fakeTCP) Stats() tcpterm.Stats { return f.st }

func testSnapshot() stats.Snapshot {
	return stats.Snapshot{
		Uptime: 1500 * time.Millisecond,
		Global: stats.Counters{Packets: 10, Bytes: 1000, Drops: 2, ECNMarks: 3},
		Ifaces: map[int]stats.IfaceSnapshot{
			2: {Counters: stats.Counters{Packets: 4, Bytes: 400, Drops: 1}},
			0: {Counters: stats.Counters{Packets: 6, Bytes: 600, Drops: 1, ECNMarks: 3}},
		},
		Queues: map[int]queue.Stats{
			0: {
				Packets: 5, Bytes: 500, Drops: 2, ECNMarks: 1,
				BacklogPackets: 3, BacklogBytes: 300,
				DelayP50: 2 * time.Millisecond, DelayP99: 9 * time.Millisecond,
				Reason: map[string]uint64{"queue_full": 2},
			},
		},
		CT: conntrack.Stats{
			Entries: 7, MaxEntries: 1024, Inserts: 8, Evictions: 1, GCDeleted: 2,
			LookupHit: 9, LookupMiss: 4, Invalid: 1, CreateFailed: 1,
		},
		NAT: nat.Stats{
			SNATAllocs: 3, SNATFailures: 1, DNATAllocs: 2, DNATFailures: 1,
			PortExhausted: 1, Rewrites: 5,
		},
		TCPTerm: tcpterm.Stats{
			Conns: 2, Accepted: 3, Dialed: 2, Injected: 4, InjectDrops: 1,
			Outbound: 5, HandshakeErr: 1, Retransmits: 2, Recovered: 1,
			Dropped: 1, RateLimited: 1, IdleTimeouts: 1, Resets: 1, GracefulClosed: 1,
		},
		Portmap: portmap.Stats{Accepts: 9, Dialed: 7, Active: 2, Bytes: 7000, Errors: 1, Rejected: 3},
		PortmapMappings: []portmap.Status{
			{Spec: portmap.Spec{
				ID: "web", Direction: portmap.LocalForward, Proto: "tcp",
				Bind: netip.MustParseAddrPort("10.0.0.1:8080"), Target: "10.0.0.2:80", Enabled: true,
			}, Listening: true, Active: 2},
		},
	}
}

func TestFwdStatsEndpointMatchesSnapshotJSON(t *testing.T) {
	col := stats.NewCollector()
	col.AddGlobal(stats.Counters{Packets: 3, Bytes: 300, Drops: 1, ECNMarks: 1})
	col.AddIface(0, stats.Counters{Packets: 3, Bytes: 300, Drops: 1, ECNMarks: 1})
	col.SetQueue(0, fakeQueue{st: queue.Stats{
		Packets: 2, Bytes: 200, Drops: 1, BacklogPackets: 1, BacklogBytes: 100,
		DelayP50: time.Millisecond, DelayP99: 2 * time.Millisecond,
		Reason: map[string]uint64{"queue_full": 1},
	}})
	col.SetConntrack(fakeConntrack{st: conntrack.Stats{Entries: 1, MaxEntries: 64, Inserts: 2}})
	col.SetNAT(fakeNAT{st: nat.Stats{SNATAllocs: 1, Rewrites: 1}})
	col.SetTCPTerm(fakeTCP{st: tcpterm.Stats{Conns: 1, Accepted: 1}})

	h := NewHandler(col)
	req := httptest.NewRequest(http.MethodGet, PathFwdStats, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != JSONContentType {
		t.Fatalf("Content-Type = %q, want %q", got, JSONContentType)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(rec.Body.Bytes())) {
		t.Fatalf("Content-Length = %q, want %d", got, rec.Body.Len())
	}
	body := rec.Body.Bytes()
	if len(body) == 0 || body[len(body)-1] != '\n' {
		t.Fatalf("body does not end with newline: %q", body)
	}
	if strings.Count(strings.TrimSuffix(string(body), "\n"), "\n") != 0 {
		t.Fatalf("JSON body is not one line: %q", body)
	}
	var report stats.Report
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatalf("body is not valid stats.Report JSON: %v\n%s", err, body)
	}
	if report.Global.Packets != 3 || report.Global.Bytes != 300 || report.Global.Drops != 1 || report.Global.ECNMarks != 1 {
		t.Fatalf("global = %+v", report.Global)
	}
	if report.Ifaces["0"].Packets != 3 {
		t.Fatalf("ifaces = %+v", report.Ifaces)
	}
	q := report.Queues["0"]
	if q.Packets != 2 || q.BacklogPacket != 1 || q.BacklogBytes != 100 || q.Reason["queue_full"] != 1 {
		t.Fatalf("queue = %+v", q)
	}
	if q.DelayP50MS != 1 || q.DelayP99MS != 2 {
		t.Fatalf("queue delays = %+v", q)
	}
	if report.Conntrack.Entries != 1 || report.Conntrack.MaxEntries != 64 || report.Conntrack.Inserts != 2 ||
		report.Conntrack.LookupHit != 0 || report.Conntrack.CreateFailed != 0 {
		t.Fatalf("conntrack = %+v", report.Conntrack)
	}
	if report.NAT.SNATAllocs != 1 || report.NAT.Rewrites != 1 || report.NAT.PortExhausted != 0 {
		t.Fatalf("nat = %+v", report.NAT)
	}
	if report.TCPTerm.Conns != 1 || report.TCPTerm.Accepted != 1 {
		t.Fatalf("tcpterm = %+v", report.TCPTerm)
	}
}

func TestFwdStatsEndpointIsStableForStaticSnapshot(t *testing.T) {
	h := NewHandler(staticSource{snap: testSnapshot()})
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, PathFwdStats, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", method, rec.Code)
		}
		if method == http.MethodHead && rec.Body.Len() != 0 {
			t.Fatalf("HEAD body = %q, want empty", rec.Body.String())
		}
		want, err := testSnapshot().JSON()
		if err != nil {
			t.Fatal(err)
		}
		if method == http.MethodGet && !bytes.Equal(rec.Body.Bytes(), want) {
			t.Fatalf("GET body differs from Snapshot.JSON:\ngot:  %s\nwant: %s", rec.Body.Bytes(), want)
		}
	}
}

func TestMetricsEndpointPrometheusFormat(t *testing.T) {
	h := NewHandler(staticSource{snap: testSnapshot()})
	req := httptest.NewRequest(http.MethodGet, PathMetrics, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != PrometheusContentType {
		t.Fatalf("Content-Type = %q, want %q", got, PrometheusContentType)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"# HELP fwdstack_uptime_seconds Seconds since the runtime stats collector started.\n# TYPE fwdstack_uptime_seconds gauge\nfwdstack_uptime_seconds 1.500000\n",
		"# TYPE fwdstack_packets_total counter\nfwdstack_packets_total 10\n",
		"fwdstack_bytes_total 1000\n",
		"fwdstack_drops_total 2\n",
		"fwdstack_ecn_marks_total 3\n",
		"fwdstack_iface_packets_total{iface=\"0\"} 6\n",
		"fwdstack_iface_packets_total{iface=\"2\"} 4\n",
		"fwdstack_iface_bytes_total{iface=\"0\"} 600\n",
		"fwdstack_iface_drops_total{iface=\"0\"} 1\n",
		"fwdstack_iface_ecn_marks_total{iface=\"0\"} 3\n",
		"fwdstack_queue_packets_total{iface=\"0\"} 5\n",
		"fwdstack_queue_bytes_total{iface=\"0\"} 500\n",
		"fwdstack_queue_drops_total{iface=\"0\"} 2\n",
		"fwdstack_queue_ecn_marks_total{iface=\"0\"} 1\n",
		"fwdstack_queue_backlog_packets{iface=\"0\"} 3\n",
		"fwdstack_queue_backlog_bytes{iface=\"0\"} 300\n",
		"fwdstack_queue_delay_p50_seconds{iface=\"0\"} 0.002000\n",
		"fwdstack_queue_delay_p99_seconds{iface=\"0\"} 0.009000\n",
		"fwdstack_queue_drops_by_reason_total{iface=\"0\",reason=\"queue_full\"} 2\n",
		"fwdstack_conntrack_entries 7\n",
		"fwdstack_conntrack_max_entries 1024\n",
		"fwdstack_conntrack_inserts_total 8\n",
		"fwdstack_conntrack_evictions_total 1\n",
		"fwdstack_conntrack_gc_deleted_total 2\n",
		"fwdstack_conntrack_lookup_hit_total 9\n",
		"fwdstack_conntrack_lookup_miss_total 4\n",
		"fwdstack_conntrack_invalid_total 1\n",
		"fwdstack_conntrack_create_failed_total 1\n",
		"fwdstack_nat_snat_allocs_total 3\n",
		"fwdstack_nat_snat_failures_total 1\n",
		"fwdstack_nat_dnat_allocs_total 2\n",
		"fwdstack_nat_dnat_failures_total 1\n",
		"fwdstack_nat_port_exhausted_total 1\n",
		"fwdstack_nat_rewrites_total 5\n",
		"fwdstack_tcpterm_conns 2\n",
		"fwdstack_tcpterm_accepted_total 3\n",
		"fwdstack_tcpterm_dialed_total 2\n",
		"fwdstack_tcpterm_injected_total 4\n",
		"fwdstack_tcpterm_inject_drops_total 1\n",
		"fwdstack_tcpterm_outbound_total 5\n",
		"fwdstack_tcpterm_handshake_err_total 1\n",
		"fwdstack_tcpterm_retransmits_total 2\n",
		"fwdstack_tcpterm_recovered_total 1\n",
		"fwdstack_tcpterm_dropped_total 1\n",
		"fwdstack_tcpterm_rate_limited_total 1\n",
		"fwdstack_tcpterm_idle_timeouts_total 1\n",
		"fwdstack_tcpterm_resets_total 1\n",
		"fwdstack_tcpterm_graceful_closed_total 1\n",
		"fwdstack_portmap_accepts_total 9\n",
		"fwdstack_portmap_dialed_total 7\n",
		"fwdstack_portmap_active 2\n",
		"fwdstack_portmap_bytes_total 7000\n",
		"fwdstack_portmap_errors_total 1\n",
		"fwdstack_portmap_rejected_total 3\n",
		"fwdstack_portmap_mapping_listening{id=\"web\",direction=\"L\",proto=\"tcp\",bind=\"10.0.0.1:8080\"} 1\n",
		"fwdstack_portmap_mapping_active{id=\"web\",direction=\"L\",proto=\"tcp\",bind=\"10.0.0.1:8080\"} 2\n",
		"fwdstack_portmap_mapping_info{id=\"web\",direction=\"L\",proto=\"tcp\",bind=\"10.0.0.1:8080\",target=\"10.0.0.2:80\",enabled=\"true\"} 1\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics body missing %q", want)
		}
	}
	// Sorted interface labels: iface 0 must appear before iface 2.
	if strings.Index(body, `fwdstack_iface_packets_total{iface="0"}`) > strings.Index(body, `fwdstack_iface_packets_total{iface="2"}`) {
		t.Fatal("interface labels are not sorted numerically")
	}
	// Every sample line must be a well-formed "name value" pair and every HELP
	// must be followed by its TYPE line.
	for i, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		if line == "" {
			t.Fatalf("line %d is empty", i+1)
		}
		if strings.HasPrefix(line, "# HELP ") {
			next := ""
			if i+1 < len(strings.Split(body, "\n")) {
				next = strings.Split(body, "\n")[i+1]
			}
			if !strings.HasPrefix(next, "# TYPE ") {
				t.Fatalf("HELP line %q not followed by TYPE: %q", line, next)
			}
			continue
		}
		if strings.HasPrefix(line, "# TYPE ") {
			continue
		}
		if !strings.Contains(line, " ") {
			t.Fatalf("sample line %q has no value", line)
		}
	}
}

func TestMetricsEndpointEscapesLabelsAndSortsReasons(t *testing.T) {
	snap := stats.Snapshot{
		Queues: map[int]queue.Stats{
			1: {Reason: map[string]uint64{
				"z_reason":  1,
				"a\"b\\c\n": 2,
				"m_reason":  3,
			}},
		},
	}
	out := string(PrometheusText(snap))
	if !strings.Contains(out, `fwdstack_queue_drops_by_reason_total{iface="1",reason="a\"b\\c\n"} 2`+"\n") {
		t.Fatalf("escaped reason sample missing:\n%s", out)
	}
	a := strings.Index(out, `reason="a\"b\\c\n"`)
	m := strings.Index(out, `reason="m_reason"`)
	z := strings.Index(out, `reason="z_reason"`)
	if a < 0 || m < 0 || z < 0 || !(a < m && m < z) {
		t.Fatalf("reasons are not sorted: positions a=%d m=%d z=%d\n%s", a, m, z, out)
	}
	// Empty snapshots still produce valid metadata-only families and zero gauges.
	empty := string(PrometheusText(stats.Snapshot{}))
	if !strings.Contains(empty, "fwdstack_queue_drops_by_reason_total") ||
		!strings.Contains(empty, "fwdstack_conntrack_entries 0\n") {
		t.Fatalf("empty snapshot output missing expected families:\n%s", empty)
	}
}

func TestMetricsNegativeCountersClampToZero(t *testing.T) {
	snap := stats.Snapshot{
		Queues:  map[int]queue.Stats{0: {BacklogPackets: -2, BacklogBytes: -3}},
		CT:      conntrack.Stats{Entries: -1, MaxEntries: -2},
		TCPTerm: tcpterm.Stats{Conns: -1},
	}
	out := string(PrometheusText(snap))
	for _, want := range []string{
		`fwdstack_queue_backlog_packets{iface="0"} 0`,
		`fwdstack_queue_backlog_bytes{iface="0"} 0`,
		"fwdstack_conntrack_entries 0",
		"fwdstack_conntrack_max_entries 0",
		"fwdstack_tcpterm_conns 0",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestHandlerMethodsAndPaths(t *testing.T) {
	h := NewHandler(staticSource{snap: testSnapshot()})
	for _, path := range []string{PathMetrics, PathFwdStats} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s %s status = %d, want 405", method, path, rec.Code)
			}
			if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
				t.Fatalf("%s %s Allow = %q", method, path, got)
			}
		}
	}
	for _, path := range []string{"/", "/metrics/extra", "/debug/fwdstats/extra", "/debug", "/unknown"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", path, rec.Code)
		}
	}

	nilHandler := NewHandler(nil)
	for _, path := range []string{PathMetrics, PathFwdStats} {
		rec := httptest.NewRecorder()
		nilHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET %s with nil source status = %d, want 503", path, rec.Code)
		}
	}
}

func TestHandlerHeadHasHeadersButNoBody(t *testing.T) {
	h := NewHandler(staticSource{snap: testSnapshot()})
	for _, path := range []string{PathMetrics, PathFwdStats} {
		get := httptest.NewRecorder()
		h.ServeHTTP(get, httptest.NewRequest(http.MethodGet, path, nil))
		head := httptest.NewRecorder()
		h.ServeHTTP(head, httptest.NewRequest(http.MethodHead, path, nil))
		if head.Code != http.StatusOK {
			t.Fatalf("HEAD %s status = %d", path, head.Code)
		}
		if head.Body.Len() != 0 {
			t.Fatalf("HEAD %s body = %q, want empty", path, head.Body.String())
		}
		if head.Header().Get("Content-Length") != get.Header().Get("Content-Length") {
			t.Fatalf("HEAD %s Content-Length = %q, want %q", path,
				head.Header().Get("Content-Length"), get.Header().Get("Content-Length"))
		}
		if head.Header().Get("Content-Type") != get.Header().Get("Content-Type") {
			t.Fatalf("HEAD %s Content-Type differs", path)
		}
	}
}

func TestHandlerConcurrentScrapesWithLiveCollector(t *testing.T) {
	col := stats.NewCollector()
	col.SetQueue(0, fakeQueue{st: queue.Stats{Packets: 1, Bytes: 64, Reason: map[string]uint64{"queue_full": 1}}})
	ts := httptest.NewServer(NewHandler(col))
	defer ts.Close()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				col.AddGlobal(stats.Counters{Packets: 1, Bytes: 64})
				col.AddIface(n%2, stats.Counters{Packets: 1, Bytes: 64})
				for _, path := range []string{PathMetrics, PathFwdStats} {
					resp, err := http.Get(ts.URL + path)
					if err != nil {
						t.Errorf("GET %s: %v", path, err)
						return
					}
					var buf bytes.Buffer
					_, _ = buf.ReadFrom(resp.Body)
					_ = resp.Body.Close()
					if resp.StatusCode != http.StatusOK {
						t.Errorf("GET %s status = %d", path, resp.StatusCode)
						return
					}
					if resp.Header.Get("Cache-Control") != "no-store" {
						t.Errorf("GET %s missing no-store", path)
					}
					if path == PathFwdStats {
						var report stats.Report
						if err := json.Unmarshal(buf.Bytes(), &report); err != nil {
							t.Errorf("bad JSON: %v", err)
							return
						}
					} else if !strings.Contains(buf.String(), "fwdstack_packets_total ") {
						t.Errorf("metrics missing packets sample: %s", buf.String())
						return
					}
				}
			}
		}(i)
	}
	wg.Wait()
}
