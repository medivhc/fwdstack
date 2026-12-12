#!/usr/bin/env bash
# Pre-release E2E checklist: build -> smoke -> example topology -> report.
#
# One command runs the release gate in order and writes a machine-readable and
# human-readable report under out/release-e2e/:
#
#   ./scripts/release-e2e.sh
#
# Stages:
#   build     gofmt, go build, go vet, go test, scripts/release.sh tarball
#   smoke     scripts/smoke-xplat.sh and scripts/chaos-drill.sh
#   topology  scripts/e2e-product.sh (real TUN ICMP/UDP/TCP) using the demo
#             binary unpacked from the release tarball
#   report    out/release-e2e/release-e2e-report.{md,json}
#
# The topology stage needs Linux, root and /dev/net/tun. On a host without
# those, run `RELEASE_E2E_SKIP_TUN=1 ./scripts/release-e2e.sh`; the report then
# marks the stage as skipped.
#
# Environment:
#   RELEASE_E2E_OUT            report/artifact root (default out/release-e2e)
#   RELEASE_E2E_ARTIFACT_DIR   release tarball directory (default $OUT/artifacts)
#   RELEASE_E2E_SKIP_BUILD=1   skip the build stage
#   RELEASE_E2E_SKIP_SMOKE=1   skip the smoke stage
#   RELEASE_E2E_SKIP_TUN=1     skip the real-TUN topology stage
#   TUN / STACK_IP / HOST_IP / TCP_PORT / UDP_PORT / BACKEND_PORT
#                              forwarded to scripts/e2e-product.sh
#
# Exit status is 0 only when every enabled stage passes.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"

if ! command -v go >/dev/null 2>&1 && [[ -x /usr/local/go/bin/go ]]; then
    export PATH=/usr/local/go/bin:$PATH
fi

VERSION=$(tr -d '[:space:]' <VERSION)
OUT=${RELEASE_E2E_OUT:-$ROOT/out/release-e2e}
ARTIFACT_DIR=${RELEASE_E2E_ARTIFACT_DIR:-$OUT/artifacts}
BASELINE=${E2E_OUT:-$OUT/e2e-baseline.json}
LOGDIR=$OUT/logs
STAGES_TSV=$OUT/stages.tsv
UNPACK_DIR=$OUT/unpacked
TUN=${TUN:-fwdrel0}
SKIP_BUILD=${RELEASE_E2E_SKIP_BUILD:-0}
SKIP_SMOKE=${RELEASE_E2E_SKIP_SMOKE:-0}
SKIP_TUN=${RELEASE_E2E_SKIP_TUN:-0}
STARTED_AT=$(date -u '+%Y-%m-%dT%H:%M:%SZ')

STAGE_NAMES=()
STAGE_STATUS=()
STAGE_MS=()
STAGE_LOGS=()
OVERALL=pass
TARBALL=""
TARBALL_SHA=""
DEMO_BIN=""

mkdir -p "$OUT" "$LOGDIR" "$ARTIFACT_DIR"
: >"$STAGES_TSV"

fail() {
    echo "release-e2e: $*" >&2
    exit 2
}

need() {
    command -v "$1" >/dev/null 2>&1 || fail "missing command: $1"
}

now_ns() { date +%s%N; }

run_stage() {
    local name=$1
    shift
    local log="$LOGDIR/$name.log"
    local start end rc ms status
    echo "release-e2e: ----- $name -----"
    start=$(now_ns)
    set +e
    "$@" 2>&1 | tee "$log"
    rc=${PIPESTATUS[0]}
    set -e
    end=$(now_ns)
    ms=$(((end - start) / 1000000))
    if [[ $rc -eq 0 ]]; then
        status=pass
    else
        status=fail
    fi
    STAGE_NAMES+=("$name")
    STAGE_STATUS+=("$status")
    STAGE_MS+=("$ms")
    STAGE_LOGS+=("$log")
    printf '%s\t%s\t%s\t%s\n' "$name" "$status" "$ms" "$log" >>"$STAGES_TSV"
    echo "release-e2e: $name: $status (${ms}ms)"
    return $rc
}

record_skip() {
    local name=$1
    local reason=$2
    STAGE_NAMES+=("$name")
    STAGE_STATUS+=("skipped")
    STAGE_MS+=("0")
    STAGE_LOGS+=("")
    printf '%s\tskipped\t0\t%s\n' "$name" "$reason" >>"$STAGES_TSV"
    echo "release-e2e: $name: skipped ($reason)"
}

stage_build() {
    local unformatted
    # Tracked Go files only: local worktrees/scratches under ignored paths must
    # not make the release gate fail or wander outside the module.
    unformatted=$(git ls-files -z '*.go' | xargs -0 gofmt -l)
    test -z "$unformatted" || {
        echo "release-e2e: gofmt found unformatted files:" >&2
        echo "$unformatted" >&2
        return 1
    }
    go build ./...
    go vet ./...
    go test ./... -count=1
    ./scripts/release.sh "$VERSION" "$ARTIFACT_DIR"
}

stage_smoke() {
    ./scripts/smoke-xplat.sh
    ./scripts/chaos-drill.sh
}

stage_topology() {
    [[ $EUID -eq 0 ]] || {
        echo "release-e2e: topology needs root; rerun with RELEASE_E2E_SKIP_TUN=1" >&2
        return 1
    }
    [[ -e /dev/net/tun ]] || {
        echo "release-e2e: /dev/net/tun is missing (try: modprobe tun)" >&2
        return 1
    }
    local demo=${DEMO_BIN:-}
    DEMO="$demo" TUN="$TUN" E2E_OUT="$BASELINE" ./scripts/e2e-product.sh
}

prepare_artifact() {
    TARBALL=$(ls -1t "$ARTIFACT_DIR"/fwdstack-"$VERSION"-linux-*.tar.gz 2>/dev/null | head -1 || true)
    [[ -n "$TARBALL" ]] || return 1
    TARBALL_SHA=$(awk '{print $1}' "$TARBALL.sha256" 2>/dev/null || true)
    rm -rf "$UNPACK_DIR"
    mkdir -p "$UNPACK_DIR"
    tar -C "$UNPACK_DIR" -xzf "$TARBALL"
    DEMO_BIN=$(find "$UNPACK_DIR" -maxdepth 4 -type f -name fwdstack-demo | head -1)
    [[ -n "$DEMO_BIN" ]] && [[ -x "$DEMO_BIN" ]] || {
        echo "release-e2e: released fwdstack-demo not found in $TARBALL" >&2
        return 1
    }
    echo "release-e2e: artifact $TARBALL"
    echo "release-e2e: sha256   ${TARBALL_SHA:-unknown}"
    echo "release-e2e: demo     $DEMO_BIN"
}

write_report() {
    local commit branch dirty kernel hostname gover arch
    commit=$(git rev-parse --short HEAD 2>/dev/null || echo unknown)
    branch=$(git symbolic-ref -q --short HEAD 2>/dev/null || echo detached)
    dirty=$(git status --porcelain --untracked-files=no 2>/dev/null | grep -q . && echo yes || echo no)
    kernel=$(uname -sr)
    hostname=$(hostname 2>/dev/null || echo unknown)
    gover=$(go version 2>/dev/null | awk '{print $3}' || echo unknown)
    arch=$(uname -m)

    VERSION="$VERSION" COMMIT="$commit" BRANCH="$branch" DIRTY="$dirty" \
    KERNEL="$kernel" HOSTNAME="$hostname" GOVER="$gover" ARCH="$arch" \
    STARTED_AT="$STARTED_AT" OVERALL="$OVERALL" TUN="$TUN" \
    BASELINE="$BASELINE" TARBALL="$TARBALL" TARBALL_SHA="$TARBALL_SHA" \
    DEMO_BIN="$DEMO_BIN" STAGES_TSV="$STAGES_TSV" OUT="$OUT" \
    python3 - <<'PY'
import json
import os
import sys


def env(name, default=""):
    return os.environ.get(name, default)


def load_stages(path):
    stages = []
    if not os.path.exists(path):
        return stages
    with open(path) as f:
        for line in f:
            line = line.rstrip("\n")
            if not line:
                continue
            name, status, ms, log = line.split("\t", 3)
            stages.append({"name": name, "status": status,
                           "duration_ms": int(ms), "log": log})
    return stages


def load_baseline(path):
    if not os.path.exists(path):
        return None
    try:
        with open(path) as f:
            return json.load(f)
    except (OSError, ValueError):
        return None


out = env("OUT", "out/release-e2e")
stages = load_stages(env("STAGES_TSV"))
baseline = load_baseline(env("BASELINE"))
result = env("OVERALL", "fail")
doc = {
    "version": env("VERSION"),
    "commit": env("COMMIT"),
    "branch": env("BRANCH"),
    "git_dirty": env("DIRTY") == "yes",
    "started_at": env("STARTED_AT"),
    "host": {
        "hostname": env("HOSTNAME"),
        "kernel": env("KERNEL"),
        "arch": env("ARCH"),
        "go": env("GOVER"),
    },
    "overall": result,
    "stages": stages,
    "artifact": {
        "tarball": env("TARBALL"),
        "sha256": env("TARBALL_SHA"),
        "demo": env("DEMO_BIN"),
    },
    "topology": baseline,
    "notes": {
        "tun": env("TUN"),
        "baseline": env("BASELINE"),
    },
}
json_path = os.path.join(out, "release-e2e-report.json")
with open(json_path, "w") as f:
    json.dump(doc, f, indent=2, sort_keys=True)
    f.write("\n")


def fmt_ms(ms):
    if ms < 1000:
        return "%d ms" % ms
    return "%.1f s" % (ms / 1000.0)


def table_topology(t):
    if not t:
        return ["_topology stage not run_"]
    rows = ["| path | result |", "|---|---|"]
    icmp = t.get("icmp") or {}
    udp = t.get("udp") or {}
    tcp = t.get("tcp") or {}
    rows.append("| ICMP | sent=%s received=%s loss=%s%% rtt_avg=%s ms |" % (
        icmp.get("sent"), icmp.get("received"), icmp.get("loss_pct"),
        icmp.get("rtt_avg_ms")))
    rows.append("| UDP | sent=%s received=%s avg_rtt=%s ms |" % (
        udp.get("sent"), udp.get("received"), udp.get("avg_rtt_ms")))
    rows.append("| TCP | small=%s B large=%s B %.3f s %s Mb/s |" % (
        tcp.get("small_bytes"), tcp.get("large_bytes"),
        tcp.get("large_seconds") or 0.0, tcp.get("large_speed_mbps")))
    rows.append("| result | `%s` |" % t.get("result"))
    return rows


lines = []
lines.append("# fwdstack release E2E report")
lines.append("")
lines.append("- version: `%s`" % doc["version"])
lines.append("- commit: `%s` (branch `%s`, dirty=%s)" %
             (doc["commit"], doc["branch"], doc["git_dirty"]))
lines.append("- started: `%s`" % doc["started_at"])
lines.append("- host: `%s` / `%s` / `%s` / `%s`" %
             (doc["host"]["hostname"], doc["host"]["kernel"],
              doc["host"]["arch"], doc["host"]["go"]))
lines.append("- overall: **%s**" % doc["overall"].upper())
lines.append("")
lines.append("## Stages")
lines.append("")
lines.append("| stage | result | duration | log |")
lines.append("|---|---|---|---|")
for s in stages:
    lines.append("| %s | %s | %s | `%s` |" % (
        s["name"], s["status"], fmt_ms(s["duration_ms"]), s["log"]))
lines.append("")
lines.append("## Release artifact")
lines.append("")
lines.append("- tarball: `%s`" % doc["artifact"]["tarball"])
lines.append("- sha256: `%s`" % doc["artifact"]["sha256"])
lines.append("- released demo: `%s`" % doc["artifact"]["demo"])
lines.append("")
lines.append("## Example topology (real TUN)")
lines.append("")
lines.extend(table_topology(baseline))
lines.append("")
if baseline:
    lines.append("- demo stats: `%s`" % baseline.get("demo_stats"))
    lines.append("- baseline: `%s`" % doc["notes"]["baseline"])
    lines.append("")
md_path = os.path.join(out, "release-e2e-report.md")
with open(md_path, "w") as f:
    f.write("\n".join(lines) + "\n")

print("release-e2e: report %s" % md_path)
print("release-e2e: report %s" % json_path)
PY
}

need go
need python3
need git
need tar
need sha256sum
[[ -n "$VERSION" ]] || fail "empty VERSION"

if [[ "$SKIP_BUILD" == "1" ]]; then
    record_skip build "RELEASE_E2E_SKIP_BUILD=1"
elif run_stage build stage_build; then
    prepare_artifact || {
        echo "release-e2e: could not prepare release artifact" >&2
        OVERALL=fail
    }
else
    OVERALL=fail
fi

if [[ "$SKIP_SMOKE" == "1" ]]; then
    record_skip smoke "RELEASE_E2E_SKIP_SMOKE=1"
elif [[ "$OVERALL" != "pass" ]]; then
    record_skip smoke "build stage did not pass"
else
    run_stage smoke stage_smoke || OVERALL=fail
fi

if [[ "$SKIP_TUN" == "1" ]]; then
    record_skip topology "RELEASE_E2E_SKIP_TUN=1"
elif [[ "$OVERALL" != "pass" ]]; then
    record_skip topology "previous stage did not pass"
else
    run_stage topology stage_topology || OVERALL=fail
fi

write_report

echo "release-e2e: overall $OVERALL"
[[ "$OVERALL" == "pass" ]] || exit 1
