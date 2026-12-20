package conntrack

import (
	"net/netip"
	"testing"
)

// BenchmarkTupleReverse measures the bidirectional key helper used by table
// lookups and entry creation.
func BenchmarkTupleReverse(b *testing.B) {
	tuple := Tuple{
		Src:   netip.MustParseAddr("192.0.2.10"),
		Dst:   netip.MustParseAddr("198.51.100.20"),
		SPort: 40000,
		DPort: 443,
		Proto: 6,
		Zone:  7,
	}
	var out Tuple
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out = tuple.Reverse()
	}
	b.StopTimer()
	if out.Src != tuple.Dst || out.DPort != tuple.SPort || out.Zone != tuple.Zone {
		b.Fatalf("Reverse = %+v", out)
	}
}

func benchTuple(port uint16) Tuple {
	return Tuple{
		Src:   netip.MustParseAddr("10.0.0.2"),
		Dst:   netip.MustParseAddr("198.51.100.20"),
		SPort: port,
		DPort: 443,
		Proto: 6,
	}
}

// BenchmarkTableLookupHit measures a single shard RLock map hit on an
// established flow, the hot path shared by fresh and reply packets.
func BenchmarkTableLookupHit(b *testing.B) {
	ct := New(Config{}, nil)
	e := newEntry(benchTuple(40000))
	if err := ct.Create(e, 1); err != nil {
		b.Fatal(err)
	}
	defer ct.Close()
	tp := e.KeyOrig
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got, ok := ct.Lookup(tp); !ok || got != e {
			b.Fatalf("Lookup miss")
		}
	}
}

// BenchmarkTableUpdateUDP measures per-packet entry updates for an existing
// UDP flow: atomic counters/LastSeen plus the per-entry state lock.
func BenchmarkTableUpdateUDP(b *testing.B) {
	ct := New(Config{}, nil)
	tp := benchTuple(40000)
	tp.Proto = 17
	e := newEntry(tp)
	if err := ct.Create(e, 1); err != nil {
		b.Fatal(err)
	}
	defer ct.Close()
	info := L4Info{Bytes: 78}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if v := ct.Update(e, DirOrig, info, int64(i+1)); v != Accept {
			b.Fatalf("Update verdict = %v", v)
		}
	}
}

// BenchmarkTableCreateDelete measures new-flow insert (both direction keys)
// followed by deletion, including shard locks and per-protocol counters.
func BenchmarkTableCreateDelete(b *testing.B) {
	ct := New(Config{MaxEntries: 1024}, nil)
	defer ct.Close()
	e := newEntry(benchTuple(40000))
	now := int64(1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := ct.Create(e, now); err != nil {
			b.Fatalf("Create: %v", err)
		}
		ct.Delete(e)
		now++
	}
}
