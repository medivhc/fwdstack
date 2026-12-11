#!/usr/bin/env bash
# End-to-end demo: a real curl process reaches a real Python HTTP server
# through the user-space TCP terminator on a TUN interface.
#
#   curl -> kernel route 198.18.0.0/24 -> TUN fwdst0
#        -> fwdstack-demo (native TCP state machine) -> 127.0.0.1:19000
#
# Requires Linux, root (TUN + address/route), Go, ip, curl, python3.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
TUN=${TUN:-fwdst0}
STACK_IP=${STACK_IP:-198.18.0.1}
HOST_IP=${HOST_IP:-198.18.0.2}
STACK_PORT=${STACK_PORT:-18080}
BACKEND_PORT=${BACKEND_PORT:-19000}
if ! command -v go >/dev/null 2>&1 && [[ -x /usr/local/go/bin/go ]]; then
    export PATH=/usr/local/go/bin:$PATH
fi
GO=${GO:-go}

WORK=$(mktemp -d)
PIDS=()

cd "$ROOT"

cleanup() {
    status=$?
    set +e
    for pid in "${PIDS[@]:-}"; do
        kill "$pid" 2>/dev/null
    done
    wait 2>/dev/null
    ip link del "$TUN" 2>/dev/null
    if [[ $status -ne 0 ]]; then
        echo "--- demo log ---" >&2
        cat "$WORK/demo.log" 2>/dev/null >&2
        echo "--- backend log ---" >&2
        cat "$WORK/backend.log" 2>/dev/null >&2
    fi
    rm -rf "$WORK"
    exit "$status"
}
trap cleanup EXIT INT TERM

fail() {
    echo "e2e: $*" >&2
    exit 1
}

if [[ $EUID -ne 0 ]]; then
    fail "root is required to create a TUN device and add a route"
fi
[[ -e /dev/net/tun ]] || fail "/dev/net/tun is missing"
for cmd in ip curl python3 sha256sum "$GO"; do
    command -v "$cmd" >/dev/null 2>&1 || fail "missing command: $cmd"
done
if ip link show "$TUN" >/dev/null 2>&1; then
    fail "interface $TUN already exists; set TUN=... to a free name"
fi

mkdir -p "$WORK/www"
printf 'fwdstack-e2e-marker-%s\n' "$(date +%s%N)" >"$WORK/www/marker.txt"
head -c 262144 /dev/urandom >"$WORK/www/payload.bin"

python3 -m http.server "$BACKEND_PORT" --bind 127.0.0.1 --directory "$WORK/www" \
    >"$WORK/backend.log" 2>&1 &
PIDS+=("$!")
BACKEND_PID=$!

for _ in $(seq 1 100); do
    curl -fsS --noproxy '*' --max-time 1 "http://127.0.0.1:$BACKEND_PORT/marker.txt" >/dev/null 2>&1 && break
    kill -0 "$BACKEND_PID" 2>/dev/null || fail "backend exited during startup"
    sleep 0.05
done

"$GO" build -o "$WORK/fwdstack-demo" ./cmd/fwdstack-demo

"$WORK/fwdstack-demo" \
    -tun "$TUN" \
    -listen "$STACK_IP:$STACK_PORT" \
    -backend "127.0.0.1:$BACKEND_PORT" \
    >"$WORK/demo.log" 2>&1 &
PIDS+=("$!")
DEMO_PID=$!

for _ in $(seq 1 100); do
    ip link show "$TUN" >/dev/null 2>&1 && break
    kill -0 "$DEMO_PID" 2>/dev/null || fail "demo exited before creating $TUN"
    sleep 0.05
done
ip link show "$TUN" >/dev/null 2>&1 || fail "TUN $TUN was not created"

ip link set "$TUN" up
ip addr add "$HOST_IP/24" dev "$TUN"

for _ in $(seq 1 100); do
    grep -q "fwdstack-demo: ready" "$WORK/demo.log" 2>/dev/null && break
    kill -0 "$DEMO_PID" 2>/dev/null || fail "demo exited during startup"
    sleep 0.05
done
grep -q "fwdstack-demo: ready" "$WORK/demo.log" || fail "demo did not become ready"

URL_BASE="http://$STACK_IP:$STACK_PORT"
curl -fsS --noproxy '*' --max-time 10 "$URL_BASE/marker.txt" -o "$WORK/marker.out"
cmp "$WORK/www/marker.txt" "$WORK/marker.out" || fail "small response mismatch"

curl -fsS --noproxy '*' --max-time 30 "$URL_BASE/payload.bin" -o "$WORK/payload.out"
cmp "$WORK/www/payload.bin" "$WORK/payload.out" || fail "large response mismatch"

if grep -q "fwdstack-demo: accepted" "$WORK/demo.log"; then
    :
else
    fail "demo did not log an accepted connection"
fi

kill -TERM "$DEMO_PID" 2>/dev/null || true
for _ in $(seq 1 100); do
    kill -0 "$DEMO_PID" 2>/dev/null || break
    sleep 0.05
done
STATS=$(grep 'fwdstack-demo: stats' "$WORK/demo.log" | tail -1 || true)

echo "PASS: curl -> TUN $TUN -> native TCP -> python backend"
echo "  small: $(wc -c <"$WORK/marker.out") bytes"
echo "  large: $(wc -c <"$WORK/payload.out") bytes, sha256 $(sha256sum "$WORK/payload.out" | cut -d' ' -f1)"
echo "  demo:  ${STATS:-stats line not captured}"
