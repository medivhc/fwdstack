#!/usr/bin/env bash
# Run the deterministic P7 GA fault-injection drills.
#
# The drills use a manual clock, an in-memory link and an injected ENOSPC trace
# probe, so they need no root, TUN, network namespace, netem or real disk full.
# Real staging recipes live in docs/CHAOS.md.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"

if ! command -v go >/dev/null 2>&1 && [[ -x /usr/local/go/bin/go ]]; then
    export PATH=/usr/local/go/bin:$PATH
fi
command -v go >/dev/null 2>&1 || { echo "chaos: go not found" >&2; exit 1; }

echo "chaos: node-disconnect / network-jitter / disk-full"
go test ./internal/chaos -run '^TestChaosDrills$' -count=1 -v

echo "chaos: degradation policy and alert hooks"
go test ./internal/resilience ./internal/alert -count=1

echo "chaos: trace storage fallback"
go test ./internal/trace -run 'TestDiskFullFallsBackToMemoryOnly|TestProbeStorage|TestCheckStorage' -count=1

echo "chaos: PASS (deterministic drills; run staging recipes from docs/CHAOS.md before GA)"
