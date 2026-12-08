# Deploying BugSentry (one program)

Production BugSentry is **a single Go binary**. The Next.js app is exported to static files at build time
and embedded in the server, which serves the web app and the API on one port:

```
https://bugsentry.example.com/            → web app (embedded static files)
https://bugsentry.example.com/api/...     → JSON API
https://bugsentry.example.com/api/webhooks/{github|gitlab/<id>|bitbucket/<id>|dodo}  → integrations
```

No Node.js runs in production.

## Build

```bash
./scripts/build.sh                               # → build/bugsentry (server + web), build/bugsentry-cli
GOOS=linux GOARCH=amd64 ./scripts/build.sh       # cross-compile for a Linux server
```

The script runs `BUGSENTRY_EMBED=1 next build` (a static export into `web/.next-embed`), copies the
export into `backend/internal/webui/dist`, and compiles. A plain `go build` without that step produces an
**API-only** binary; it logs `web: no embedded app in this build`.

Or with Docker (multi-stage, distroless, runs as non-root):

```bash
docker build -t bugsentry .
docker run -p 8080:8080 -v bugsentry-data:/data \
  -e BUGSENTRY_APP_URL=https://bugsentry.example.com bugsentry
```

## Run

```bash
BUGSENTRY_ADDR=0.0.0.0:8080 \
BUGSENTRY_DATA=/var/lib/bugsentry \
BUGSENTRY_APP_URL=https://bugsentry.example.com \
BUGSENTRY_PUBLIC_API_URL=https://bugsentry.example.com \
BUGSENTRY_ADMIN_EMAILS=you@example.com \
./bugsentry
```

| Must set | Why |
|---|---|
| `BUGSENTRY_APP_URL` | Public URL, used in emails, invites and checkout/portal return links |
| `BUGSENTRY_DATA` | A persistent directory (JSON store, project files, `secret.key`). Back it up |
| `BUGSENTRY_PUBLIC_API_URL` | Same URL; lets BugSentry create GitLab/Bitbucket webhooks itself |

Internal GitLab or GitHub Enterprise Server: `BUGSENTRY_TRUSTED_SCM_HOSTS` and `BUGSENTRY_SCM_CA_FILE`, see
[private-git-hosts.md](private-git-hosts.md).

Optional integrations use the same variables as before: SMTP, GitHub App, Dodo Payments. See
`.env.example`, [github-app-setup.md](github-app-setup.md),
[gitlab-bitbucket-setup.md](gitlab-bitbucket-setup.md) and [dodo-payments-setup.md](dodo-payments-setup.md).

Put HTTPS in front of it with a reverse proxy (Caddy, nginx, a cloud load balancer) that forwards
`X-Forwarded-Proto: https`. Session cookies are then marked `Secure`. Example Caddyfile:

```
bugsentry.example.com {
  reverse_proxy 127.0.0.1:8080
}
```

## Pull-request integrations on one deployment

One BugSentry deployment serves every team and repository:

| Code host | Webhook URL to give the provider |
|---|---|
| GitHub (App) | `https://<host>/api/webhooks/github`, set once in the GitHub App settings |
| GitLab | `https://<host>/api/webhooks/gitlab/<connection id>`, created automatically per connected project |
| Bitbucket Cloud | `https://<host>/api/webhooks/bitbucket/<connection id>`, created automatically per connected repository |
| Bitbucket Data Center | `https://<host>/api/webhooks/bitbucket-server/<connection id>`, created automatically when the token allows |
| Gitea / Forgejo | `https://<host>/api/webhooks/gitea/<connection id>`, created automatically when the token allows |
| Dodo Payments | `https://<host>/api/webhooks/dodo` |
| Any other git host or CI | No webhook. CI calls `bugsentry diff` or `POST https://<host>/api/changes/scan`, see [change-scan-api.md](change-scan-api.md) |

Webhooks return `202` immediately and the review runs in the background, so a single instance handles
many repositories.

## What the embedded app changes

- Pages that used path parameters now use query strings (static export has no dynamic routes):
  - `/project?id=…`
  - `/invite?token=…`
  - `/verify-email?token=…`
  - `/reset-password?token=…`
- Old links (`/invite/<token>`, `/verify-email/<token>`, `/reset-password/<token>`, `/projects/<id>`)
  are redirected (301), so emails sent earlier keep working.
- The server adds `X-Content-Type-Options`, `Referrer-Policy` and `X-Frame-Options: DENY`. Hashed assets
  under `/_next/static/` are cached as immutable; pages are revalidated.

## Limits

- One instance at a time: the data store is a single JSON file. For several instances or high volume,
  move storage to Postgres behind the same store API.
- Development is unchanged: `go -C backend run ./cmd/server` plus `npm --prefix web run dev`
  (Next proxies `/api` to Go), or `./scripts/sandbox.sh` for the full emulated stack.
