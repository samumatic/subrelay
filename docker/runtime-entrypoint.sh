#!/usr/bin/env sh
set -eu

export PORT="${PORT:-8080}"
WEB_PORT="${WEB_PORT:-5173}"

./subrelay-api &
api_pid="$!"

cleanup() {
  kill "$api_pid" 2>/dev/null || true
}

trap cleanup INT TERM EXIT

cd /app/frontend
exec bun run preview --host 0.0.0.0 --port "$WEB_PORT"
