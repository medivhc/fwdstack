// Command fwdstack loads and validates the fwdstack configuration.
//
// The forwarding data plane is not assembled yet, so the command currently
// provides the configuration experience that operators need before a daemon
// can start: parse, default, validate and print the effective configuration.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/platform"
	"github.com/medivhc/fwdstack/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("fwdstack", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		configPath   string
		checkConfig  bool
		printConfig  bool
		showVersion  bool
		platformInfo bool
	)
	fs.StringVar(&configPath, "config", "", "YAML configuration file")
	fs.BoolVar(&checkConfig, "check-config", false, "validate the configuration and exit")
	fs.BoolVar(&printConfig, "print-config", false, "print the effective configuration and exit")
	fs.BoolVar(&showVersion, "version", false, "print version and exit")
	fs.BoolVar(&platformInfo, "platform-info", false, "print platform, TUN backend and directory information and exit")
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintln(out, "usage: fwdstack -config <file> [-check-config|-print-config]")
		fmt.Fprintln(out, "       fwdstack -version")
		fmt.Fprintln(out, "       fwdstack -platform-info")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "fwdstack loads and validates YAML configuration. The forwarding data")
		fmt.Fprintln(out, "plane is not implemented in this build, so no traffic is processed.")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "flags:")
		fs.PrintDefaults()
		fmt.Fprintln(out)
		fmt.Fprintln(out, "examples:")
		fmt.Fprintln(out, "  fwdstack -config examples/fwdstack.yaml -check-config")
		fmt.Fprintln(out, "  fwdstack -config examples/fwdstack.yaml -print-config > effective.yaml")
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
		fmt.Fprintf(stdout, "fwdstack: configuration OK (%s)\n", configPath)
		return 0
	case printConfig:
		if err := config.Write(stdout, cfg); err != nil {
			printError(stderr, fmt.Errorf("print configuration: %w", err))
			return 1
		}
		return 0
	default:
		printError(stderr, errors.New("data plane is not implemented in this build; use -check-config or -print-config"))
		return 1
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
