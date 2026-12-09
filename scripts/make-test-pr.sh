#!/usr/bin/env bash
# Create a branch with known security bugs in a clone of a test repository,
# so you can open a pull request and watch BugSentry review it.
#
#   ./scripts/make-test-pr.sh /path/to/test-repo            # branch bugsentry-test with the bugs
#   ./scripts/make-test-pr.sh /path/to/test-repo --fix      # next commit: fixes the YAML bug
#   ./scripts/make-test-pr.sh /path/to/test-repo --clean    # adds a harmless change (passing review)
#
# It only commits locally. Push the branch and open the pull/merge request yourself.
# Use a throwaway repository: these files are deliberately vulnerable.
set -euo pipefail

repo="${1:-}"
mode="${2:-}"
branch="${BUGSENTRY_TEST_BRANCH:-bugsentry-test}"
if [ -z "$repo" ] || [ ! -d "$repo/.git" ]; then
  echo "usage: $0 <path to a git clone of a throwaway test repository> [--fix|--clean]" >&2
  exit 2
fi
cd "$repo"
if [ -n "$(git status --porcelain)" ]; then
  echo "error: $repo has uncommitted changes; commit or stash them first" >&2
  exit 2
fi
commit() { git add -A && git -c user.name="${GIT_AUTHOR_NAME:-BugSentry test}" -c user.email="${GIT_AUTHOR_EMAIL:-bugsentry-test@example.invalid}" commit -q -m "$1"; }

case "$mode" in
--fix)
  git checkout -q "$branch"
  sed -i.bak 's/yaml\.load(data)/yaml.safe_load(data)/' app/loader.py && rm -f app/loader.py.bak
  commit "Use yaml.safe_load"
  echo "Committed a fix on $branch (yaml.load -> yaml.safe_load). Push it:"
  echo "  git -C \"$repo\" push"
  exit 0
  ;;
--clean)
  git checkout -q -B "$branch-clean"
  mkdir -p docs && printf '# Notes\n\nNothing risky here.\n' > docs/NOTES.md
  commit "Add notes"
  echo "Committed a harmless change on $branch-clean. Push it and open a pull request; BugSentry should pass it:"
  echo "  git -C \"$repo\" push -u origin $branch-clean"
  exit 0
  ;;
"") ;;
*)
  echo "unknown option: $mode" >&2
  exit 2
  ;;
esac

git checkout -q -B "$branch"
mkdir -p app svc web tests

# Python: unsafe YAML (high, one-line suggested fix) and shell injection (high)
cat > app/loader.py <<'PY'
import subprocess
import yaml


def load_config(data):
    return yaml.load(data)


def archive(name):
    return subprocess.call("tar czf backup.tgz " + name, shell=True)
PY

# Go: SQL built with fmt.Sprintf (critical, blocks by default)
cat > svc/users.go <<'GO'
package svc

import (
	"database/sql"
	"fmt"
)

func FindUser(db *sql.DB, id string) (*sql.Rows, error) {
	return db.Query(fmt.Sprintf("SELECT * FROM users WHERE id = '%s'", id))
}
GO

# JavaScript: DOM XSS (high)
cat > web/profile.js <<'JS'
export function showBio(user) {
  document.getElementById("bio").innerHTML = user.bio;
}
JS

# Dependencies: a known malicious release (critical, blocks) and a vulnerable lodash (high)
cat > package.json <<'JSON'
{
  "name": "bugsentry-test",
  "version": "1.0.0",
  "dependencies": {
    "event-stream": "3.3.6",
    "lodash": "4.17.15"
  }
}
JSON

# Test code: weak hash (medium, monitor only: no inline comment)
cat > tests/test_helpers.py <<'PY'
import hashlib


def fingerprint(b):
    return hashlib.md5(b).hexdigest()
PY

commit "Add loader, user lookup and profile widget"
cat <<EOF
Committed known bugs on branch $branch in $repo:
  app/loader.py         yaml.load (high, suggested fix) + shell=True (high)
  svc/users.go          SQL via fmt.Sprintf (critical: blocks)
  web/profile.js        innerHTML (high)
  package.json          event-stream 3.3.6 (malicious: blocks) + lodash 4.17.15 (high)
  tests/test_helpers.py MD5 (medium: monitor only)

Push it and open a pull/merge request against your default branch:
  git -C "$repo" push -u origin $branch
EOF
