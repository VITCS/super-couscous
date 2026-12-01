# Change-scan API: pull-request checks for any git host or CI

GitHub, GitLab and Bitbucket can be connected directly (see [github-app-setup.md](github-app-setup.md) and
[gitlab-bitbucket-setup.md](gitlab-bitbucket-setup.md)). For any other setup, such as Gitea, Forgejo,
Azure DevOps, Gerrit, self-hosted Bitbucket Server, Jenkins, TeamCity, Buildkite or CircleCI, your CI sends
the change to BugSentry and gets back the same verdict:

- issues **only on lines the change adds**
- your org's rules, Block/Comment/Monitor policies, triage decisions and memories apply
- `conclusion: failure` when a rule set to *Block* fires
- Markdown summary (ready to post as a PR comment), JSON findings, or SARIF 2.1.0

BugSentry doesn't read from or write to your code host, so the check works with any git server.
Each check counts as one scan on your plan and appears under **Integrations → Recent pull request scans**
(labelled `API · <ci name>`).

Requirements: Team plan and an API token (**Settings → API token**, needs a verified email).

## 1. The CLI (recommended)

```bash
export BUGSENTRY_URL=https://bugsentry.example.com
export BUGSENTRY_TOKEN=bs_…            # store as a CI secret
git fetch origin main                   # the diff needs the target branch
bugsentry diff --base origin/main       # exit 1 = a blocking issue was added
```

`bugsentry diff` finds where `HEAD` branched from `--base`, diffs from that commit to the working tree,
reads the changed files and sends both to `POST /api/changes/scan`.

| Flag | Default | |
|---|---|---|
| `--base REF` | from CI variables, else `origin/main` | target branch or commit |
| `--format` | `text` | `text`, `json`, `sarif`, `markdown` |
| `--output FILE` | stdout | write the report to a file (a one-line verdict goes to stderr) |
| `--fail-on` | `block` | `block`, `any` (any finding fails), `never` |
| `--local` | off | scan offline with the built-in rules and default policies |
| `--repo`, `--number`, `--title`, `--url`, `--source` | detected | shown in BugSentry's scan history |

Without `BUGSENTRY_TOKEN`, the command runs offline with the built-in rules, so developers can run it before
pushing.

The base branch and PR number are detected from GitHub Actions, GitLab CI, Bitbucket Pipelines,
Azure Pipelines, Jenkins multibranch (`CHANGE_TARGET`, `CHANGE_ID`), Drone, Woodpecker and Buildkite.
`BUGSENTRY_BASE` overrides the detection.

Install: `go install github.com/VITCS/super-couscous/backend/cmd/bugsentry@main`, or copy
`build/bugsentry-cli` from `./scripts/build.sh`.

### Examples

**Jenkins (multibranch)**

```groovy
stage('BugSentry') {
  when { changeRequest() }
  environment { BUGSENTRY_TOKEN = credentials('bugsentry-token'); BUGSENTRY_URL = 'https://bugsentry.example.com' }
  steps {
    sh 'git fetch origin "$CHANGE_TARGET"'
    sh 'bugsentry diff --format markdown --output bugsentry.md'
  }
}
```

**Azure Pipelines**

```yaml
- checkout: self
  fetchDepth: 0
- script: bugsentry diff --format sarif --output $(Build.ArtifactStagingDirectory)/bugsentry.sarif
  condition: eq(variables['Build.Reason'], 'PullRequest')
  env: { BUGSENTRY_TOKEN: $(BUGSENTRY_TOKEN), BUGSENTRY_URL: https://bugsentry.example.com }
```

**Gitea / Forgejo Actions:** same as GitHub Actions. Check out with `fetch-depth: 0` and run
`bugsentry diff --base "origin/${{ github.base_ref }}"`.

**GitHub code scanning without the app:** run `--format sarif` and upload the file with
`github/codeql-action/upload-sarif`. The workflow on the Integrations page does this.

## 2. The HTTP API

```
POST /api/changes/scan?format=json|sarif|markdown
Authorization: Bearer bs_…
Content-Type: application/json
```

```json
{
  "source": "jenkins",
  "repo": "acme/api",
  "number": 42,
  "title": "Add export",
  "url": "https://git.acme.example/acme/api/pulls/42",
  "ref": "feature/export",
  "headSha": "06ed674…",
  "diff": "<output of git diff --unified=0 <merge-base>>",
  "files": [
    { "path": "backend/export.py", "content": "<new content of the file>" },
    { "path": "web/package.json", "content": "…", "patch": "@@ -10,0 +11 @@\n+    \"event-stream\": \"3.3.6\"," }
  ]
}
```

- `files` (required) holds the **new** content of each changed file, up to 500 files of 1 MB each (60 MB per request).
- Added lines come from `diff`, a whole multi-file `git diff`, or from each file's own `patch`. A file
  with no diff at all counts as new: every line is checked.
- All the metadata fields are optional and only label the scan in BugSentry.

Response (`format=json`, always `200` when the scan ran):

```json
{
  "id": "prs_…",
  "conclusion": "failure",
  "title": "1 blocking issue(s) found",
  "summary": "BugSentry scanned **2 changed file(s)** …| Severity | Issue | Location | Policy |…",
  "filesScanned": 2, "rules": 29, "blocking": 1, "excluded": 0,
  "findings": [
    { "ruleId": "malware.npm.event-stream", "severity": "critical", "path": "web/package.json", "line": 11,
      "mode": "block", "level": "failure", "fingerprint": "…", "message": "…", "fix": null }
  ],
  "skipped": [ { "path": "dist/app.min.js", "reason": "vendored, generated or binary path" } ]
}
```

The `X-BugSentry-Conclusion` and `X-BugSentry-Scan` headers are set for every format.
`format=sarif` returns `application/sarif+json`. Blocking findings are `error`, Comment findings are
`warning` and Monitor findings are `note`, each with GitHub's `security-severity` and a stable
`partialFingerprints["bugsentry/v1"]`. `format=markdown` returns the PR-comment text.

Errors: `401` no or invalid token · `402` Free plan or scan limit reached · `400` bad body or format.
