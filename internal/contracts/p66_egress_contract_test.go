package contracts_test

// P66 cross-package egress contract.
//
// P66 changed two observable engine behaviours: the egress owner now batches
// DequeueBatch/Write when the device advertises BatchSize()>1, and a failed or
// short device write is counted as DropWriteError ("write_error") instead of
// being silently discarded or mislabelled queue_full. This contract drives the
// real config.Parse -> fifo.Register -> forward.Engine.Run path (not the
// synchronous Send shortcut) and fixes:
//
//   - a batching device receives a whole queued backlog in one Write call,
//     in packet order, with counters that still add up;
//   - a failing device produces one forward.drop(reason="write_error") per
//     unwritten packet, no queue_full, and a balanced pool;
//   - the assembled stats collector reports the same packets/bytes the device
//     observed, so the new CLI -stats-json path has a trustworthy source.

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/forward"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/trace"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// batchContractDevice is a batching tunio.Device that records each Write call's
// packet count and optionally fails or blocks on the first write.
type batchContractDevice struct {
	name  string
	size  int
	err   error
	short int
	// gate, when non-nil, blocks the first Write call until the test closes
	// firstWriteDone. It lets a test accumulate packets in the egress channel
	// while a write is in flight, which is the situation batching exists for.
	gate           chan struct{}
	firstWriteDone chan struct{}

	mu        sync.Mutex
	batches   []int
	packets   [][]byte
	closed    chan struct{}
	started   chan struct{}
	once      sync.Once
	startOnce sync.Once
	gateOnce  sync.Once
	writeCall int
}

func newBatchContractDevice(name string, size int) *batchContractDevice {
	return &batchContractDevice{
		name:    name,
		size:    size,
		closed:  make(chan struct{}),
		started: make(chan struct{}),
	}
}

// waitRunning blocks until the engine's read loop has entered this device,
// which can only happen after Run set running=true. Without it a test could
// call Ingest before Run starts and take the synchronous write path instead of
// the egress owner.
func (d *batchContractDevice) waitRunning(t *testing.T) {
	t.Helper()
	select {
	case <-d.started:
	case <-time.After(3 * time.Second):
		t.Fatal("engine never started its read loop on the egress device")
	}
}

func (d *batchContractDevice) Read([][]byte, []int, int) (int, error) {
	d.startOnce.Do(func() { close(d.started) })
	select {
	case <-d.closed:
		return 0, nil
	case <-time.After(time.Millisecond):
		return 0, nil
	}
}

func (d *batchContractDevice) Write(bufs [][]byte, offset int) (int, error) {
	if d.gate != nil {
		d.gateOnce.Do(func() { close(d.gate) })
		<-d.firstWriteDone
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.writeCall++
	d.batches = append(d.batches, len(bufs))
	for _, raw := range bufs {
		d.packets = append(d.packets, append([]byte(nil), raw[offset:]...))
	}
	if d.err != nil {
		return 0, d.err
	}
	if d.short > 0 && d.short < len(bufs) {
		return d.short, nil
	}
	return len(bufs), nil
}

func (d *batchContractDevice) MTU() (int, error)          { return config.DefaultMTU, nil }
func (d *batchContractDevice) Name() (string, error)      { return d.name, nil }
func (d *batchContractDevice) Events() <-chan tunio.Event { return nil }
func (d *batchContractDevice) BatchSize() int             { return d.size }
func (d *batchContractDevice) Close() error {
	d.once.Do(func() { close(d.closed) })
	return nil
}

func (d *batchContractDevice) stats() (batches []int, packets [][]byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([][]byte, len(d.packets))
	for i := range d.packets {
		out[i] = append([]byte(nil), d.packets[i]...)
	}
	return append([]int(nil), d.batches...), out
}

// p66Doc is the shared two-interface configuration with a small FIFO on the
// egress link so the queue path (not direct write) is exercised.
const p66Doc = `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: [10.0.0.1/24]
    forward: true
  - name: tun1
    mtu: 1500
    addrs: [10.0.1.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
  - dst: 10.0.1.0/24
    iface: tun1
queues:
  - iface: 1
    kind: fifo
    limit: 16
`

// p66Engine assembles a running engine from p66Doc with the given egress
// device, a virtual clock, a stats collector and an in-memory tracer.
func p66Engine(t *testing.T, egress *batchContractDevice) (*forward.Engine, *pkt.Pool, *stats.Collector, *trace.Tracer) {
	t.Helper()
	cfg, err := config.Parse([]byte(p66Doc))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != "fifo" {
		t.Fatalf("parsed queues = %+v", cfg.Queues)
	}
	pool := pkt.NewPool(65535)
	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}
	q, err := reg.New(queue.Config{Kind: cfg.Queues[0].Kind, Limit: cfg.Queues[0].Limit, Pool: pool})
	if err != nil {
		t.Fatalf("registry.New: %v", err)
	}
	if _, ok := q.(queue.BatchDequeuer); !ok {
		t.Fatal("fifo from the registry does not implement queue.BatchDequeuer")
	}
	routes := route.New()
	for i, rc := range cfg.Routes {
		dst, perr := netip.ParsePrefix(rc.Dst)
		if perr != nil {
			t.Fatalf("route %d dst: %v", i, perr)
		}
		ifIndex := 0
		if rc.Iface == "tun1" {
			ifIndex = 1
		}
		if err := routes.Add(route.Route{Dst: dst, IfIndex: ifIndex}); err != nil {
			t.Fatalf("route %d: %v", i, err)
		}
	}
	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	collector := stats.NewCollector()
	eng, err := forward.New(cfg, forward.Dependencies{
		Routes: routes,
		Pool:   pool,
		Clock:  clock.NewVirtualClock(1000),
		Stats:  collector,
		Trace:  tr,
	})
	if err != nil {
		t.Fatalf("forward.New: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close(context.Background()) })
	for i, ic := range cfg.Ifaces {
		dev := tunio.Device(newBatchContractDevice(ic.Name, 1))
		if i == 1 {
			dev = egress
		}
		iface := forward.Interface{ID: i, Name: ic.Name, Device: dev, MTU: ic.MTU, Forward: ic.Forward}
		if i == 1 {
			iface.Queue = q
		}
		if err := eng.AddInterface(iface); err != nil {
			t.Fatalf("AddInterface %d: %v", i, err)
		}
	}
	return eng, pool, collector, tr
}

// TestContractEgressBatchedRunWritesOneBatchPerDrain pins the Run-path batching
// contract. The first Write is held open so the remaining packets pile up in the
// egress channel; once it is released, the egress owner must coalesce everything
// already queued into a single device batch instead of one Write per packet.
func TestContractEgressBatchedRunWritesOneBatchPerDrain(t *testing.T) {
	egress := newBatchContractDevice("tun1", 8)
	egress.gate = make(chan struct{})
	egress.firstWriteDone = make(chan struct{})
	eng, pool, collector, _ := p66Engine(t, egress)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx) }()
	egress.waitRunning(t)

	payloads := []string{"r01", "r02", "r03", "r04", "r05", "r06"}
	// First packet alone: the egress owner picks it up and blocks in Write.
	buf := p60PooledUDP(t, pool, 40000, 5353, payloads[0], 0, 0)
	if v := eng.Ingest(0, buf, 0); v != forward.VerdictForward {
		t.Fatalf("Ingest[0] verdict = %v, want VerdictForward", v)
	}
	select {
	case <-egress.gate:
	case <-time.After(3 * time.Second):
		t.Fatal("egress owner never started the first Write")
	}
	// With the writer blocked, the rest accumulate in egressCh.
	for i, payload := range payloads[1:] {
		b := p60PooledUDP(t, pool, uint16(40001+i), 5353, payload, 0, 0)
		if v := eng.Ingest(0, b, 0); v != forward.VerdictForward {
			t.Fatalf("Ingest[%d] verdict = %v, want VerdictForward", i+1, v)
		}
	}
	close(egress.firstWriteDone)

	deadline := time.Now().Add(3 * time.Second)
	for {
		_, packets := egress.stats()
		if len(packets) == len(payloads) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("device received %d packets, want %d", len(packets), len(payloads))
		}
		time.Sleep(5 * time.Millisecond)
	}

	batches, packets := egress.stats()
	if len(batches) >= len(payloads) {
		t.Fatalf("Write calls = %d (%v), want fewer than %d packets", len(batches), batches, len(payloads))
	}
	// Everything queued behind the blocked write must leave in one batch.
	maxBatch := 0
	for _, n := range batches {
		if n > maxBatch {
			maxBatch = n
		}
	}
	if maxBatch != len(payloads)-1 {
		t.Fatalf("largest batch = %d (%v), want %d coalesced packets", maxBatch, batches, len(payloads)-1)
	}
	// Payload order must survive batching.
	for i, payload := range payloads {
		info, err := ip.Parse(packets[i])
		if err != nil {
			t.Fatalf("parse written packet %d: %v", i, err)
		}
		if got := string(packets[i][info.L4Off+8 : info.L4Off+info.L4Len]); got != payload {
			t.Fatalf("packet %d payload = %q, want %q", i, got, payload)
		}
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}

	snap := collector.Snapshot()
	if snap.Global.Packets != uint64(len(payloads)) {
		t.Fatalf("collector packets = %d, want %d", snap.Global.Packets, len(payloads))
	}
	if snap.Global.Drops != 0 {
		t.Fatalf("collector drops = %d, want 0", snap.Global.Drops)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

// TestContractEgressWriteErrorTraceAndStats pins the failure attribution on the
// Run path: a failing device must produce one forward.drop(reason="write_error")
// per unwritten packet, no queue_full drops, and no buffer leak.
func TestContractEgressWriteErrorTraceAndStats(t *testing.T) {
	egress := newBatchContractDevice("tun1", 4)
	egress.err = errors.New("link down")
	eng, pool, collector, tr := p66Engine(t, egress)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx) }()
	egress.waitRunning(t)

	const packets = 3
	for i := 0; i < packets; i++ {
		buf := p60PooledUDP(t, pool, uint16(40000+i), 5353, "bad", 0, 0)
		if v := eng.Ingest(0, buf, 0); v != forward.VerdictForward {
			t.Fatalf("Ingest[%d] verdict = %v, want VerdictForward", i, v)
		}
	}

	// Poll the device, not the collector: queue.Stats is single-owner and must
	// not be read while the egress owner is enqueuing. The collector is read
	// after Run returns, when every goroutine has stopped.
	deadline := time.Now().Add(3 * time.Second)
	for {
		if batches, _ := egress.stats(); len(batches) >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("device never received the failing write")
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}

	snap := collector.Snapshot()
	if snap.Global.Drops != packets {
		t.Fatalf("global drops = %d, want %d", snap.Global.Drops, packets)
	}
	if snap.Ifaces[1].Counters.Drops != packets {
		t.Fatalf("iface 1 drops = %d, want %d", snap.Ifaces[1].Counters.Drops, packets)
	}
	// The queue never overflowed; a write failure must not be labelled
	// queue_full.
	if got := snap.Queues[1].Reason["queue_full"]; got != 0 {
		t.Fatalf("queue_full = %d, want 0", got)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}

	reasons := map[string]int{}
	for _, ev := range tr.Snapshot() {
		if ev.Name != "forward.drop" {
			continue
		}
		reasons[fmtString(ev.KV["reason"])]++
	}
	if reasons["write_error"] != packets {
		t.Fatalf("forward.drop reasons = %v, want write_error=%d", reasons, packets)
	}
	if reasons["queue_full"] != 0 {
		t.Fatalf("forward.drop reasons = %v, must not contain queue_full", reasons)
	}
}

// TestContractEgressShortWriteCountsOnlyRejected pins that a short batch write
// attributes drops to the packets the device did not accept, and only those.
//
// The first Write is held open with one packet so the shape of the second batch
// is deterministic: three packets pile up behind it, leave together in one
// Write, and the device accepts exactly one of them, so exactly two drops are
// recorded and the accepted packet is not counted as dropped.
func TestContractEgressShortWriteCountsOnlyRejected(t *testing.T) {
	egress := newBatchContractDevice("tun1", 4)
	egress.short = 1
	egress.gate = make(chan struct{})
	egress.firstWriteDone = make(chan struct{})
	eng, pool, collector, _ := p66Engine(t, egress)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx) }()
	egress.waitRunning(t)

	// One packet alone: the egress owner takes it and blocks inside Write.
	buf := p60PooledUDP(t, pool, 40000, 5353, "shrt", 0, 0)
	if v := eng.Ingest(0, buf, 0); v != forward.VerdictForward {
		t.Fatalf("Ingest[0] verdict = %v, want VerdictForward", v)
	}
	select {
	case <-egress.gate:
	case <-time.After(3 * time.Second):
		t.Fatal("egress owner never started the first Write")
	}
	// Three more accumulate in egressCh while that write is blocked.
	for i := 1; i <= 3; i++ {
		b := p60PooledUDP(t, pool, uint16(40000+i), 5353, "shrt", 0, 0)
		if v := eng.Ingest(0, b, 0); v != forward.VerdictForward {
			t.Fatalf("Ingest[%d] verdict = %v, want VerdictForward", i, v)
		}
	}
	close(egress.firstWriteDone)

	deadline := time.Now().Add(3 * time.Second)
	for {
		if batches, _ := egress.stats(); len(batches) >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("device never received the coalesced batch")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done

	if got := collector.Snapshot().Global.Drops; got != 2 {
		t.Fatalf("short-write drops = %d, want exactly 2", got)
	}
	batches, _ := egress.stats()
	// The blocked write held one packet; the coalesced one held three.
	if len(batches) != 2 || batches[0] != 1 || batches[1] != 3 {
		t.Fatalf("Write batches = %v, want [1 3]", batches)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

func p66Port(i int) string {
	switch i {
	case 0:
		return "40000"
	case 1:
		return "40001"
	case 2:
		return "40002"
	case 3:
		return "40003"
	case 4:
		return "40004"
	default:
		return "40005"
	}
}

func fmtString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
