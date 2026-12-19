package shaper

import (
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/testutil"
)

func benchmarkFairIPv4ECNTemplate() []byte {
	payload := make([]byte, 36) // 20 IPv4 + 8 UDP + 36 payload = 64 bytes
	b := testutil.BuildIPv4UDP(
		netip.MustParseAddrPort("10.0.0.1:1234"),
		netip.MustParseAddrPort("10.0.0.2:5678"),
		payload,
	)
	raw := append([]byte(nil), b.B[:b.Len]...)
	raw[1] = 46<<2 | 2 // DSCP 46, ECT(0)
	ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
	return raw
}

func benchmarkFairIPv6ECNTemplate() []byte {
	const dscp, ecn = uint8(46), uint8(1) // ECT(1)
	tc := dscp<<2 | ecn
	raw := make([]byte, 64) // 40 IPv6 + 24 bytes payload, no next header
	raw[0] = 0x60 | tc>>4
	raw[1] = (tc & 0x0f) << 4
	raw[4] = 0
	raw[5] = 24
	raw[6] = 59
	raw[7] = 64
	return raw
}

func BenchmarkFairECNMarkIPv4(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Kind:  FairKind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"rate":          "1gbit",
			"burst":         "64kb",
			"flows":         "8",
			"quantum":       "1500",
			"ecn_threshold": "1",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	tmpl := benchmarkFairIPv4ECNTemplate()
	if len(tmpl) != 64 {
		b.Fatalf("IPv4 template length = %d, want 64", len(tmpl))
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now := int64(i) * 1_000_000
		buf := pool.Get()
		copy(buf.B, tmpl)
		buf.Len = len(tmpl)
		buf.Meta.DSCP = 46
		buf.Meta.ECN = 2
		buf.Meta.FlowHash = 1
		if got := q.Enqueue(buf, now); got != queue.ResultQueued {
			b.Fatalf("Enqueue = %v, want ResultQueued", got)
		}
		out := q.Dequeue(now)
		if out == nil {
			b.Fatal("Dequeue returned nil with full tokens")
		}
		if out.Meta.ECN != 3 || out.B[1]&0x03 != 3 {
			b.Fatalf("IPv4 ECN = raw %d meta %d, want CE (3)", out.B[1]&0x03, out.Meta.ECN)
		}
		pool.Put(out)
	}
	if st := q.Stats(); st.ECNMarks != uint64(b.N) {
		b.Fatalf("ECNMarks = %d, want %d", st.ECNMarks, b.N)
	}
}

func BenchmarkFairECNMarkIPv6(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Kind:  FairKind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"rate":               "1gbit",
			"burst":              "64kb",
			"flows":              "8",
			"quantum":            "1500",
			"ecn_threshold":      "2",
			"flow_ecn_threshold": "1",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	tmpl := benchmarkFairIPv6ECNTemplate()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now := int64(i) * 1_000_000
		buf := pool.Get()
		copy(buf.B, tmpl)
		buf.Len = len(tmpl)
		buf.Meta.DSCP = 46
		buf.Meta.ECN = 1
		buf.Meta.FlowHash = 1
		if got := q.Enqueue(buf, now); got != queue.ResultQueued {
			b.Fatalf("Enqueue = %v, want ResultQueued", got)
		}
		out := q.Dequeue(now)
		if out == nil {
			b.Fatal("Dequeue returned nil with full tokens")
		}
		// The shared count is 1 < 2, but the selected flow holds 1 packet
		// which meets flow_ecn_threshold=1, so ECT(1) must become CE.
		if out.Meta.ECN != 3 || out.B[1]&0x30 != 0x30 {
			b.Fatalf("IPv6 ECN = raw %d meta %d, want CE (3)", (out.B[1]>>4)&0x03, out.Meta.ECN)
		}
		pool.Put(out)
	}
	if st := q.Stats(); st.ECNMarks != uint64(b.N) {
		b.Fatalf("ECNMarks = %d, want %d", st.ECNMarks, b.N)
	}
}

func BenchmarkFairECNBelowThreshold(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := NewFair(queue.Config{
		Kind:  FairKind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"rate":               "1gbit",
			"burst":              "64kb",
			"flows":              "8",
			"quantum":            "1500",
			"ecn_threshold":      "2",
			"flow_ecn_threshold": "2",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	tmpl := benchmarkFairIPv4ECNTemplate()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now := int64(i) * 1_000_000
		buf := pool.Get()
		copy(buf.B, tmpl)
		buf.Len = len(tmpl)
		buf.Meta.DSCP = 46
		buf.Meta.ECN = 2
		buf.Meta.FlowHash = 1
		if got := q.Enqueue(buf, now); got != queue.ResultQueued {
			b.Fatalf("Enqueue = %v, want ResultQueued", got)
		}
		out := q.Dequeue(now)
		if out == nil {
			b.Fatal("Dequeue returned nil with full tokens")
		}
		// A single queued packet is below both thresholds of 2, so the
		// ECT(0) codepoint and metadata must remain untouched.
		if out.Meta.ECN != 2 || out.B[1]&0x03 != 2 {
			b.Fatalf("below-threshold IPv4 ECN = raw %d meta %d, want ECT(0) (2)", out.B[1]&0x03, out.Meta.ECN)
		}
		pool.Put(out)
	}
	if st := q.Stats(); st.ECNMarks != 0 {
		b.Fatalf("below-threshold ECNMarks = %d, want 0", st.ECNMarks)
	}
}
