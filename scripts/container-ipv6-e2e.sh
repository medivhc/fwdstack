#!/usr/bin/env bash
# Run the real-TUN IPv6 data-plane check inside a Linux container.
#
# The image is built from scripts/container/ipv6-e2e.Dockerfile when it is not
# present locally. The container needs /dev/net/tun and NET_ADMIN; IPv6 is
# enabled explicitly because Docker's default bridge disables it.
#
#   ./scripts/container-ipv6-e2e.sh
#   IMAGE=fwdstack-ipv6-e2e:local ./scripts/container-ipv6-e2e.sh
#   E2E_OUT=/tmp/e2e-ipv6.json ./scripts/container-ipv6-e2e.sh
#
# The host go module cache is mounted read-only so the check works offline and
# does not redownload tracekit/yaml.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"

IMAGE=${IMAGE:-fwdstack-ipv6-e2e:local}
DOCKER=${DOCKER:-docker}
E2E_OUT=${E2E_OUT:-/src/out/e2e-ipv6-container.json}
TUN=${TUN:-fwdst7}

command -v "$DOCKER" >/dev/null 2>&1 || {
    echo "container-ipv6-e2e: missing $DOCKER" >&2
    exit 1
}
[[ -e /dev/net/tun ]] || {
    echo "container-ipv6-e2e: /dev/net/tun is missing on the host" >&2
    exit 1
}

if ! "$DOCKER" image inspect "$IMAGE" >/dev/null 2>&1; then
    "$DOCKER" build -f scripts/container/ipv6-e2e.Dockerfile -t "$IMAGE" .
fi

GOMODCACHE=$("${GO:-go}" env GOMODCACHE 2>/dev/null || true)
if [[ -z "$GOMODCACHE" && -x /usr/local/go/bin/go ]]; then
    GOMODCACHE=$(/usr/local/go/bin/go env GOMODCACHE 2>/dev/null || true)
fi
MOUNTS=(-v "$ROOT:/src")
if [[ -n "$GOMODCACHE" && -d "$GOMODCACHE" ]]; then
    MOUNTS+=(-v "$GOMODCACHE:/go/pkg/mod:ro")
fi

COMMIT=${E2E_COMMIT:-$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)}
GIT_DIRTY=${E2E_GIT_DIRTY:-$(git -C "$ROOT" status --porcelain --untracked-files=no 2>/dev/null | grep -q . && echo yes || echo no)}

echo "container-ipv6-e2e: image=$IMAGE tun=$TUN out=$E2E_OUT"
"$DOCKER" run --rm \
    --device /dev/net/tun \
    --cap-add NET_ADMIN \
    --sysctl net.ipv6.conf.all.disable_ipv6=0 \
    --sysctl net.ipv6.conf.default.disable_ipv6=0 \
    -e CONTAINER_IMAGE="$IMAGE" \
    -e E2E_COMMIT="$COMMIT" \
    -e E2E_GIT_DIRTY="$GIT_DIRTY" \
    -e E2E_OUT="$E2E_OUT" \
    -e TUN="$TUN" \
    "${MOUNTS[@]}" \
    -w /src \
    "$IMAGE" \
    bash scripts/e2e-ipv6.sh
