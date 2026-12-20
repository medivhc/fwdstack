package forward

// P66 egress batching and write-failure contracts.
//
// Before P66 the egress owner dequeued and wrote one packet at a time even
// though tunio.Device is batch-oriented and queue.BatchDequeuer exists, and a
// failed or short Device.Write inside Run was discarded without any counter.
// These tests fix both halves: a device that advertises BatchSize()>1 must
// receive several packets per Write, and a failing/short write must be counted
// as DropWriteError ("write_error") instead of disappearing or being reported
// as "queue_full".

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tunio"
)

// batchDevice records the exact batch shape of every Write call so a test can
// prove the egress owner batched rather than writing packet by packet.
type batchDevice struct {
	name string
	size int

	mu      sync.Mutex
	batches [][]int  // packet lengths per Write call
	packets [][]byte // every written packet, in order
	writeN  int
	err     error
	short   int // when >0, Write reports this many packets written
	closed  chan struct{}
	once    sync.Once
}

func newBatchDevice(name string, size int) *batchDevice {
	return &batchDevice{name: name, size: size, closed: make(chan struct{})}
}

func (d *batchDevice) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	select {
	case <-d.closed:
		return 0, nil
	case <-time.After(5 * time.Millisecond):
		return 0, nil
	}
}

func (d *batchDevice) Write(bufs [][]byte, offset int) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.writeN++
	lens := make([]int, 0, len(bufs))
	for _, raw := range bufs {
		p := append([]byte(nil), raw[offset:]...)
		lens = append(lens, len(p))
		d.packets = append(d.packets, p)
	}
	d.batches = append(d.batches, lens)
	if d.err != nil {
		return 0, d.err
	}
	if d.short > 0 && d.short < len(bufs) {
		return d.short, nil
	}
	return len(bufs), nil
}

func (d *batchDevice) MTU() (int, error)          { return config.DefaultMTU, nil }
func (d *batchDevice) Name() (string, error)      { return d.name, nil }
func (d *batchDevice) Events() <-chan tunio.Event { return nil }
func (d *batchDevice) BatchSize() int             { return d.size }
func (d *batchDevice) Close() error {
	d.once.Do(func() { close(d.closed) })
	return nil
}

func (d *batchDevice) snapshot() (batches [][]int, packets int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([][]int, len(d.batches))
	for i := range d.batches {
		out[i] = append([]int(nil), d.batches[i]...)
	}
	return out, len(d.packets)
}

// TestEgressBatchesDequeueAndWrite pins the batching contract: with a FIFO that
// implements BatchDequeuer and a device advertising BatchSize()==4, the egress
// owner must hand several queued packets to one Write call while preserving
// packet order and releasing every buffer.
func TestEgressBatchesDequeueAndWrite(t *testing.T) {
	pool := pkt.NewPool(64)
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	q, err := fifo.New(queue.Config{Limit: 8, Pool: pool})
	if err != nil {
		t.Fatal(err)
	}
	dev := newBatchDevice("tun1", 4)
	e, err := New(config.Config{}, Dependencies{
		Routes: routes,
		Pool:   pool,
		Clock:  clock.NewVirtualClock(1000),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 1, Device: dev, Queue: q, Forward: true}); err != nil {
		t.Fatal(err)
	}

	// Four small packets, each a distinct payload so order is observable.
	payloads := []string{"b01", "b02", "b03", "b04"}
	for i, payload := range payloads {
		raw := mustUDPPacket(t, "10.0.0.2:"+port(i), "10.0.1.2:5353", []byte(payload))
		buf := pool.Get()
		buf.B = append(buf.B[:0], raw...)
		buf.Len = len(raw)
		if res := q.Enqueue(buf, 1000); res != queue.ResultQueued {
			t.Fatalf("Enqueue[%d] = %v, want ResultQueued", i, res)
		}
	}

	// Drive exactly one drain iteration instead of Run so the assertion is
	// deterministic: drainQueue is what the egress owner calls.
	e.drainQueue(e.lookupInterface(1), 1000)

	batches, packets := dev.snapshot()
	if packets != len(payloads) {
		t.Fatalf("written packets = %d, want %d", packets, len(payloads))
	}
	if len(batches) != 1 {
		t.Fatalf("Write calls = %d (%v), want 1 batch of %d", len(batches), batches, len(payloads))
	}
	if len(batches[0]) != len(payloads) {
		t.Fatalf("first batch sizes = %v, want %d packets in one Write", batches[0], len(payloads))
	}
	if got := q.Stats().BacklogPackets; got != 0 {
		t.Fatalf("backlog after drain = %d, want 0", got)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after drain = %d, want 0", got)
	}
}

// TestEgressBatchSizeOneWritesPerPacket is the negative control: a device that
// advertises BatchSize()==1 must still receive one packet per Write so the
// batching change cannot silently coalesce packets on backends that cannot
// frame them (Linux/Wintun/Android all report 1).
func TestEgressBatchSizeOneWritesPerPacket(t *testing.T) {
	pool := pkt.NewPool(64)
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	q, err := fifo.New(queue.Config{Limit: 8, Pool: pool})
	if err != nil {
		t.Fatal(err)
	}
	dev := newBatchDevice("tun1", 1)
	e, err := New(config.Config{}, Dependencies{
		Routes: routes,
		Pool:   pool,
		Clock:  clock.NewVirtualClock(1000),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 1, Device: dev, Queue: q, Forward: true}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		raw := mustUDPPacket(t, "10.0.0.2:"+port(i), "10.0.1.2:5353", []byte("one"))
		buf := pool.Get()
		buf.B = append(buf.B[:0], raw...)
		buf.Len = len(raw)
		if res := q.Enqueue(buf, 1000); res != queue.ResultQueued {
			t.Fatalf("Enqueue[%d] = %v, want ResultQueued", i, res)
		}
	}
	e.drainQueue(e.lookupInterface(1), 1000)
	batches, packets := dev.snapshot()
	if packets != 3 {
		t.Fatalf("written packets = %d, want 3", packets)
	}
	if len(batches) != 3 {
		t.Fatalf("Write calls = %d (%v), want 3 single-packet writes", len(batches), batches)
	}
	for i, b := range batches {
		if len(b) != 1 {
			t.Fatalf("Write[%d] batch = %v, want exactly one packet", i, b)
		}
	}
}

// TestEgressWriteErrorCountsDropWriteError pins the new attribution: a failing
// device write must count every unwritten packet as DropWriteError and must not
// report queue_full, and the pool must still be balanced.
func TestEgressWriteErrorCountsDropWriteError(t *testing.T) {
	pool := pkt.NewPool(64)
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	q, err := fifo.New(queue.Config{Limit: 8, Pool: pool})
	if err != nil {
		t.Fatal(err)
	}
	dev := newBatchDevice("tun1", 1)
	dev.err = errors.New("link down")
	collector := stats.NewCollector()
	e, err := New(config.Config{}, Dependencies{
		Routes: routes,
		Pool:   pool,
		Clock:  clock.NewVirtualClock(1000),
		Stats:  collector,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 1, Device: dev, Queue: q, Forward: true}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		raw := mustUDPPacket(t, "10.0.0.2:"+port(i), "10.0.1.2:5353", []byte("bad"))
		buf := pool.Get()
		buf.B = append(buf.B[:0], raw...)
		buf.Len = len(raw)
		if res := q.Enqueue(buf, 1000); res != queue.ResultQueued {
			t.Fatalf("Enqueue[%d] = %v, want ResultQueued", i, res)
		}
	}
	e.drainQueue(e.lookupInterface(1), 1000)

	snap := collector.Snapshot()
	if snap.Global.Drops != 2 {
		t.Fatalf("global drops = %d, want 2 write errors", snap.Global.Drops)
	}
	if snap.Ifaces[1].Counters.Drops != 2 {
		t.Fatalf("iface 1 drops = %d, want 2", snap.Ifaces[1].Counters.Drops)
	}
	if got := q.Stats().Reason["queue_full"]; got != 0 {
		t.Fatalf("queue_full = %d, want 0 (a write error is not a full queue)", got)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

// TestEgressShortWriteCountsRemainingPackets pins that a short batch write
// counts exactly the packets the device did not accept.
func TestEgressShortWriteCountsRemainingPackets(t *testing.T) {
	pool := pkt.NewPool(64)
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	q, err := fifo.New(queue.Config{Limit: 8, Pool: pool})
	if err != nil {
		t.Fatal(err)
	}
	dev := newBatchDevice("tun1", 4)
	dev.short = 1 // accept only the first packet of a 3-packet batch
	collector := stats.NewCollector()
	e, err := New(config.Config{}, Dependencies{
		Routes: routes,
		Pool:   pool,
		Clock:  clock.NewVirtualClock(1000),
		Stats:  collector,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 1, Device: dev, Queue: q, Forward: true}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		raw := mustUDPPacket(t, "10.0.0.2:"+port(i), "10.0.1.2:5353", []byte("shrt"))
		buf := pool.Get()
		buf.B = append(buf.B[:0], raw...)
		buf.Len = len(raw)
		if res := q.Enqueue(buf, 1000); res != queue.ResultQueued {
			t.Fatalf("Enqueue[%d] = %v, want ResultQueued", i, res)
		}
	}
	e.drainQueue(e.lookupInterface(1), 1000)

	if snap := collector.Snapshot(); snap.Global.Drops != 2 {
		t.Fatalf("short-write drops = %d, want 2 (packets 2 and 3 rejected)", snap.Global.Drops)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

// TestSendWriteErrorIsNotQueueFull pins the synchronous Send attribution: a
// write failure must surface as a write error, not as a full egress queue.
func TestSendWriteErrorIsNotQueueFull(t *testing.T) {
	pool := pkt.NewPool(64)
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatal(err)
	}
	dev := newBatchDevice("tun1", 1)
	dev.err = errors.New("link down")
	collector := stats.NewCollector()
	e, err := New(config.Config{}, Dependencies{
		Routes: routes,
		Pool:   pool,
		Clock:  clock.NewVirtualClock(1000),
		Stats:  collector,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	if err := e.AddInterface(Interface{ID: 1, Device: dev, Forward: true}); err != nil {
		t.Fatal(err)
	}
	raw := mustUDPPacket(t, "10.0.0.2:40000", "10.0.1.2:5353", []byte("send"))
	buf := pool.Get()
	buf.B = append(buf.B[:0], raw...)
	buf.Len = len(raw)
	if err := e.Send(buf, 1000); err == nil {
		t.Fatal("Send over a failing device returned nil error")
	}
	snap := collector.Snapshot()
	if snap.Global.Drops != 1 {
		t.Fatalf("Send write failure drops = %d, want 1", snap.Global.Drops)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

func port(i int) string {
	switch i {
	case 0:
		return "40000"
	case 1:
		return "40001"
	case 2:
		return "40002"
	default:
		return "40099"
	}
}
