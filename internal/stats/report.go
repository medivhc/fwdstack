package stats

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/portmap"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

// Report is the stable JSON projection of a Snapshot.
//
// Snapshot itself is an internal aggregation shape: its maps are keyed by int
// and its sub-structs are shared with the subsystems they come from, so
// encoding it directly would leak Go field names and 256-entry arrays into an
// operator-facing contract. Report fixes the wire names once, keys every map
// by decimal string, converts durations to integer milliseconds/nanoseconds and
// omits the per-protocol conntrack array. Scripts may rely on these names.
type Report struct {
	UptimeMS  int64                     `json:"uptime_ms"`
	Global    ReportCounters            `json:"global"`
	Ifaces    map[string]ReportCounters `json:"ifaces"`
	Queues    map[string]ReportQueue    `json:"queues"`
	Conntrack ReportConntrack           `json:"conntrack"`
	NAT       ReportNAT                 `json:"nat"`
	TCPTerm   ReportTCPTerm             `json:"tcpterm"`
	Portmap   ReportPortmap             `json:"portmap"`
	// PortmapMappings is always an array (possibly empty), sorted by id, so
	// scripts can iterate it without null checks.
	PortmapMappings []ReportPortmapMapping `json:"portmap_mappings"`
}

// ReportCounters is one set of packet counters.
type ReportCounters struct {
	Packets  uint64 `json:"packets"`
	Bytes    uint64 `json:"bytes"`
	Drops    uint64 `json:"drops"`
	ECNMarks uint64 `json:"ecn_marks"`
}

// ReportQueue is one interface's egress queue snapshot. Reason is nil when the
// queue never dropped a packet, matching queue.Stats.
type ReportQueue struct {
	Packets       uint64            `json:"packets"`
	Bytes         uint64            `json:"bytes"`
	Drops         uint64            `json:"drops"`
	ECNMarks      uint64            `json:"ecn_marks"`
	BacklogPacket int               `json:"backlog_packets"`
	BacklogBytes  int               `json:"backlog_bytes"`
	DelayP50MS    float64           `json:"delay_p50_ms"`
	DelayP99MS    float64           `json:"delay_p99_ms"`
	Reason        map[string]uint64 `json:"reason"`
}

// ReportConntrack is the connection tracking snapshot without the 256-entry
// per-protocol array.
type ReportConntrack struct {
	Entries      int64  `json:"entries"`
	MaxEntries   int64  `json:"max_entries"`
	Inserts      uint64 `json:"inserts"`
	Evictions    uint64 `json:"evictions"`
	GCDeleted    uint64 `json:"gc_deleted"`
	LookupHit    uint64 `json:"lookup_hit"`
	LookupMiss   uint64 `json:"lookup_miss"`
	Invalid      uint64 `json:"invalid"`
	CreateFailed uint64 `json:"create_failed"`
}

// ReportNAT is the NAT44 snapshot.
type ReportNAT struct {
	SNATAllocs    uint64 `json:"snat_allocs"`
	SNATFailures  uint64 `json:"snat_failures"`
	DNATAllocs    uint64 `json:"dnat_allocs"`
	DNATFailures  uint64 `json:"dnat_failures"`
	PortExhausted uint64 `json:"port_exhausted"`
	Rewrites      uint64 `json:"rewrites"`
}

// ReportTCPTerm is the TCP termination snapshot.
type ReportTCPTerm struct {
	Conns          int64  `json:"conns"`
	Accepted       uint64 `json:"accepted"`
	Dialed         uint64 `json:"dialed"`
	Injected       uint64 `json:"injected"`
	InjectDrops    uint64 `json:"inject_drops"`
	Outbound       uint64 `json:"outbound"`
	HandshakeErr   uint64 `json:"handshake_err"`
	Retransmits    uint64 `json:"retransmits"`
	Recovered      uint64 `json:"recovered"`
	Dropped        uint64 `json:"dropped"`
	RateLimited    uint64 `json:"rate_limited"`
	IdleTimeouts   uint64 `json:"idle_timeouts"`
	Resets         uint64 `json:"resets"`
	GracefulClosed uint64 `json:"graceful_closed"`
}

// ReportPortmap is the aggregate port-mapping snapshot.
type ReportPortmap struct {
	Accepts  uint64 `json:"accepts"`
	Dialed   uint64 `json:"dialed"`
	Active   int64  `json:"active"`
	Bytes    uint64 `json:"bytes"`
	Errors   uint64 `json:"errors"`
	Rejected uint64 `json:"rejected"`
}

// ReportPortmapMapping is one mapping's status projection. Direction is the
// configured CLI letter ("L" or "R"), Timings are omitted (the wire contract
// only carries the operational state).
type ReportPortmapMapping struct {
	ID        string `json:"id"`
	Direction string `json:"direction"`
	Proto     string `json:"proto"`
	Bind      string `json:"bind"`
	Target    string `json:"target"`
	Enabled   bool   `json:"enabled"`
	Listening bool   `json:"listening"`
	Active    int    `json:"active"`
	LastError string `json:"last_error"`
}

func reportCounters(c Counters) ReportCounters {
	return ReportCounters{Packets: c.Packets, Bytes: c.Bytes, Drops: c.Drops, ECNMarks: c.ECNMarks}
}

func reportQueue(s queue.Stats) ReportQueue {
	out := ReportQueue{
		Packets:       s.Packets,
		Bytes:         s.Bytes,
		Drops:         s.Drops,
		ECNMarks:      s.ECNMarks,
		BacklogPacket: s.BacklogPackets,
		BacklogBytes:  s.BacklogBytes,
		DelayP50MS:    durationMS(s.DelayP50),
		DelayP99MS:    durationMS(s.DelayP99),
	}
	if len(s.Reason) > 0 {
		out.Reason = make(map[string]uint64, len(s.Reason))
		for k, v := range s.Reason {
			out.Reason[k] = v
		}
	}
	return out
}

func reportConntrack(s conntrack.Stats) ReportConntrack {
	return ReportConntrack{
		Entries:      s.Entries,
		MaxEntries:   s.MaxEntries,
		Inserts:      s.Inserts,
		Evictions:    s.Evictions,
		GCDeleted:    s.GCDeleted,
		LookupHit:    s.LookupHit,
		LookupMiss:   s.LookupMiss,
		Invalid:      s.Invalid,
		CreateFailed: s.CreateFailed,
	}
}

func reportNAT(s nat.Stats) ReportNAT {
	return ReportNAT{
		SNATAllocs:    s.SNATAllocs,
		SNATFailures:  s.SNATFailures,
		DNATAllocs:    s.DNATAllocs,
		DNATFailures:  s.DNATFailures,
		PortExhausted: s.PortExhausted,
		Rewrites:      s.Rewrites,
	}
}

func reportTCPTerm(s tcpterm.Stats) ReportTCPTerm {
	return ReportTCPTerm{
		Conns:          s.Conns,
		Accepted:       s.Accepted,
		Dialed:         s.Dialed,
		Injected:       s.Injected,
		InjectDrops:    s.InjectDrops,
		Outbound:       s.Outbound,
		HandshakeErr:   s.HandshakeErr,
		Retransmits:    s.Retransmits,
		Recovered:      s.Recovered,
		Dropped:        s.Dropped,
		RateLimited:    s.RateLimited,
		IdleTimeouts:   s.IdleTimeouts,
		Resets:         s.Resets,
		GracefulClosed: s.GracefulClosed,
	}
}

func reportPortmap(s portmap.Stats) ReportPortmap {
	return ReportPortmap{
		Accepts:  s.Accepts,
		Dialed:   s.Dialed,
		Active:   s.Active,
		Bytes:    s.Bytes,
		Errors:   s.Errors,
		Rejected: s.Rejected,
	}
}

func reportPortmapMapping(st portmap.Status) ReportPortmapMapping {
	dir := "L"
	if st.Spec.Direction == portmap.RemoteForward {
		dir = "R"
	} else if st.Spec.Direction != portmap.LocalForward {
		dir = "?"
	}
	return ReportPortmapMapping{
		ID:        st.Spec.ID,
		Direction: dir,
		Proto:     st.Spec.Proto,
		Bind:      st.Spec.Bind.String(),
		Target:    st.Spec.Target,
		Enabled:   st.Spec.Enabled,
		Listening: st.Listening,
		Active:    st.Active,
		LastError: st.LastError,
	}
}

func durationMS(d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(d) / float64(time.Millisecond)
}

// Report projects a snapshot onto the stable JSON shape.
func (s Snapshot) Report() Report {
	out := Report{
		UptimeMS:        s.Uptime.Milliseconds(),
		Global:          reportCounters(s.Global),
		Ifaces:          make(map[string]ReportCounters, len(s.Ifaces)),
		Queues:          make(map[string]ReportQueue, len(s.Queues)),
		Conntrack:       reportConntrack(s.CT),
		NAT:             reportNAT(s.NAT),
		TCPTerm:         reportTCPTerm(s.TCPTerm),
		Portmap:         reportPortmap(s.Portmap),
		PortmapMappings: make([]ReportPortmapMapping, 0, len(s.PortmapMappings)),
	}
	if out.UptimeMS < 0 {
		out.UptimeMS = 0
	}
	for id, iface := range s.Ifaces {
		out.Ifaces[itoa(id)] = reportCounters(iface.Counters)
	}
	for id, q := range s.Queues {
		out.Queues[itoa(id)] = reportQueue(q)
	}
	for _, st := range s.PortmapMappings {
		out.PortmapMappings = append(out.PortmapMappings, reportPortmapMapping(st))
	}
	sort.Slice(out.PortmapMappings, func(i, j int) bool {
		return out.PortmapMappings[i].ID < out.PortmapMappings[j].ID
	})
	return out
}

// JSON returns the snapshot as one compact JSON object with a trailing
// newline, suitable for one-line-per-snapshot NDJSON consumers.
func (s Snapshot) JSON() ([]byte, error) {
	raw, err := json.Marshal(s.Report())
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// itoa formats small interface indexes without pulling strconv into the
// snapshot hot path for the common single-digit case.
func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
