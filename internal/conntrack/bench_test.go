package conntrack

import (
	"net/netip"
	"testing"
)

// BenchmarkTupleReverse measures the implemented bidirectional key helper used
// by table lookups and entry creation; the table itself is still a stub.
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
