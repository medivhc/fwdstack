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

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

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
SMOKE_TARGETS=${SMOKE_TARGETS:-"windows/amd64 android/arm64 darwin/arm64 darwin/amd64"}
TARGETS="$SMOKE_TARGETS" ./scripts/cross-check.sh

echo "smoke-xplat: linux/darwin/android/windows IPv4 data-plane profile (simulated targets, host execution)"
if ! IPV4_MATRIX=$(CGO_ENABLED=0 go test -short -count=1 -v \
    -run '^TestXplatProtocolMatrix$' ./internal/contracts 2>&1); then
    printf '%s\n' "$IPV4_MATRIX" >&2
    exit 1
fi
printf '%s\n' "$IPV4_MATRIX"
for target in linux darwin android windows; do
    for spec in ICMP:2 UDP:3 TCP:2; do
        protocol=${spec%%:*}
        want=${spec##*:}
        count=$(grep -c -- "--- PASS: TestXplatProtocolMatrix/${protocol}/.*/${target}" <<<"$IPV4_MATRIX" || true)
        if ((count != want)); then
            echo "smoke-xplat: ${target}/${protocol} matrix leaves = ${count}, want exactly ${want}" >&2
            exit 1
        fi
    done
done
echo "smoke-xplat: IPv4 profile matrix OK (7 cases x 4 targets = 28 leaves)"

echo "smoke-xplat: linux/darwin/android/windows IPv6 data-plane profile (simulated targets, host execution)"
if ! DARWIN_MATRIX6=$(CGO_ENABLED=0 go test -short -count=1 -v \
    -run '^TestXplatIPv6ProtocolMatrix$' ./internal/contracts 2>&1); then
    printf '%s\n' "$DARWIN_MATRIX6" >&2
    exit 1
fi
printf '%s\n' "$DARWIN_MATRIX6"
for target in linux darwin android windows; do
    for spec in ICMPv6:6 UDPv6:7 TCPv6:6; do
        protocol=${spec%%:*}
        want=${spec##*:}
        count=$(grep -c -- "--- PASS: TestXplatIPv6ProtocolMatrix/${protocol}/.*/${target}" <<<"$DARWIN_MATRIX6" || true)
        if ((count != want)); then
            echo "smoke-xplat: ${target}/${protocol} matrix leaves = ${count}, want exactly ${want}" >&2
            exit 1
        fi
    done
done
for case in ICMPv6/packet-too-big UDPv6/zero-checksum-rejected UDPv6/bad-length-rejected TCPv6/bad-checksum-rejected; do
    for target in linux darwin android windows; do
        grep -q -- "--- PASS: TestXplatIPv6ProtocolMatrix/${case}/${target}" <<<"$DARWIN_MATRIX6" || {
            echo "smoke-xplat: ${target} IPv6 edge case ${case} did not pass" >&2
            exit 1
        }
    done
done
echo "smoke-xplat: IPv6 profile matrix OK (19 cases x 4 targets = 76 leaves)"

echo "smoke-xplat: darwin binaries (arm64 + amd64 identity and backend isolation)"
for arch in arm64 amd64; do
    bin="$WORK/fwdstack-darwin-$arch"
    CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -o "$bin" ./cmd/fwdstack
    settings=$(go version -m "$bin")
    grep -q 'GOOS=darwin' <<<"$settings" || {
        echo "smoke-xplat: darwin/$arch build settings do not report GOOS=darwin" >&2
        exit 1
    }
    grep -q "GOARCH=$arch" <<<"$settings" || {
        echo "smoke-xplat: darwin/$arch build settings do not report GOARCH=$arch" >&2
        exit 1
    }
    grep -aqF 'unsupported (build-only)' "$bin" || {
        echo "smoke-xplat: darwin/$arch binary is missing the build-only TUN backend" >&2
        exit 1
    }
    for marker in 'Linux TUN (/dev/net/tun)' 'Wintun (wintun.dll)'; do
        if grep -aqF "$marker" "$bin"; then
            echo "smoke-xplat: darwin/$arch binary leaked foreign backend marker: $marker" >&2
            exit 1
        fi
    done
    echo "smoke-xplat: darwin/$arch binary identity OK"
done

echo "smoke-xplat: android binary (arm64 identity and backend isolation)"
bin="$WORK/fwdstack-android-arm64"
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build -o "$bin" ./cmd/fwdstack
settings=$(go version -m "$bin")
grep -q 'GOOS=android' <<<"$settings" || {
    echo "smoke-xplat: android/arm64 build settings do not report GOOS=android" >&2
    exit 1
}
grep -q 'GOARCH=arm64' <<<"$settings" || {
    echo "smoke-xplat: android/arm64 build settings do not report GOARCH=arm64" >&2
    exit 1
}
grep -aqF 'Android VpnService fd' "$bin" || {
    echo "smoke-xplat: android/arm64 binary is missing the VpnService fd backend" >&2
    exit 1
}
for marker in 'Linux TUN (/dev/net/tun)' 'Wintun (wintun.dll)'; do
    if grep -aqF "$marker" "$bin"; then
        echo "smoke-xplat: android/arm64 binary leaked foreign backend marker: $marker" >&2
        exit 1
    fi
done
echo "smoke-xplat: android/arm64 binary identity OK"

echo "smoke-xplat: android platform and VpnService fd contracts (compile-only)"
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go test -exec=true -count=1 \
    -run 'TestPlatformSmokeAndroid' ./internal/platform
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go test -exec=true -count=1 \
    -run 'TestContractAndroid' ./internal/tunio ./internal/tunio/tundev
echo "smoke-xplat: android contracts compile OK"

echo "smoke-xplat: windows binary (amd64 identity and backend isolation)"
bin="$WORK/fwdstack-windows-amd64.exe"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o "$bin" ./cmd/fwdstack
settings=$(go version -m "$bin")
grep -q 'GOOS=windows' <<<"$settings" || {
    echo "smoke-xplat: windows/amd64 build settings do not report GOOS=windows" >&2
    exit 1
}
grep -q 'GOARCH=amd64' <<<"$settings" || {
    echo "smoke-xplat: windows/amd64 build settings do not report GOARCH=amd64" >&2
    exit 1
}
grep -aqF 'Wintun (wintun.dll)' "$bin" || {
    echo "smoke-xplat: windows/amd64 binary is missing the Wintun backend" >&2
    exit 1
}
for marker in 'Linux TUN (/dev/net/tun)' 'Android VpnService fd'; do
    if grep -aqF "$marker" "$bin"; then
        echo "smoke-xplat: windows/amd64 binary leaked foreign backend marker: $marker" >&2
        exit 1
    fi
done
echo "smoke-xplat: windows/amd64 binary identity OK"

echo "smoke-xplat: windows platform and Wintun contracts (compile-only)"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -exec=true -count=1 \
    -run 'TestPlatformSmokeWindows' ./internal/platform
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -exec=true -count=1 \
    -run 'TestContractWindows' ./internal/tunio
echo "smoke-xplat: windows contracts compile OK"

echo "smoke-xplat: host platform, adapter and linux/darwin/android/windows forwarding contracts"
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
for target in linux darwin android windows; do
    for layer in ICMP UDP TCP; do
        count=$(grep -c -- "--- PASS: TestXplatLayeredForwardingContract/${target}/${layer}/" <<<"$LAYERED" || true)
        if ((count < 2)); then
            echo "smoke-xplat: ${target}/${layer} assertions = ${count}, want at least 2" >&2
            exit 1
        fi
    done
done
echo "smoke-xplat: layered assertions OK (ICMP/UDP/TCP >= 2 each on linux+darwin+android+windows)"

echo "smoke-xplat: IPv6 ICMP/UDP/TCP layered forwarding assertions"
if ! LAYERED6=$(CGO_ENABLED=0 go test -short -count=1 -v \
    -run '^TestXplatIPv6LayeredForwardingContract$' ./internal/contracts 2>&1); then
    printf '%s\n' "$LAYERED6" >&2
    exit 1
fi
printf '%s\n' "$LAYERED6"
for target in linux darwin android windows; do
    for layer in ICMPv6 UDPv6 TCPv6; do
        count=$(grep -c -- "--- PASS: TestXplatIPv6LayeredForwardingContract/${target}/${layer}/" <<<"$LAYERED6" || true)
        if ((count < 2)); then
            echo "smoke-xplat: ${target}/${layer} assertions = ${count}, want at least 2" >&2
            exit 1
        fi
    done
done
echo "smoke-xplat: IPv6 layered assertions OK (ICMPv6/UDPv6/TCPv6 >= 2 each on linux+darwin+android+windows)"

echo "smoke-xplat: IPv6 extension header assertions"
if ! EXT6=$(CGO_ENABLED=0 go test -short -count=1 -v \
    -run '^TestXplatIPv6ExtensionHeaderContract$' ./internal/contracts 2>&1); then
    printf '%s\n' "$EXT6" >&2
    exit 1
fi
printf '%s\n' "$EXT6"
for target in linux darwin android windows; do
    count=$(grep -c -- "--- PASS: TestXplatIPv6ExtensionHeaderContract/${target}/" <<<"$EXT6" || true)
    if ((count != 14)); then
        echo "smoke-xplat: ${target}/ipv6-ext assertions = ${count}, want exactly 14" >&2
        exit 1
    fi
    for case in ah-header-lengths mixed-chain-order fragment-after-dest-options no-next-header truncated-ah-rejected fragment-before-dest-options non-first-fragment-opaque-payload; do
        grep -q -- "--- PASS: TestXplatIPv6ExtensionHeaderContract/${target}/${case}" <<<"$EXT6" || {
            echo "smoke-xplat: ${target} IPv6 extension case ${case} did not pass" >&2
            exit 1
        }
    done
done
echo "smoke-xplat: IPv6 extension header assertions OK (14 each on linux+darwin+android+windows)"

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

echo "smoke-xplat: checking -platform-info backend identity"
info_value() { sed -n "s/^$1=//p" <<<"$INFO"; }
HOST_GOOS=$(go env GOOS)
HOST_GOARCH=$(go env GOARCH)
[[ "$(info_value goos)" == "$HOST_GOOS" ]] || {
    echo "smoke-xplat: goos=$(info_value goos), go env reports $HOST_GOOS" >&2
    exit 1
}
[[ "$(info_value goarch)" == "$HOST_GOARCH" ]] || {
    echo "smoke-xplat: goarch=$(info_value goarch), go env reports $HOST_GOARCH" >&2
    exit 1
}
case "$HOST_GOOS" in
    linux)
        [[ "$(info_value tun_backend)" == "Linux TUN (/dev/net/tun)" ]] || {
            echo "smoke-xplat: linux tun_backend=$(info_value tun_backend)" >&2
            exit 1
        }
        [[ "$(info_value vnet_hdr)" == "true" ]] || {
            echo "smoke-xplat: linux vnet_hdr=$(info_value vnet_hdr), want true" >&2
            exit 1
        }
        ;;
    windows)
        [[ "$(info_value tun_backend)" == "Wintun (wintun.dll)" ]] || {
            echo "smoke-xplat: windows tun_backend=$(info_value tun_backend)" >&2
            exit 1
        }
        [[ "$(info_value vnet_hdr)" == "false" ]] || {
            echo "smoke-xplat: windows vnet_hdr=$(info_value vnet_hdr), want false" >&2
            exit 1
        }
        ;;
    darwin)
        [[ "$(info_value tun_backend)" == "unsupported (build-only)" ]] || {
            echo "smoke-xplat: darwin tun_backend=$(info_value tun_backend)" >&2
            exit 1
        }
        [[ "$(info_value vnet_hdr)" == "false" ]] || {
            echo "smoke-xplat: darwin vnet_hdr=$(info_value vnet_hdr), want false" >&2
            exit 1
        }
        ;;
    *)
        [[ "$(info_value tun_backend)" == "unsupported (build-only)" ]] || {
            echo "smoke-xplat: ${HOST_GOOS} tun_backend=$(info_value tun_backend)" >&2
            exit 1
        }
        [[ "$(info_value vnet_hdr)" == "false" ]] || {
            echo "smoke-xplat: ${HOST_GOOS} vnet_hdr=$(info_value vnet_hdr), want false" >&2
            exit 1
        }
        ;;
esac
for field in config_dir state_dir shutdown_signals; do
    [[ -n "$(info_value "$field")" ]] || {
        echo "smoke-xplat: -platform-info has an empty $field" >&2
        exit 1
    }
done
echo "smoke-xplat: backend identity OK (${HOST_GOOS}/${HOST_GOARCH}, cgo=false)"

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

echo "smoke-xplat: building and executing the host binary"
BIN="$WORK/fwdstack"
[[ "$HOST_GOOS" == "windows" ]] && BIN="$BIN.exe"
CGO_ENABLED=0 go build -o "$BIN" ./cmd/fwdstack
VER=$("$BIN" -version)
grep -q '^fwdstack ' <<<"$VER" || {
    echo "smoke-xplat: unexpected -version output: $VER" >&2
    exit 1
}
grep -Fq "$VERSION" <<<"$VER" || {
    echo "smoke-xplat: -version does not mention VERSION=$VERSION: $VER" >&2
    exit 1
}
BIN_INFO=$("$BIN" -platform-info)
for field in goos goarch cgo tun_backend vnet_hdr; do
    [[ "$(sed -n "s/^${field}=//p" <<<"$BIN_INFO")" == "$(info_value "$field")" ]] || {
        echo "smoke-xplat: binary ${field}=$(sed -n "s/^${field}=//p" <<<"$BIN_INFO"), go run reports $(info_value "$field")" >&2
        exit 1
    }
done
CFG=$("$BIN" -config examples/fwdstack.yaml -check-config)
grep -Fq 'configuration OK' <<<"$CFG" || {
    echo "smoke-xplat: valid config was not accepted: $CFG" >&2
    exit 1
}
printf 'routes:\n  - dst: 10.0.0.0/8\n    gateway: fd00::1\n' >"$WORK/invalid.yaml"
if "$BIN" -config "$WORK/invalid.yaml" -check-config >"$WORK/invalid.out" 2>&1; then
    echo "smoke-xplat: invalid config was accepted" >&2
    exit 1
fi
grep -Fq 'invalid configuration' "$WORK/invalid.out" || {
    echo "smoke-xplat: invalid config failed without a validation error" >&2
    cat "$WORK/invalid.out" >&2
    exit 1
}
echo "smoke-xplat: host binary and config validation OK ($VER)"

echo "smoke-xplat: OK (cross targets: $SMOKE_TARGETS)"
