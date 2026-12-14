package main

// Data-plane lifecycle for the fwdstack CLI.
//
// The packet pipeline is still being assembled, but the command must own the
// process-level lifecycle that operators and tracekit query rely on: create the
// tracer, install configured routes, open configured interfaces, wait for a
// shutdown signal (or a bounded diagnostic run) and tear everything down in
// reverse order. Every phase emits a tracekit event so a daemon start/stop can
// be audited end to end instead of being invisible to the trace files.

import (
	"context"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/platform"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/trace"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// daemonOptions injects the process boundary for tests. Zero values use the
// production implementations: real signals and tunio.Open.
type daemonOptions struct {
	Signals    <-chan os.Signal
	OpenDevice func(tunio.Config) (tunio.Device, error)
}

type openedIface struct {
	name  string
	index int
	dev   tunio.Device
}

// runDataplane owns the CLI data-plane lifecycle. runFor > 0 stops after the
// bounded duration, which is used by smoke tests; zero waits for a shutdown
// signal or context cancellation.
func runDataplane(ctx context.Context, cfg config.Config, runFor time.Duration, stdout, stderr io.Writer, opts daemonOptions) (exit int) {
	started := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}

	var tr *trace.Tracer
	if cfg.Trace {
		path := cfg.TracePath
		if path == "" {
			path = trace.DefaultPath
		}
		var err error
		tr, err = trace.New(trace.Config{Path: path, Component: "fwdstack"})
		if err != nil {
			printError(stderr, fmt.Errorf("start trace: %w", err))
			return 1
		}
		defer func() {
			if err := tr.Close(); err != nil {
				printError(stderr, fmt.Errorf("close trace: %w", err))
				exit = 1
			}
		}()
	}
	emit := func(level trace.Level, event string, kv ...trace.Field) {
		if tr != nil {
			tr.EmitRoot(level, event, kv...)
		}
	}
	traceStatus := "off"
	if tr != nil {
		traceStatus = tr.Path()
	}

	emit(trace.LevelInfo, "dataplane.start",
		trace.Int("pid", int64(os.Getpid())),
		trace.Int("ifaces", int64(len(cfg.Ifaces))),
		trace.Int("routes", int64(len(cfg.Routes))),
		trace.Str("trace_path", traceStatus),
		trace.Str("forwarding", "not_assembled"),
	)

	open := opts.OpenDevice
	if open == nil {
		open = tunio.Open
	}
	var opened []openedIface
	closeIfaces := func() error {
		var firstErr error
		for i := len(opened) - 1; i >= 0; i-- {
			item := opened[i]
			if err := item.dev.Close(); err != nil {
				emit(trace.LevelError, "iface.close.error",
					trace.Str("iface", item.name),
					trace.Int("ifindex", int64(item.index)),
					trace.Str("error", err.Error()),
				)
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			emit(trace.LevelInfo, "iface.close",
				trace.Str("iface", item.name),
				trace.Int("ifindex", int64(item.index)),
			)
		}
		opened = nil
		return firstErr
	}
	stop := func(reason string, level trace.Level) int {
		closeErr := closeIfaces()
		emit(level, "dataplane.stop",
			trace.Str("reason", reason),
			trace.Int("uptime_ms", time.Since(started).Milliseconds()),
			trace.Int("ifaces", int64(len(cfg.Ifaces))),
			trace.Int("routes", int64(len(cfg.Routes))),
		)
		fmt.Fprintf(stdout, "fwdstack: data plane stopped (%s)\n", reason)
		if closeErr != nil {
			printError(stderr, fmt.Errorf("close interface: %w", closeErr))
			return 1
		}
		return 0
	}
	fail := func(stage string, err error) int {
		emit(trace.LevelError, "dataplane.start.error",
			trace.Str("stage", stage),
			trace.Str("error", err.Error()),
		)
		printError(stderr, err)
		stop("startup_error", trace.LevelWarn)
		return 1
	}

	// Install configured routes through the existing route-table tracer so the
	// CLI inherits route.add/route.invalid events instead of inventing a
	// parallel event vocabulary.
	indexByName := make(map[string]int, len(cfg.Ifaces))
	for i, iface := range cfg.Ifaces {
		indexByName[iface.Name] = i
	}
	routes := route.NewWithTrace(tr)
	for i, rc := range cfg.Routes {
		dst, err := netip.ParsePrefix(rc.Dst)
		if err != nil {
			return fail("route", fmt.Errorf("route %d: parse dst %q: %w", i, rc.Dst, err))
		}
		var gateway netip.Addr
		if strings.TrimSpace(rc.Gateway) != "" {
			gateway, err = netip.ParseAddr(rc.Gateway)
			if err != nil {
				return fail("route", fmt.Errorf("route %d: parse gateway %q: %w", i, rc.Gateway, err))
			}
		}
		ifIndex := 0
		if idx, ok := indexByName[rc.Iface]; ok {
			ifIndex = idx
		}
		if err := routes.Add(route.Route{
			Dst:     dst,
			Gateway: gateway,
			IfIndex: ifIndex,
			Metric:  rc.Metric,
		}); err != nil {
			return fail("route", fmt.Errorf("route %d: %w", i, err))
		}
	}

	for i, iface := range cfg.Ifaces {
		mtu := iface.MTU
		if mtu == 0 {
			mtu = config.DefaultMTU
		}
		dev, err := open(tunio.Config{Name: iface.Name, MTU: mtu})
		if err != nil {
			return fail("iface", fmt.Errorf("open interface %s: %w", iface.Name, err))
		}
		opened = append(opened, openedIface{name: iface.Name, index: i, dev: dev})
		emit(trace.LevelInfo, "iface.open",
			trace.Str("iface", iface.Name),
			trace.Int("ifindex", int64(i)),
			trace.Int("mtu", int64(mtu)),
			trace.Str("addrs", strings.Join(iface.Addrs, ",")),
			trace.Bool("forward", iface.Forward),
		)
	}

	fmt.Fprintf(stdout, "fwdstack: data plane started (pid=%d, ifaces=%d, routes=%d, trace=%s, forwarding=not_assembled)\n",
		os.Getpid(), len(cfg.Ifaces), len(cfg.Routes), traceStatus)

	signalCh := opts.Signals
	if signalCh == nil {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, platform.ShutdownSignals()...)
		defer signal.Stop(ch)
		signalCh = ch
	}
	var timer <-chan time.Time
	if runFor > 0 {
		t := time.NewTimer(runFor)
		defer t.Stop()
		timer = t.C
	}

	reason := "context_done"
	level := trace.LevelInfo
	select {
	case <-ctx.Done():
	case <-timer:
		reason = "run_for_elapsed"
	case sig := <-signalCh:
		reason = "signal:" + sig.String()
		emit(trace.LevelInfo, "dataplane.signal", trace.Str("signal", sig.String()))
	}

	return stop(reason, level)
}
