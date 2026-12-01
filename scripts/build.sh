#!/usr/bin/env bash
# Build BugSentry as ONE program: the Next.js app is exported to static files
# and embedded into the Go server, which serves it next to /api.
#
#   ./scripts/build.sh            -> build/bugsentry (server + web) and build/bugsentry-cli
#   GOOS=linux GOARCH=amd64 ./scripts/build.sh   cross-compile for a server
set -euo pipefail
cd "$(dirname "$0")/.."

command -v go >/dev/null || { echo "Go 1.24+ is required"; exit 1; }
command -v npm >/dev/null || { echo "Node.js 20+ is required"; exit 1; }
[ -d web/node_modules ] || npm --prefix web ci

echo "1/3 Exporting the web app…"
rm -rf web/.next-embed
(cd web && BUGSENTRY_EMBED=1 npx next build) > build-web.log 2>&1 || { tail -40 build-web.log; exit 1; }
rm -f build-web.log

echo "2/3 Embedding it into the server…"
DIST=backend/internal/webui/dist
find "$DIST" -mindepth 1 ! -name .gitkeep -delete
cp -R web/.next-embed/. "$DIST/"

echo "3/3 Compiling…"
mkdir -p build
VERSION=$(git describe --always --dirty 2>/dev/null || echo dev)
go -C backend build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o ../build/bugsentry ./cmd/server
go -C backend build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o ../build/bugsentry-cli ./cmd/bugsentry

# keep the repo clean: the embedded copy is a build artifact
find "$DIST" -mindepth 1 ! -name .gitkeep -delete

ls -lh build/bugsentry build/bugsentry-cli | awk '{print $5, $9}'
echo "Run: BUGSENTRY_APP_URL=http://localhost:8080 ./build/bugsentry   (then open http://localhost:8080)"
