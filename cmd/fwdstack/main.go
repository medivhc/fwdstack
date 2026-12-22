// Command fwdstack loads, validates and runs the fwdstack data-plane lifecycle.
//
// The command owns configuration loading and validation, tracekit
// initialisation, route installation, TUN interface open/close, forwarding
// engine assembly (UDP mux, ICMP and route-based egress) and signal-driven
// shutdown. Every phase emits trace events so a start/stop and the UDP packet
// path can be audited with tracekit query.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/platform"
	"github.com/medivhc/fwdstack/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "stats" {
		return runStats(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("fwdstack", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		configPath   string
		checkConfig  bool
		printConfig  bool
		showVersion  bool
		platformInfo bool
		statsJSON    bool
		runFor       time.Duration
	)
	fs.StringVar(&configPath, "config", "", "YAML configuration file")
	fs.BoolVar(&checkConfig, "check-config", false, "validate the configuration and exit")
	fs.BoolVar(&printConfig, "print-config", false, "print the effective configuration and exit")
	fs.BoolVar(&showVersion, "version", false, "print version and exit")
	fs.BoolVar(&platformInfo, "platform-info", false, "print platform, TUN backend and directory information and exit")
	fs.BoolVar(&statsJSON, "stats-json", false, "print one JSON snapshot of the runtime counters when the data plane stops")
	fs.DurationVar(&runFor, "run-for", 0, "run the data-plane lifecycle for this duration, then stop (0 waits for a shutdown signal)")
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintln(out, "usage: fwdstack -config <file> [-check-config|-print-config]")
		fmt.Fprintln(out, "       fwdstack -config <file> [-run-for <duration>] [-stats-json]")
		fmt.Fprintln(out, "       fwdstack stats -url <base-url>|-config <file> [-prometheus] [-timeout <duration>]")
		fmt.Fprintln(out, "       fwdstack -version")
		fmt.Fprintln(out, "       fwdstack -platform-info")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "fwdstack loads and validates YAML configuration. Without a mode flag it")
		fmt.Fprintln(out, "starts the data-plane lifecycle: it initialises tracekit, installs routes,")
		fmt.Fprintln(out, "opens configured interfaces, assembles the forwarding engine (IPv4/IPv6")
		fmt.Fprintln(out, "route forwarding, UDP mux and ICMP) and waits for a shutdown signal.")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "flags:")
		fs.PrintDefaults()
		fmt.Fprintln(out)
		fmt.Fprintln(out, "examples:")
		fmt.Fprintln(out, "  fwdstack -config examples/fwdstack.yaml -check-config")
		fmt.Fprintln(out, "  fwdstack -config examples/fwdstack.yaml -print-config > effective.yaml")
		fmt.Fprintln(out, "  fwdstack -config examples/fwdstack.yaml -run-for 5s")
		fmt.Fprintln(out, "  fwdstack -config examples/fwdstack.yaml -run-for 5s -stats-json")
		fmt.Fprintln(out, "  fwdstack -version")
		fmt.Fprintln(out, "  fwdstack -platform-info")
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "fwdstack: unexpected argument %q\n", fs.Arg(0))
		fs.Usage()
		return 2
	}
	if showVersion {
		fmt.Fprintf(stdout, "fwdstack %s\n", version.Full())
		return 0
	}
	if platformInfo {
		printPlatform(stdout)
		return 0
	}
	if checkConfig && printConfig {
		fmt.Fprintln(stderr, "fwdstack: -check-config and -print-config are mutually exclusive")
		return 2
	}
	if runFor < 0 {
		fmt.Fprintln(stderr, "fwdstack: -run-for must be >= 0")
		return 2
	}
	if runFor != 0 && (checkConfig || printConfig) {
		fmt.Fprintln(stderr, "fwdstack: -run-for is only valid when starting the data plane")
		return 2
	}
	if statsJSON && (checkConfig || printConfig) {
		fmt.Fprintln(stderr, "fwdstack: -stats-json is only valid when starting the data plane")
		return 2
	}
	if configPath == "" {
		if checkConfig || printConfig {
			fmt.Fprintln(stderr, "fwdstack: -config is required with -check-config or -print-config")
			return 2
		}
		fs.Usage()
		return 2
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		printError(stderr, err)
		return 1
	}
	switch {
	case checkConfig:
		if err := preflightConfig(cfg); err != nil {
			printError(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "fwdstack: configuration OK (%s)\n", configPath)
		return 0
	case printConfig:
		if err := config.Write(stdout, cfg); err != nil {
			printError(stderr, fmt.Errorf("print configuration: %w", err))
			return 1
		}
		return 0
	default:
		return runDataplane(context.Background(), cfg, runFor, stdout, stderr, daemonOptions{StatsJSON: statsJSON, ConfigPath: configPath})
	}
}

func printError(w io.Writer, err error) {
	fmt.Fprintf(w, "fwdstack: %v\n", err)
}

func printPlatform(w io.Writer) {
	info := platform.Current()
	fmt.Fprintf(w, "goos=%s\ngoarch=%s\ncgo=%t\ntun_backend=%s\nvnet_hdr=%t\nprivileges=%s\nconfig_dir=%s\nstate_dir=%s\nshutdown_signals=%s\n",
		info.GOOS, info.GOARCH, info.CGOEnabled, info.TUNBackend, info.VnetHdr,
		info.Privileges, info.ConfigDir, info.StateDir, strings.Join(info.ShutdownSignals, ","))
}
