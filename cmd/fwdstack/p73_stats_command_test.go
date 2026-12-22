package main

// P73 `fwdstack stats` subcommand tests.
//
// The resident HTTP endpoints from P69 expose live snapshots, but until P73
// there was no CLI client for them. These tests pin the one-shot command:
// verbatim body passthrough for JSON and Prometheus, URL derivation from a
// running config's metrics.listen, disabled-config refusal, transport/status
// failures, and usage-error exit codes.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/livestats"
	"github.com/medivhc/fwdstack/internal/stats"
)

func TestStatsCommandPrintsResponseBodyVerbatim(t *testing.T) {
	const payload = "{\"uptime_ms\":1,\"global\":{\"packets\":2}}\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != livestats.PathFwdStats {
			t.Errorf("path = %q, want %q", r.URL.Path, livestats.PathFwdStats)
		}
		if got := r.Header.Get("Accept"); got != livestats.JSONContentType {
			t.Errorf("Accept = %q, want %q", got, livestats.JSONContentType)
		}
		w.Header().Set("Content-Type", livestats.JSONContentType)
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	for _, base := range []string{
		srv.URL,
		srv.URL + "/",
		srv.URL + livestats.PathFwdStats,
	} {
		var stdout, stderr bytes.Buffer
		code := run([]string{"stats", "-url", base}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("base %q: exit code = %d, stderr = %q", base, code, stderr.String())
		}
		if stdout.String() != payload {
			t.Fatalf("base %q: stdout = %q, want verbatim %q", base, stdout.String(), payload)
		}
		if stderr.Len() != 0 {
			t.Fatalf("base %q: stderr = %q, want empty", base, stderr.String())
		}
	}
}

func TestStatsCommandLiveEndpointsMatchCollector(t *testing.T) {
	collector := stats.NewCollector()
	collector.AddGlobal(stats.Counters{Packets: 3, Bytes: 93})
	collector.AddIface(0, stats.Counters{Packets: 3, Bytes: 93})
	srv := httptest.NewServer(livestats.NewHandler(collector))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	if code := run([]string{"stats", "-url", srv.URL}, &stdout, &stderr); code != 0 {
		t.Fatalf("json stats exit = %d, stderr = %q", code, stderr.String())
	}
	var rep stats.Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("json stats output is not a Report: %v\n%s", err, stdout.String())
	}
	if rep.Global.Packets != 3 || rep.Global.Bytes != 93 || rep.Global.Drops != 0 {
		t.Fatalf("global = %+v, want 3 packets / 93 bytes / 0 drops", rep.Global)
	}
	if got := rep.Ifaces["0"]; got.Packets != 3 || got.Bytes != 93 {
		t.Fatalf("iface 0 = %+v, want 3 packets / 93 bytes", got)
	}
	if !strings.HasSuffix(stdout.String(), "\n") || strings.Count(strings.TrimSuffix(stdout.String(), "\n"), "\n") != 0 {
		t.Fatalf("json stats output must be one line ending in newline: %q", stdout.String())
	}

	// A later scrape reflects new live counters without restarting anything.
	collector.AddGlobal(stats.Counters{Packets: 2, Bytes: 62})
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"stats", "-url", srv.URL}, &stdout, &stderr); code != 0 {
		t.Fatalf("second json stats exit = %d, stderr = %q", code, stderr.String())
	}
	rep = stats.Report{}
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("second json stats output is not a Report: %v", err)
	}
	if rep.Global.Packets != 5 || rep.Global.Bytes != 155 {
		t.Fatalf("second global = %+v, want 5 packets / 155 bytes", rep.Global)
	}

	// Prometheus mode hits /metrics and prints the text exposition verbatim.
	var promStdout, promStderr bytes.Buffer
	if code := run([]string{"stats", "-url", srv.URL, "-prometheus"}, &promStdout, &promStderr); code != 0 {
		t.Fatalf("prometheus stats exit = %d, stderr = %q", code, promStderr.String())
	}
	body := promStdout.String()
	for _, want := range []string{
		"fwdstack_packets_total 5",
		"fwdstack_bytes_total 155",
		"fwdstack_iface_packets_total{iface=\"0\"} 3",
		"fwdstack_uptime_seconds ",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("prometheus output missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "\"uptime_ms\"") {
		t.Fatalf("prometheus output unexpectedly contains JSON:\n%s", body)
	}
}

func TestStatsCommandDerivesEndpointFromConfig(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case livestats.PathFwdStats:
			_, _ = w.Write([]byte("{\"uptime_ms\":0}\n"))
		case livestats.PathMetrics:
			_, _ = w.Write([]byte("fwdstack_packets_total 0\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	path := writeConfig(t, fmt.Sprintf("metrics:\n  enabled: true\n  listen: %q\n", srv.Listener.Addr().String()))

	var stdout, stderr bytes.Buffer
	if code := run([]string{"stats", "-config", path}, &stdout, &stderr); code != 0 {
		t.Fatalf("config stats exit = %d, stderr = %q", code, stderr.String())
	}
	if stdout.String() != "{\"uptime_ms\":0}\n" || stderr.Len() != 0 {
		t.Fatalf("stdout = %q stderr = %q", stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"stats", "-config", path, "-prometheus"}, &stdout, &stderr); code != 0 {
		t.Fatalf("config prometheus exit = %d, stderr = %q", code, stderr.String())
	}
	if stdout.String() != "fwdstack_packets_total 0\n" || stderr.Len() != 0 {
		t.Fatalf("prometheus stdout = %q stderr = %q", stdout.String(), stderr.String())
	}
}

func TestStatsCommandRefusesDisabledOrInvalidConfig(t *testing.T) {
	disabled := writeConfig(t, "metrics:\n  enabled: false\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"stats", "-config", disabled}, &stdout, &stderr); code != 1 {
		t.Fatalf("disabled config exit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "metrics endpoint is disabled") {
		t.Fatalf("disabled stderr = %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("disabled stdout = %q, want empty", stdout.String())
	}

	invalid := writeConfig(t, "log_level: verbose\n")
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"stats", "-config", invalid}, &stdout, &stderr); code != 1 {
		t.Fatalf("invalid config exit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "invalid configuration") || !strings.Contains(stderr.String(), "log_level") {
		t.Fatalf("invalid config stderr = %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("invalid config stdout = %q, want empty", stdout.String())
	}
}

func TestStatsCommandReportsHTTPAndTransportFailures(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "stats source unavailable\nsecond line", http.StatusServiceUnavailable)
	}))
	defer failing.Close()

	var stdout, stderr bytes.Buffer
	if code := run([]string{"stats", "-url", failing.URL}, &stdout, &stderr); code != 1 {
		t.Fatalf("503 exit = %d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Fatalf("503 stdout = %q, want empty", stdout.String())
	}
	for _, want := range []string{"HTTP 503", "stats source unavailable second line"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("503 stderr = %q, want %q", stderr.String(), want)
		}
	}

	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"stats", "-url", closedURL, "-timeout", "1s"}, &stdout, &stderr); code != 1 {
		t.Fatalf("closed server exit = %d, want 1", code)
	}
	if stdout.Len() != 0 || !strings.Contains(stderr.String(), "stats request") {
		t.Fatalf("closed stdout = %q stderr = %q", stdout.String(), stderr.String())
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer slow.Close()
	stdout.Reset()
	stderr.Reset()
	start := time.Now()
	if code := run([]string{"stats", "-url", slow.URL, "-timeout", "40ms"}, &stdout, &stderr); code != 1 {
		t.Fatalf("timeout exit = %d, want 1", code)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout took %v, want bounded by -timeout", elapsed)
	}
	if stdout.Len() != 0 || !strings.Contains(stderr.String(), "stats request") {
		t.Fatalf("timeout stdout = %q stderr = %q", stdout.String(), stderr.String())
	}
}

func TestStatsCommandUsageErrorsAndHelp(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"missing target", []string{"stats"}, "-url or -config is required"},
		{"both targets", []string{"stats", "-url", srv.URL, "-config", "x.yaml"}, "mutually exclusive"},
		{"non-positive timeout", []string{"stats", "-url", srv.URL, "-timeout", "0s"}, "-timeout must be > 0"},
		{"negative timeout", []string{"stats", "-url", srv.URL, "-timeout", "-1s"}, "-timeout must be > 0"},
		{"extra arg", []string{"stats", "-url", srv.URL, "extra"}, `unexpected argument "extra"`},
		{"bad scheme", []string{"stats", "-url", "ftp://127.0.0.1:9100"}, "scheme must be http or https"},
		{"missing host", []string{"stats", "-url", "http:///debug/fwdstats"}, "missing host"},
		{"wrong path", []string{"stats", "-url", srv.URL + "/other"}, "does not match"},
		{"prometheus path mismatch", []string{"stats", "-url", srv.URL + livestats.PathFwdStats, "-prometheus"}, "does not match"},
		{"query rejected", []string{"stats", "-url", srv.URL + "?x=1"}, "query and fragment"},
		{"userinfo rejected", []string{"stats", "-url", "http://user@127.0.0.1:9100"}, "userinfo"},
		{"unknown flag", []string{"stats", "-nope"}, "flag provided but not defined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, &stdout, &stderr); code != 2 {
				t.Fatalf("exit code = %d, want 2 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", stdout.String())
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Fatalf("stderr = %q, want %q", stderr.String(), tt.want)
			}
		})
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"stats", "-h"}, &stdout, &stderr); code != 0 {
		t.Fatalf("stats -h exit = %d, want 0", code)
	}
	for _, want := range []string{"usage: fwdstack stats", "-url", "-config", "-prometheus", "-timeout"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stats help = %q, want %q", stderr.String(), want)
		}
	}
}

func TestStatsURLHelpers(t *testing.T) {
	baseTests := []struct {
		listen string
		want   string
	}{
		{"127.0.0.1:9100", "http://127.0.0.1:9100"},
		{":9100", "http://127.0.0.1:9100"},
		{"0.0.0.0:9100", "http://127.0.0.1:9100"},
		{"[::]:9100", "http://[::1]:9100"},
		{"[::1]:9200", "http://[::1]:9200"},
		{"localhost:9100", "http://localhost:9100"},
	}
	for _, tt := range baseTests {
		got, err := metricsBaseURL(tt.listen)
		if err != nil {
			t.Fatalf("metricsBaseURL(%q): %v", tt.listen, err)
		}
		if got != tt.want {
			t.Fatalf("metricsBaseURL(%q) = %q, want %q", tt.listen, got, tt.want)
		}
	}
	for _, bad := range []string{"", "127.0.0.1", "127.0.0.1:0", "127.0.0.1:70000", "127.0.0.1:abc"} {
		if got, err := metricsBaseURL(bad); err == nil {
			t.Fatalf("metricsBaseURL(%q) = %q, want error", bad, got)
		}
	}

	targetTests := []struct {
		base, endpoint, want string
	}{
		{"http://127.0.0.1:9100", livestats.PathFwdStats, "http://127.0.0.1:9100/debug/fwdstats"},
		{"https://example.test/base/", livestats.PathFwdStats, ""},
		{"http://127.0.0.1:9100/metrics", livestats.PathMetrics, "http://127.0.0.1:9100/metrics"},
		{"http://127.0.0.1:9100/debug/fwdstats/", livestats.PathFwdStats, "http://127.0.0.1:9100/debug/fwdstats"},
	}
	for _, tt := range targetTests {
		got, err := statsTargetURL(tt.base, tt.endpoint)
		if tt.want == "" {
			if err == nil {
				t.Fatalf("statsTargetURL(%q, %q) = %q, want error", tt.base, tt.endpoint, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("statsTargetURL(%q, %q): %v", tt.base, tt.endpoint, err)
		}
		if got != tt.want {
			t.Fatalf("statsTargetURL(%q, %q) = %q, want %q", tt.base, tt.endpoint, got, tt.want)
		}
	}
}
