package main

// Runtime-observation client for the resident metrics endpoint.
//
// `fwdstack -config file -run-for ...` starts the data plane in the foreground;
// operators sampling it while it runs can scrape GET /debug/fwdstats (stable
// JSON) or GET /metrics (Prometheus text) from another terminal. This command
// turns that HTTP contract into a one-shot CLI client: it prints the response
// body verbatim to stdout and reports transport/status failures on stderr.

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/livestats"
)

const defaultStatsTimeout = 5 * time.Second

func runStats(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("fwdstack stats", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		configPath string
		rawURL     string
		timeout    time.Duration
		prometheus bool
	)
	fs.StringVar(&configPath, "config", "", "configuration file whose metrics endpoint to query")
	fs.StringVar(&rawURL, "url", "", "base URL of the resident metrics endpoint (mutually exclusive with -config)")
	fs.DurationVar(&timeout, "timeout", defaultStatsTimeout, "HTTP request timeout (must be > 0)")
	fs.BoolVar(&prometheus, "prometheus", false, "fetch /metrics instead of /debug/fwdstats")
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintln(out, "usage: fwdstack stats -url <base-url> [-prometheus] [-timeout <duration>]")
		fmt.Fprintln(out, "       fwdstack stats -config <file> [-prometheus] [-timeout <duration>]")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "fwdstack stats performs one GET against a running daemon's resident")
		fmt.Fprintln(out, "observation endpoint and prints the response body verbatim to stdout.")
		fmt.Fprintln(out, "Without -prometheus it fetches /debug/fwdstats (the stable JSON report);")
		fmt.Fprintln(out, "with -prometheus it fetches /metrics (Prometheus text).")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "flags:")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "fwdstack stats: unexpected argument %q\n", fs.Arg(0))
		fs.Usage()
		return 2
	}
	configPath = strings.TrimSpace(configPath)
	rawURL = strings.TrimSpace(rawURL)
	switch {
	case configPath == "" && rawURL == "":
		fmt.Fprintln(stderr, "fwdstack stats: -url or -config is required")
		return 2
	case configPath != "" && rawURL != "":
		fmt.Fprintln(stderr, "fwdstack stats: -url and -config are mutually exclusive")
		return 2
	case timeout <= 0:
		fmt.Fprintln(stderr, "fwdstack stats: -timeout must be > 0")
		return 2
	}

	endpoint := livestats.PathFwdStats
	accept := livestats.JSONContentType
	if prometheus {
		endpoint = livestats.PathMetrics
		accept = livestats.PrometheusContentType
	}
	base := rawURL
	if configPath != "" {
		cfg, err := config.Load(configPath)
		if err != nil {
			printError(stderr, err)
			return 1
		}
		if !cfg.Metrics.Enabled {
			fmt.Fprintf(stderr, "fwdstack: config %s: metrics endpoint is disabled (set metrics.enabled: true)\n", configPath)
			return 1
		}
		baseURL, err := metricsBaseURL(cfg.Metrics.Listen)
		if err != nil {
			printError(stderr, fmt.Errorf("metrics.listen %q: %w", cfg.Metrics.Listen, err))
			return 1
		}
		base = baseURL
	}
	target, err := statsTargetURL(base, endpoint)
	if err != nil {
		fmt.Fprintf(stderr, "fwdstack stats: invalid URL %q: %v\n", base, err)
		return 2
	}

	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		fmt.Fprintf(stderr, "fwdstack stats: invalid request %q: %v\n", target, err)
		return 2
	}
	req.Header.Set("Accept", accept)
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintf(stderr, "fwdstack: stats request %s: %v\n", target, err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(body))
		if msg != "" {
			fmt.Fprintf(stderr, "fwdstack: stats request %s: HTTP %d: %s\n", target, resp.StatusCode, strings.ReplaceAll(msg, "\n", " "))
		} else {
			fmt.Fprintf(stderr, "fwdstack: stats request %s: HTTP %d\n", target, resp.StatusCode)
		}
		return 1
	}
	if _, err := io.Copy(stdout, resp.Body); err != nil {
		fmt.Fprintf(stderr, "fwdstack: stats request %s: read body: %v\n", target, err)
		return 1
	}
	return 0
}

// metricsBaseURL turns a configured host:port listen address into a loopback
// HTTP base URL. Wildcard listeners (empty host, 0.0.0.0, ::) are reachable
// through the loopback address of the same address family.
func metricsBaseURL(listen string) (string, error) {
	listen = strings.TrimSpace(listen)
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", err
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("invalid port %q (want 1..65535)", port)
	}
	switch {
	case host == "":
		host = "127.0.0.1"
	default:
		if ip, err := netip.ParseAddr(host); err == nil && ip.IsUnspecified() {
			if ip.Is4() {
				host = "127.0.0.1"
			} else {
				host = "::1"
			}
		}
	}
	return "http://" + net.JoinHostPort(host, port), nil
}

// statsTargetURL joins a base URL with one fixed endpoint path. The base must
// be an absolute http(s) URL with a host, no query/fragment, and either an
// empty path or the exact endpoint path being requested.
func statsTargetURL(base, endpoint string) (string, error) {
	base = strings.TrimSpace(base)
	if base == "" {
		return "", errors.New("empty URL")
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("scheme must be http or https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return "", errors.New("missing host")
	}
	if u.User != nil {
		return "", errors.New("userinfo is not supported")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("query and fragment are not supported")
	}
	path := strings.TrimRight(u.Path, "/")
	switch path {
	case "":
		u.Path = endpoint
	case endpoint:
		u.Path = endpoint
	default:
		return "", fmt.Errorf("path %q does not match %s", u.Path, endpoint)
	}
	u.RawPath = ""
	return u.String(), nil
}
