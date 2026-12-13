#!/usr/bin/env bash
# Cross-compile fwdstack for the supported non-Linux targets and compile every
# test binary. Android and darwin test binaries cannot execute on a Linux CI
# host, so -exec=true checks compilation without running the tests; Windows runs
# its tests natively on windows-latest and darwin on macos-latest.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"

if ! command -v go >/dev/null 2>&1 && [[ -x /usr/local/go/bin/go ]]; then
    export PATH=/usr/local/go/bin:$PATH
fi
command -v go >/dev/null 2>&1 || { echo "cross-check: go not found" >&2; exit 1; }

TARGETS=${TARGETS:-"windows/amd64 android/arm64 darwin/arm64 darwin/amd64"}
for target in $TARGETS; do
    GOOS=${target%/*}
    GOARCH=${target#*/}
    echo "cross-check: building ${GOOS}/${GOARCH} (CGO_ENABLED=0)"
    CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" go build ./...
    echo "cross-check: compiling tests for ${GOOS}/${GOARCH} (CGO_ENABLED=0)"
    CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" go test -exec=true -count=1 ./...
done

echo "cross-check: all targets compiled"
