#!/usr/bin/env bash
# Start the Go API (:8080) and the Next.js app (:3000) together.
# Loads ./.env if present. Ctrl+C stops both.
set -euo pipefail
cd "$(dirname "$0")/.."

if [ -f .env ]; then
  set -a
  # shellcheck disable=SC1091
  . ./.env
  set +a
fi

command -v go >/dev/null || { echo "Go is not installed (need 1.24+)"; exit 1; }
command -v npm >/dev/null || { echo "Node.js/npm is not installed (need Node 20+)"; exit 1; }
[ -d web/node_modules ] || npm --prefix web install

trap 'kill 0' EXIT INT TERM
go -C backend run ./cmd/server &
npm --prefix web run dev &
echo "API → http://127.0.0.1:8080   Web → http://localhost:3000"
wait
