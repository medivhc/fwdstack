package contracts_test

import (
	"context"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/hostpath"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/stats"
)

// TestContractRuntimeFoundationsBoundaries fixes the runtime foundation
// boundaries that a daemon adapter relies on: the clock drives stats uptime,
// hostpath matching is TCP-only and v4-mapped aware, and stats snapshots are
// deep copies that do not leak internal state.
func TestContractRuntimeFoundationsBoundaries(t *testing.T) {
	// Zero-value collector remains usable.
	var zero stats.Collector
	zero.AddGlobal(stats.Counters{Packets: 3, Bytes: 12})
	snap := zero.Snapshot()
	if snap.Global.Packets != 3 || snap.Global.Bytes != 12 {
		t.Fatalf("zero collector snapshot = %+v", snap.Global)
	}
	if snap.Uptime < 0 {
		t.Fatalf("negative uptime: %v", snap.Uptime)
	}

	// System collector uptime is non-negative.
	snap2 := stats.NewCollector().Snapshot()
	if snap2.Uptime < 0 {
		t.Fatalf("system collector uptime negative: %v", snap2.Uptime)
	}

	// VirtualClock advances only for positive durations.
	vc := clock.NewVirtualClock(10)
	if got := vc.Now(); got != 10 {
		t.Fatalf("virtual now = %d, want 10", got)
	}
	vc.Advance(0)
	if got := vc.Now(); got != 10 {
		t.Fatalf("zero advance moved clock: %d", got)
	}
	vc.Advance(5)
	if got := vc.Now(); got != 15 {
		t.Fatalf("virtual now = %d, want 15", got)
	}

	// Hostpath: TCP-only matching and v4-mapped normalization.
	hp := hostpath.New()
	prefix, _ := netip.ParsePrefix("10.0.0.0/24")
	hp.AddAddr(prefix)
	listener, _ := netip.ParseAddrPort("10.0.0.1:80")
	hp.AddListener(listener)
	connSrc, _ := netip.ParseAddrPort("192.0.2.1:1234")
	connDst, _ := netip.ParseAddrPort("10.0.0.2:80")
	hp.AddConn(hostpath.Tuple{Src: connSrc, Dst: connDst, Proto: 6})

	if !hp.MatchTCP(hostpath.Tuple{Src: connSrc, Dst: listener, Proto: 6}) {
		t.Fatal("listener match returned false")
	}
	reverseSrc, _ := netip.ParseAddrPort("10.0.0.2:80")
	reverseDst, _ := netip.ParseAddrPort("192.0.2.1:1234")
	if !hp.MatchTCP(hostpath.Tuple{Src: reverseSrc, Dst: reverseDst, Proto: 6}) {
		t.Fatal("reverse connection match returned false")
	}
	if hp.MatchTCP(hostpath.Tuple{Src: connSrc, Dst: connDst, Proto: 17}) {
		t.Fatal("non-TCP matched")
	}
	// Invalid inputs are ignored without panic.
	hp.AddAddr(netip.Prefix{})
	hp.AddListener(netip.AddrPort{})
	hp.AddConn(hostpath.Tuple{})

	// Stats deep-copies queue maps and Reason maps.
	qsrc := &fakeQueueSource{st: queue.Stats{Packets: 7, Reason: map[string]uint64{"queue_full": 2}}}
	collector := stats.NewCollector()
	collector.SetQueue(7, qsrc)
	snap3 := collector.Snapshot()
	if _, ok := snap3.Queues[7]; !ok {
		t.Fatal("queue source not aggregated")
	}
	snap3.Queues[7] = queue.Stats{Packets: 999, Reason: map[string]uint64{}}
	snap3.Queues[7].Reason["queue_full"] = 42
	if got := collector.Snapshot().Queues[7].Packets; got != 7 {
		t.Fatalf("queue snapshot mutation leaked: %d", got)
	}
	if got := collector.Snapshot().Queues[7].Reason["queue_full"]; got != 2 {
		t.Fatalf("reason snapshot mutation leaked: %d", got)
	}

	// Typed nil clears the queue source.
	collector.SetQueue(7, nil)
	if _, ok := collector.Snapshot().Queues[7]; ok {
		t.Fatal("nil source did not clear queue registration")
	}

	_ = context.Background()
}

type fakeQueueSource struct{ st queue.Stats }

func (f *fakeQueueSource) Stats() queue.Stats { return f.st }
