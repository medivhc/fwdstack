#!/usr/bin/env bash
# Cross-platform release smoke test.
#
# This is the fast, repeatable check used before cutting a release when the
# change touches Windows Wintun, Android VpnService, darwin build targets,
# platform directories or signals. It deliberately exercises both the compiled
# targets and the host platform identity without needing a Windows/Mac machine,
# a TUN device or root.
#
#   ./scripts/smoke-xplat.sh
#   SMOKE_TARGETS="windows/amd64" ./scripts/smoke-xplat.sh
#
# The full test matrix still runs in CI: native short tests on windows-latest
# and macos-latest, and test-binary compilation for android/arm64. Real
# Wintun/Android acceptance remains a device/runner checklist in
# docs/PLATFORMS.md.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"

if ! command -v go >/dev/null 2>&1 && [[ -x /usr/local/go/bin/go ]]; then
    export PATH=/usr/local/go/bin:$PATH
fi
command -v go >/dev/null 2>&1 || { echo "smoke-xplat: go not found" >&2; exit 1; }

required=(
    README.md
    CHANGELOG.md
    VERSION
    docs/PLATFORMS.md
    docs/CONTRACT-MATRIX.md
    docs/INSTALL.md
    docs/RELEASE-NOTES-xplat.md
    docs/RELEASE.md
    scripts/cross-check.sh
)
for path in "${required[@]}"; do
    [[ -f "$path" ]] || { echo "smoke-xplat: missing $path" >&2; exit 1; }
done

echo "smoke-xplat: cross-compiling and compiling tests for non-host targets"
SMOKE_TARGETS=${SMOKE_TARGETS:-"windows/amd64 android/arm64 darwin/arm64"}
TARGETS="$SMOKE_TARGETS" ./scripts/cross-check.sh

echo "smoke-xplat: host platform, adapter and linux/darwin forwarding contracts"
CGO_ENABLED=0 go test -short -count=1 \
    -run 'TestPlatformSmoke|TestContract|TestXplat' \
    ./internal/platform ./internal/tunio/... ./internal/wintun ./internal/contracts

echo "smoke-xplat: ICMP/UDP/TCP layered forwarding assertions"
if ! LAYERED=$(CGO_ENABLED=0 go test -short -count=1 -v \
    -run '^TestXplatLayeredForwardingContract$' ./internal/contracts 2>&1); then
    printf '%s\n' "$LAYERED" >&2
    exit 1
fi
printf '%s\n' "$LAYERED"
for target in linux darwin; do
    for layer in ICMP UDP TCP; do
        count=$(grep -c -- "--- PASS: TestXplatLayeredForwardingContract/${target}/${layer}/" <<<"$LAYERED" || true)
        if ((count < 2)); then
            echo "smoke-xplat: ${target}/${layer} assertions = ${count}, want at least 2" >&2
            exit 1
        fi
    done
done
echo "smoke-xplat: layered assertions OK (ICMP/UDP/TCP >= 2 each on linux+darwin)"

echo "smoke-xplat: IPv6 ICMP/UDP/TCP layered forwarding assertions"
if ! LAYERED6=$(CGO_ENABLED=0 go test -short -count=1 -v \
    -run '^TestXplatIPv6LayeredForwardingContract$' ./internal/contracts 2>&1); then
    printf '%s\n' "$LAYERED6" >&2
    exit 1
fi
printf '%s\n' "$LAYERED6"
for target in linux darwin; do
    for layer in ICMPv6 UDPv6 TCPv6; do
        count=$(grep -c -- "--- PASS: TestXplatIPv6LayeredForwardingContract/${target}/${layer}/" <<<"$LAYERED6" || true)
        if ((count < 2)); then
            echo "smoke-xplat: ${target}/${layer} assertions = ${count}, want at least 2" >&2
            exit 1
        fi
    done
done
echo "smoke-xplat: IPv6 layered assertions OK (ICMPv6/UDPv6/TCPv6 >= 2 each on linux+darwin)"

echo "smoke-xplat: checking -platform-info fields"
INFO=$(CGO_ENABLED=0 go run ./cmd/fwdstack -platform-info)
for field in goos goarch cgo tun_backend vnet_hdr privileges config_dir state_dir shutdown_signals; do
    grep -q "^${field}=" <<<"$INFO" || {
        echo "smoke-xplat: -platform-info missing field $field" >&2
        exit 1
    }
done
grep -qx 'cgo=false' <<<"$INFO" || {
    echo "smoke-xplat: release smoke must be cgo-free" >&2
    exit 1
}

echo "smoke-xplat: version metadata"
VERSION=$(tr -d '[:space:]' <VERSION)
[[ -n "$VERSION" ]] || { echo "smoke-xplat: empty VERSION" >&2; exit 1; }
grep -Fq "$VERSION" docs/RELEASE.md || {
    echo "smoke-xplat: docs/RELEASE.md does not mention VERSION=$VERSION" >&2
    exit 1
}
grep -Fq "$VERSION" docs/RELEASE-NOTES-xplat.md || {
    echo "smoke-xplat: docs/RELEASE-NOTES-xplat.md does not mention VERSION=$VERSION" >&2
    exit 1
}
echo "smoke-xplat: VERSION=$VERSION"
echo "smoke-xplat: $INFO"
echo "smoke-xplat: OK (cross targets: $SMOKE_TARGETS)"
