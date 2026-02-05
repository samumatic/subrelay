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

cleanup() {
  kill "$api_pid" 2>/dev/null || true
}

trap cleanup INT TERM EXIT

cd /app/frontend
export PORT="$WEB_PORT"
export HOST="0.0.0.0"
exec node ./build/index.js
