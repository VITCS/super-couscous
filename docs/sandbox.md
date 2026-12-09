# End-to-end sandbox

Run the whole product on one machine: the real BugSentry API and a production build of the web app,
wired to a **sandbox service** that emulates every external system BugSentry talks to.
Nothing leaves your machine, and each run starts with fresh, throwaway data.

```bash
./scripts/sandbox.sh
```

| URL | What |
|---|---|
| http://127.0.0.1:3001 | BugSentry (sign up as `admin@sandbox.test`, which is a platform admin) |
| http://127.0.0.1:9900 | Sandbox: overview, **Inbox**, **GitHub**, **GitLab**, **Bitbucket**, **Dodo Payments**, **Webhooks** log |

Logs are in `.sandbox/{sandbox,api,web}.log`. Use `KEEP_DATA=1 ./scripts/sandbox.sh` to keep the previous run's
BugSentry data. The sandbox's own state (fake repos, subscriptions) is in memory and resets on restart.
Stop everything with Ctrl+C.

## What is emulated

| Service | How BugSentry reaches it | What you can do in the sandbox UI |
|---|---|---|
| **Email (SMTP)** | `SMTP_HOST=127.0.0.1:1025` | Read every email (verification, invites, password reset) and click its links |
| **Dodo Payments** | `DODO_API_BASE_URL` → `/dodo` | Hosted checkout ("Pay with test card" / cancel), customer portal, **Renew now**, **Fail renewal**, **Cancel now**. Every event goes to BugSentry as a Standard-Webhooks-signed webhook |
| **GitHub App** | `GITHUB_API_URL` / `GITHUB_WEB_URL` → `/github`, `/github-web` | Install page (signed `state` round trip), open PR #7, push a fix, reset; per thread: resolve/unresolve as *maintainer* (write access) or *outsider* (read), reply `/bugsentry ignore` as either |
| **GitLab** | Connect with URL `http://127.0.0.1:9900/gitlab`, project `acme/shop`, token from the sandbox overview | Open MR !3, push a fix; per discussion: resolve or reply as *Developer* or *Guest* |
| **Bitbucket Cloud** | `BITBUCKET_API_URL` → `/bitbucket`; connect `acme/shop` with the sandbox token | Open PR #9, push a fix; per comment: resolve, reopen or reply as *Alice* (maintainer) |

The emulators check credentials the way the real services do:
- GitHub: app JWTs are verified against the generated RSA key, and installation tokens are required.
- GitLab: the `PRIVATE-TOKEN` header.
- Bitbucket: a Bearer token.
- Dodo: the API key.

Every webhook BugSentry receives is signed or tokenised like the real thing.

The sandbox repository `acme/shop` adds files with real bugs:
- YAML deserialisation and `os.system` (Python)
- `fmt.Sprintf` SQL (Go)
- `innerHTML` (JavaScript)
- a malicious `event-stream`, and a vulnerable `lodash`
- an MD5 call in `tests/`

**Push a fix** changes `yaml.load` to `yaml.safe_load`.

## Suggested walkthrough (about 20 minutes)

1. **Accounts:** sign up at :3001 → Inbox → open "Verify your email" → the banner disappears.
2. **Scanning:** Projects → Load sample project → open a finding → Apply fix.
3. **Team:** Team → invite `bob@sandbox.test` → Inbox shows the invite → open the link in a private window → join.
4. **Billing:** Billing → Upgrade to Team → sandbox checkout → **Pay with test card** → back on Billing:
   "You're on Team now" and status trialing.
   - Change seats, then **Payment methods & receipts** (portal) → Return.
   - Cancel plan → Keep Team.
   - In the sandbox Dodo page: Renew now / Fail renewal / Cancel now, and watch Billing follow.
5. **GitHub:** Integrations → Connect GitHub → Install → "GitHub connected ✓".
   - Sandbox GitHub → **Open pull request**: a failing check, annotations and 6 review comments.
   - **Push a fix**: the YAML thread becomes "✓ Fixed in …".
   - Try resolving and `/bugsentry ignore` as maintainer and as outsider.
6. **GitLab / Bitbucket:** Integrations → connect with the sandbox URL and token (shown on the sandbox overview).
   Open the MR/PR and repeat the actions as Developer/Guest or Alice.
7. **On-demand reviews:** Integrations → *When BugSentry reviews* → **Only when asked**.
   - Sandbox GitHub: **Open pull request** (no check), then **Comment /bugsentry review** as outsider (refused) and
     as maintainer (👀, then a check), then **Re-run the BugSentry check**.
   - Sandbox GitLab: **Open merge request** (nothing), then **Add bugsentry-bot as reviewer** as Guest (refused) and
     as Developer (reviewed). **Push a fix** while it's a reviewer re-reviews, and **Comment /bugsentry review** always does.
   - The scan history shows *asked with /bugsentry review by …*, *re-run by …*, *requested as reviewer by …*.
8. **Triage:** Settings → *Dismissed in code review* lists every dismissal; **Reopen** brings a finding back.
9. **Admin:** /admin shows MRR, invoices synced from Dodo, usage per source (`github_pr`, `gitlab_pr`,
   `bitbucket_pr`), members and leads.

What the last full run found and verified: [sandbox-e2e-report.md](sandbox-e2e-report.md).
To test against a real git host instead, see [pr-testing-guide.md](pr-testing-guide.md).
