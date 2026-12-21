package livestats

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

func benchSnapshot() stats.Snapshot {
	return stats.Snapshot{
		Uptime: 90 * time.Second,
		Global: stats.Counters{Packets: 100000, Bytes: 128000000, Drops: 12, ECNMarks: 34},
		Ifaces: map[int]stats.IfaceSnapshot{
			0: {Counters: stats.Counters{Packets: 50000, Bytes: 64000000, Drops: 6, ECNMarks: 17}},
			1: {Counters: stats.Counters{Packets: 50000, Bytes: 64000000, Drops: 6, ECNMarks: 17}},
		},
		Queues: map[int]queue.Stats{
			1: {
				Packets: 50000, Bytes: 64000000, Drops: 6, ECNMarks: 17,
				BacklogPackets: 8, BacklogBytes: 10240,
				DelayP50: 2 * time.Millisecond, DelayP99: 12 * time.Millisecond,
				Reason: map[string]uint64{"queue_full": 4, "aqm": 2},
			},
		},
		CT: conntrack.Stats{
			Entries: 256, MaxEntries: 65536, Inserts: 1000, Evictions: 2, GCDeleted: 700,
			LookupHit: 90000, LookupMiss: 10000, Invalid: 3, CreateFailed: 4,
		},
		NAT: nat.Stats{
			SNATAllocs: 500, SNATFailures: 2, DNATAllocs: 50, DNATFailures: 1,
			PortExhausted: 1, Rewrites: 100000,
		},
		TCPTerm: tcpterm.Stats{
			Conns: 8, Accepted: 200, Dialed: 190, Injected: 4000, InjectDrops: 3,
			Outbound: 4200, HandshakeErr: 1, Retransmits: 12, Recovered: 10,
			Dropped: 5, RateLimited: 2, IdleTimeouts: 6, Resets: 4, GracefulClosed: 180,
		},
	}
}

func BenchmarkPrometheusText(b *testing.B) {
	snap := benchSnapshot()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := PrometheusText(snap); len(out) == 0 {
			b.Fatal("empty output")
		}
	}
}

func BenchmarkSnapshotJSON(b *testing.B) {
	snap := benchSnapshot()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if raw, err := snap.JSON(); err != nil || len(raw) == 0 {
			b.Fatalf("JSON: %v (%d bytes)", err, len(raw))
		}
	}
}

func BenchmarkFwdStatsHandler(b *testing.B) {
	h := NewHandler(staticSource{snap: benchSnapshot()})
	req := httptest.NewRequest(http.MethodGet, PathFwdStats, nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}
