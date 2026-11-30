#!/usr/bin/env bash
# End-to-end sandbox: emulated GitHub/GitLab/Bitbucket/Dodo/SMTP + the real
# BugSentry API and a production web build, all local, with throwaway data.
#
#   ./scripts/sandbox.sh          start (fresh data each run)
#   KEEP_DATA=1 ./scripts/sandbox.sh   keep data from the previous run
#
# Sandbox UI  http://127.0.0.1:9900   (inbox, GitHub, GitLab, Bitbucket, Dodo)
# BugSentry   http://127.0.0.1:3001   (sign up as admin@sandbox.test)
set -euo pipefail
cd "$(dirname "$0")/.."
DIR="$(pwd)/.sandbox"

if [ -z "${KEEP_DATA:-}" ] || [ ! -f "$DIR/sandbox.env" ]; then
  rm -rf "$DIR"
  mkdir -p "$DIR"
  go -C backend build -o "$DIR/sandbox" ./cmd/sandbox
  "$DIR/sandbox" -init "$DIR"
fi
go -C backend build -o "$DIR/sandbox" ./cmd/sandbox
go -C backend build -o "$DIR/bugsentry-api" ./cmd/server

[ -d web/node_modules ] || npm --prefix web install
echo "Building the web app for the sandbox (.next-sandbox)…"
NEXT_DIST_DIR=.next-sandbox BUGSENTRY_API_ORIGIN=http://127.0.0.1:8081 npm --prefix web run build >"$DIR/web-build.log" 2>&1 \
  || { tail -30 "$DIR/web-build.log"; exit 1; }

trap 'kill 0' EXIT INT TERM
"$DIR/sandbox" -dir "$DIR" > "$DIR/sandbox.log" 2>&1 &
( set -a; . "$DIR/sandbox.env"; set +a; exec "$DIR/bugsentry-api" ) > "$DIR/api.log" 2>&1 &
( cd web && NEXT_DIST_DIR=.next-sandbox BUGSENTRY_API_ORIGIN=http://127.0.0.1:8081 exec npx next start -p 3001 -H 127.0.0.1 ) > "$DIR/web.log" 2>&1 &

echo "Sandbox UI  → http://127.0.0.1:9900"
echo "BugSentry   → http://127.0.0.1:3001   (sign up as admin@sandbox.test)"
echo "Logs        → $DIR/{sandbox,api,web}.log"
wait
