# BugSentry

[![CI](https://github.com/VITCS/super-couscous/actions/workflows/ci.yml/badge.svg)](https://github.com/VITCS/super-couscous/actions/workflows/ci.yml)

Find, triage and fix security bugs before they ship. A **Go** API that does the scanning, plus a **Next.js** app for the marketing site and the product UI.

```
backend/   Go 1.24+ API, scan engine and CLI (standard library only); embeds the web app for production
web/       Next.js 16 app: marketing page (/) and product (/dashboard, /projects, …)
docs/      feature-map.md (what was derived with REA and how it maps to BugSentry)
```

## Production: one program

```bash
./scripts/build.sh          # → build/bugsentry: Go server with the Next.js app embedded
BUGSENTRY_APP_URL=http://localhost:8080 ./build/bugsentry   # open http://localhost:8080
```

Or `docker build -t bugsentry .` for the same thing as an image. Details: [docs/deploy.md](docs/deploy.md).

## Try it on a real pull request

[docs/pr-testing-guide.md](docs/pr-testing-guide.md) walks through connecting GitHub, GitLab, Bitbucket (Cloud or Data Center) or Gitea, opening
a pull request with known bugs (`./scripts/make-test-pr.sh`) and checking every part of the review.

## Run it locally

Full walkthrough: [docs/local-setup.md](docs/local-setup.md). Short version:

```bash
BUGSENTRY_ADMIN_EMAILS=admin@bugsentry.test go -C backend run ./cmd/server   # API on :8080, data in backend/data/
npm --prefix web install
npm --prefix web run dev              # app on http://localhost:3000 (proxies /api/* to Go)
```

Sign up at http://localhost:3000/signup and click **Scan the sample project**.

## Features

| Feature | Where |
|---|---|
| Code scanning with Semgrep-style patterns (`$VAR` metavariables, `...` ellipsis, pattern-not, regex) | `backend/internal/engine/pattern.go`, 29 built-in rules in `rules.go` |
| Secrets detection with entropy checks and redaction (raw secrets are never stored) | `engine/rules.go`, `engine/scan.go` |
| Dependency scanning (package.json, requirements.txt, go.mod) with reachability | `engine/deps.go` |
| Malicious package detection ("Watchtower") | `engine/deps.go` |
| Autofix: rule fix templates, diff preview, apply and rescan | Findings drawer → **Apply fix** |
| Triage (ignore / fix / reopen), plus **memories** that auto-triage future scans | Findings drawer, Settings → Triage memories |
| Triage assist: flags likely noise (test code, unreachable dependencies) | Findings list ("likely noise") |
| Policies per rule: monitor / comment / block / disabled | Rules & policies |
| Custom rules, plus a rule playground with live matching | Rules & policies, Playground (no login needed) |
| Projects from a .zip upload, pasted code or the sample repo; rescans reconcile new and fixed findings | Projects |
| Dashboard: open findings by severity/product, blocking count, noise filtered, MTTR | Dashboard |
| CLI for terminals and CI (exit code 1 on blocking findings) | `backend/cmd/bugsentry` |
| Marketing forms (demo request, newsletter) stored by the API | `/api/leads/*` |
| Plans and pricing: Free, Team ($40/dev/mo, $32 billed yearly, 14-day trial), Enterprise | `/pricing`, `backend/internal/api/billing.go` |
| Subscriptions: upgrade, trial, seats (prorated), cancel at period end, resume, renewals and invoices | `/billing` |
| Usage metering and enforced plan limits (projects, scans per period, custom rules, CLI upload) | `store.UsageEvent`, `checkLimit` (HTTP 402) |
| Admin console: MRR, orgs and plans (comp/override, end period), users, usage events, invoices, leads | `/admin` (emails in `BUGSENTRY_ADMIN_EMAILS`) |
| Email verification (gates invites, billing and API tokens) and password reset (signs out other sessions) | `/verify-email/[token]`, `/forgot-password`, `/reset-password/[token]`, `api/accounts.go` |
| Teams: invite by link or email, owner/admin/member roles, remove/leave, seats enforced by plan | `/team`, `/invite/[token]`, `api/team.go` |
| **Pull/merge request reviews on GitHub, GitLab and Bitbucket**: diff-aware scans, pass/fail status, inline comments with suggested fixes, no duplicates; fixed issues auto-resolved; resolving a thread or `/bugsentry ignore` feeds back into triage | `/integrations`, `internal/{github,gitlab,bitbucket,scm}`, `api/review.go`, [GitHub](docs/github-app-setup.md), [GitLab & Bitbucket](docs/gitlab-bitbucket-setup.md) |
| **Dismissal labels**: false positive / by design / accepted risk (reason and review date; reopens when due), in the app and via `/bugsentry` commands; filter and report by label | `api/resolution.go`, [docs/dismissal-labels.md](docs/dismissal-labels.md) |
| **Reviews on request or on every PR**: per-team mode; `/bugsentry review`, GitHub *Re-run*, or adding BugSentry as a GitLab/Bitbucket reviewer | `api/ondemand.go`, [docs/on-demand-review.md](docs/on-demand-review.md) |
| **Self-hosted code hosts on private networks**: admin-trusted hosts/networks, internal CA, DNS-pinned SSRF guard | `internal/scm` (NetPolicy), [docs/private-git-hosts.md](docs/private-git-hosts.md) |
| **Self-hosted code hosts**: Bitbucket Server / Data Center and Gitea / Forgejo (and Codeberg), alongside GitHub Enterprise Server and self-managed GitLab | `internal/{bbserver,gitea}`, `api/{bbserver,gitea}.go`, [docs/self-hosted-git.md](docs/self-hosted-git.md) |
| **Change-scan API for any git host or CI** (Gitea, Azure DevOps, Jenkins…): `bugsentry diff` / `POST /api/changes/scan` returns the same diff-aware verdict as JSON, Markdown or SARIF 2.1.0 | `api/changes.go`, `internal/report`, `cmd/bugsentry/diff.go`, [docs/change-scan-api.md](docs/change-scan-api.md) |
| Payments via **Dodo Payments**: hosted checkout, prorated seat changes, cancel/resume, customer portal, signed webhooks | `backend/internal/dodo`, `api/payments.go`, [docs/dodo-payments-setup.md](docs/dodo-payments-setup.md) |

## CLI

```bash
go -C backend build -o bin/bugsentry ./cmd/bugsentry
backend/bin/bugsentry scan ./some/repo                         # local scan with built-in rules
BUGSENTRY_TOKEN=bs_… backend/bin/bugsentry scan --upload .     # scan with your org's rules, policies and memories
backend/bin/bugsentry diff --base origin/main                  # PR check: only lines added since the base (any CI)
```

Create the token in **Settings → CLI & CI token**.

## Configuration

| Variable | Default | Purpose |
|---|---|---|
| `BUGSENTRY_ADDR` | `127.0.0.1:8080` | API listen address |
| `BUGSENTRY_DATA` | `data` | Data directory (JSON store and project files) |
| `BUGSENTRY_SECRET` | generated into `data/secret.key` | Session signing key |
| `BUGSENTRY_ADMIN_EMAILS` | none | Comma-separated emails with platform-admin access |
| `BUGSENTRY_APP_URL` | `http://localhost:3000` | Web app URL used for checkout and portal return links |
| `SMTP_HOST` / `SMTP_PORT` / `SMTP_USERNAME` / `SMTP_PASSWORD` / `SMTP_FROM` | none (links shown in app) | Email delivery for team invites |
| `GITHUB_APP_ID` / `GITHUB_APP_SLUG` / `GITHUB_WEBHOOK_SECRET` / `GITHUB_APP_PRIVATE_KEY_FILE` | none | GitHub App for pull-request reviews |
| `BUGSENTRY_PUBLIC_API_URL` | none | Public API URL so BugSentry can create GitLab/Bitbucket webhooks itself |
| `BUGSENTRY_ALLOW_PRIVATE_SCM` | off | `1` allows http/private-network GitLab hosts (local dev only) |
| `DODO_API_KEY` | none (manual billing) | Dodo Payments API key; enables real payments |
| `DODO_MODE` | `test` (`live` for `dodo_live_` keys) | Dodo environment |
| `DODO_WEBHOOK_SECRET` | none | Webhook signing secret (`whsec_…`) |
| `DODO_PRODUCT_TEAM_MONTHLY` / `DODO_PRODUCT_TEAM_ANNUAL` | none | Dodo product IDs for Team (price per seat) |
| `BUGSENTRY_API_ORIGIN` (web) | `http://127.0.0.1:8080` | Where Next proxies `/api/*` |

## Tests and verification

```bash
go -C backend test ./...     # engine, Dodo webhook signatures, TestEndToEnd, TestDodoPayments (fake Dodo API)
npm --prefix web run build
npm --prefix web run lint               # ESLint (Next.js rules); CI runs it too
```

For a manual release check, follow [docs/admin-verification-guide.md](docs/admin-verification-guide.md).

**End-to-end sandbox:** `./scripts/sandbox.sh` runs the real API and web app against emulated GitHub, GitLab,
Bitbucket, Dodo Payments and an email inbox, all local. See [docs/sandbox.md](docs/sandbox.md) and the latest
[test report](docs/sandbox-e2e-report.md).

## Known limits

- Storage is a single JSON file guarded by a mutex: fine for one instance, but swap in Postgres before real multi-user load.
- Patterns are matched textually (regex compiled from the pattern), not on a parsed AST, so a metavariable binds one expression and cross-function data flow is not tracked.
- The advisory and malware lists are a small bundled set of real, public entries, not a live feed.
- "Triage assist" is heuristic, not an LLM.
- Code-host integrations are tested against fake GitHub, GitLab and Bitbucket APIs; verify once against real ones (setup docs). Bitbucket Server/Data Center and Azure DevOps aren't supported.
- Without `DODO_API_KEY`, billing runs in manual mode: plan changes apply immediately and invoices are recorded without charging anyone. The Dodo flow is tested against a fake Dodo API, not yet against a real Dodo test account.
- A person belongs to one team at a time. Joining another team moves them, and their old workspace is left behind.
