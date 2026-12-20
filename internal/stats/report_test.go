package stats

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

// TestSnapshotReportJSONShape fixes the operator-facing JSON projection: the
// wire names are the contract, maps are keyed by decimal interface index and
// the conntrack per-protocol array is dropped.
func TestSnapshotReportJSONShape(t *testing.T) {
	snap := Snapshot{
		Global: Counters{Packets: 9, Bytes: 270, Drops: 2, ECNMarks: 3},
		Ifaces: map[int]IfaceSnapshot{
			0:  {Counters: Counters{Packets: 4, Bytes: 120, Drops: 1}},
			12: {Counters: Counters{Packets: 5, Bytes: 150, ECNMarks: 3}},
		},
		Queues: map[int]queue.Stats{
			12: {
				Packets: 5, Bytes: 150, Drops: 1, ECNMarks: 3,
				BacklogPackets: 2, BacklogBytes: 60,
				DelayP50: 3 * time.Millisecond, DelayP99: 2500 * time.Microsecond,
				Reason: map[string]uint64{"aqm_drop": 1},
			},
		},
		CT:      conntrack.Stats{Entries: 3, MaxEntries: 4096, Inserts: 5, LookupHit: 11, LookupMiss: 2},
		NAT:     nat.Stats{SNATAllocs: 4, Rewrites: 6, PortExhausted: 1},
		TCPTerm: tcpterm.Stats{Conns: 2, Accepted: 7, Dropped: 1},
		Uptime:  1250 * time.Millisecond,
	}

	raw, err := snap.JSON()
	if err != nil {
		t.Fatalf("Snapshot.JSON: %v", err)
	}
	if len(raw) == 0 || raw[len(raw)-1] != '\n' {
		t.Fatalf("JSON output must end with a newline, got %q", raw)
	}

	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("JSON is not decodable: %v\n%s", err, raw)
	}
	for _, key := range []string{"uptime_ms", "global", "ifaces", "queues", "conntrack", "nat", "tcpterm"} {
		if _, ok := got[key]; !ok {
			t.Fatalf("JSON missing top-level key %q: %s", key, raw)
		}
	}
	// The internal conntrack array must not leak into the operator contract.
	ct, ok := got["conntrack"].(map[string]any)
	if !ok {
		t.Fatalf("conntrack = %T, want object", got["conntrack"])
	}
	if _, leaked := ct["PerProto"]; leaked {
		t.Fatalf("conntrack JSON leaks PerProto: %v", ct)
	}

	ifaces, ok := got["ifaces"].(map[string]any)
	if !ok {
		t.Fatalf("ifaces = %T, want object", got["ifaces"])
	}
	// Map keys must be decimal strings, not Go's map[int] JSON encoding.
	if _, ok := ifaces["12"]; !ok {
		t.Fatalf("ifaces keys = %v, want decimal string key \"12\"", keysOf(ifaces))
	}
	queues, ok := got["queues"].(map[string]any)
	if !ok {
		t.Fatalf("queues = %T, want object", got["queues"])
	}
	q12, ok := queues["12"].(map[string]any)
	if !ok {
		t.Fatalf("queues[\"12\"] = %T, want object (keys %v)", queues["12"], keysOf(queues))
	}
	if q12["backlog_packets"] != float64(2) || q12["delay_p50_ms"] != float64(3) ||
		q12["delay_p99_ms"] != float64(2.5) {
		t.Fatalf("queue JSON = %v", q12)
	}
	reason, ok := q12["reason"].(map[string]any)
	if !ok || reason["aqm_drop"] != float64(1) {
		t.Fatalf("queue reason JSON = %v", q12["reason"])
	}

	if got["uptime_ms"] != float64(1250) {
		t.Fatalf("uptime_ms = %v, want 1250", got["uptime_ms"])
	}

	// Report() must be a value projection: mutating it must not touch the
	// snapshot's maps.
	rep := snap.Report()
	rep.Ifaces["0"] = ReportCounters{Packets: 999}
	if snap.Ifaces[0].Counters.Packets != 4 {
		t.Fatalf("Report aliased Ifaces map: %+v", snap.Ifaces[0])
	}
	rep.Queues["12"].Reason["aqm_drop"] = 999
	if snap.Queues[12].Reason["aqm_drop"] != 1 {
		t.Fatalf("Report aliased queue Reason map: %v", snap.Queues[12].Reason)
	}
}

// TestSnapshotReportZeroValue pins the empty snapshot projection so a
// collector with no traffic still produces valid JSON with empty maps.
func TestSnapshotReportZeroValue(t *testing.T) {
	raw, err := Snapshot{}.JSON()
	if err != nil {
		t.Fatalf("zero Snapshot.JSON: %v", err)
	}
	var got Report
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("zero snapshot JSON is not decodable: %v\n%s", err, raw)
	}
	if got.UptimeMS != 0 || got.Global != (ReportCounters{}) {
		t.Fatalf("zero snapshot report = %+v", got)
	}
	if got.Ifaces == nil || got.Queues == nil {
		t.Fatalf("zero snapshot must encode empty objects, not null: %s", raw)
	}
	if len(got.Ifaces) != 0 || len(got.Queues) != 0 {
		t.Fatalf("zero snapshot maps = %v / %v, want empty", got.Ifaces, got.Queues)
	}
}

// TestSnapshotReportNegativeUptime clamps a clock that moves backwards.
func TestSnapshotReportNegativeUptime(t *testing.T) {
	rep := Snapshot{Uptime: -3 * time.Second}.Report()
	if rep.UptimeMS != 0 {
		t.Fatalf("negative uptime_ms = %d, want 0", rep.UptimeMS)
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
