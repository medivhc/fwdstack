package stats

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

type fakeQueue struct {
	mu sync.Mutex
	st queue.Stats
}

func (f *fakeQueue) Stats() queue.Stats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st
}

type fakeCT struct{ st conntrack.Stats }

func (f *fakeCT) Stats() conntrack.Stats { return f.st }

type fakeNAT struct{ st nat.Stats }

func (f *fakeNAT) Stats() nat.Stats { return f.st }

type fakeTCP struct {
	mu sync.Mutex
	st tcpterm.Stats
}

func (f *fakeTCP) Stats() tcpterm.Stats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st
}

func TestCollectorZeroValue(t *testing.T) {
	var c Collector
	c.AddGlobal(Counters{Packets: 2, Bytes: 20})
	got := c.Snapshot()
	if got.Global.Packets != 2 || got.Global.Bytes != 20 {
		t.Fatalf("Global = %+v", got.Global)
	}
	if got.Ifaces == nil || got.Queues == nil {
		t.Fatalf("nil maps in snapshot: ifaces=%v queues=%v", got.Ifaces, got.Queues)
	}
	if got.Uptime < 0 {
		t.Fatalf("Uptime = %v, want >= 0", got.Uptime)
	}
}

func TestCollectorCountersSourcesAndCopies(t *testing.T) {
	clk := clock.NewVirtualClock(100)
	c := newCollector(clk)
	c.AddGlobal(Counters{Packets: 1, Bytes: 10})
	c.AddGlobal(Counters{Packets: 2, Bytes: 20, Drops: 1, ECNMarks: 3})
	c.AddIface(1, Counters{Packets: 4, Bytes: 40})
	c.AddIface(1, Counters{Packets: 1, Drops: 2})
	c.AddIface(2, Counters{Packets: 9})

	q := &fakeQueue{st: queue.Stats{
		Packets:        5,
		Bytes:          500,
		Drops:          1,
		BacklogPackets: 2,
		Reason:         map[string]uint64{"queue_full": 1},
	}}
	ct := &fakeCT{st: conntrack.Stats{Entries: 7, MaxEntries: 100}}
	natSrc := &fakeNAT{st: nat.Stats{SNATAllocs: 3, Rewrites: 4}}
	tcpSrc := &fakeTCP{st: tcpterm.Stats{Accepted: 2, Conns: 1}}
	c.SetQueue(0, q)
	c.SetConntrack(ct)
	c.SetNAT(natSrc)
	c.SetTCPTerm(tcpSrc)

	clk.Advance(3 * time.Second)
	got := c.Snapshot()
	if got.Global != (Counters{Packets: 3, Bytes: 30, Drops: 1, ECNMarks: 3}) {
		t.Fatalf("Global = %+v", got.Global)
	}
	if got.Ifaces[1].Counters != (Counters{Packets: 5, Bytes: 40, Drops: 2}) {
		t.Fatalf("Ifaces[1] = %+v", got.Ifaces[1])
	}
	if got.Ifaces[2].Counters.Packets != 9 {
		t.Fatalf("Ifaces[2] = %+v", got.Ifaces[2])
	}
	if got.CT != ct.st || got.NAT != natSrc.st || got.TCPTerm != tcpSrc.st {
		t.Fatalf("subsystem stats not propagated: CT=%+v NAT=%+v TCP=%+v", got.CT, got.NAT, got.TCPTerm)
	}
	if got.Queues[0].Packets != 5 || got.Queues[0].Reason["queue_full"] != 1 {
		t.Fatalf("Queues[0] = %+v", got.Queues[0])
	}
	if got.Uptime != 3*time.Second {
		t.Fatalf("Uptime = %v, want 3s", got.Uptime)
	}

	// Mutating returned maps must not change collector state.
	delete(got.Ifaces, 1)
	got.Queues[0].Reason["queue_full"] = 99
	got.Queues[1] = queue.Stats{Packets: 99}
	delete(got.Queues, 0)
	again := c.Snapshot()
	if _, ok := again.Ifaces[1]; !ok {
		t.Fatal("Ifaces map mutation leaked into collector")
	}
	if again.Queues[0].Reason["queue_full"] != 1 {
		t.Fatalf("queue Reason mutation leaked: %v", again.Queues[0].Reason)
	}
	if len(again.Queues) != 1 {
		t.Fatalf("Queues map mutation leaked: %+v", again.Queues)
	}

	c.RemoveIface(2)
	c.RemoveQueue(0)
	var typedNil *fakeQueue
	c.SetQueue(1, typedNil)
	c.SetConntrack(nil)
	c.SetNAT(nil)
	c.SetTCPTerm(nil)
	cleared := c.Snapshot()
	if _, ok := cleared.Ifaces[2]; ok {
		t.Fatal("removed interface still present")
	}
	if len(cleared.Queues) != 0 {
		t.Fatalf("queues not cleared: %+v", cleared.Queues)
	}
	if cleared.CT != (conntrack.Stats{}) || cleared.NAT != (nat.Stats{}) || cleared.TCPTerm != (tcpterm.Stats{}) {
		t.Fatalf("sources not cleared: %+v", cleared)
	}
}

func TestCollectorUptimeNeverNegative(t *testing.T) {
	clk := &backwardsClock{now: 100}
	c := newCollector(clk)
	clk.now = 99
	if got := c.Snapshot().Uptime; got != 0 {
		t.Fatalf("negative elapsed Uptime = %v, want 0", got)
	}
}

// backwardsClock simulates a clock whose reading moves backwards (for example
// a misbehaving test clock) so the collector's clamping is exercised.
type backwardsClock struct{ now clock.Timestamp }

func (c *backwardsClock) Now() clock.Timestamp { return c.now }
func (c *backwardsClock) WaitUntil(context.Context, clock.Timestamp) error {
	return nil
}
func (c *backwardsClock) NewTimer(clock.Timestamp) clock.Timer {
	timer := &backwardsTimer{ch: make(chan struct{}, 1)}
	timer.ch <- struct{}{}
	return timer
}

type backwardsTimer struct{ ch chan struct{} }

func (t *backwardsTimer) C() <-chan struct{}         { return t.ch }
func (t *backwardsTimer) Stop() bool                 { return false }
func (t *backwardsTimer) Reset(clock.Timestamp) bool { return false }

func TestCollectorFIFOIntegration(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := fifo.New(queue.Config{Limit: 2, Pool: pool})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	mk := func(payload string) *pkt.Buffer {
		b := pool.Get()
		copy(b.B, payload)
		b.Len = len(payload)
		return b
	}
	if q.Enqueue(mk("aa"), 0) != queue.ResultQueued || q.Enqueue(mk("bbb"), 0) != queue.ResultQueued {
		t.Fatal("enqueue failed")
	}

	c := NewCollector()
	c.SetQueue(3, q)
	snap := c.Snapshot()
	st := snap.Queues[3]
	if st.Packets != 2 || st.Bytes != 5 || st.BacklogPackets != 2 || st.BacklogBytes != 5 {
		t.Fatalf("queue snapshot = %+v", st)
	}

	if q.Enqueue(mk("cccc"), 0) != queue.ResultDropped {
		t.Fatal("full queue did not drop")
	}
	snap = c.Snapshot()
	if snap.Queues[3].Drops != 1 || snap.Queues[3].Reason["queue_full"] != 1 {
		t.Fatalf("drop snapshot = %+v", snap.Queues[3])
	}
	snap.Queues[3].Reason["queue_full"] = 42
	if got := c.Snapshot().Queues[3].Reason["queue_full"]; got != 1 {
		t.Fatalf("FIFO Reason mutation leaked through snapshot: %d", got)
	}

	out := q.Dequeue(0)
	if out == nil || out.Len != 2 {
		t.Fatalf("Dequeue = %+v", out)
	}
	pool.Put(out)
	if got := c.Snapshot().Queues[3].BacklogPackets; got != 1 {
		t.Fatalf("BacklogPackets = %d, want 1", got)
	}
	if err := q.Close(); err != nil {
		t.Fatal(err)
	}
	if pool.Outstanding() != 0 {
		t.Fatalf("pool outstanding = %d, want 0", pool.Outstanding())
	}
}

func TestCollectorConcurrent(t *testing.T) {
	c := NewCollector()
	q := &fakeQueue{}
	tcpSrc := &fakeTCP{}
	c.SetQueue(0, q)
	c.SetTCPTerm(tcpSrc)

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				c.AddGlobal(Counters{Packets: 1, Bytes: 2})
				c.AddIface(i, Counters{Packets: 1})
				_ = c.Snapshot()
				if i%2 == 0 {
					c.SetQueue(1, q)
					c.RemoveQueue(1)
				}
			}
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 100; j++ {
			q.mu.Lock()
			q.st.Packets++
			q.mu.Unlock()
			tcpSrc.mu.Lock()
			tcpSrc.st.Accepted++
			tcpSrc.mu.Unlock()
		}
	}()
	wg.Wait()

	got := c.Snapshot()
	if got.Global.Packets != 800 || got.Ifaces[0].Counters.Packets != 200 {
		t.Fatalf("Global=%+v Iface0=%+v", got.Global, got.Ifaces[0])
	}
}
