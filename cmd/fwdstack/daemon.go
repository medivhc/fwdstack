package main

// Data-plane lifecycle and forwarding for the fwdstack CLI.
//
// The command owns the process-level lifecycle that operators and tracekit
// query rely on: create the tracer, install configured routes, open configured
// interfaces, assemble the forwarding engine with its UDP mux and ICMP handler,
// wait for a shutdown signal (or a bounded diagnostic run) and tear everything
// down in reverse order. Every phase emits a tracekit event so a daemon
// start/stop and packet path can be audited end to end instead of being
// invisible to the trace files.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/forward"
	"github.com/medivhc/fwdstack/internal/hostpath"
	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/livestats"
	"github.com/medivhc/fwdstack/internal/logging"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/platform"
	"github.com/medivhc/fwdstack/internal/portmap"
	"github.com/medivhc/fwdstack/internal/porttarget"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/queue/shaper"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tcpterm"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/trace"
	"github.com/medivhc/fwdstack/internal/tunio"
	"github.com/medivhc/fwdstack/internal/udp"
)

// daemonOptions injects the process boundary for tests. Zero values use the
// production implementations: real signals and tunio.Open.
type daemonOptions struct {
	Signals    <-chan os.Signal
	OpenDevice func(tunio.Config) (tunio.Device, error)
	// BindUDP registers local UDP echo endpoints on the data-plane mux. The
	// zero value starts no local endpoints; forwarded UDP still uses the same
	// engine path and the mux emits udp.mux.open/close lifecycle events.
	BindUDP []netip.AddrPort
	// Stats, when non-nil, receives the collector the data plane assembled so
	// tests and embedders can read snapshots after the run. Nil lets the data
	// plane create its own collector.
	Stats **stats.Collector
	// OnStats, when non-nil, is called synchronously with the assembled
	// collector before any device is opened. It exists so callers can learn
	// about the collector without racing the data-plane goroutine.
	OnStats func(*stats.Collector)
	// StatsJSON, when true, writes one JSON snapshot of the runtime counters to
	// stdout just before the stop line. It is the machine-readable counterpart
	// of the human start/stop lines.
	StatsJSON bool
	// ListenMetrics, when non-nil, replaces net.Listen for the resident
	// metrics endpoint. Tests use it to bind an ephemeral loopback port.
	ListenMetrics func(addr string) (net.Listener, error)
	// OnMetricsAddr, when non-nil, is called synchronously with the bound
	// metrics address once the listener is open, before the serve goroutine
	// starts. It lets callers discover an ephemeral port without racing.
	OnMetricsAddr func(net.Addr)
	// ConfigPath, when non-empty, enables SIGHUP reload of the port_map section:
	// the daemon re-reads and validates the file, rejects changes to immutable
	// sections, and reconciles the mapping manager in place. Empty disables
	// reload handling (used by embedders and tests that construct Config
	// directly).
	ConfigPath string
	// TraceHealthInterval overrides the periodic trace storage health check
	// interval. Zero uses one second; a negative value disables the check.
	// Tests use a short interval to exercise runtime storage degradation.
	TraceHealthInterval time.Duration
}

type daemonUDPTx struct {
	engine func() *forward.Engine
}

func (t daemonUDPTx) Send(payload []byte, src, dst netip.AddrPort) error {
	e := t.engine()
	if e == nil {
		return errors.New("fwdstack: data plane not ready")
	}
	return e.SendUDP(src, dst, payload)
}

type daemonICMPTx struct {
	engine func() *forward.Engine
}

func (t daemonICMPTx) Send(b *pkt.Buffer) error {
	e := t.engine()
	if e == nil {
		return errors.New("fwdstack: data plane not ready")
	}
	return e.Send(b, 0)
}

type openedIface struct {
	name  string
	index int
	dev   tunio.Device
}

type mountedQueue struct {
	kind  string
	limit int
	q     queue.Discipline
}

// runDataplane owns the CLI data-plane lifecycle. runFor > 0 stops after the
// bounded duration, which is used by smoke tests; zero waits for a shutdown
// signal or context cancellation.
func runDataplane(ctx context.Context, cfg config.Config, runFor time.Duration, stdout, stderr io.Writer, opts daemonOptions) (exit int) {
	started := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	logger := logging.New(stderr, logging.ParseLevel(cfg.LogLevel))

	var tr *trace.Tracer
	if cfg.Trace {
		path := cfg.TracePath
		if path == "" {
			path = trace.DefaultPath
		}
		var err error
		tr, err = trace.New(trace.Config{
			Path:      path,
			Component: "fwdstack",
			OnStorageError: func(serr error) {
				logger.Warnf("trace persistence degraded: %v; events are kept in memory", serr)
			},
		})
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
	traceDegraded := tr != nil && tr.Degraded()
	logger.Debugf("dataplane: starting log_level=%s trace=%t trace_path=%s metrics=%t ifaces=%d routes=%d",
		cfg.LogLevel, cfg.Trace, cfg.TracePath, cfg.Metrics.Enabled, len(cfg.Ifaces), len(cfg.Routes))

	const forwardingMode = "udp"
	emit(trace.LevelInfo, "dataplane.start",
		trace.Int("pid", int64(os.Getpid())),
		trace.Int("ifaces", int64(len(cfg.Ifaces))),
		trace.Int("routes", int64(len(cfg.Routes))),
		trace.Str("trace_path", traceStatus),
		trace.Str("forwarding", forwardingMode),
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
	var (
		engine        *forward.Engine
		ct            conntrack.Table
		natT          *nat.NAT
		udpMux        udp.Mux
		tcpStack      tcpterm.Stack
		hostTable     hostpath.Table
		portMgr       portmap.Manager
		echoWG        sync.WaitGroup
		createdQueues []queue.Discipline
		queuedIfaces  = make(map[int]mountedQueue)
		metricsSrv    *http.Server
		metricsLn     net.Listener
		metricsWG     sync.WaitGroup
		metricsAddr   string
		// activeListeners mirrors the local (-L) listener binds currently
		// registered with hostTable so a SIGHUP reconcile can add/remove only
		// the changed endpoints.
		activeListeners = make(map[netip.AddrPort]struct{})
	)
	// One collector aggregates interface counters, queue snapshots and (when
	// configured) conntrack/NAT/tcpterm. It is created before the engine so a
	// caller can observe the same instance the data plane writes to.
	collector := stats.NewCollector()
	if opts.OnStats != nil {
		opts.OnStats(collector)
	}
	if opts.Stats != nil {
		*opts.Stats = collector
	}
	stop := func(reason string, level trace.Level) int {
		logger.Debugf("dataplane: stopping reason=%s", reason)
		// Stop accepting live scrapes first so teardown never races a scrape
		// against a half-closed collector. Close is immediate and idempotent;
		// the serve goroutine treats ErrServerClosed/net.ErrClosed as normal.
		if metricsSrv != nil {
			_ = metricsSrv.Close()
			if metricsLn != nil {
				_ = metricsLn.Close()
			}
			metricsWG.Wait()
			emit(trace.LevelInfo, "metrics.stop",
				trace.Str("addr", metricsAddr),
			)
		}
		// Close devices first: a blocking TUN read only returns when the
		// device is closed, which lets the engine's readers retire before
		// Engine.Close waits for its goroutines and drains egress.
		closeErr := closeIfaces()
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if portMgr != nil {
			_ = portMgr.Close(closeCtx)
		}
		if engine != nil {
			_ = engine.Close(closeCtx)
		}
		if tcpStack != nil {
			_ = tcpStack.Close(closeCtx)
		}
		cancel()
		if ct != nil {
			ct.Close()
		}
		// Interface queues are normally closed by Engine.Close; close the
		// remaining (or partially attached) queues idempotently so startup
		// failures never leak buffered packets.
		for _, q := range createdQueues {
			if q != nil {
				_ = q.Close()
			}
		}
		if udpMux != nil {
			_ = udpMux.Close()
		}
		echoWG.Wait()
		// Emit the machine-readable snapshot before the human stop line so a
		// script that tails stdout sees JSON immediately followed by the stop
		// reason, and the JSON line is never the last partial line.
		if opts.StatsJSON {
			writeStatsJSON(stdout, stderr, collector)
		}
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

	// Start the resident observation endpoint before touching host links so a
	// bind error (for example a port already in use) fails startup cleanly at
	// stage=metrics without opening any device. The handler reads the same
	// collector the engine will write to.
	if cfg.Metrics.Enabled {
		listen := opts.ListenMetrics
		if listen == nil {
			listen = func(addr string) (net.Listener, error) { return net.Listen("tcp", addr) }
		}
		ln, lerr := listen(strings.TrimSpace(cfg.Metrics.Listen))
		if lerr != nil {
			return fail("metrics", fmt.Errorf("listen metrics %s: %w", cfg.Metrics.Listen, lerr))
		}
		metricsLn = ln
		metricsAddr = ln.Addr().String()
		if opts.OnMetricsAddr != nil {
			opts.OnMetricsAddr(ln.Addr())
		}
		metricsSrv = &http.Server{
			Handler:           livestats.NewHandler(collector),
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       30 * time.Second,
		}
		logger.Debugf("metrics: listening addr=%s", metricsAddr)
		emit(trace.LevelInfo, "metrics.start",
			trace.Str("addr", metricsAddr),
			trace.Str("endpoints", livestats.PathMetrics+","+livestats.PathFwdStats),
		)
		metricsWG.Add(1)
		go func(srv *http.Server, ln net.Listener) {
			defer metricsWG.Done()
			serr := srv.Serve(ln)
			if serr != nil && !errors.Is(serr, http.ErrServerClosed) && !errors.Is(serr, net.ErrClosed) {
				logger.Errorf("metrics serve error: %v", serr)
				emit(trace.LevelError, "metrics.serve.error", trace.Str("error", serr.Error()))
			}
		}(metricsSrv, ln)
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
	logger.Debugf("dataplane: routes installed count=%d", len(cfg.Routes))

	// Build the configured egress queues before opening devices so an
	// unsupported kind or invalid shaper parameters fail startup cleanly
	// without touching the host links. queues[] entries are authoritative;
	// ifaces[].queue is the shorthand fallback for an interface without an
	// explicit queues[] entry.
	pool := pkt.NewPool(65535)
	registry := queue.NewRegistry()
	if err := fifo.Register(registry); err != nil {
		return fail("queue", fmt.Errorf("register fifo queue: %w", err))
	}
	if err := shaper.Register(registry); err != nil {
		return fail("queue", fmt.Errorf("register shaper queue: %w", err))
	}
	if err := shaper.RegisterFair(registry); err != nil {
		return fail("queue", fmt.Errorf("register fair queue: %w", err))
	}
	if err := shaper.RegisterPrio(registry); err != nil {
		return fail("queue", fmt.Errorf("register prio queue: %w", err))
	}
	addQueue := func(ifIndex int, kind string, limit int, raw map[string]string) error {
		effective := limit
		if effective == 0 {
			effective = queue.DefaultLimit
		}
		q, err := registry.New(queue.Config{Kind: kind, Limit: effective, Raw: raw, Pool: pool})
		if err != nil {
			return err
		}
		createdQueues = append(createdQueues, q)
		queuedIfaces[ifIndex] = mountedQueue{kind: strings.ToLower(strings.TrimSpace(kind)), limit: effective, q: q}
		return nil
	}
	for i, qc := range cfg.Queues {
		if err := addQueue(qc.Iface, qc.Kind, qc.Limit, qc.Raw); err != nil {
			return fail("queue", fmt.Errorf("create queue %d for interface %d: %w", i, qc.Iface, err))
		}
	}
	for i, iface := range cfg.Ifaces {
		if _, exists := queuedIfaces[i]; exists {
			continue
		}
		kind := strings.TrimSpace(iface.Queue)
		if kind == "" {
			continue
		}
		if err := addQueue(i, kind, 0, nil); err != nil {
			return fail("queue", fmt.Errorf("create queue for interface %s: %w", iface.Name, err))
		}
	}
	logger.Debugf("dataplane: queues ready count=%d", len(queuedIfaces))

	// Connection tracking and NAT44 are real data-plane components now. Build
	// them before opening devices so malformed rule addresses fail startup
	// without touching host links; NAT ports are released through the
	// conntrack OnDelete callback on GC, eviction and shutdown.
	clk := clock.NewSystemClock()
	ctCfg := conntrack.Config{
		MaxEntries:         cfg.Conntrack.MaxEntries,
		Buckets:            cfg.Conntrack.Buckets,
		GCInterval:         cfg.Conntrack.GCInterval,
		TCPLoose:           cfg.Conntrack.TCPLoose,
		TCPLiberal:         cfg.Conntrack.TCPLiberal,
		EstablishedTimeout: cfg.Conntrack.EstablishedTimeout,
	}
	if cfg.NAT.Enabled {
		natCfg, nerr := natConfigFromConfig(cfg, indexByName)
		if nerr != nil {
			return fail("nat", nerr)
		}
		natT = nat.New(natCfg, clk)
		ctCfg.OnDelete = natT.Release
	}
	ct = conntrack.New(ctCfg, clk)

	// Port mappings are validated before opening devices. Local (-L) mappings
	// need the in-tree native TCP termination plane plus a shared hostpath table
	// so the forwarder injects matching TCP segments into the stack; remote (-R)
	// mappings need a nexus RemoteTransport, which this build does not provide.
	portSpecs, perr := portMapSpecsFromConfig(cfg)
	if perr != nil {
		return fail("portmap", perr)
	}
	hasLocalPort, hasRemotePort := false, false
	for _, spec := range portSpecs {
		if !spec.Enabled {
			continue
		}
		switch spec.Direction {
		case portmap.LocalForward:
			hasLocalPort = true
		case portmap.RemoteForward:
			hasRemotePort = true
		}
	}
	if hasRemotePort {
		return fail("portmap", fmt.Errorf("portmap: remote (-R) mappings require a nexus RemoteTransport, which is not available in this build"))
	}
	if hasLocalPort {
		nativeCfg := native.DefaultConfig()
		nativeCfg.MaxConns = cfg.TCP.MaxConns
		nativeCfg.RecvBuffer = cfg.TCP.RecvBuffer
		nativeCfg.SendBuffer = cfg.TCP.SendBuffer
		nativeCfg.IdleTimeout = cfg.TCP.IdleTimeout
		nativeCfg.ShutdownGrace = cfg.TCP.ShutdownGrace
		nativeCfg.MaxConnsPerListener = cfg.TCP.MaxConnsPerListener
		nativeCfg.ConnRate = cfg.TCP.ConnRate
		nativeCfg.ConnBurst = cfg.TCP.ConnBurst
		nativeCfg.Trace = tr
		tcpStack, perr = native.New(nativeCfg)
		if perr != nil {
			return fail("portmap", fmt.Errorf("create native TCP stack: %w", perr))
		}
		hostTable = hostpath.New()
	}
	if len(portSpecs) > 0 {
		// Even when every mapping is disabled (or only remote disabled entries
		// exist), keep a manager so Status/Stats expose the configured entries
		// as non-listening mappings instead of omitting them from snapshots.
		portMgr = portmap.NewManager(cfg, tcpStack, &net.Dialer{Timeout: 10 * time.Second}, nil)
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

	// Assemble the forwarding engine around the opened links, the route table
	// and a UDP mux. Local UDP endpoints and forwarded packets share the same
	// egress path, so tracekit observes udp.deliver/udp.write alongside the
	// route/interface lifecycle events.
	var enginePtr *forward.Engine
	udpMux = udp.NewMux(udp.Config{Trace: tr}, daemonUDPTx{engine: func() *forward.Engine { return enginePtr }})
	icmpHandler := icmp.NewHandler(icmp.Config{
		Rate:  cfg.ICMP.Rate,
		Burst: cfg.ICMP.Burst,
		Trace: tr,
	}, daemonICMPTx{engine: func() *forward.Engine { return enginePtr }})
	var err error
	engine, err = forward.New(cfg, forward.Dependencies{
		Clock:     clk,
		Pool:      pool,
		Conntrack: ct,
		NAT:       natT,
		Routes:    routes,
		UDP:       udpMux,
		ICMP:      icmpHandler,
		HostPath:  hostTable,
		TCPTerm:   tcpStack,
		Trace:     tr,
		Stats:     collector,
	})
	if err != nil {
		return fail("engine", fmt.Errorf("create forwarding engine: %w", err))
	}
	enginePtr = engine
	if tcpStack != nil {
		tcpStack.SetSink(func(b *pkt.Buffer) error { return enginePtr.Send(b, 0) })
	}
	for i, item := range opened {
		addrs := make([]netip.Prefix, 0, len(cfg.Ifaces[i].Addrs))
		for _, raw := range cfg.Ifaces[i].Addrs {
			p, perr := netip.ParsePrefix(strings.TrimSpace(raw))
			if perr != nil {
				return fail("engine", fmt.Errorf("interface %s: parse addr %q: %w", item.name, raw, perr))
			}
			addrs = append(addrs, p)
		}
		mount, hasQueue := queuedIfaces[item.index]
		iface := forward.Interface{
			ID:      item.index,
			Name:    item.name,
			Device:  item.dev,
			MTU:     cfg.Ifaces[i].MTU,
			Addrs:   addrs,
			Forward: cfg.Ifaces[i].Forward,
		}
		if hasQueue {
			iface.Queue = mount.q
		}
		if err := engine.AddInterface(iface); err != nil {
			return fail("engine", fmt.Errorf("attach interface %s: %w", item.name, err))
		}
		if hasQueue {
			emit(trace.LevelInfo, "queue.attach",
				trace.Str("iface", item.name),
				trace.Int("ifindex", int64(item.index)),
				trace.Str("kind", mount.kind),
				trace.Int("limit", int64(mount.limit)),
			)
		}
	}
	logger.Debugf("dataplane: interfaces attached count=%d", len(opened))
	if portMgr != nil {
		if aerr := portMgr.Apply(ctx, portSpecs); aerr != nil {
			return fail("portmap", fmt.Errorf("apply port mappings: %w", aerr))
		}
		collector.SetPortmap(portMgr)
		syncHostListeners(hostTable, activeListeners, portMgr.Status())
		logger.Debugf("portmap: applied mappings=%d", len(portSpecs))
	}
	for _, addr := range opts.BindUDP {
		ep, berr := udpMux.Bind(addr)
		if berr != nil {
			return fail("udp", fmt.Errorf("bind UDP %s: %w", addr, berr))
		}
		echoWG.Add(1)
		go func(ep udp.Endpoint) {
			defer echoWG.Done()
			daemonUDPEcho(ep)
		}(ep)
	}
	runErr := make(chan error, 1)
	go func() { runErr <- engine.Run(ctx) }()

	traceExtra := ""
	if traceDegraded {
		traceExtra = ", trace_degraded=true"
	}
	if metricsAddr != "" {
		fmt.Fprintf(stdout, "fwdstack: data plane started (pid=%d, ifaces=%d, routes=%d, queues=%d, trace=%s%s, metrics=%s, forwarding=%s)\n",
			os.Getpid(), len(cfg.Ifaces), len(cfg.Routes), len(queuedIfaces), traceStatus, traceExtra, metricsAddr, forwardingMode)
	} else {
		// Keep the P66 start line byte-for-byte unchanged when the resident
		// endpoint is disabled and trace persistence is healthy so existing log
		// parsers are unaffected.
		fmt.Fprintf(stdout, "fwdstack: data plane started (pid=%d, ifaces=%d, routes=%d, queues=%d, trace=%s%s, forwarding=%s)\n",
			os.Getpid(), len(cfg.Ifaces), len(cfg.Routes), len(queuedIfaces), traceStatus, traceExtra, forwardingMode)
	}

	signalCh := opts.Signals
	if signalCh == nil {
		ch := make(chan os.Signal, 1)
		watched := append([]os.Signal(nil), platform.ShutdownSignals()...)
		if opts.ConfigPath != "" {
			watched = append(watched, platform.ReloadSignals()...)
		}
		signal.Notify(ch, watched...)
		defer signal.Stop(ch)
		signalCh = ch
	}
	var timer <-chan time.Time
	if runFor > 0 {
		t := time.NewTimer(runFor)
		defer t.Stop()
		timer = t.C
	}
	var traceHealth <-chan time.Time
	if tr != nil && tr.Dir() != "" {
		interval := opts.TraceHealthInterval
		if interval == 0 {
			interval = time.Second
		}
		if interval > 0 {
			healthTicker := time.NewTicker(interval)
			defer healthTicker.Stop()
			traceHealth = healthTicker.C
		}
	}

	reason := "context_done"
	level := trace.LevelInfo
wait:
	for {
		select {
		case <-ctx.Done():
			reason = "context_done"
			break wait
		case <-timer:
			reason = "run_for_elapsed"
			break wait
		case <-traceHealth:
			if err := tr.CheckStorage(); err != nil {
				traceHealth = nil
			}
			continue wait
		case sig := <-signalCh:
			if sig == nil {
				reason = "signal_channel_closed"
				break wait
			}
			logger.Debugf("dataplane: signal=%s", sig.String())
			if opts.ConfigPath != "" && isReloadSignal(sig) {
				updated, rerr := reloadDataplaneConfig(ctx, opts.ConfigPath, cfg, portMgr, hostTable, activeListeners)
				if rerr != nil {
					emit(trace.LevelError, "config.reload.error",
						trace.Str("path", opts.ConfigPath),
						trace.Str("error", rerr.Error()),
					)
					printError(stderr, rerr)
					continue wait
				}
				cfg = updated
				emit(trace.LevelInfo, "config.reload",
					trace.Str("path", opts.ConfigPath),
					trace.Int("port_map", int64(len(cfg.PortMap))),
				)
				fmt.Fprintf(stdout, "fwdstack: configuration reloaded (port_map=%d)\n", len(cfg.PortMap))
				continue wait
			}
			reason = "signal:" + sig.String()
			emit(trace.LevelInfo, "dataplane.signal", trace.Str("signal", sig.String()))
			break wait
		case err := <-runErr:
			// The engine only returns when its context is cancelled or its
			// lifecycle is closed. Treat an unexpected return as a stop cause
			// rather than hanging forever.
			if err != nil {
				logger.Warnf("forward engine stopped unexpectedly: %v", err)
				emit(trace.LevelWarn, "dataplane.engine.error", trace.Str("error", err.Error()))
				reason = "engine_error"
			} else {
				reason = "engine_stopped"
			}
			break wait
		}
	}

	return stop(reason, level)
}

// isReloadSignal reports whether sig requests a configuration reload on this
// platform.
func isReloadSignal(sig os.Signal) bool {
	if sig == nil {
		return false
	}
	for _, candidate := range platform.ReloadSignals() {
		if candidate == sig {
			return true
		}
	}
	return false
}

// reloadDataplaneConfig implements the SIGHUP contract: only port_map entries
// may change at runtime; every other section must match the running
// configuration. The new file is loaded and validated before Apply touches any
// existing listener. A nil manager (startup had no enabled -L mapping) cannot
// add a first local mapping because the native TCP stack and hostpath table are
// wired into the engine once at startup.
func reloadDataplaneConfig(ctx context.Context, path string, current config.Config, mgr portmap.Manager, hostTable hostpath.Table, active map[netip.AddrPort]struct{}) (config.Config, error) {
	if strings.TrimSpace(path) == "" {
		return current, errors.New("config reload: no configuration path was provided")
	}
	next, err := config.Load(path)
	if err != nil {
		return current, fmt.Errorf("config reload: %w", err)
	}
	oldImmutable := current
	nextImmutable := next
	oldImmutable.PortMap = nil
	nextImmutable.PortMap = nil
	if !reflect.DeepEqual(oldImmutable, nextImmutable) {
		return current, errors.New("config reload: only port_map may be changed at runtime; restart for other sections")
	}
	specs, err := portMapSpecsFromConfig(next)
	if err != nil {
		return current, fmt.Errorf("config reload: %w", err)
	}
	hasLocal, hasRemote := false, false
	for _, spec := range specs {
		if !spec.Enabled {
			continue
		}
		switch spec.Direction {
		case portmap.LocalForward:
			hasLocal = true
		case portmap.RemoteForward:
			hasRemote = true
		}
	}
	if hasRemote {
		return current, errors.New("portmap: remote (-R) mappings require a nexus RemoteTransport, which is not available in this build")
	}
	if mgr == nil {
		if hasLocal {
			return current, errors.New("config reload: local port mappings were not enabled at startup; restart to add the first -L mapping")
		}
		updated := current
		updated.PortMap = next.PortMap
		return updated, nil
	}
	if err := mgr.Apply(ctx, specs); err != nil {
		syncHostListeners(hostTable, active, mgr.Status())
		return current, fmt.Errorf("config reload: apply port mappings: %w", err)
	}
	syncHostListeners(hostTable, active, mgr.Status())
	updated := current
	updated.PortMap = next.PortMap
	return updated, nil
}

// syncHostListeners updates hostTable from the manager's listening local
// mappings, removing binds that disappeared and adding new ones.
func syncHostListeners(hostTable hostpath.Table, active map[netip.AddrPort]struct{}, statuses []portmap.Status) {
	if hostTable == nil || active == nil {
		return
	}
	next := make(map[netip.AddrPort]struct{}, len(statuses))
	for _, status := range statuses {
		if status.Listening && status.Spec.Direction == portmap.LocalForward {
			next[status.Spec.Bind] = struct{}{}
		}
	}
	for bind := range active {
		if _, ok := next[bind]; !ok {
			hostTable.RemoveListener(bind)
		}
	}
	for bind := range next {
		if _, ok := active[bind]; !ok {
			hostTable.AddListener(bind)
		}
		active[bind] = struct{}{}
	}
	for bind := range active {
		if _, ok := next[bind]; !ok {
			delete(active, bind)
		}
	}
}

// portMapSpecsFromConfig converts validated port_map entries into portmap
// specs. It performs the shape checks needed by direct library callers that
// bypass config.Validate, and keeps disabled entries so Apply can report them.
func portMapSpecsFromConfig(cfg config.Config) ([]portmap.Spec, error) {
	if len(cfg.PortMap) == 0 {
		return nil, nil
	}
	out := make([]portmap.Spec, 0, len(cfg.PortMap))
	ids := make(map[string]int, len(cfg.PortMap))
	binds := make(map[string]int, len(cfg.PortMap))
	for i, pm := range cfg.PortMap {
		id := strings.TrimSpace(pm.ID)
		if id == "" {
			return nil, fmt.Errorf("port_map[%d].id: must not be empty", i)
		}
		if prev, dup := ids[id]; dup {
			return nil, fmt.Errorf("port_map[%d].id: duplicate mapping id %q (also port_map[%d])", i, id, prev)
		}
		ids[id] = i
		bind, err := netip.ParseAddrPort(strings.TrimSpace(pm.Bind))
		if err != nil {
			return nil, fmt.Errorf("port_map[%d].bind %q: %w", i, pm.Bind, err)
		}
		if bind.Port() == 0 {
			return nil, fmt.Errorf("port_map[%d].bind: port must not be 0", i)
		}
		bind = netip.AddrPortFrom(bind.Addr().Unmap(), bind.Port())
		var dir portmap.Direction
		var dirName string
		switch strings.ToUpper(strings.TrimSpace(pm.Direction)) {
		case "L":
			dir, dirName = portmap.LocalForward, "L"
		case "R":
			dir, dirName = portmap.RemoteForward, "R"
		default:
			return nil, fmt.Errorf("port_map[%d].direction: unsupported direction %q (want L or R)", i, pm.Direction)
		}
		bindKey := dirName + "/" + bind.String()
		if prev, dup := binds[bindKey]; dup {
			return nil, fmt.Errorf("port_map[%d].bind: duplicate bind %s (also port_map[%d])", i, bind, prev)
		}
		binds[bindKey] = i
		proto := strings.ToLower(strings.TrimSpace(pm.Proto))
		if proto == "" {
			proto = "tcp"
		}
		if proto != "tcp" {
			return nil, fmt.Errorf("port_map[%d].proto: unsupported protocol %q (only tcp is supported)", i, pm.Proto)
		}
		target := strings.TrimSpace(pm.Target)
		parsedTarget, terr := porttarget.Parse(target)
		if terr != nil {
			return nil, fmt.Errorf("port_map[%d].target %q: %v", i, target, terr)
		}
		target = parsedTarget.Raw
		if pm.IdleTimeout < 0 {
			return nil, fmt.Errorf("port_map[%d].idle_timeout: must be >= 0", i)
		}
		if pm.MaxConns < 0 {
			return nil, fmt.Errorf("port_map[%d].max_conns: must be >= 0", i)
		}
		out = append(out, portmap.Spec{
			ID:          id,
			Direction:   dir,
			Proto:       proto,
			Bind:        bind,
			Target:      target,
			IdleTimeout: pm.IdleTimeout,
			MaxConns:    pm.MaxConns,
			Enabled:     pm.Enabled,
		})
	}
	return out, nil
}

// natConfigFromConfig maps validated config NAT settings onto nat.Config.
// Interface addresses resolve SNAT rules whose To address is omitted.
func natConfigFromConfig(cfg config.Config, idx map[string]int) (nat.Config, error) {
	mode := nat.MappingEndpointDependent
	modeName := strings.ToLower(strings.TrimSpace(cfg.NAT.Mode))
	if modeName == "" {
		modeName = "endpoint-dependent"
	}
	switch modeName {
	case "endpoint-dependent":
	case "endpoint-independent":
		mode = nat.MappingEndpointIndependent
	default:
		return nat.Config{}, fmt.Errorf("nat.mode: unsupported mode %q", cfg.NAT.Mode)
	}
	out := nat.Config{
		Enabled:        cfg.NAT.Enabled,
		Mode:           mode,
		PortMin:        cfg.NAT.PortMin,
		PortMax:        cfg.NAT.PortMax,
		Hairpin:        cfg.NAT.Hairpin,
		InterfaceAddrs: make(map[int]netip.Addr, len(cfg.Ifaces)),
	}
	// An omitted iface is documented as "matches every interface". Map it to
	// nat.AnyInterface instead of Go's zero-value lookup, which silently bound
	// the rule to interface index 0.
	resolveIface := func(field, name string) (int, error) {
		name = strings.TrimSpace(name)
		if name == "" {
			return nat.AnyInterface, nil
		}
		if v, ok := idx[name]; ok {
			return v, nil
		}
		return 0, fmt.Errorf("%s: unknown interface %q", field, name)
	}
	for i, rule := range cfg.NAT.SNAT {
		src, err := netip.ParsePrefix(strings.TrimSpace(rule.Source))
		if err != nil {
			return nat.Config{}, fmt.Errorf("nat.snat[%d].source %q: %w", i, rule.Source, err)
		}
		outIf, err := resolveIface(fmt.Sprintf("nat.snat[%d].iface", i), rule.Iface)
		if err != nil {
			return nat.Config{}, err
		}
		r := nat.SNATRule{OutIf: outIf, Source: src}
		if strings.TrimSpace(rule.To) != "" {
			to, err := netip.ParseAddr(strings.TrimSpace(rule.To))
			if err != nil {
				return nat.Config{}, fmt.Errorf("nat.snat[%d].to %q: %w", i, rule.To, err)
			}
			r.To = to
		}
		out.SNAT = append(out.SNAT, r)
	}
	for i, rule := range cfg.NAT.DNAT {
		var proto uint8
		protoName := strings.ToLower(strings.TrimSpace(rule.Proto))
		if protoName == "" {
			protoName = "tcp"
		}
		switch protoName {
		case "tcp":
			proto = 6
		case "udp":
			proto = 17
		default:
			return nat.Config{}, fmt.Errorf("nat.dnat[%d].proto %q: unsupported protocol", i, rule.Proto)
		}
		dest, err := netip.ParseAddrPort(strings.TrimSpace(rule.Dest))
		if err != nil {
			return nat.Config{}, fmt.Errorf("nat.dnat[%d].dest %q: %w", i, rule.Dest, err)
		}
		to, err := netip.ParseAddrPort(strings.TrimSpace(rule.To))
		if err != nil {
			return nat.Config{}, fmt.Errorf("nat.dnat[%d].to %q: %w", i, rule.To, err)
		}
		inIf, err := resolveIface(fmt.Sprintf("nat.dnat[%d].iface", i), rule.Iface)
		if err != nil {
			return nat.Config{}, err
		}
		out.DNAT = append(out.DNAT, nat.DNATRule{
			InIf:    inIf,
			Proto:   proto,
			Dest:    dest,
			To:      to,
			Enabled: rule.Enable,
		})
	}
	for i, iface := range cfg.Ifaces {
		for _, raw := range iface.Addrs {
			p, err := netip.ParsePrefix(strings.TrimSpace(raw))
			if err != nil {
				continue
			}
			if a := p.Addr().Unmap(); a.Is4() {
				out.InterfaceAddrs[i] = a
				break
			}
		}
	}
	return out, nil
}

// writeStatsJSON writes one JSON snapshot line of the runtime counters. A nil
// collector or an encoding failure is reported on stderr without turning a
// clean shutdown into a failure, because the data plane already stopped.
func writeStatsJSON(stdout, stderr io.Writer, collector *stats.Collector) {
	if collector == nil {
		return
	}
	raw, err := collector.Snapshot().JSON()
	if err != nil {
		printError(stderr, fmt.Errorf("stats snapshot: %w", err))
		return
	}
	if _, err := stdout.Write(raw); err != nil {
		printError(stderr, fmt.Errorf("stats snapshot: %w", err))
	}
}

func daemonUDPEcho(ep udp.Endpoint) {
	buf := make([]byte, 65535)
	for {
		n, src, err := ep.ReadFrom(buf)
		if err != nil {
			return
		}
		if n < 0 {
			continue
		}
		if _, err := ep.WriteTo(buf[:n], src); err != nil {
			// An unrouteable or closed egress is observable via udp.write.error
			// in the trace; the echo loop keeps serving future datagrams.
			continue
		}
	}
}
