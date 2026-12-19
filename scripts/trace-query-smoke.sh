#!/usr/bin/env bash
# End-to-end check that the CLI owns the data-plane lifecycle and that
# tracekit query can read what it emitted.
#
# The config has no interfaces, so this needs neither root nor /dev/net/tun.
# The CLI runs for a bounded duration, then tracekit query selects the
# dataplane.* and udp.* events from the NDJSON segments.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"

if ! command -v go >/dev/null 2>&1 && [[ -x /usr/local/go/bin/go ]]; then
    export PATH=/usr/local/go/bin:$PATH
fi
command -v go >/dev/null 2>&1 || { echo "trace-query-smoke: go not found" >&2; exit 1; }

OUT=${OUT:-$ROOT/out/trace-query-smoke}
rm -rf "$OUT"
mkdir -p "$OUT"
CONFIG=$OUT/fwdstack.yaml
cat >"$CONFIG" <<EOF
log_level: info
trace: true
trace_path: $OUT/trace.ndjson
EOF

echo "trace-query-smoke: starting bounded data-plane lifecycle"
go run ./cmd/fwdstack -config "$CONFIG" -run-for 200ms >"$OUT/run.log" 2>&1 || {
    cat "$OUT/run.log" >&2
    echo "trace-query-smoke: CLI failed" >&2
    exit 1
}
grep -q "data plane started" "$OUT/run.log"
grep -q "forwarding=udp" "$OUT/run.log"
grep -q "data plane stopped (run_for_elapsed)" "$OUT/run.log"

echo "trace-query-smoke: querying tracekit"
QUERY=$(go run medivhc/tracekit/cmd/tracekit query --dir "$OUT" --event 'dataplane.*')
printf '%s\n' "$QUERY"

for want in dataplane.start dataplane.stop; do
    if ! grep -q "\"event\":\"$want\"" <<<"$QUERY"; then
        echo "trace-query-smoke: missing $want event" >&2
        exit 1
    fi
done
if ! grep -q '"reason":"run_for_elapsed"' <<<"$QUERY"; then
    echo "trace-query-smoke: dataplane.stop has no run_for_elapsed reason" >&2
    exit 1
fi

TRACE_IDS=$(grep -o '"trace":"[^"]*"' <<<"$QUERY" | sort -u | wc -l)
if [[ "$TRACE_IDS" -ne 1 ]]; then
    echo "trace-query-smoke: lifecycle events span $TRACE_IDS trace ids, want 1" >&2
    exit 1
fi

echo "trace-query-smoke: querying udp.* events"
UDP_QUERY=$(go run medivhc/tracekit/cmd/tracekit query --dir "$OUT" --event 'udp.*')
printf '%s\n' "$UDP_QUERY"
for want in udp.mux.open udp.mux.close; do
    if ! grep -q "\"event\":\"$want\"" <<<"$UDP_QUERY"; then
        echo "trace-query-smoke: missing $want event" >&2
        exit 1
    fi
done

echo "trace-query-smoke: PASS (events in $OUT)"
