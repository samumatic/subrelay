#!/usr/bin/env sh
set -eu

export PORT="${PORT:-8080}"
WEB_PORT="${WEB_PORT:-5173}"

if ! touch /app/data/.subrelay-write-test 2>/dev/null; then
  echo "subrelay startup error: /app/data is not writable by user $(id -u):$(id -g)" >&2
  ls -ld /app/data >&2 || true
  exit 1
fi
rm -f /app/data/.subrelay-write-test

if [ ! -f /app/frontend/build/index.js ]; then
  echo "subrelay startup error: frontend build output missing at /app/frontend/build/index.js" >&2
  exit 1
fi

./subrelay-api &
api_pid="$!"

(
  cd /app/frontend
  PORT="$WEB_PORT" HOST="0.0.0.0" exec bun ./build/index.js
) &
web_pid="$!"

stop_all() {
  kill -TERM "$api_pid" "$web_pid" 2>/dev/null || true
}

on_signal() {
  trap '' INT TERM
  stop_all
  wait "$api_pid" 2>/dev/null || true
  wait "$web_pid" 2>/dev/null || true
  exit 0
}
trap on_signal INT TERM

# busybox sh has no `wait -n`: poll both children; if either dies, take the
# other down and exit non-zero so the container restarts instead of limping.
while kill -0 "$api_pid" 2>/dev/null && kill -0 "$web_pid" 2>/dev/null; do
  sleep 1 &
  wait "$!" 2>/dev/null || true
done

echo "subrelay: a process exited (api=$api_pid web=$web_pid); shutting down" >&2
stop_all
wait "$api_pid" 2>/dev/null || true
wait "$web_pid" 2>/dev/null || true
exit 1
