package contracts_test

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/forward"
	"github.com/medivhc/fwdstack/internal/hostpath"
	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/portmap"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tcpterm"
	"github.com/medivhc/fwdstack/internal/tcpterm/gvisor"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/udp"
)

func requireNotImplementedPanic(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("%s did not panic", name)
		}
		err, ok := r.(error)
		if !ok || !errors.Is(err, errs.ErrNotImplemented) {
			t.Fatalf("%s panic = %v (%T), want ErrNotImplemented", name, r, r)
		}
	}()
	fn()
}

func natConfigFromConfig(t *testing.T, cfg config.Config) nat.Config {
	t.Helper()
	mode := nat.MappingEndpointDependent
	switch cfg.NAT.Mode {
	case "endpoint-dependent":
	case "endpoint-independent":
		mode = nat.MappingEndpointIndependent
	default:
		t.Fatalf("config NAT mode %q has no nat.MappingMode mapping", cfg.NAT.Mode)
	}
	idx := testIfIndex(cfg)
	out := nat.Config{
		Enabled: cfg.NAT.Enabled,
		Mode:    mode,
		PortMin: cfg.NAT.PortMin,
		PortMax: cfg.NAT.PortMax,
		Hairpin: cfg.NAT.Hairpin,
	}
	ifaceIndex := func(name string) int {
		if name == "" {
			return nat.AnyInterface
		}
		return idx[name]
	}
	for i, rule := range cfg.NAT.SNAT {
		src, err := netip.ParsePrefix(rule.Source)
		if err != nil {
			t.Fatalf("nat.snat[%d].source %q: %v", i, rule.Source, err)
		}
		outRule := nat.SNATRule{OutIf: ifaceIndex(rule.Iface), Source: src}
		if rule.To != "" {
			to, err := netip.ParseAddr(rule.To)
			if err != nil {
				t.Fatalf("nat.snat[%d].to %q: %v", i, rule.To, err)
			}
			outRule.To = to
		}
		out.SNAT = append(out.SNAT, outRule)
	}
	for i, rule := range cfg.NAT.DNAT {
		proto := uint8(6)
		switch rule.Proto {
		case "tcp":
		case "udp":
			proto = 17
		default:
			t.Fatalf("nat.dnat[%d].proto %q has no transport number mapping", i, rule.Proto)
		}
		dest, err := netip.ParseAddrPort(rule.Dest)
		if err != nil {
			t.Fatalf("nat.dnat[%d].dest %q: %v", i, rule.Dest, err)
		}
		to, err := netip.ParseAddrPort(rule.To)
		if err != nil {
			t.Fatalf("nat.dnat[%d].to %q: %v", i, rule.To, err)
		}
		out.DNAT = append(out.DNAT, nat.DNATRule{
			InIf:    ifaceIndex(rule.Iface),
			Proto:   proto,
			Dest:    dest,
			To:      to,
			Enabled: rule.Enable,
		})
	}
	return out
}

// TestContractConfigConntrackNATBoundary fixes the config -> conntrack/NAT
// boundary. Config-validated values must map onto the typed rule structs; the
// tuple helpers keep their bidirectional semantics; conntrack is a working
// table (create/lookup/update/delete/GC/stats/close and TCP state transitions)
// while NAT rewrite remains an explicit ErrNotImplemented stub until P67's NAT
// implementation lands.
func TestContractConfigConntrackNATBoundary(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
  - name: tun1
    addrs: [203.0.113.1/24]
conntrack:
  max_entries: 4096
  buckets: 64
  gc_interval: 2s
  tcp_loose: false
  tcp_liberal: true
  established_timeout: 1h
nat:
  enabled: true
  mode: " Endpoint-Independent "
  port_min: 20000
  port_max: 21000
  hairpin: true
  snat:
    - iface: tun1
      source: 10.0.0.0/24
      to: 203.0.113.1
  dnat:
    - iface: tun1
      proto: " TCP "
      dest: 203.0.113.1:8080
      to: 10.0.0.2:80
      enabled: true
`
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if cfg.NAT.Mode != "endpoint-independent" || cfg.NAT.DNAT[0].Proto != "tcp" {
		t.Fatalf("NAT normalization = mode %q dnat proto %q, want endpoint-independent / tcp",
			cfg.NAT.Mode, cfg.NAT.DNAT[0].Proto)
	}

	ctCfg := conntrack.Config{
		MaxEntries:         cfg.Conntrack.MaxEntries,
		Buckets:            cfg.Conntrack.Buckets,
		GCInterval:         cfg.Conntrack.GCInterval,
		TCPLoose:           cfg.Conntrack.TCPLoose,
		TCPLiberal:         cfg.Conntrack.TCPLiberal,
		EstablishedTimeout: cfg.Conntrack.EstablishedTimeout,
	}
	if ctCfg.MaxEntries != 4096 || ctCfg.Buckets != 64 || ctCfg.GCInterval != 2*time.Second ||
		ctCfg.TCPLoose || !ctCfg.TCPLiberal || ctCfg.EstablishedTimeout != time.Hour {
		t.Fatalf("mapped conntrack.Config = %+v", ctCfg)
	}
	natCfg := natConfigFromConfig(t, cfg)
	if !natCfg.Enabled || natCfg.Mode != nat.MappingEndpointIndependent ||
		natCfg.PortMin != 20000 || natCfg.PortMax != 21000 || !natCfg.Hairpin {
		t.Fatalf("mapped nat.Config = %+v", natCfg)
	}
	if len(natCfg.SNAT) != 1 || natCfg.SNAT[0].OutIf != 2 || natCfg.SNAT[0].Source.String() != "10.0.0.0/24" ||
		natCfg.SNAT[0].To.String() != "203.0.113.1" {
		t.Fatalf("mapped SNAT = %+v", natCfg.SNAT)
	}
	if len(natCfg.DNAT) != 1 || natCfg.DNAT[0].InIf != 2 || natCfg.DNAT[0].Proto != 6 ||
		natCfg.DNAT[0].Dest.String() != "203.0.113.1:8080" || natCfg.DNAT[0].To.String() != "10.0.0.2:80" ||
		!natCfg.DNAT[0].Enabled {
		t.Fatalf("mapped DNAT = %+v", natCfg.DNAT)
	}

	clk := clock.NewVirtualClock(100)
	ct := conntrack.New(ctCfg, clk)
	if ct == nil {
		t.Fatal("conntrack.New returned nil table")
	}
	tuple := conntrack.Tuple{
		Src:   mustAddr(t, "10.0.0.2"),
		Dst:   mustAddr(t, "203.0.113.1"),
		SPort: 40000,
		DPort: 8080,
		Proto: protoTCP,
		Zone:  3,
	}
	rev := tuple.Reverse()
	if rev.Src != tuple.Dst || rev.Dst != tuple.Src || rev.SPort != tuple.DPort ||
		rev.DPort != tuple.SPort || rev.Proto != tuple.Proto || rev.Zone != tuple.Zone {
		t.Fatalf("Tuple.Reverse = %+v, want reverse of %+v", rev, tuple)
	}
	if tuple.IsZero() || !(conntrack.Tuple{}).IsZero() {
		t.Fatal("Tuple.IsZero does not distinguish zero and populated tuples")
	}

	entry := &conntrack.Entry{Orig: tuple, Reply: rev, KeyOrig: tuple, KeyReply: rev, Proto: protoTCP, Zone: tuple.Zone}
	if err := ct.Create(entry, 100); err != nil {
		t.Fatalf("conntrack.Table.Create = %v, want nil", err)
	}
	if err := ct.Create(entry, 100); err != nil {
		t.Fatalf("conntrack.Table.Create idempotent = %v, want nil", err)
	}
	got, ok := ct.Lookup(tuple)
	if !ok || got != entry {
		t.Fatalf("conntrack.Table.Lookup = %v, %v, want inserted entry", got, ok)
	}
	if got, ok := ct.Lookup(rev); !ok || got != entry {
		t.Fatalf("conntrack.Table.Lookup(reverse) = %v, %v, want inserted entry", got, ok)
	}
	if v := ct.Update(entry, conntrack.DirOrig, conntrack.L4Info{TCPFlags: 0x02}, 101); v != conntrack.Accept {
		t.Fatalf("conntrack.Table.Update(SYN) = %v, want Accept", v)
	}
	if st := ct.Stats(); st.Entries != 1 || st.Inserts != 1 || st.LookupHit != 2 {
		t.Fatalf("conntrack.Stats = %+v", st)
	}
	if n := ct.GC(101 + int64(time.Minute)); n != 0 {
		t.Fatalf("conntrack.Table.GC live SYN = %d, want 0", n)
	}
	if n := ct.GC(101 + int64(2*time.Minute) + 1); n != 1 {
		t.Fatalf("conntrack.Table.GC expired SYN = %d, want 1", n)
	}
	if got, ok := ct.Lookup(tuple); ok {
		t.Fatalf("conntrack.Table.Lookup after Delete = %v, want miss", got)
	}
	ct.Close()
	ct.Close()

	n := nat.New(natCfg, clk)
	if n == nil {
		t.Fatal("nat.New returned nil translator")
	}
	if got := n.Stats(); got != (nat.Stats{}) {
		t.Fatalf("fresh NAT Stats = %+v, want zero snapshot", got)
	}
	if err := nat.RewriteForward(nil, nil, nil); !errors.Is(err, nat.ErrInvalid) {
		t.Fatalf("nat.RewriteForward(nil) = %v, want nat.ErrInvalid", err)
	}
	if err := nat.RewriteReply(nil, nil, nil); !errors.Is(err, nat.ErrInvalid) {
		t.Fatalf("nat.RewriteReply(nil) = %v, want nat.ErrInvalid", err)
	}
	natEntry := &conntrack.Entry{Orig: tuple, Reply: rev, KeyOrig: tuple, KeyReply: rev, Proto: protoTCP, Zone: tuple.Zone}
	if !n.ApplyDNAT(natEntry, 2) {
		t.Fatal("config-derived DNAT rule did not match")
	}
	if !natEntry.NAT.DstSet || natEntry.NAT.DstXlate.String() != "10.0.0.2:80" {
		t.Fatalf("DNAT NATInfo = %+v", natEntry.NAT)
	}
	if err := n.ApplySNAT(natEntry, 2); err != nil {
		t.Fatalf("ApplySNAT: %v", err)
	}
	if !natEntry.NAT.SrcSet || natEntry.NAT.SrcXlate.Addr().String() != "203.0.113.1" {
		t.Fatalf("SNAT NATInfo = %+v", natEntry.NAT)
	}
	port := natEntry.NAT.SrcXlate.Port()
	if port < natCfg.PortMin || port > natCfg.PortMax {
		t.Fatalf("SNAT port %d outside configured range [%d, %d]", port, natCfg.PortMin, natCfg.PortMax)
	}
	wantReply := conntrack.Tuple{Src: mustAddr(t, "10.0.0.2"), Dst: mustAddr(t, "203.0.113.1"), SPort: 80, DPort: port, Proto: protoTCP, Zone: 3}
	if natEntry.KeyReply != wantReply {
		t.Fatalf("NAT KeyReply = %+v, want %+v", natEntry.KeyReply, wantReply)
	}
	if got := n.Stats(); got.DNATAllocs != 1 || got.SNATAllocs != 1 {
		t.Fatalf("NAT Stats = %+v, want 1 DNAT and 1 SNAT allocation", got)
	}
	n.Release(natEntry)
}

func portMapSpecFromConfig(t *testing.T, pm config.PortMapConfig) portmap.Spec {
	t.Helper()
	dir := portmap.LocalForward
	switch pm.Direction {
	case "L":
	case "R":
		dir = portmap.RemoteForward
	default:
		t.Fatalf("port_map direction %q has no portmap.Direction mapping", pm.Direction)
	}
	bind, err := netip.ParseAddrPort(pm.Bind)
	if err != nil {
		t.Fatalf("port_map bind %q: %v", pm.Bind, err)
	}
	return portmap.Spec{
		ID:          pm.ID,
		Direction:   dir,
		Proto:       pm.Proto,
		Bind:        bind,
		Target:      pm.Target,
		IdleTimeout: pm.IdleTimeout,
		MaxConns:    pm.MaxConns,
		Enabled:     pm.Enabled,
	}
}

// TestContractConfigTCPAndPortMapAdapters fixes the config -> TCP
// termination/port mapping adapter boundary. The in-tree native stack accepts
// config-derived limits and is constructible; P68 makes the port mapping
// manager reconcile local listeners and report status instead of returning
// ErrNotImplemented. The gVisor adapter remains an explicit stub.
func TestContractConfigTCPAndPortMapAdaptersStayExplicitStubs(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
tcp:
  max_conns: 2048
  recv_buffer: 524288
  send_buffer: 1048576
  congestion: " Reno "
  idle_timeout: 3m
  shutdown_grace: 2s
  max_conns_per_listener: 512
  conn_rate: 50
  conn_burst: 75
port_map:
  - id: web
    direction: l
    proto: " TCP "
    bind: 127.0.0.1:8080
    target: 10.0.0.2:80
    idle_timeout: 30s
    max_conns: 64
    enabled: true
  - id: ssh
    direction: R
    bind: 0.0.0.0:9000
    target: 127.0.0.1:22
    enabled: false
`
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if cfg.TCP.Congestion != "reno" || cfg.TCP.ConnBurst != 75 {
		t.Fatalf("TCP normalization = %+v", cfg.TCP)
	}
	if len(cfg.PortMap) != 2 || cfg.PortMap[0].Direction != "L" || cfg.PortMap[0].Proto != "tcp" ||
		cfg.PortMap[1].Direction != "R" || cfg.PortMap[1].Proto != "tcp" {
		t.Fatalf("port_map normalization = %+v", cfg.PortMap)
	}

	def := config.Default().TCP
	nativeDef := native.DefaultConfig()
	if def.MaxConns != nativeDef.MaxConns || def.RecvBuffer != nativeDef.RecvBuffer ||
		def.SendBuffer != nativeDef.SendBuffer || def.IdleTimeout != nativeDef.IdleTimeout ||
		def.ShutdownGrace != nativeDef.ShutdownGrace {
		t.Fatalf("config TCP defaults %+v disagree with native.DefaultConfig %+v", def, nativeDef)
	}

	clk := clock.NewVirtualClock(1_000)
	nativeCfg := native.DefaultConfig()
	nativeCfg.MaxConns = cfg.TCP.MaxConns
	nativeCfg.RecvBuffer = cfg.TCP.RecvBuffer
	nativeCfg.SendBuffer = cfg.TCP.SendBuffer
	nativeCfg.IdleTimeout = cfg.TCP.IdleTimeout
	nativeCfg.ShutdownGrace = cfg.TCP.ShutdownGrace
	nativeCfg.MaxConnsPerListener = cfg.TCP.MaxConnsPerListener
	nativeCfg.ConnRate = cfg.TCP.ConnRate
	nativeCfg.ConnBurst = cfg.TCP.ConnBurst
	nativeCfg.TickInterval = time.Hour
	nativeCfg.Now = clk.Now
	var isn uint32 = 1000
	nativeCfg.ISN = func() uint32 { return isn }

	eng, err := native.New(nativeCfg)
	if err != nil {
		t.Fatalf("native.New(config-derived): %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	defer func() {
		if err := eng.Close(ctx); err != nil {
			t.Errorf("native.Engine.Close: %v", err)
		}
	}()
	if got := eng.Stats(); got != (tcpterm.Stats{}) {
		t.Fatalf("fresh native Stats = %+v, want zero", got)
	}
	if eng.Match(tcpterm.Tuple{
		Src:   mustAddrPort(t, "198.51.100.2:40000"),
		Dst:   mustAddrPort(t, "10.0.0.2:80"),
		Proto: protoTCP,
	}) {
		t.Fatal("empty native engine matched an unregistered TCP tuple")
	}

	gvisorCfg := gvisor.Config{
		MaxConns:   cfg.TCP.MaxConns,
		RecvBuffer: cfg.TCP.RecvBuffer,
		SendBuffer: cfg.TCP.SendBuffer,
		Congestion: cfg.TCP.Congestion,
	}
	if gvisorCfg.Congestion != "reno" {
		t.Fatalf("mapped gvisor.Config = %+v", gvisorCfg)
	}
	if _, err := gvisor.New(gvisorCfg); !errors.Is(err, errs.ErrNotImplemented) {
		t.Fatalf("gvisor.New = %v, want ErrNotImplemented", err)
	}

	specs := make([]portmap.Spec, 0, len(cfg.PortMap))
	for i, pm := range cfg.PortMap {
		specs = append(specs, portMapSpecFromConfig(t, pm))
		if i == 0 {
			spec := specs[0]
			if spec.ID != "web" || spec.Direction != portmap.LocalForward || spec.Proto != "tcp" ||
				spec.Bind.String() != "127.0.0.1:8080" || spec.Target != "10.0.0.2:80" ||
				spec.IdleTimeout != 30*time.Second || spec.MaxConns != 64 || !spec.Enabled {
				t.Fatalf("mapped -L spec = %+v", spec)
			}
		}
	}
	spec2 := specs[1]
	if spec2.ID != "ssh" || spec2.Direction != portmap.RemoteForward || spec2.Proto != "tcp" ||
		spec2.Bind.String() != "0.0.0.0:9000" || spec2.Target != "127.0.0.1:22" ||
		spec2.IdleTimeout != 0 || spec2.MaxConns != 0 || spec2.Enabled {
		t.Fatalf("mapped -R spec = %+v", spec2)
	}

	mgr := portmap.NewManager(cfg, eng, nil, nil)
	if mgr == nil {
		t.Fatal("portmap.NewManager returned nil manager")
	}
	if err := mgr.Apply(ctx, specs); err != nil {
		t.Fatalf("portmap.Manager.Apply = %v, want nil", err)
	}
	status := mgr.Status()
	if len(status) != 2 {
		t.Fatalf("portmap.Manager.Status = %+v, want 2 mappings", status)
	}
	if status[0].Spec.ID != "ssh" || status[0].Listening || status[1].Spec.ID != "web" || !status[1].Listening {
		t.Fatalf("portmap status = %+v, want disabled ssh and listening web", status)
	}
	if stats := mgr.Stats(); stats.Accepts != 0 || stats.Active != 0 || stats.Errors != 0 {
		t.Fatalf("fresh portmap stats = %+v, want zero traffic", stats)
	}
	if err := mgr.Close(ctx); err != nil {
		t.Fatalf("portmap.Manager.Close = %v, want nil", err)
	}
	for _, st := range mgr.Status() {
		if st.Listening {
			t.Fatalf("status after Close still listening: %+v", st)
		}
	}
	if err := mgr.Apply(ctx, specs); !errors.Is(err, portmap.ErrClosed) {
		t.Fatalf("Apply after Close = %v, want ErrClosed", err)
	}
}

// TestContractForwardAssemblyAndQueueStatsBoundary fixes the daemon assembly
// boundary: config queues feed the FIFO registry and a stats collector snapshot
// end-to-end, and forward.New accepts the assembled runtime dependencies while
// the real engine exposes lifecycle, ingest and snapshot entry points.
func TestContractForwardAssemblyAndQueueStatsBoundary(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    addrs: [10.0.0.1/24]
  - name: tun1
    addrs: [203.0.113.1/24]
queues:
  - iface: 0
    kind: fifo
    limit: 2
  - iface: 1
    kind: fifo
`
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if len(cfg.Queues) != 2 || cfg.Queues[0].Limit != 2 || cfg.Queues[1].Limit != config.DefaultQueueLimit {
		t.Fatalf("parsed queues = %+v", cfg.Queues)
	}

	clk := clock.NewVirtualClock(1_000)
	pool := pkt.NewPool(2048)
	eng, err := native.New(native.Config{
		MaxConns:     cfg.TCP.MaxConns,
		TickInterval: time.Hour,
		Now:          clk.Now,
	})
	if err != nil {
		t.Fatalf("native.New: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	defer func() {
		if err := eng.Close(ctx); err != nil {
			t.Errorf("native.Engine.Close: %v", err)
		}
	}()

	udpMux := udp.NewMux(udp.Config{MaxEndpoints: 8}, nil)
	defer func() {
		if err := udpMux.Close(); err != nil {
			t.Errorf("udp.Mux.Close: %v", err)
		}
	}()

	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}
	collector := stats.NewCollector()
	queues := make([]queue.Discipline, 0, len(cfg.Queues))
	for i, qc := range cfg.Queues {
		q, err := reg.New(queue.Config{Kind: qc.Kind, Limit: qc.Limit, Pool: pool})
		if err != nil {
			t.Fatalf("registry New(queues[%d] = %+v): %v", i, qc, err)
		}
		queues = append(queues, q)
		collector.SetQueue(qc.Iface, q)
	}
	defer func() {
		for _, q := range queues {
			if err := q.Close(); err != nil {
				t.Errorf("queue.Close: %v", err)
			}
		}
	}()

	natT := nat.New(nat.Config{Enabled: true}, clk)
	collector.SetNAT(natT)
	collector.SetTCPTerm(eng)

	// Conntrack remains an explicit stub in P52, so the collected snapshot
	// boundary is exercised without wiring the stub into the stats collector.
	fwd, err := forward.New(cfg, forward.Dependencies{
		Clock:    clk,
		Pool:     pool,
		NAT:      natT,
		Routes:   route.New(),
		HostPath: hostpath.New(),
		ICMP:     icmp.NewHandler(icmp.Config{Now: clk.Now}, nil),
		UDP:      udpMux,
		TCPTerm:  eng,
		Queues:   reg,
		Stats:    collector,
	})
	if err != nil {
		t.Fatalf("forward.New: %v", err)
	}
	if fwd == nil {
		t.Fatal("forward.New returned nil engine")
	}

	q0 := queues[0]
	enqueue := func(payload string) queue.Result {
		t.Helper()
		b := pool.Get()
		copy(b.B, payload)
		b.Len = len(payload)
		return q0.Enqueue(b, 0)
	}
	if got := enqueue("aa"); got != queue.ResultQueued {
		t.Fatalf("Enqueue aa = %v, want ResultQueued", got)
	}
	if got := enqueue("bbb"); got != queue.ResultQueued {
		t.Fatalf("Enqueue bbb = %v, want ResultQueued", got)
	}
	if got := enqueue("cccc"); got != queue.ResultDropped {
		t.Fatalf("Enqueue cccc beyond configured limit = %v, want ResultDropped", got)
	}

	snap := collector.Snapshot()
	st := snap.Queues[0]
	if st.Packets != 2 || st.Bytes != 5 || st.Drops != 1 || st.BacklogPackets != 2 ||
		st.BacklogBytes != 5 || st.Reason["queue_full"] != 1 {
		t.Fatalf("config->FIFO->stats snapshot = %+v", st)
	}
	if snap.Uptime < 0 {
		t.Fatalf("collector uptime = %v, want >= 0", snap.Uptime)
	}
	snap.Queues[0].Reason["queue_full"] = 99
	if got := collector.Snapshot().Queues[0].Reason["queue_full"]; got != 1 {
		t.Fatalf("snapshot Reason mutation leaked into collector: %d", got)
	}

	out := q0.Dequeue(0)
	if out == nil || string(out.Bytes()) != "aa" {
		t.Fatalf("Dequeue = %v, want payload aa", out)
	}
	pool.Put(out)
	if got := collector.Snapshot().Queues[0].BacklogPackets; got != 1 {
		t.Fatalf("BacklogPackets after Dequeue = %d, want 1", got)
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	cancelRun()
	if err := fwd.Run(runCtx); err != nil {
		t.Fatalf("forward.Engine.Run = %v, want nil", err)
	}
	if err := fwd.AddInterface(forward.Interface{ID: 0, Name: "tun0"}); !errors.Is(err, forward.ErrInvalidInterface) {
		t.Fatalf("forward.Engine.AddInterface = %v, want ErrInvalidInterface", err)
	}
	if err := fwd.RemoveInterface(99); err != nil {
		t.Fatalf("forward.Engine.RemoveInterface(missing) = %v, want nil", err)
	}
	if v := fwd.Ingest(0, nil, 0); v != forward.VerdictDrop {
		t.Fatalf("forward.Engine.Ingest(nil) = %v, want VerdictDrop", v)
	}
	if snap := fwd.Snapshot(); snap.Queues[0].Packets != 2 || snap.Queues[0].BacklogPackets != 1 {
		t.Fatalf("forward.Engine.Snapshot queues = %+v", snap.Queues)
	}
	if err := fwd.Close(ctx); err != nil {
		t.Fatalf("forward.Engine.Close = %v, want nil", err)
	}
}
