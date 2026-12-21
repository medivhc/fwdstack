// Package livestats serves the resident runtime-observation endpoints.
//
// It exposes the same stats.Collector snapshot that -stats-json prints at
// shutdown through two read-only HTTP endpoints:
//
//   - GET /debug/fwdstats: one compact JSON object (the stable stats.Report
//     shape, byte-for-byte identical to Snapshot.JSON) with a trailing newline.
//   - GET /metrics: Prometheus text exposition format (version 0.0.4) with
//     deterministic metric ordering and label values.
//
// Both handlers take a fresh snapshot per request, so an operator can sample
// counters while the data plane is running instead of only at process exit.
package livestats

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/medivhc/fwdstack/internal/portmap"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/stats"
)

// Endpoint paths served by NewHandler.
const (
	PathMetrics  = "/metrics"
	PathFwdStats = "/debug/fwdstats"
)

// JSONContentType and PrometheusContentType are the response content types
// pinned by the API contract.
const (
	JSONContentType       = "application/json"
	PrometheusContentType = "text/plain; version=0.0.4; charset=utf-8"
)

// Source is the subset of *stats.Collector used by the handler.
type Source interface {
	Snapshot() stats.Snapshot
}

// NewHandler returns the read-only observation handler for src. Unknown paths
// return 404 and non-GET/HEAD requests on known paths return 405 with an Allow
// header.
func NewHandler(src Source) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(PathFwdStats, func(w http.ResponseWriter, r *http.Request) {
		handleFwdStats(w, r, src)
	})
	mux.HandleFunc(PathMetrics, func(w http.ResponseWriter, r *http.Request) {
		handleMetrics(w, r, src)
	})
	return mux
}

func methodAllowed(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", "GET, HEAD")
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

func handleFwdStats(w http.ResponseWriter, r *http.Request, src Source) {
	if !methodAllowed(w, r) {
		return
	}
	if src == nil {
		http.Error(w, "stats source unavailable", http.StatusServiceUnavailable)
		return
	}
	raw, err := src.Snapshot().JSON()
	if err != nil {
		http.Error(w, "encode stats snapshot: "+err.Error(), http.StatusInternalServerError)
		return
	}
	writeBody(w, r, JSONContentType, raw)
}

func handleMetrics(w http.ResponseWriter, r *http.Request, src Source) {
	if !methodAllowed(w, r) {
		return
	}
	if src == nil {
		http.Error(w, "stats source unavailable", http.StatusServiceUnavailable)
		return
	}
	raw := PrometheusText(src.Snapshot())
	writeBody(w, r, PrometheusContentType, raw)
}

func writeBody(w http.ResponseWriter, r *http.Request, contentType string, raw []byte) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Length", strconv.Itoa(len(raw)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(raw)
}

// PrometheusText renders one snapshot as Prometheus text exposition format.
// Output ordering is deterministic: fixed metric order, interface and queue
// ids sorted numerically, and queue drop reasons sorted lexicographically.
func PrometheusText(s stats.Snapshot) []byte {
	var b strings.Builder
	writeFamily(&b, "fwdstack_uptime_seconds", "gauge",
		"Seconds since the runtime stats collector started.")
	appendFloat(&b, "fwdstack_uptime_seconds", "", durationSeconds(s.Uptime))

	writeFamily(&b, "fwdstack_packets_total", "counter",
		"Packets processed by the forwarding engine.")
	appendUint(&b, "fwdstack_packets_total", "", s.Global.Packets)
	writeFamily(&b, "fwdstack_bytes_total", "counter",
		"Bytes processed by the forwarding engine.")
	appendUint(&b, "fwdstack_bytes_total", "", s.Global.Bytes)
	writeFamily(&b, "fwdstack_drops_total", "counter",
		"Packets dropped by the forwarding engine.")
	appendUint(&b, "fwdstack_drops_total", "", s.Global.Drops)
	writeFamily(&b, "fwdstack_ecn_marks_total", "counter",
		"Packets marked with ECN CE by the forwarding engine.")
	appendUint(&b, "fwdstack_ecn_marks_total", "", s.Global.ECNMarks)

	ifaceIDs := sortedKeys(s.Ifaces)
	writeFamily(&b, "fwdstack_iface_packets_total", "counter",
		"Packets processed by one interface.")
	for _, id := range ifaceIDs {
		appendUint(&b, "fwdstack_iface_packets_total", ifaceLabel(id), s.Ifaces[id].Counters.Packets)
	}
	writeFamily(&b, "fwdstack_iface_bytes_total", "counter",
		"Bytes processed by one interface.")
	for _, id := range ifaceIDs {
		appendUint(&b, "fwdstack_iface_bytes_total", ifaceLabel(id), s.Ifaces[id].Counters.Bytes)
	}
	writeFamily(&b, "fwdstack_iface_drops_total", "counter",
		"Packets dropped by one interface.")
	for _, id := range ifaceIDs {
		appendUint(&b, "fwdstack_iface_drops_total", ifaceLabel(id), s.Ifaces[id].Counters.Drops)
	}
	writeFamily(&b, "fwdstack_iface_ecn_marks_total", "counter",
		"Packets marked with ECN CE by one interface.")
	for _, id := range ifaceIDs {
		appendUint(&b, "fwdstack_iface_ecn_marks_total", ifaceLabel(id), s.Ifaces[id].Counters.ECNMarks)
	}

	queueIDs := sortedQueueKeys(s.Queues)
	writeFamily(&b, "fwdstack_queue_packets_total", "counter",
		"Packets dequeued from an interface egress queue.")
	for _, id := range queueIDs {
		appendUint(&b, "fwdstack_queue_packets_total", ifaceLabel(id), s.Queues[id].Packets)
	}
	writeFamily(&b, "fwdstack_queue_bytes_total", "counter",
		"Bytes dequeued from an interface egress queue.")
	for _, id := range queueIDs {
		appendUint(&b, "fwdstack_queue_bytes_total", ifaceLabel(id), s.Queues[id].Bytes)
	}
	writeFamily(&b, "fwdstack_queue_drops_total", "counter",
		"Packets dropped by an interface egress queue.")
	for _, id := range queueIDs {
		appendUint(&b, "fwdstack_queue_drops_total", ifaceLabel(id), s.Queues[id].Drops)
	}
	writeFamily(&b, "fwdstack_queue_ecn_marks_total", "counter",
		"Packets marked with ECN CE by an interface egress queue.")
	for _, id := range queueIDs {
		appendUint(&b, "fwdstack_queue_ecn_marks_total", ifaceLabel(id), s.Queues[id].ECNMarks)
	}
	writeFamily(&b, "fwdstack_queue_backlog_packets", "gauge",
		"Packets currently queued by an interface egress queue.")
	for _, id := range queueIDs {
		appendUint(&b, "fwdstack_queue_backlog_packets", ifaceLabel(id), uint64(maxInt(s.Queues[id].BacklogPackets)))
	}
	writeFamily(&b, "fwdstack_queue_backlog_bytes", "gauge",
		"Bytes currently queued by an interface egress queue.")
	for _, id := range queueIDs {
		appendUint(&b, "fwdstack_queue_backlog_bytes", ifaceLabel(id), uint64(maxInt(s.Queues[id].BacklogBytes)))
	}
	writeFamily(&b, "fwdstack_queue_delay_p50_seconds", "gauge",
		"Egress queue p50 queueing delay in seconds.")
	for _, id := range queueIDs {
		appendFloat(&b, "fwdstack_queue_delay_p50_seconds", ifaceLabel(id), durationSeconds(s.Queues[id].DelayP50))
	}
	writeFamily(&b, "fwdstack_queue_delay_p99_seconds", "gauge",
		"Egress queue p99 queueing delay in seconds.")
	for _, id := range queueIDs {
		appendFloat(&b, "fwdstack_queue_delay_p99_seconds", ifaceLabel(id), durationSeconds(s.Queues[id].DelayP99))
	}
	writeFamily(&b, "fwdstack_queue_drops_by_reason_total", "counter",
		"Packets dropped by an interface egress queue, split by drop reason.")
	for _, id := range queueIDs {
		reason := s.Queues[id].Reason
		if len(reason) == 0 {
			continue
		}
		reasons := make([]string, 0, len(reason))
		for key := range reason {
			reasons = append(reasons, key)
		}
		sort.Strings(reasons)
		for _, key := range reasons {
			labels := `{iface="` + strconv.Itoa(id) + `",reason="` + escapeLabelValue(key) + `"}`
			appendUint(&b, "fwdstack_queue_drops_by_reason_total", labels, reason[key])
		}
	}

	writeFamily(&b, "fwdstack_conntrack_entries", "gauge",
		"Current connection tracking table entries.")
	appendUint(&b, "fwdstack_conntrack_entries", "", uint64(maxInt64(s.CT.Entries)))
	writeFamily(&b, "fwdstack_conntrack_max_entries", "gauge",
		"Configured connection tracking table capacity.")
	appendUint(&b, "fwdstack_conntrack_max_entries", "", uint64(maxInt64(s.CT.MaxEntries)))
	writeFamily(&b, "fwdstack_conntrack_inserts_total", "counter",
		"Connection tracking entries inserted.")
	appendUint(&b, "fwdstack_conntrack_inserts_total", "", s.CT.Inserts)
	writeFamily(&b, "fwdstack_conntrack_evictions_total", "counter",
		"Connection tracking entries evicted because the table was full.")
	appendUint(&b, "fwdstack_conntrack_evictions_total", "", s.CT.Evictions)
	writeFamily(&b, "fwdstack_conntrack_gc_deleted_total", "counter",
		"Connection tracking entries removed by garbage collection.")
	appendUint(&b, "fwdstack_conntrack_gc_deleted_total", "", s.CT.GCDeleted)
	writeFamily(&b, "fwdstack_conntrack_lookup_hit_total", "counter",
		"Connection tracking lookups that matched an entry.")
	appendUint(&b, "fwdstack_conntrack_lookup_hit_total", "", s.CT.LookupHit)
	writeFamily(&b, "fwdstack_conntrack_lookup_miss_total", "counter",
		"Connection tracking lookups that found no entry.")
	appendUint(&b, "fwdstack_conntrack_lookup_miss_total", "", s.CT.LookupMiss)
	writeFamily(&b, "fwdstack_conntrack_invalid_total", "counter",
		"Packets rejected by the connection tracking TCP state machine.")
	appendUint(&b, "fwdstack_conntrack_invalid_total", "", s.CT.Invalid)
	writeFamily(&b, "fwdstack_conntrack_create_failed_total", "counter",
		"Connection tracking entry creations that failed.")
	appendUint(&b, "fwdstack_conntrack_create_failed_total", "", s.CT.CreateFailed)

	writeFamily(&b, "fwdstack_nat_snat_allocs_total", "counter",
		"NAT44 SNAT allocations.")
	appendUint(&b, "fwdstack_nat_snat_allocs_total", "", s.NAT.SNATAllocs)
	writeFamily(&b, "fwdstack_nat_snat_failures_total", "counter",
		"NAT44 SNAT allocation failures.")
	appendUint(&b, "fwdstack_nat_snat_failures_total", "", s.NAT.SNATFailures)
	writeFamily(&b, "fwdstack_nat_dnat_allocs_total", "counter",
		"NAT44 DNAT allocations.")
	appendUint(&b, "fwdstack_nat_dnat_allocs_total", "", s.NAT.DNATAllocs)
	writeFamily(&b, "fwdstack_nat_dnat_failures_total", "counter",
		"NAT44 DNAT allocation failures.")
	appendUint(&b, "fwdstack_nat_dnat_failures_total", "", s.NAT.DNATFailures)
	writeFamily(&b, "fwdstack_nat_port_exhausted_total", "counter",
		"NAT44 allocations that ran out of ports.")
	appendUint(&b, "fwdstack_nat_port_exhausted_total", "", s.NAT.PortExhausted)
	writeFamily(&b, "fwdstack_nat_rewrites_total", "counter",
		"NAT44 packet rewrites.")
	appendUint(&b, "fwdstack_nat_rewrites_total", "", s.NAT.Rewrites)

	writeFamily(&b, "fwdstack_tcpterm_conns", "gauge",
		"Current TCP termination connections.")
	appendUint(&b, "fwdstack_tcpterm_conns", "", uint64(maxInt64(s.TCPTerm.Conns)))
	writeFamily(&b, "fwdstack_tcpterm_accepted_total", "counter",
		"TCP termination connections accepted.")
	appendUint(&b, "fwdstack_tcpterm_accepted_total", "", s.TCPTerm.Accepted)
	writeFamily(&b, "fwdstack_tcpterm_dialed_total", "counter",
		"TCP termination outbound connections dialed.")
	appendUint(&b, "fwdstack_tcpterm_dialed_total", "", s.TCPTerm.Dialed)
	writeFamily(&b, "fwdstack_tcpterm_injected_total", "counter",
		"TCP termination packets injected into the stack.")
	appendUint(&b, "fwdstack_tcpterm_injected_total", "", s.TCPTerm.Injected)
	writeFamily(&b, "fwdstack_tcpterm_inject_drops_total", "counter",
		"TCP termination injected packets dropped.")
	appendUint(&b, "fwdstack_tcpterm_inject_drops_total", "", s.TCPTerm.InjectDrops)
	writeFamily(&b, "fwdstack_tcpterm_outbound_total", "counter",
		"TCP termination outbound packets emitted.")
	appendUint(&b, "fwdstack_tcpterm_outbound_total", "", s.TCPTerm.Outbound)
	writeFamily(&b, "fwdstack_tcpterm_handshake_err_total", "counter",
		"TCP termination handshake errors.")
	appendUint(&b, "fwdstack_tcpterm_handshake_err_total", "", s.TCPTerm.HandshakeErr)
	writeFamily(&b, "fwdstack_tcpterm_retransmits_total", "counter",
		"TCP termination retransmissions.")
	appendUint(&b, "fwdstack_tcpterm_retransmits_total", "", s.TCPTerm.Retransmits)
	writeFamily(&b, "fwdstack_tcpterm_recovered_total", "counter",
		"TCP termination retransmission recoveries.")
	appendUint(&b, "fwdstack_tcpterm_recovered_total", "", s.TCPTerm.Recovered)
	writeFamily(&b, "fwdstack_tcpterm_dropped_total", "counter",
		"TCP termination packets dropped.")
	appendUint(&b, "fwdstack_tcpterm_dropped_total", "", s.TCPTerm.Dropped)
	writeFamily(&b, "fwdstack_tcpterm_rate_limited_total", "counter",
		"TCP termination connections rejected by rate limiting.")
	appendUint(&b, "fwdstack_tcpterm_rate_limited_total", "", s.TCPTerm.RateLimited)
	writeFamily(&b, "fwdstack_tcpterm_idle_timeouts_total", "counter",
		"TCP termination connections closed by idle timeout.")
	appendUint(&b, "fwdstack_tcpterm_idle_timeouts_total", "", s.TCPTerm.IdleTimeouts)
	writeFamily(&b, "fwdstack_tcpterm_resets_total", "counter",
		"TCP termination connections reset.")
	appendUint(&b, "fwdstack_tcpterm_resets_total", "", s.TCPTerm.Resets)
	writeFamily(&b, "fwdstack_tcpterm_graceful_closed_total", "counter",
		"TCP termination connections closed gracefully.")
	appendUint(&b, "fwdstack_tcpterm_graceful_closed_total", "", s.TCPTerm.GracefulClosed)

	writeFamily(&b, "fwdstack_portmap_accepts_total", "counter",
		"Port mapping inbound connections or datagrams accepted.")
	appendUint(&b, "fwdstack_portmap_accepts_total", "", s.Portmap.Accepts)
	writeFamily(&b, "fwdstack_portmap_dialed_total", "counter",
		"Port mapping outbound connections dialed.")
	appendUint(&b, "fwdstack_portmap_dialed_total", "", s.Portmap.Dialed)
	writeFamily(&b, "fwdstack_portmap_active", "gauge",
		"Currently active port mapping connections.")
	appendUint(&b, "fwdstack_portmap_active", "", uint64(maxInt64(s.Portmap.Active)))
	writeFamily(&b, "fwdstack_portmap_bytes_total", "counter",
		"Bytes relayed by port mappings.")
	appendUint(&b, "fwdstack_portmap_bytes_total", "", s.Portmap.Bytes)
	writeFamily(&b, "fwdstack_portmap_errors_total", "counter",
		"Port mapping accept, dial and relay errors.")
	appendUint(&b, "fwdstack_portmap_errors_total", "", s.Portmap.Errors)
	writeFamily(&b, "fwdstack_portmap_rejected_total", "counter",
		"Port mapping connections rejected by limits or shutdown.")
	appendUint(&b, "fwdstack_portmap_rejected_total", "", s.Portmap.Rejected)

	mappings := append([]portmap.Status(nil), s.PortmapMappings...)
	sort.Slice(mappings, func(i, j int) bool { return mappings[i].Spec.ID < mappings[j].Spec.ID })
	writeFamily(&b, "fwdstack_portmap_mapping_listening", "gauge",
		"Whether one port mapping listener is currently active (1 or 0).")
	for _, st := range mappings {
		appendUint(&b, "fwdstack_portmap_mapping_listening", portmapLabels(st, false), boolUint(st.Listening))
	}
	writeFamily(&b, "fwdstack_portmap_mapping_active", "gauge",
		"Currently active connections of one port mapping.")
	for _, st := range mappings {
		appendUint(&b, "fwdstack_portmap_mapping_active", portmapLabels(st, false), uint64(maxInt(st.Active)))
	}
	writeFamily(&b, "fwdstack_portmap_mapping_info", "gauge",
		"Static metadata for one port mapping (always 1).")
	for _, st := range mappings {
		appendUint(&b, "fwdstack_portmap_mapping_info", portmapLabels(st, true), 1)
	}

	return []byte(b.String())
}

func writeFamily(b *strings.Builder, name, typ, help string) {
	b.WriteString("# HELP ")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(help)
	b.WriteString("\n# TYPE ")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(typ)
	b.WriteString("\n")
}

func appendUint(b *strings.Builder, name, labels string, v uint64) {
	b.WriteString(name)
	b.WriteString(labels)
	b.WriteByte(' ')
	b.WriteString(strconv.FormatUint(v, 10))
	b.WriteByte('\n')
}

func appendFloat(b *strings.Builder, name, labels string, v float64) {
	if v < 0 || v != v {
		v = 0
	}
	b.WriteString(name)
	b.WriteString(labels)
	b.WriteByte(' ')
	b.WriteString(strconv.FormatFloat(v, 'f', 6, 64))
	b.WriteByte('\n')
}

func portmapLabels(st portmap.Status, withTarget bool) string {
	dir := "L"
	if st.Spec.Direction == portmap.RemoteForward {
		dir = "R"
	} else if st.Spec.Direction != portmap.LocalForward {
		dir = "?"
	}
	labels := `{id="` + escapeLabelValue(st.Spec.ID) +
		`",direction="` + dir +
		`",proto="` + escapeLabelValue(st.Spec.Proto) +
		`",bind="` + escapeLabelValue(st.Spec.Bind.String()) + `"`
	if withTarget {
		labels += `,target="` + escapeLabelValue(st.Spec.Target) +
			`",enabled="` + strconv.FormatBool(st.Spec.Enabled) + `"`
	}
	return labels + "}"
}

func boolUint(v bool) uint64 {
	if v {
		return 1
	}
	return 0
}

func ifaceLabel(id int) string {
	return `{iface="` + strconv.Itoa(id) + `"}`
}

func escapeLabelValue(v string) string {
	if !strings.ContainsAny(v, "\\\"\n") {
		return v
	}
	var b strings.Builder
	for _, r := range v {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func sortedKeys(m map[int]stats.IfaceSnapshot) []int {
	out := make([]int, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}

func sortedQueueKeys(m map[int]queue.Stats) []int {
	out := make([]int, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}

func maxInt(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

func maxInt64(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

// durationSeconds is kept for symmetry with stats.durationMS and to document
// that Prometheus delay samples are seconds, not the report's milliseconds.
func durationSeconds(d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return d.Seconds()
}
