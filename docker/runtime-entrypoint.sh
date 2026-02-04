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

if [ ! -d /app/frontend/.svelte-kit/output/server ]; then
  echo "subrelay startup error: frontend build output missing at /app/frontend/.svelte-kit/output/server" >&2
  exit 1
fi

./subrelay-api &
api_pid="$!"

cleanup() {
  kill "$api_pid" 2>/dev/null || true
}

trap cleanup INT TERM EXIT

cd /app/frontend
exec bun run preview --host 0.0.0.0 --port "$WEB_PORT"
