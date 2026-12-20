package fifo

import (
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/testutil"
)

func benchmarkFIFOIPv4ECNTemplate() []byte {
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

func benchmarkFIFOIPv6ECNTemplate() []byte {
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

func benchmarkFIFOAQMPrefill(b *testing.B, pool *pkt.Pool, q queue.Discipline, tmpl []byte) {
	b.Helper()
	buf := pool.Get()
	if buf == nil {
		b.Fatal("pool.Get returned nil for prefill")
	}
	copy(buf.B, tmpl)
	buf.Len = len(tmpl)
	buf.Meta.DSCP = 46
	buf.Meta.ECN = 2
	if got := q.Enqueue(buf, 0); got != queue.ResultQueued {
		b.Fatalf("prefill Enqueue = %v, want ResultQueued", got)
	}
}

// BenchmarkFIFOAQMDropThreshold measures the FIFO early-drop reject path once
// the queue already meets drop_threshold=1. Each iteration takes a pooled
// 64-byte buffer, copies the fixed template and calls Enqueue, which records
// aqm_drop and returns ResultAQMDropped without enqueuing or marking ECN. The
// prefilled 64-byte packet stays queued for the whole benchmark and is
// released by Close.
func BenchmarkFIFOAQMDropThreshold(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := New(queue.Config{
		Kind:  Kind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"drop_threshold": "1",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	tmpl := make([]byte, 64)
	benchmarkFIFOAQMPrefill(b, pool, q, tmpl)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get()
		copy(buf.B, tmpl)
		buf.Len = len(tmpl)
		buf.Meta.DSCP = 46
		buf.Meta.ECN = 2
		if got := q.Enqueue(buf, 0); got != queue.ResultAQMDropped {
			b.Fatalf("Enqueue = %v, want ResultAQMDropped", got)
		}
	}
	b.StopTimer()
	st := q.Stats()
	if st.Packets != 1 || st.Bytes != uint64(len(tmpl)) || st.Drops != uint64(b.N) ||
		st.ECNMarks != 0 || st.BacklogPackets != 1 || st.BacklogBytes != len(tmpl) ||
		st.Reason["aqm_drop"] != uint64(b.N) || len(st.Reason) != 1 {
		b.Fatalf("AQM stats = %+v, want 1 prefilled packet, %d aqm_drop only", st, b.N)
	}
	if err := q.Close(); err != nil {
		b.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		b.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

// BenchmarkFIFOECNMarkIPv4 measures FIFO threshold ECN marking on the
// IPv4/UDP dequeue path with ecn_threshold=1. Each iteration enqueues one
// pooled 64-byte ECT(0) packet (DSCP 46), dequeues it, and verifies CE was
// written to the IPv4 TOS ECN bits and Meta.ECN.
func BenchmarkFIFOECNMarkIPv4(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := New(queue.Config{
		Kind:  Kind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"ecn_threshold": "1",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	tmpl := benchmarkFIFOIPv4ECNTemplate()
	if len(tmpl) != 64 {
		b.Fatalf("IPv4 template length = %d, want 64", len(tmpl))
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get()
		copy(buf.B, tmpl)
		buf.Len = len(tmpl)
		buf.Meta.DSCP = 46
		buf.Meta.ECN = 2
		if got := q.Enqueue(buf, 0); got != queue.ResultQueued {
			b.Fatalf("Enqueue = %v, want ResultQueued", got)
		}
		out := q.Dequeue(0)
		if out == nil {
			b.Fatal("Dequeue returned nil")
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

// BenchmarkFIFOECNMarkIPv6 measures FIFO threshold ECN marking on the IPv6
// dequeue path with ecn_threshold=1. Each iteration enqueues one pooled
// 64-byte ECT(1) IPv6 packet (DSCP 46), dequeues it, and verifies CE was
// written to the IPv6 traffic class ECN bits and Meta.ECN.
func BenchmarkFIFOECNMarkIPv6(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := New(queue.Config{
		Kind:  Kind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"ecn_threshold": "1",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	tmpl := benchmarkFIFOIPv6ECNTemplate()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get()
		copy(buf.B, tmpl)
		buf.Len = len(tmpl)
		buf.Meta.DSCP = 46
		buf.Meta.ECN = 1
		if got := q.Enqueue(buf, 0); got != queue.ResultQueued {
			b.Fatalf("Enqueue = %v, want ResultQueued", got)
		}
		out := q.Dequeue(0)
		if out == nil {
			b.Fatal("Dequeue returned nil")
		}
		if out.Meta.ECN != 3 || out.B[1]&0x30 != 0x30 {
			b.Fatalf("IPv6 ECN = raw 0x%02x meta %d, want CE", out.B[1]&0x30, out.Meta.ECN)
		}
		pool.Put(out)
	}
	if st := q.Stats(); st.ECNMarks != uint64(b.N) {
		b.Fatalf("ECNMarks = %d, want %d", st.ECNMarks, b.N)
	}
}

// BenchmarkFIFOECNBelowThreshold measures the FIFO dequeue path when
// ecn_threshold=2 but only one packet is queued, so the threshold is not
// reached and no ECN rewrite occurs. The packet stays ECT(0).
func BenchmarkFIFOECNBelowThreshold(b *testing.B) {
	pool := pkt.NewPool(128)
	q, err := New(queue.Config{
		Kind:  Kind,
		Limit: queue.DefaultLimit,
		Pool:  pool,
		Raw: map[string]string{
			"ecn_threshold": "2",
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()
	tmpl := benchmarkFIFOIPv4ECNTemplate()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get()
		copy(buf.B, tmpl)
		buf.Len = len(tmpl)
		buf.Meta.DSCP = 46
		buf.Meta.ECN = 2
		if got := q.Enqueue(buf, 0); got != queue.ResultQueued {
			b.Fatalf("Enqueue = %v, want ResultQueued", got)
		}
		out := q.Dequeue(0)
		if out == nil {
			b.Fatal("Dequeue returned nil")
		}
		if out.Meta.ECN != 2 || out.B[1]&0x03 != 2 {
			b.Fatalf("IPv4 ECN = raw %d meta %d, want ECT(0) (2)", out.B[1]&0x03, out.Meta.ECN)
		}
		pool.Put(out)
	}
	if st := q.Stats(); st.ECNMarks != 0 {
		b.Fatalf("ECNMarks = %d, want 0 (below threshold)", st.ECNMarks)
	}
}
