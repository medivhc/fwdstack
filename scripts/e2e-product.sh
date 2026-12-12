#!/usr/bin/env bash
# Real-TUN end-to-end acceptance for ICMP, UDP and TCP.
#
#   ping -c 5       -> 198.18.0.1                     (ICMP echo)
#   UDP datagrams   -> 198.18.0.1:18081               (UDP echo)
#   curl            -> 198.18.0.1:18080 -> 127.0.0.1:19000 (python http.server)
#
# All three paths share one TUN device and one fwdstack-demo process. The
# script writes a JSON baseline (default: out/e2e-baseline.json) and fails if
# any path is corrupted, dropped, or unexpectedly slow to become ready.
#
# Requires Linux, root (TUN/address/route), Go, ip, ping, curl and python3.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"

TUN=${TUN:-fwdst0}
STACK_IP=${STACK_IP:-198.18.0.1}
HOST_IP=${HOST_IP:-198.18.0.2}
TCP_PORT=${TCP_PORT:-18080}
UDP_PORT=${UDP_PORT:-18081}
BACKEND_PORT=${BACKEND_PORT:-19000}
E2E_OUT=${E2E_OUT:-$ROOT/out/e2e-baseline.json}
GO=${GO:-go}

if ! command -v "$GO" >/dev/null 2>&1 && [[ -x /usr/local/go/bin/go ]]; then
    export PATH=/usr/local/go/bin:$PATH
    GO=go
fi

WORK=$(mktemp -d)
PIDS=()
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

[[ $EUID -eq 0 ]] || fail "root is required to create a TUN device and add a route"
[[ -e /dev/net/tun ]] || fail "/dev/net/tun is missing (try: modprobe tun)"
[[ -z "${STACK_IP##*:*}" ]] && fail "STACK_IP must be IPv4: $STACK_IP"
for cmd in ip ping curl python3 sha256sum; do
    command -v "$cmd" >/dev/null 2>&1 || fail "missing command: $cmd"
done
if [[ -n "${DEMO:-}" ]] && [[ ! -x "$DEMO" ]]; then
    fail "DEMO is not executable: $DEMO"
fi
if [[ -z "${DEMO:-}" ]] && [[ ! -x "$ROOT/bin/fwdstack-demo" ]]; then
    command -v "$GO" >/dev/null 2>&1 || fail "missing command: go (or provide bin/fwdstack-demo / DEMO=...)"
fi
ip link show "$TUN" >/dev/null 2>&1 && fail "interface $TUN already exists; set TUN=... to a free name"
ip route show | grep -qE "^${STACK_IP%.*}\.0/24" && fail "route for ${STACK_IP%.*}.0/24 already exists"

mkdir -p "$WORK/www" "$(dirname "$E2E_OUT")"
printf 'fwdstack-e2e-marker-%s\n' "$(date +%s%N)" >"$WORK/www/marker.txt"
head -c 262144 /dev/urandom >"$WORK/www/payload.bin"

python3 -m http.server "$BACKEND_PORT" --bind 127.0.0.1 --directory "$WORK/www" \
    >"$WORK/backend.log" 2>&1 &
BACKEND_PID=$!
PIDS+=("$BACKEND_PID")
for _ in $(seq 1 100); do
    curl -fsS --noproxy '*' --max-time 1 "http://127.0.0.1:$BACKEND_PORT/marker.txt" >/dev/null 2>&1 && break
    kill -0 "$BACKEND_PID" 2>/dev/null || fail "TCP backend exited during startup"
    sleep 0.05
done

if [[ -n "${DEMO:-}" ]]; then
    # Callers can point at an already built binary, e.g. the fwdstack-demo
    # unpacked from the release tarball by scripts/release-e2e.sh.
    :
elif [[ -x "$ROOT/bin/fwdstack-demo" ]]; then
    DEMO="$ROOT/bin/fwdstack-demo"
else
    DEMO="$WORK/fwdstack-demo"
    "$GO" build -trimpath -o "$DEMO" ./cmd/fwdstack-demo
fi

"$DEMO" \
    -tun "$TUN" \
    -listen "$STACK_IP:$TCP_PORT" \
    -udp "$STACK_IP:$UDP_PORT" \
    -backend "127.0.0.1:$BACKEND_PORT" \
    >"$WORK/demo.log" 2>&1 &
DEMO_PID=$!
PIDS+=("$DEMO_PID")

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

echo "e2e: ICMP"
python3 - "$STACK_IP" >"$WORK/ping.json" <<'PY'
import json, re, subprocess, sys
ip = sys.argv[1]
p = subprocess.run(["ping", "-c", "5", "-i", "0.2", "-W", "1", "-n", ip],
                   text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
out = p.stdout
loss = None
m = re.search(r"(\d+(?:\.\d+)?)%", out)
if m:
    loss = float(m.group(1))
avg = None
m = re.search(r"=\s*([\d.]+)/([\d.]+)/([\d.]+)", out)
if m:
    avg = float(m.group(2))
recv = None
m = re.search(r"(\d+)\s+(?:packets )?received", out)
if m:
    recv = int(m.group(1))
m = re.search(r"已接收\s*(\d+)\s*个包", out)
if m:
    recv = int(m.group(1))
print(json.dumps({"sent": 5, "received": recv, "loss_pct": loss,
                  "rtt_avg_ms": avg, "exit": p.returncode}))
sys.exit(0 if p.returncode == 0 and loss == 0 else 1)
PY
cat "$WORK/ping.json"

echo "e2e: UDP"
python3 - "$STACK_IP" "$UDP_PORT" >"$WORK/udp.json" <<'PY'
import json, socket, sys, time
ip, port = sys.argv[1], int(sys.argv[2])
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.settimeout(1.0)
sent = 5
recv = 0
rtts = []
for i in range(sent):
    msg = ("fwdstack-udp-%d-%d" % (i, time.time_ns())).encode()
    for _ in range(3):
        try:
            t = time.perf_counter()
            s.sendto(msg, (ip, port))
            data, _ = s.recvfrom(65535)
            dt = (time.perf_counter() - t) * 1000
        except socket.timeout:
            continue
        if data == msg:
            recv += 1
            rtts.append(dt)
            break
print(json.dumps({"sent": sent, "received": recv,
                  "avg_rtt_ms": round(sum(rtts) / len(rtts), 3) if rtts else None}))
sys.exit(0 if recv == sent else 1)
PY
cat "$WORK/udp.json"

echo "e2e: TCP"
curl -fsS --noproxy '*' --max-time 10 "http://$STACK_IP:$TCP_PORT/marker.txt" -o "$WORK/marker.out"
cmp "$WORK/www/marker.txt" "$WORK/marker.out" || fail "small TCP response mismatch"
LARGE_METRICS=$(curl -fsS --noproxy '*' --max-time 30 \
    -w '%{time_total} %{speed_download}' \
    "http://$STACK_IP:$TCP_PORT/payload.bin" -o "$WORK/payload.out")
cmp "$WORK/www/payload.bin" "$WORK/payload.out" || fail "large TCP response mismatch"
SMALL_BYTES=$(wc -c <"$WORK/marker.out")
LARGE_BYTES=$(wc -c <"$WORK/payload.out")
LARGE_TIME=$(awk '{print $1}' <<<"$LARGE_METRICS")
LARGE_SPEED=$(awk '{print $2}' <<<"$LARGE_METRICS")

python3 - "$SMALL_BYTES" "$LARGE_BYTES" "$LARGE_TIME" "$LARGE_SPEED" "$WORK/payload.out" >"$WORK/tcp.json" <<'PY'
import hashlib, json, sys
small, large, secs, speed, path = int(sys.argv[1]), int(sys.argv[2]), float(sys.argv[3]), float(sys.argv[4]), sys.argv[5]
h = hashlib.sha256()
with open(path, "rb") as f:
    for chunk in iter(lambda: f.read(1 << 20), b""):
        h.update(chunk)
print(json.dumps({"small_bytes": small, "large_bytes": large,
                  "large_seconds": round(secs, 4),
                  "large_speed_mbps": round(speed * 8 / 1e6, 3),
                  "large_sha256": h.hexdigest()}))
PY
cat "$WORK/tcp.json"

kill -TERM "$DEMO_PID" 2>/dev/null || true
for _ in $(seq 1 100); do
    kill -0 "$DEMO_PID" 2>/dev/null || break
    sleep 0.05
done
STATS=$(grep 'fwdstack-demo: stats' "$WORK/demo.log" | tail -1 || true)
[[ -n "$STATS" ]] || fail "demo did not print final stats"

ICMP_REPLIES=$(sed -n 's/.*icmp_replies=\([0-9]*\).*/\1/p' <<<"$STATS")
UDP_ECHOES=$(sed -n 's/.*udp_echoes=\([0-9]*\).*/\1/p' <<<"$STATS")
TCP_ACCEPTED=$(sed -n 's/.*accepted=\([0-9]*\).*/\1/p' <<<"$STATS")
[[ "${ICMP_REPLIES:-0}" -ge 1 ]] || fail "demo reported no ICMP replies"
[[ "${UDP_ECHOES:-0}" -ge 5 ]] || fail "demo reported fewer than 5 UDP echoes"
[[ "${TCP_ACCEPTED:-0}" -ge 2 ]] || fail "demo reported fewer than 2 TCP accepts"

COMMIT=$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)
GIT_DIRTY=$(git -C "$ROOT" status --porcelain --untracked-files=no 2>/dev/null | grep -q . && echo yes || echo no)
KERNEL=$(uname -sr)
GO_VERSION=$(go version 2>/dev/null | awk '{print $3}' || echo unknown)

python3 - "$E2E_OUT" "$WORK/ping.json" "$WORK/udp.json" "$WORK/tcp.json" \
    "$STATS" "$COMMIT" "$GIT_DIRTY" "$KERNEL" "$GO_VERSION" \
    "$TUN" "$STACK_IP" "$HOST_IP" <<'PY'
import datetime, json, sys
(out, ping, udp, tcp, stats, commit, dirty, kernel, gover, tun, stack, host) = sys.argv[1:]
def load(path):
    with open(path) as f:
        return json.load(f)
doc = {
    "captured_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
    "version": 1,
    "commit": commit,
    "git_dirty": dirty == "yes",
    "kernel": kernel,
    "go": gover,
    "topology": {"tun": tun, "stack_ip": stack, "host_ip": host,
                 "icmp": "echo", "udp": "echo", "tcp": "python http.server proxy"},
    "icmp": load(ping),
    "udp": load(udp),
    "tcp": load(tcp),
    "demo_stats": stats,
    "result": "pass",
}
with open(out, "w") as f:
    json.dump(doc, f, indent=2, sort_keys=True)
    f.write("\n")
PY

echo "PASS: ICMP + UDP + TCP through TUN $TUN"
echo "  icmp: $(cat "$WORK/ping.json")"
echo "  udp:  $(cat "$WORK/udp.json")"
echo "  tcp:  $(cat "$WORK/tcp.json")"
echo "  demo: $STATS"
echo "  baseline: $E2E_OUT"
