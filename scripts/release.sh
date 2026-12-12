#!/usr/bin/env bash
# Build a repeatable fwdstack release tarball and verify the unpacked binary.
#
#   scripts/release.sh [version] [output-dir]
#
# The project is pure Go, so a Python wheel is not applicable. The release
# artifact is a Linux tar.gz containing the CLI, the demo binary, docs and the
# example configuration, plus a SHA-256 checksum.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"

if ! command -v go >/dev/null 2>&1 && [[ -x /usr/local/go/bin/go ]]; then
    export PATH=/usr/local/go/bin:$PATH
fi
command -v go >/dev/null 2>&1 || { echo "release: go not found" >&2; exit 1; }

VERSION=${1:-$(tr -d '[:space:]' <VERSION)}
OUT=${2:-${OUT:-$ROOT/dist}}
GOOS=${GOOS:-linux}
GOARCH=${GOARCH:-$(go env GOARCH)}
COMMIT=$(git rev-parse --short HEAD 2>/dev/null || echo unknown)
DATE=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
MODULE=github.com/medivhc/fwdstack

if [[ "$GOOS" != "linux" ]]; then
    echo "release: only linux artifacts are supported (GOOS=$GOOS)" >&2
    exit 1
fi
case "$GOARCH" in
    amd64|arm64) ;;
    *) echo "release: unsupported GOARCH=$GOARCH (want amd64 or arm64)" >&2; exit 1 ;;
esac

NAME="fwdstack-${VERSION}-${GOOS}-${GOARCH}"
STAGE=$(mktemp -d)
WORK=$(mktemp -d)
trap 'rm -rf "$STAGE" "$WORK"' EXIT
PKGROOT="$STAGE/$NAME"

mkdir -p "$PKGROOT/bin" "$OUT"
LDFLAGS="-s -w"
LDFLAGS+=" -X ${MODULE}/internal/version.Version=${VERSION}"
LDFLAGS+=" -X ${MODULE}/internal/version.Commit=${COMMIT}"
LDFLAGS+=" -X ${MODULE}/internal/version.Date=${DATE}"

echo "release: building $NAME (commit $COMMIT)"
CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" \
    go build -trimpath -ldflags "$LDFLAGS" -o "$PKGROOT/bin/fwdstack" ./cmd/fwdstack
CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" \
    go build -trimpath -ldflags "$LDFLAGS" -o "$PKGROOT/bin/fwdstack-demo" ./cmd/fwdstack-demo

cp README.md CHANGELOG.md VERSION "$PKGROOT/"
cp -a docs examples "$PKGROOT/"
mkdir -p "$PKGROOT/scripts"
cp scripts/e2e-product.sh scripts/chaos-drill.sh \
    scripts/cross-check.sh scripts/smoke-xplat.sh scripts/release-e2e.sh \
    "$PKGROOT/scripts/"

cat >"$PKGROOT/RELEASE-METADATA.txt" <<EOF
version=$VERSION
commit=$COMMIT
date=$DATE
goos=$GOOS
goarch=$GOARCH
go=$(go version | awk '{print $3}')
packaging=tarball
python_wheel=not-applicable
EOF

TARBALL="$OUT/${NAME}.tar.gz"
CHECKSUM="$TARBALL.sha256"
tar -C "$STAGE" -czf "$TARBALL" "$NAME"
(cd "$OUT" && sha256sum "$(basename "$TARBALL")" >"$(basename "$CHECKSUM")")
(cd "$OUT" && sha256sum -c "$(basename "$CHECKSUM")" >/dev/null)

# Smoke-test the artifact exactly as a user would: verify the checksum, unpack,
# run the binary and validate the bundled example configuration.
tar -C "$WORK" -xzf "$TARBALL"
UNPACKED="$WORK/$NAME"
grep -Fqx "version=$VERSION" "$UNPACKED/RELEASE-METADATA.txt" || {
    echo "release: metadata version mismatch" >&2
    exit 1
}
grep -Fqx "commit=$COMMIT" "$UNPACKED/RELEASE-METADATA.txt" || {
    echo "release: metadata commit mismatch" >&2
    exit 1
}
[[ -x "$UNPACKED/bin/fwdstack-demo" ]] || { echo "release: demo binary missing" >&2; exit 1; }
GOT_VERSION=$("$UNPACKED/bin/fwdstack" -version)
if [[ "$GOT_VERSION" != "fwdstack ${VERSION} (commit ${COMMIT}, built ${DATE})" ]]; then
    echo "release: version mismatch: $GOT_VERSION" >&2
    exit 1
fi
"$UNPACKED/bin/fwdstack" -config "$UNPACKED/examples/fwdstack.yaml" -check-config >/dev/null
PLATFORM_INFO=$("$UNPACKED/bin/fwdstack" -platform-info)
grep -Fqx "goos=linux" <<<"$PLATFORM_INFO" || { echo "release: platform-info goos mismatch" >&2; exit 1; }
grep -Fqx "cgo=false" <<<"$PLATFORM_INFO" || { echo "release: release binary is not cgo-free" >&2; exit 1; }
[[ -x "$UNPACKED/scripts/e2e-product.sh" ]] || { echo "release: e2e script missing" >&2; exit 1; }
[[ -x "$UNPACKED/scripts/chaos-drill.sh" ]] || { echo "release: chaos drill script missing" >&2; exit 1; }
[[ -x "$UNPACKED/scripts/cross-check.sh" ]] || { echo "release: cross-check script missing" >&2; exit 1; }
[[ -x "$UNPACKED/scripts/smoke-xplat.sh" ]] || { echo "release: xplat smoke script missing" >&2; exit 1; }
[[ -x "$UNPACKED/scripts/release-e2e.sh" ]] || { echo "release: release-e2e checklist script missing" >&2; exit 1; }
[[ -f "$UNPACKED/docs/CHAOS.md" ]] || { echo "release: chaos documentation missing" >&2; exit 1; }
[[ -f "$UNPACKED/docs/GA-CHECKLIST.md" ]] || { echo "release: GA checklist missing" >&2; exit 1; }
[[ -f "$UNPACKED/docs/INSTALL.md" ]] || { echo "release: install documentation missing" >&2; exit 1; }
[[ -f "$UNPACKED/docs/PLATFORMS.md" ]] || { echo "release: platform documentation missing" >&2; exit 1; }
[[ -f "$UNPACKED/docs/RELEASE-NOTES-xplat.md" ]] || { echo "release: xplat release notes missing" >&2; exit 1; }

echo "release: packed  $TARBALL"
echo "release: checksum $CHECKSUM"
echo "release: verified $GOT_VERSION"
echo "release: wheel    not applicable (pure Go, no Python package)"
