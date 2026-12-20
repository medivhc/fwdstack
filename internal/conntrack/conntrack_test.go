package conntrack

import (
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
)

func addr(s string) netip.Addr { return netip.MustParseAddr(s) }

func tuple(src, dst string, sp, dp uint16, proto uint8, zone Zone) Tuple {
	return Tuple{Src: addr(src), Dst: addr(dst), SPort: sp, DPort: dp, Proto: proto, Zone: zone}
}

func newEntry(tp Tuple) *Entry {
	return &Entry{Orig: tp, Reply: tp.Reverse(), KeyOrig: tp, KeyReply: tp.Reverse(), Proto: tp.Proto, Zone: tp.Zone}
}

func TestLookupBidirectionalAndNATKeys(t *testing.T) {
	clk := clock.NewVirtualClock(100)
	ct := New(Config{MaxEntries: 16}, clk)
	defer ct.Close()
	tp := tuple("10.0.0.2", "203.0.113.1", 40000, 80, 6, 3)
	natKey := Tuple{Src: addr("203.0.113.1"), Dst: addr("203.0.113.9"), SPort: 80, DPort: 51000, Proto: 6, Zone: 3}
	e := &Entry{Orig: tp, Reply: tp.Reverse(), KeyOrig: tp, KeyReply: natKey, Proto: 6, Zone: 3}
	if err := ct.Create(e, 100); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Idempotent same pointer.
	if err := ct.Create(e, 100); err != nil {
		t.Fatalf("Create duplicate same entry: %v", err)
	}
	got, ok := ct.Lookup(tp)
	if !ok || got != e {
		t.Fatalf("Lookup(orig) = %v, %v", got, ok)
	}
	got, ok = ct.Lookup(natKey)
	if !ok || got != e {
		t.Fatalf("Lookup(NAT reply key) = %v, %v", got, ok)
	}
	if _, ok := ct.Lookup(tp.Reverse()); ok {
		t.Fatal("Lookup(untranslated reverse) hit, want miss")
	}
	// A different entry conflicting on either key must fail.
	other := &Entry{Orig: tp, Reply: tp.Reverse(), Proto: 6, Zone: 3}
	if err := ct.Create(other, 100); err != ErrExists {
		t.Fatalf("Create conflicting = %v, want ErrExists", err)
	}
	st := ct.Stats()
	if st.Entries != 1 || st.Inserts != 1 || st.CreateFailed != 1 || st.LookupHit != 2 || st.LookupMiss != 1 {
		t.Fatalf("Stats = %+v", st)
	}
	if st.PerProto[6].Entries != 1 {
		t.Fatalf("PerProto[6] = %+v", st.PerProto[6])
	}
	ct.Delete(e)
	ct.Delete(e) // idempotent
	if _, ok := ct.Lookup(tp); ok {
		t.Fatal("entry still present after Delete")
	}
	if st := ct.Stats(); st.Entries != 0 || st.PerProto[6].Entries != 0 {
		t.Fatalf("Stats after Delete = %+v", st)
	}
}

func TestGCExpiresByProtocolAndState(t *testing.T) {
	clk := clock.NewVirtualClock(100)
	var deleted []*Entry
	var mu sync.Mutex
	ct := New(Config{MaxEntries: 16, OnDelete: func(e *Entry) {
		mu.Lock()
		deleted = append(deleted, e)
		mu.Unlock()
	}}, clk)
	udp := newEntry(tuple("10.0.0.2", "10.0.0.3", 1000, 53, 17, 0))
	if err := ct.Create(udp, 100); err != nil {
		t.Fatal(err)
	}
	tcp := newEntry(tuple("10.0.0.2", "10.0.0.3", 1001, 80, 6, 0))
	tcp.Timeout = 60 * time.Second
	if err := ct.Create(tcp, 100); err != nil {
		t.Fatal(err)
	}
	now := int64(100 + 30*time.Second)
	if n := ct.GC(now); n != 0 {
		t.Fatalf("GC at exact timeout = %d, want 0", n)
	}
	if n := ct.GC(now + 1); n != 1 {
		t.Fatalf("GC after UDP timeout = %d, want 1", n)
	}
	if len(deleted) != 1 || deleted[0] != udp {
		t.Fatalf("OnDelete calls = %v, want UDP entry only", deleted)
	}
	if _, ok := ct.Lookup(udp.KeyOrig); ok {
		t.Fatal("expired UDP entry still present")
	}
	if _, ok := ct.Lookup(tcp.KeyOrig); !ok {
		t.Fatal("live TCP entry disappeared")
	}
	if st := ct.Stats(); st.Entries != 1 || st.GCDeleted != 1 || st.PerProto[17].Entries != 0 {
		t.Fatalf("Stats after GC = %+v", st)
	}
	if n := ct.GC(now + int64(61*time.Second)); n != 1 {
		t.Fatalf("GC after TCP timeout = %d, want 1", n)
	}
	if len(deleted) != 2 {
		t.Fatalf("OnDelete total = %d, want 2", len(deleted))
	}
}

func TestCapacityEvictsOldestAndCloseClears(t *testing.T) {
	clk := clock.NewVirtualClock(100)
	var deleted int
	ct := New(Config{MaxEntries: 2, OnDelete: func(*Entry) { deleted++ }}, clk)
	a := newEntry(tuple("10.0.0.1", "10.0.0.2", 1, 2, 17, 0))
	b := newEntry(tuple("10.0.0.1", "10.0.0.2", 3, 4, 17, 0))
	c := newEntry(tuple("10.0.0.1", "10.0.0.2", 5, 6, 17, 0))
	if err := ct.Create(a, 100); err != nil {
		t.Fatal(err)
	}
	if err := ct.Create(b, 200); err != nil {
		t.Fatal(err)
	}
	// Touch a so b becomes the oldest.
	if _, ok := ct.Lookup(a.KeyOrig); !ok {
		t.Fatal("missing a")
	}
	ct.Update(a, DirOrig, L4Info{}, 300)
	if err := ct.Create(c, 400); err != nil {
		t.Fatalf("Create c: %v", err)
	}
	if _, ok := ct.Lookup(b.KeyOrig); ok {
		t.Fatal("oldest entry b was not evicted")
	}
	if _, ok := ct.Lookup(a.KeyOrig); !ok {
		t.Fatal("recently updated entry a was evicted")
	}
	st := ct.Stats()
	if st.Entries != 2 || st.Evictions != 1 || deleted != 1 {
		t.Fatalf("Stats after eviction = %+v deleted=%d", st, deleted)
	}
	ct.Close()
	ct.Close()
	if st := ct.Stats(); st.Entries != 0 || deleted != 3 {
		t.Fatalf("Stats after Close = %+v deleted=%d", st, deleted)
	}
	if err := ct.Create(newEntry(a.Orig), 500); err != ErrClosed {
		t.Fatalf("Create after Close = %v, want ErrClosed", err)
	}
}

func TestUpdateTCPStateMachineAndStats(t *testing.T) {
	clk := clock.NewVirtualClock(100)
	ct := New(Config{MaxEntries: 8, TCPLoose: false, EstablishedTimeout: time.Hour}, clk)
	defer ct.Close()
	tp := tuple("10.0.0.2", "10.0.0.3", 40000, 80, 6, 0)
	e := newEntry(tp)
	if err := ct.Create(e, 100); err != nil {
		t.Fatal(err)
	}
	// Pure ACK without SYN is rejected when loose mode is off.
	if v := ct.Update(e, DirOrig, L4Info{TCPFlags: 0x10, Bytes: 60}, 100); v != DropInvalid {
		t.Fatalf("loose-off ACK verdict = %v, want DropInvalid", v)
	}
	if st := ct.Stats(); st.Invalid != 1 {
		t.Fatalf("Invalid = %d, want 1", st.Invalid)
	}
	// Normal handshake on a fresh entry.
	e2 := newEntry(tuple("10.0.0.2", "10.0.0.3", 40001, 80, 6, 0))
	if err := ct.Create(e2, 100); err != nil {
		t.Fatal(err)
	}
	if v := ct.Update(e2, DirOrig, L4Info{TCPFlags: 0x02}, 100); v != Accept || e2.TCP != TCPSynSent {
		t.Fatalf("SYN -> %v/%v", v, e2.TCP)
	}
	if v := ct.Update(e2, DirReply, L4Info{TCPFlags: 0x12}, 101); v != Accept || e2.TCP != TCPSynRecv {
		t.Fatalf("SYN-ACK -> %v/%v", v, e2.TCP)
	}
	if e2.Status&StatusSeenReply == 0 {
		t.Fatal("reply direction did not set StatusSeenReply")
	}
	if v := ct.Update(e2, DirOrig, L4Info{TCPFlags: 0x10, Bytes: 60}, 102); v != Accept || e2.TCP != TCPEstablished {
		t.Fatalf("ACK -> %v/%v", v, e2.TCP)
	}
	if e2.Status&StatusAssured == 0 || e2.State != StateEstablished {
		t.Fatalf("established status=%v state=%v", e2.Status, e2.State)
	}
	if e2.Timeout != time.Hour {
		t.Fatalf("established timeout = %v, want 1h", e2.Timeout)
	}
	if v := ct.Update(e2, DirOrig, L4Info{TCPFlags: 0x11}, 103); v != Accept || e2.TCP != TCPFinWait {
		t.Fatalf("FIN -> %v/%v", v, e2.TCP)
	}
	if v := ct.Update(e2, DirReply, L4Info{TCPFlags: 0x11}, 104); v != Accept || e2.TCP != TCPTimeWait {
		t.Fatalf("FIN/ACK -> %v/%v", v, e2.TCP)
	}
	if v := ct.Update(e2, DirOrig, L4Info{TCPFlags: 0x14}, 105); v != Accept || e2.TCP != TCPClose {
		t.Fatalf("RST -> %v/%v", v, e2.TCP)
	}
	if v := ct.Update(e2, DirOrig, L4Info{TCPFlags: 0x03}, 106); v != DropInvalid {
		t.Fatalf("SYN+FIN -> %v, want DropInvalid", v)
	}
	st := ct.Stats()
	if st.LookupHit != 0 || st.LookupMiss != 0 {
		t.Fatalf("unexpected lookup counters: %+v", st)
	}
	// e's rejected loose-off ACK and e2's seven updates (six valid plus the
	// SYN+FIN rejection) are all counted per protocol; the two packets that
	// carried a length contribute 60 bytes each.
	if st.PerProto[6].Packets != 8 || st.PerProto[6].Bytes != 120 {
		t.Fatalf("PerProto[6] = %+v, want 8 packets / 120 bytes", st.PerProto[6])
	}
}

func TestLookupStatsAndZeroEntryUpdate(t *testing.T) {
	ct := New(Config{}, clock.NewVirtualClock(1))
	defer ct.Close()
	if v := ct.Update(nil, DirOrig, L4Info{}, 1); v != DropInvalid {
		t.Fatalf("Update(nil) = %v", v)
	}
	if _, ok := ct.Lookup(Tuple{}); ok {
		t.Fatal("zero tuple unexpectedly hit")
	}
	if st := ct.Stats(); st.MaxEntries != defaultMaxEntries || st.LookupMiss != 1 || st.Invalid != 1 {
		t.Fatalf("Stats = %+v", st)
	}
}

func TestConcurrentCreateLookupUpdateDeleteGCDoesNotRace(t *testing.T) {
	clk := clock.NewVirtualClock(1)
	var deleted atomic.Uint64
	ct := New(Config{MaxEntries: 64, OnDelete: func(*Entry) { deleted.Add(1) }}, clk)
	defer ct.Close()

	ready := make(chan struct{})
	var wg sync.WaitGroup
	// Producers create and update a bounded set of entries.
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			<-ready
			for i := 0; i < 500; i++ {
				port := uint16(10000 + g*1000 + i%512)
				tp := tuple("10.0.0.2", "10.0.0.3", port, 53, 17, 0)
				e := newEntry(tp)
				if err := ct.Create(e, int64(i+1)); err != nil {
					continue
				}
				ct.Update(e, DirOrig, L4Info{Bytes: 40}, int64(i+2))
				if i%3 == 0 {
					ct.Delete(e)
				}
			}
		}(g)
	}
	// Readers, GC and stats observers run in parallel with the mutators.
	for g := 0; g < 2; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			<-ready
			for i := 0; i < 1500; i++ {
				port := uint16(10000 + (g*7+i)%4096)
				tp := tuple("10.0.0.2", "10.0.0.3", port, 53, 17, 0)
				if e, ok := ct.Lookup(tp); ok {
					ct.Update(e, DirReply, L4Info{Bytes: 40}, int64(i+3))
				}
				if i%100 == 0 {
					ct.GC(int64(i) + int64(time.Hour))
				}
				st := ct.Stats()
				if st.Entries < 0 || st.Entries > 64 {
					t.Errorf("entries out of range: %d", st.Entries)
				}
				for _, p := range []uint8{6, 17} {
					if got := st.PerProto[p].Entries; int64(got) > 1<<20 {
						t.Errorf("per-proto entries underflow for proto %d: %d", p, got)
					}
				}
			}
		}(g)
	}
	close(ready)
	wg.Wait()
	ct.Close()
	if st := ct.Stats(); st.Entries != 0 {
		t.Fatalf("entries after Close = %d", st.Entries)
	}
	if st := ct.Stats(); st.PerProto[17].Entries != 0 {
		t.Fatalf("PerProto[17].Entries = %d, want 0", st.PerProto[17].Entries)
	}
	if deleted.Load() == 0 {
		t.Fatal("OnDelete callback never ran")
	}
}
