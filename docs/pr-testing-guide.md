# Test pull-request reviews end to end

This guide connects BugSentry to a real git host, opens a pull request with known bugs, and checks every part of the
review: status, inline comments, fixes, dismissals, commands and on-demand reviews. Allow about 30 minutes per git host.

| Path | Use it to | Needs |
|---|---|---|
| **A. Sandbox** (section 1) | Try everything offline in 10 minutes, with emulated GitHub, GitLab and Bitbucket | Go, Node.js |
| **B. A real git host** (sections 2–5) | Verify a real integration: GitHub, GitLab, Bitbucket Cloud, Bitbucket Data Center, Gitea/Forgejo | A throwaway repository, a tunnel or a server |
| **C. Any CI** (section 6) | Hosts without a direct integration (Azure DevOps, Gerrit, …) | A CI job |

---

## 1. Sandbox (no accounts, no internet)

```bash
./scripts/sandbox.sh
```

Open http://127.0.0.1:3001, sign up as `admin@sandbox.test`, and follow the walkthrough in [sandbox.md](sandbox.md).
The sandbox UI at http://127.0.0.1:9900 has buttons for each step: open a PR, push a fix, resolve a thread, and reply
`/bugsentry …` as a maintainer or an outsider. It doesn't emulate Bitbucket Data Center or Gitea; use a real server
for those (section 5).

---

## 2. Run BugSentry where your git host can reach it

The git host sends webhooks to BugSentry, so BugSentry needs a URL the host can reach. Pick one option.

**Option 1: your machine with a tunnel** (quickest for github.com, gitlab.com, bitbucket.org and Codeberg)

```bash
./scripts/build.sh                                  # → build/bugsentry: the app and API in one program
cloudflared tunnel --url http://localhost:8080      # or: ngrok http 8080
```

The tunnel prints a public URL, for example `https://quiet-river-1234.trycloudflare.com`. Start BugSentry with it:

```bash
export URL=https://quiet-river-1234.trycloudflare.com     # your tunnel URL
BUGSENTRY_ADDR=127.0.0.1:8080 \
BUGSENTRY_DATA=$HOME/bugsentry-test-data \
BUGSENTRY_APP_URL=$URL \
BUGSENTRY_PUBLIC_API_URL=$URL \
BUGSENTRY_ADMIN_EMAILS=you@example.com \
./build/bugsentry
```

A free tunnel URL changes whenever the tunnel restarts. When it does, update `URL` and the webhook and setup URLs you
give the git host.

**Option 2: a server.** Deploy as in [deploy.md](deploy.md), with `BUGSENTRY_APP_URL` and `BUGSENTRY_PUBLIC_API_URL`
set to its HTTPS address. For a git server on your internal network, also set:

```bash
BUGSENTRY_TRUSTED_SCM_HOSTS=gitlab.corp.example,bitbucket.corp.example,gitea.corp.example
BUGSENTRY_SCM_CA_FILE=/etc/bugsentry/corp-ca.pem     # only if the git server uses an internal certificate authority
```

See [private-git-hosts.md](private-git-hosts.md).

**Then, in the browser (`$URL`):**
1. **Sign up** with the email from `BUGSENTRY_ADMIN_EMAILS`.
2. **Verify your email.** Without SMTP configured, the server log prints the link:
   `email disabled — "Verify your email for BugSentry" for you@example.com: https://…/verify-email?token=…`.
   Open it.
3. **Plan:** the Free plan includes 50 scans a month, which is enough to test PR reviews. Only section 6 (`bugsentry diff`
   against the server) needs Team. Without Dodo configured, **Billing → Upgrade to Team** starts the trial straight
   away, with no payment.

---

## 3. Make a test repository and a pull request with known bugs

Create an **empty throwaway repository** on the git host, with a README so it has a default branch. Clone it, then:

```bash
./scripts/make-test-pr.sh /path/to/your-clone
git -C /path/to/your-clone push -u origin bugsentry-test
```

Open a pull/merge request from `bugsentry-test` into the default branch. Connect the repository in BugSentry
(section 4 or 5) **before** opening it, so the "opened" webhook reaches BugSentry.

The branch adds these files. With default policies, BugSentry should report exactly this:

| File | Issue | Severity | Policy | On the PR |
|---|---|---|---|---|
| `package.json:5` | Malicious package event-stream 3.3.6 | critical | **block** | inline comment |
| `svc/users.go:9` | SQL injection via fmt.Sprintf | critical | **block** | inline comment |
| `app/loader.py:6` | Unsafe YAML load | high | comment | inline comment **with a one-click suggestion** |
| `app/loader.py:10` | OS command injection (shell=True) | high | comment | inline comment |
| `package.json:6` | lodash 4.17.15 (CVE-2021-23337) | high | comment | inline comment |
| `web/profile.js:2` | DOM XSS via innerHTML | high | comment | inline comment with a suggestion |
| `tests/test_helpers.py:5` | Weak hash (MD5) | medium | monitor | no comment (GitHub: notice annotation) |

Result: **status failed, "2 blocking issue(s) found"**, 6 inline comments and a summary.

Two more branches are available from the same script:
- `./scripts/make-test-pr.sh <clone> --fix` commits `yaml.safe_load` on the same branch; push it to test fixed issues.
- `./scripts/make-test-pr.sh <clone> --clean` creates a harmless branch; a PR from it should **pass**.

The same expectations offline: `cd <clone> && bugsentry diff --base main` (no token) prints the same seven findings.

---

## 4. Connect your git host

### GitHub (github.com or GitHub Enterprise Server)

1. **Create a GitHub App:** GitHub → Settings → Developer settings → GitHub Apps → New. Full details are in
   [github-app-setup.md](github-app-setup.md).

   | Field | Value |
   |---|---|
   | Homepage URL | `$URL` |
   | Setup URL | `$URL/integrations/github/callback`, and tick *Redirect on update* |
   | Webhook URL | `$URL/api/webhooks/github` |
   | Webhook secret | `openssl rand -hex 32` |
   | Repository permissions | Checks: Read & write · Pull requests: Read & write · Contents: Read · Metadata: Read |
   | Events | Pull request, Pull request review comment, Pull request review thread, Issue comment, Check run, Check suite |

   Create it, note the **App ID**, and **generate a private key** (`.pem`).
2. **Restart BugSentry with the app settings:**
   ```bash
   GITHUB_APP_ID=123456 GITHUB_APP_SLUG=<app-slug> GITHUB_WEBHOOK_SECRET=<secret> \
   GITHUB_APP_PRIVATE_KEY_FILE=/path/to/app.pem  …the variables from section 2…  ./build/bugsentry
   ```
   The log says `github: app 123456 (<slug>) enabled`. For GitHub Enterprise Server, also set
   `GITHUB_API_URL=https://github.example.com/api/v3` and `GITHUB_WEB_URL=https://github.example.com`.
3. In BugSentry, **Integrations → Connect GitHub**, install the app on the test repository, and you return to
   "GitHub connected ✓".
4. Open the pull request (section 3).

### GitLab (gitlab.com or self-managed)

1. In the test project, go to **Settings → Access tokens** and create a token with role **Developer** and scope **api**.
2. In BugSentry, **Integrations → GitLab → Connect a project**: enter the GitLab URL (leave `https://gitlab.com` as is,
   or your server), `group/project` and the token. The webhook is created automatically.
3. Open the merge request.

### Bitbucket Cloud

1. In the repository, go to **Repository settings → Access tokens** and create one with **Pull requests: Write,
   Repositories: Read, Webhooks: Read and write**.
2. In BugSentry, **Integrations → Bitbucket Cloud → Connect a repository**: enter `workspace/repository` and the token.
3. Open the pull request. Use a **private** repository: on public ones Bitbucket doesn't say whether a commenter can
   write, so BugSentry ignores `/bugsentry` commands and resolved threads there.

---

## 5. Self-hosted: Bitbucket Data Center, Gitea, Forgejo

Details are in [self-hosted-git.md](self-hosted-git.md). If the server is internal, trust it first (section 2, option 2).

### Bitbucket Server / Data Center

1. Create a bot user with **write** access to the repository and an **HTTP access token** for it. Repository admin also
   lets BugSentry create the webhook itself.
2. In BugSentry, **Integrations → Bitbucket Data Center → Connect a repository**: enter the server URL,
   `PROJECT/repository` and the token.
3. If BugSentry shows a webhook URL and secret instead of creating the webhook, add them under **Repository settings →
   Webhooks**, with the events *Pull request: Opened, Source branch updated, Reviewers updated, Comment added*.
   Click **Test connection**; BugSentry answers `pong`.
4. Open the pull request (use a non-public repository).

### Gitea / Forgejo / Codeberg

1. Create a bot account with **write** access (admin, if it should create the webhook), and a token with scopes
   `write:repository` and `read:user`.
2. In BugSentry, **Integrations → Gitea / Forgejo → Connect a repository**: enter the server URL (Codeberg by default),
   `owner/repository` and the token.
3. If you add the webhook by hand: use a *Gitea* webhook, content type JSON, events *Pull request, Pull request
   synchronized, Pull request comment, Pull request review requested*.
4. Open the pull request.

> Bitbucket Data Center and Gitea are tested against emulators of their APIs, but not yet against live servers. This
> guide is how to confirm them on yours. If a step fails, the troubleshooting table below shows where to look.

---

## 6. Any CI (no direct integration)

In BugSentry, go to **Billing → Upgrade to Team** (instant in manual billing mode), then **Settings → CLI & CI token →
Generate**. Then, in a clone of the test repository on the `bugsentry-test` branch:

```bash
go install github.com/VITCS/super-couscous/backend/cmd/bugsentry@main   # or use build/bugsentry-cli
export BUGSENTRY_URL=$URL BUGSENTRY_TOKEN=bs_…
bugsentry diff --base origin/main; echo "exit=$?"
```

It prints the seven findings and `exit=1` (blocking issues). `--format markdown` or `--format sarif --output r.sarif`
produce the report formats. The run appears under **Integrations → Recent pull request scans** as *API · cli*.
CI examples are in [change-scan-api.md](change-scan-api.md).

---

## 7. What to try on the pull request, and what you should see

Run these in order on the PR from section 3. "Host" means your git host's PR page; "BugSentry" means `$URL`.

| # | Do this | You should see |
|---|---|---|
| 1 | Open the PR | Within ~10 s: status **BugSentry: 2 blocking issue(s) found** (failed), 6 inline comments on the added lines, a summary comment/review. GitHub also shows annotations, the MD5 one as a *notice*. |
| 2 | BugSentry → Integrations → Recent pull request scans | A row for the PR, *blocked*, 7 issues / 2 blocking; click it for the list |
| 3 | GitHub / GitLab / Bitbucket DC: on the YAML comment, click **Commit suggestion** / **Apply suggestion** | The fix commits; the next review drops that finding |
| 4 | Or: `make-test-pr.sh <clone> --fix` and push | New review; the YAML thread gets **"✓ Fixed in <sha>"** and is resolved (Gitea: the note goes on the conversation, once). No duplicate comments for the rest |
| 5 | Reply to the **lodash** comment: `/bugsentry accepted-risk 30d template() isn't used with user input` | Reply: "✓ Marked as **accepted risk** … until <date in 30 days>"; the thread is resolved (not on Gitea, see below) |
| 6 | Reply to the **shell=True** comment: `/bugsentry by-design admin-only maintenance script` | "✓ Marked as **by design**" |
| 7 | BugSentry → Settings → *Dismissed in code review* | Both dismissals, with their label, who did it and a link; accepted risk shows *review by <date>* |
| 8 | Resolve the **innerHTML** thread yourself (as someone with write access) | Listed as dismissed, with no label: right away on GitHub and Bitbucket Cloud; on GitLab, Bitbucket DC and Gitea at the next review (push any commit) |
| 9 | As someone **without** write access (Guest on GitLab), reply `/bugsentry false-positive x` | BugSentry replies that you can't triage this finding, and nothing changes |
| 10 | Reply `/bugsentry reopen` to a dismissed comment | "✓ Reopened"; the finding is reported again at the next review (GitLab also reopens the thread) |
| 11 | BugSentry → Rules & policies: set *SQL injection via fmt.Sprintf* to **Monitor**; push a commit | Only the malicious package still blocks |
| 12 | BugSentry → Integrations → *When BugSentry reviews* → **Only when asked**; open a new PR from the `--clean` branch | **No review runs** |
| 13 | Comment `/bugsentry review` on that PR | GitHub: 👀 reaction, then the check. Others: the status appears. History shows *asked with /bugsentry review by <you>* |
| 14 | GitLab / Bitbucket / DC / Gitea: add BugSentry's account as a **reviewer** (Gitea: *request review*); GitHub: click **Re-run** on the check | A review runs; while it stays a reviewer, each new commit is reviewed once |
| 15 | The `--clean` PR after step 13 | Status **passed: No new security issues**, no comments |
| 16 | Branch protection: make the **BugSentry** check/status required | The PR from step 1 can't be merged until the blocking issues are fixed or triaged |
| 17 | Integrations → Disconnect the repository | The webhook disappears from the repository's settings (if BugSentry created it; remove a hand-added one yourself) |

Where hosts differ:

| | GitHub | GitLab | Bitbucket Cloud | Bitbucket DC | Gitea / Forgejo |
|---|---|---|---|---|---|
| Status name | check run *BugSentry* | commit status | build status | build status | commit status |
| One-click suggestions | ✓ | ✓ | code block | ✓ (7.x+) | code block |
| `/bugsentry …` replies | ✓ | ✓ | private repos | non-public repos | ✗ (resolve the conversation instead) |
| Resolving a thread dismisses | ✓ (write access) | ✓ (next review) | private repos | non-public repos | ✓ (write access, next review) |
| Ask for a review | comment, Re-run | comment, reviewer | comment, reviewer | comment, reviewer | comment, request review |

---

## 8. Troubleshooting

| Symptom | Where to look | Usual cause |
|---|---|---|
| Nothing happens when the PR opens | Git host's webhook *recent deliveries*; BugSentry log lines `github webhook …`, `gitlab webhook …` | Webhook URL wrong or tunnel URL changed; repository connected after the PR opened (push a commit, or comment `/bugsentry review`) |
| Delivery returns **401** | The response body | Webhook secret doesn't match (re-enter it, or disconnect and reconnect) |
| `installation not linked to a BugSentry team` (GitHub) | Delivery response | Install the app from **Integrations → Connect GitHub**, not from GitHub directly |
| `on-demand mode: …` | Delivery response | The team is set to *Only when asked*: comment `/bugsentry review` |
| Connect fails: "couldn't reach the server" | Error in the connect form | URL typo, or the server isn't reachable from where BugSentry runs |
| Connect fails: "private network …" | Error in the connect form | Add the host to `BUGSENTRY_TRUSTED_SCM_HOSTS` |
| Connect fails: "doesn't trust its TLS certificate" | Error in the connect form | Set `BUGSENTRY_SCM_CA_FILE` to your internal CA |
| Connect fails: "rejected the token or repository" | Error in the connect form | Token scope or permission, or the repository path format (see each host above) |
| Review row shows **error** | Integrations → Recent pull request scans → row | The failing API call is named; usually a token permission |
| `Scan limit reached` status | Billing | 50 scans/month on Free: upgrade (instant without Dodo) |
| `/bugsentry` reply ignored | — | It must be a **reply** to a BugSentry comment; public Bitbucket repos ignore commands; Gitea doesn't support replies |

When you're done: disconnect the repository in BugSentry (this removes the webhook), delete the test repository, and
uninstall the GitHub App if you created one only for testing.
