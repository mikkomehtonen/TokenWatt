#!/bin/sh
set -eu

if [ "$#" -ne 2 ]; then
    echo "usage: $0 BINARY CONFIG" >&2
    exit 2
fi

binary=$1
config=$2
base_url=http://127.0.0.1:8080
tmpdir=$(mktemp -d "${TMPDIR:-/tmp}/tokenwatt-smoke.XXXXXX")
server_pid=
curl_pid=

cleanup() {
    if [ -n "$curl_pid" ]; then
        kill "$curl_pid" 2>/dev/null || true
        wait "$curl_pid" 2>/dev/null || true
    fi
    if [ -n "$server_pid" ]; then
        kill -TERM "$server_pid" 2>/dev/null || true
        wait "$server_pid" 2>/dev/null || true
    fi
    rm -rf "$tmpdir"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

# Keep the example's script timeline, but accelerate collection so the smoke
# test does not need to wait for fifteen one-second ticks.
sed 's/"interval"[[:space:]]*:[[:space:]]*"[^"]*"/"interval": "100ms"/' \
    "$config" > "$tmpdir/config.json"
if cmp -s "$config" "$tmpdir/config.json"; then
    echo "smoke: could not accelerate the synthetic interval in $config" >&2
    exit 1
fi

"$binary" -config "$tmpdir/config.json" > "$tmpdir/server.log" 2>&1 &
server_pid=$!

ready=0
attempt=0
while [ "$attempt" -lt 100 ]; do
    if ! kill -0 "$server_pid" 2>/dev/null; then
        cat "$tmpdir/server.log" >&2
        exit 1
    fi
    if curl -fsS "$base_url/api/v1/health" > "$tmpdir/health.json" 2>/dev/null; then
        ready=1
        break
    fi
    sleep 0.05
    attempt=$((attempt + 1))
done
if [ "$ready" -ne 1 ]; then
    echo "smoke: server did not become ready" >&2
    cat "$tmpdir/server.log" >&2
    exit 1
fi

grep -q '"schema_version":1' "$tmpdir/health.json"
grep -q '"synthetic":true' "$tmpdir/health.json"
grep -q '"status":"ok"' "$tmpdir/health.json"

curl -fsS "$base_url/api/v1/hardware" > "$tmpdir/hardware.json"
for gpu in 0 1 2; do
    grep -q "\"id\":\"synthetic:gpu:$gpu\"" "$tmpdir/hardware.json"
done
grep -q '"presence":"present"' "$tmpdir/hardware.json"

curl -sN --max-time 5 "$base_url/api/v1/events" > "$tmpdir/events.txt" 2> "$tmpdir/curl.log" &
curl_pid=$!

curl -fsS "$base_url/api/v1/live" > "$tmpdir/live_before.json"
before_sequence=$(sed -n 's/.*"sequence":\([0-9][0-9]*\).*/\1/p' "$tmpdir/live_before.json" | head -n 1)
before_value=$(sed -n 's/.*"value":\(-\{0,1\}[0-9][0-9.]*\).*/\1/p' "$tmpdir/live_before.json" | head -n 1)
if [ -z "$before_sequence" ] || [ -z "$before_value" ]; then
    echo "smoke: initial live response has no sequence/value" >&2
    exit 1
fi

changed=0
attempt=0
while [ "$attempt" -lt 100 ]; do
    sleep 0.05
    curl -fsS "$base_url/api/v1/live" > "$tmpdir/live_after.json"
    after_sequence=$(sed -n 's/.*"sequence":\([0-9][0-9]*\).*/\1/p' "$tmpdir/live_after.json" | head -n 1)
    after_value=$(sed -n 's/.*"value":\(-\{0,1\}[0-9][0-9.]*\).*/\1/p' "$tmpdir/live_after.json" | head -n 1)
    if [ -n "$after_sequence" ] && [ "$after_sequence" != "$before_sequence" ] && [ -n "$after_value" ] && [ "$after_value" != "$before_value" ]; then
        changed=1
        break
    fi
    attempt=$((attempt + 1))
done
if [ "$changed" -ne 1 ]; then
    echo "smoke: live sequence/value did not change" >&2
    exit 1
fi

sse_ready=0
attempt=0
while [ "$attempt" -lt 100 ]; do
    if grep -q 'event: snapshot' "$tmpdir/events.txt" && grep -q 'event: frame' "$tmpdir/events.txt"; then
        sse_ready=1
        break
    fi
    if ! kill -0 "$curl_pid" 2>/dev/null; then
        cat "$tmpdir/curl.log" >&2
        exit 1
    fi
    sleep 0.05
    attempt=$((attempt + 1))
done
if [ "$sse_ready" -ne 1 ]; then
    echo "smoke: SSE snapshot/frame events were not received" >&2
    exit 1
fi
grep -q '"type":"snapshot"' "$tmpdir/events.txt"
grep -q '"type":"frame"' "$tmpdir/events.txt"
grep -q '"synthetic":true' "$tmpdir/events.txt"

kill "$curl_pid" 2>/dev/null || true
wait "$curl_pid" 2>/dev/null || true
curl_pid=

if ! kill -TERM "$server_pid" 2>/dev/null; then
    cat "$tmpdir/server.log" >&2
    exit 1
fi
if ! wait "$server_pid"; then
    cat "$tmpdir/server.log" >&2
    exit 1
fi
server_pid=
grep -q 'tokenwatt shutdown complete' "$tmpdir/server.log"

echo "synthetic smoke test passed"
