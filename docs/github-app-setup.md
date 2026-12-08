# GitHub pull request reviews (GitHub App)

When a pull request is opened, reopened, marked ready or pushed to, BugSentry:

1. Fetches **only the changed files** at the PR's head commit.
2. Scans them with your team's rules, policies and triage memories.
3. Keeps **only findings on lines the PR adds**. Existing code isn't re-reported.
4. Posts a **`BugSentry` check run**:
   - It **fails** when any finding's rule policy is **Block**, and passes otherwise.
   - It adds line annotations: failure for Block, warning for Comment, notice for Monitor.
5. Posts **inline review comments** for rules set to **Comment** or **Block**, with a GitHub
   *suggested change* for single-line autofixes. Each comment carries a hidden fingerprint, so new
   pushes never duplicate a comment.
6. Records the scan under **Integrations → Recent pull request scans**. It counts toward the plan's scans.

Make the `BugSentry` check **required** in branch protection to block merging.

```
GitHub ──pull_request webhook (signed)──▶ POST /api/webhooks/github
                                              │ 202 right away, scan in background
                                              ▼
   installation token (app JWT) ─▶ list PR files ─▶ fetch contents @ head SHA ─▶ scan
                                              │
              check run + annotations ◀───────┤
              review with inline comments ◀───┘
```

## 1. Create the GitHub App

GitHub → **Settings → Developer settings → GitHub Apps → New GitHub App**. For an organization,
use the org's **Settings → Developer settings**.

| Field | Value |
|---|---|
| GitHub App name | e.g. `BugSentry` (the URL slug becomes `GITHUB_APP_SLUG`) |
| Homepage URL | your web app URL |
| Setup URL | `https://<web-host>/integrations/github/callback`, and tick **Redirect on update** |
| Webhook URL | `https://<api-host>/api/webhooks/github` (the web host works too, since it proxies `/api/*`) |
| Webhook secret | a long random string; this becomes `GITHUB_WEBHOOK_SECRET` (`openssl rand -hex 32`) |

**Repository permissions**

| Permission | Access | Why |
|---|---|---|
| Checks | Read & write | Create the `BugSentry` check run and annotations |
| Pull requests | Read & write | List changed files, read and post review comments |
| Contents | Read-only | Read changed files at the PR head commit |
| Metadata | Read-only | Required by GitHub |

**Subscribe to events:** *Pull request*, *Pull request review comment*, *Pull request review thread*, and for
[on-demand reviews](on-demand-review.md) *Issue comment*, *Check run* and *Check suite*. The *Installation* and
*Installation repositories* events are sent automatically to every app.

Create the app, then:
- Note the **App ID**, which becomes `GITHUB_APP_ID`.
- **Generate a private key** and download the `.pem`, which becomes `GITHUB_APP_PRIVATE_KEY_FILE`.
  Keep it out of git.

## 2. Configure the API

```bash
export GITHUB_APP_ID=123456
export GITHUB_APP_SLUG=bugsentry
export GITHUB_WEBHOOK_SECRET=<the secret from step 1>
export GITHUB_APP_PRIVATE_KEY_FILE=/secure/path/bugsentry.private-key.pem
# GitHub Enterprise Server only (internal CA: also BUGSENTRY_SCM_CA_FILE, see private-git-hosts.md):
# export GITHUB_API_URL=https://github.example.com/api/v3
# export GITHUB_WEB_URL=https://github.example.com
```

On start the API logs `github: app 123456 (bugsentry) enabled`.

## 3. Connect a team (in BugSentry)

An owner or admin with a verified email opens **Integrations → Connect GitHub**, picks the account
and repositories on GitHub, and is sent back to `/integrations/github/callback`. BugSentry then:
- checks the signed `state` it put in the install link (valid 1 hour, bound to that team),
- asks GitHub to confirm the installation belongs to this app and was created within the last hour,
- refuses installations already connected to another team.

This stops someone from linking an installation they don't own by guessing its ID.

## 4. Local testing

GitHub has to reach your machine. Use a tunnel to the API and set it as the app's Webhook URL:

```bash
cloudflared tunnel --url http://localhost:8080      # or: ngrok http 8080
```

Set the app's Setup URL to `http://localhost:3000/integrations/github/callback`. That's fine, because
your own browser follows that redirect. Use a throwaway repository and:

1. Integrations → **Connect GitHub** → install on the test repo → back on Integrations, the account shows as connected.
2. Create a branch that adds, for example, `app.py` with `cfg = yaml.load(data)` and `db.go` with
   `db.Query(fmt.Sprintf("SELECT %s", id))`. Open a pull request.
3. Within seconds you should see:
   - the **BugSentry** check fail ("blocking issue(s) found"),
   - annotations on the added lines,
   - a review with inline comments, the YAML one with a *Commit suggestion* button.
4. Push another commit. The check runs again and no duplicate comments appear.
5. In BugSentry, set the Go SQL rule to **Monitor** under Rules & policies and push again. The check passes,
   and the finding shows only as a notice annotation.
6. Integrations → **Recent pull request scans** lists each run. Click a row for its findings.

GitHub → App settings → **Advanced → Recent deliveries** shows each webhook and our response, such as
`{"result":"scan started prs_…"}` or `"installation not linked to a BugSentry team"`.

## Without the app: GitHub Actions

The Integrations page has a ready workflow that runs `bugsentry scan --upload`. It fails the job when
blocking findings exist (Team plan, API token from Settings). If this repository is private, `go install`
needs `GOPRIVATE=github.com/VITCS/*` plus a token with read access. Alternatively, check out this repo in the
workflow and run `go build ./backend/cmd/bugsentry`.

## Fixed issues and dismissals

- **Fixed:** when a later push removes the issue, BugSentry replies "✓ Fixed in abc1234" and resolves the thread.
  If the issue was triaged in BugSentry instead, the reply says so.
- **Dismissed:** resolving a BugSentry thread, or replying `/bugsentry false-positive <reason>`,
  `/bugsentry by-design <reason>` or `/bugsentry accepted-risk 90d <reason>`, dismisses the finding in
  BugSentry with that label ([dismissal-labels.md](dismissal-labels.md)), including project scans and future PRs. `/bugsentry ignore-file` saves a team memory for that rule
  and file. Unresolving or `/bugsentry reopen` undoes it. Only people with **write** access count.
  Dismissals are listed in **Settings → Dismissed in code review**. Details in
  [gitlab-bitbucket-setup.md](gitlab-bitbucket-setup.md#commands-reply-to-a-bugsentry-comment).
- Permissions: the resolve/reply features use the same *Pull requests: Read & write* permission. Checking a
  person's write access uses *Metadata: Read*.

## Limits

- Changed files only: up to 300 per PR, and the first 150 non-vendored files are scanned.
  Dependency reachability only sees the changed files.
- Draft PRs are scanned like any other. Closed PRs are ignored.
- GitLab and Bitbucket: see [gitlab-bitbucket-setup.md](gitlab-bitbucket-setup.md).
