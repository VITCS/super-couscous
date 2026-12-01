# Local setup and end-to-end test

This guide takes you from a fresh clone to a full end-to-end check on your own machine:
scanning, triage, team invites, seats, billing, admin and the CLI. It takes about 30 minutes.
For the full release checklist with data checks for every step, use
[admin-verification-guide.md](admin-verification-guide.md) afterwards.

---

## 1. Prerequisites

| Tool | Version | Check |
|---|---|---|
| Go | 1.24 or newer | `go version` |
| Node.js + npm | Node 20 or newer | `node -v` |
| git | any | `git --version` |
| jq | optional, for data checks | `jq --version` |
| Docker | optional, for the Mailpit email inbox | `docker info` |

Ports **8080** (API) and **3000** (web) must be free. For Mailpit, also 1025 and 8025.

## 2. Get the code and install

```bash
git clone https://github.com/VITCS/super-couscous.git
cd super-couscous
cp .env.example .env
npm --prefix web install
```

`.env` is git-ignored. The defaults make `admin@bugsentry.test` a platform admin and point
invite and checkout links at `http://localhost:3000`.

## 3. Run the automated tests first

```bash
go -C backend test ./...
```

You should see `ok` for four packages:

| Package | Covers |
|---|---|
| `internal/engine` | Scanner rules, secret redaction, dependency reachability, autofix |
| `internal/api` | Full API flow, team invites and seats (`TestTeamInvites`), email verification and password reset (`TestEmailVerificationAndPasswordReset`), Dodo checkout and webhooks against a fake Dodo (`TestDodoPayments`) |
| `internal/dodo` | Webhook signature verification |
| `internal/mail` | SMTP delivery and header-injection safety |
| `internal/github` | GitHub App JWTs, webhook signatures, diff parsing (plus `TestGitHubPullRequestReview` in `internal/api` against a fake GitHub) |

```bash
npm --prefix web run build
```
The build should finish with no errors.

> **Want everything wired up without any accounts?** `./scripts/sandbox.sh` starts BugSentry against
> emulated GitHub, GitLab, Bitbucket, Dodo Payments and an email inbox. See [sandbox.md](sandbox.md).

## 4. Start the app

Option A, one command:
```bash
./scripts/dev.sh
```

Option B, two terminals:
```bash
set -a; . ./.env; set +a; go -C backend run ./cmd/server
```
```bash
npm --prefix web run dev
```

The API log should show:
```
email: disabled (set SMTP_HOST to email invites; links are shown in the app)
payments: manual mode (set DODO_API_KEY to enable Dodo Payments)
BugSentry API listening on http://127.0.0.1:8080 (data: data)
```
Open http://localhost:3000.

> **No email configured?** Verification and password-reset links are printed in the API log
> instead, for example `email disabled — "Verify your email for BugSentry" for you@…: http://localhost:3000/verify-email/…`.
> Copy the link into the browser. (Invite links are also shown in the Team page.)

### Optional: real invite emails with Mailpit
Mailpit is a local fake inbox: nothing leaves your machine.
```bash
docker run -d --name mailpit -p 8025:8025 -p 1025:1025 axllent/mailpit
```
In `.env`, uncomment `SMTP_HOST=127.0.0.1`, `SMTP_PORT=1025` and `SMTP_FROM`, then restart the API.
The log should now say `email: SMTP via 127.0.0.1`. Invites then show up at http://localhost:8025.

### Optional: GitHub pull-request reviews
Follow [github-app-setup.md](github-app-setup.md): create a GitHub App, set the four `GITHUB_*`
variables in `.env`, and expose the API with a tunnel so GitHub can deliver webhooks. Then use
**Integrations → Connect GitHub**, and open a PR on a test repository (§4 of that guide).

### Optional: GitLab or Bitbucket reviews
Follow [gitlab-bitbucket-setup.md](gitlab-bitbucket-setup.md): create a project/repository access token,
connect it under **Integrations**, and (with a tunnel + `BUGSENTRY_PUBLIC_API_URL`) let BugSentry create
the webhook. Then open a merge/pull request with the sample bugs.

### Optional: real payments with Dodo test mode
Follow [dodo-payments-setup.md](dodo-payments-setup.md). You need a Dodo test account, two products, a
webhook secret and a tunnel such as `cloudflared tunnel --url http://localhost:8080`, so Dodo can reach
`/api/webhooks/dodo`. Without it, billing runs in **manual mode**: plans change instantly and nothing is
charged, which is fine for everything in this guide.

## 5. Test accounts

You'll use three people. Keep each in its own browser profile or private window so their sessions stay separate.

| Who | Email | Password | Window |
|---|---|---|---|
| Owner (and platform admin) | admin@bugsentry.test | sentry-admin-2026 | Normal window |
| Invited new person | bob@bugsentry.test | bob-pass-2026 | Private window 1 |
| Person with an existing account | carol@bugsentry.test | carol-pass-2026 | Private window 2 |

## 6. End-to-end walkthrough

Tick each box as you go. If a step fails, check the API terminal: every request is logged with its status.

### 6.1 Sign up, verify email and scan (owner)
- [ ] http://localhost:3000/signup → name `Olive`, team `Olive Co`, admin@bugsentry.test → **Create account**.
- [ ] A yellow banner says "Please verify admin@bugsentry.test". The sidebar shows **Team**, **Billing · Free** and **Admin console**.
- [ ] While unverified: Team → invite someone, or Settings → **Generate token** → "Verify your email address first".
- [ ] Click **Resend link** right away → "Link sent recently. Try again in a minute."
- [ ] Open the verification link (Mailpit inbox, or the API log) → "Email verified ✓". The banner is gone after you go back.
- [ ] Open the same link again → "This link has already been used…".
- [ ] **Scan the sample project** → about 28 findings (9 critical).
- [ ] Open "Unsafe YAML load" → **Apply fix** → it moves to *Fixed*.
- [ ] Open "Prototype pollution in minimist" → reason `build only`, tick **Remember**, then **Ignore**.

### 6.2 Invite a new teammate (owner → Bob)
- [ ] Sidebar → **Team**. Seats show **1 of 10** (Free includes 10 seats).
- [ ] Invite `bob@bugsentry.test` as **Member** → the invite link appears with a **Copy** button. With Mailpit, it's also in the inbox at http://localhost:8025.
- [ ] Seats now show **2 of 10 (1 member, 1 pending)**, and Bob appears under *Pending invites*.
- [ ] Inviting Bob again gives "already has a pending invite".
- [ ] In private window 1, open the link. The page says "Olive invited bob@bugsentry.test to join as a member".
- [ ] Enter name `Bob`, password `bob-pass-2026` → **Create account and join** → you land on Projects.
- [ ] Bob sees **acme-shop** and its findings (shared team data).
- [ ] Bob's sidebar has **Team** but no **Admin console**. On Team, Bob sees "Only owners and admins can invite people".
- [ ] Bob → Billing → **Upgrade to Team** → error "Only owners and admins can do this".
- [ ] Opening the same invite link again shows "already been used".

### 6.3 Invite someone who already has an account (owner → Carol)
- [ ] In private window 2, sign up carol@bugsentry.test normally (she gets her own workspace), then **Sign out**.
- [ ] Owner → Team → invite `carol@bugsentry.test` as **Admin**.
- [ ] Open the link in private window 2 while signed out → "Sign in as carol@bugsentry.test to accept" → sign in → you return to the invite → **Join Olive Co**.
- [ ] Carol now sees acme-shop. Her old empty workspace is gone from her view.
- [ ] Open Carol's invite link in Bob's window → "this invite is for carol@…" with a switch-account button.

### 6.4 Seats on the Team plan (owner)
- [ ] Billing → **Upgrade to Team** → the seats field says "Your team has 3 members… you need at least 3".
- [ ] Try **2** seats → "Your team has 3 members, so you need at least 3 seats".
- [ ] Choose **3** seats → **Start Team** → status trialing. Seats meter: 3 of 3.
- [ ] Team → invite `dave@bugsentry.test` → "All 3 seats are used or invited. Add seats on the Billing page first."
- [ ] Billing → **Change seats** → 4 → Team → invite Dave → works. Then **Revoke** Dave → the seat frees up (3 of 4).
- [ ] Invite `erin@bugsentry.test` → copy the link → **New link** (or **Resend**) → the old link now says "Invite not found"; the new one works.

### 6.5 Roles and removal (owner, Carol)
- [ ] Owner makes Bob an **Admin**, then back to **Member**.
- [ ] Carol (admin) can't pick Admin/Owner in Bob's role menu, but **can** remove Bob.
- [ ] Owner tries to change their own role → no menu (only other people can be changed). Through the API it's refused: "A team needs at least one owner".
- [ ] Carol removes Bob → Bob's window, after refresh, shows his own new empty workspace. acme-shop is gone for him, and his account still works.
- [ ] Carol clicks **Leave** on her own row → she moves to her own workspace.

### 6.6 Admin console (owner = platform admin)
- [ ] /admin → **Organizations**: "Olive Co" on Team with seats and MRR; Bob's and Carol's new workspaces on Free.
- [ ] **Usage events**: `member_invited` and `member_joined` rows next to scans, projects and the autofix.
- [ ] **Users**: everyone with login counts.
- [ ] Manage Olive Co → **End period now** → trial converts to active and a renewal invoice appears (manual mode only).

### 6.7 CLI (owner on Team)
- [ ] Settings → **Generate token** → copy it.
```bash
go -C backend build -o bin/bugsentry ./cmd/bugsentry
mkdir -p /tmp/bs-cli && printf 'db.Query(fmt.Sprintf("SELECT %%s", id))\n' > /tmp/bs-cli/main.go
BUGSENTRY_TOKEN=<token> BUGSENTRY_URL=http://localhost:8080 backend/bin/bugsentry scan --upload --project cli-demo /tmp/bs-cli; echo "exit=$?"
```
- [ ] It prints a critical SQL injection with `exit=1`. **cli-demo** appears under Projects for the whole team.

### 6.8 Forgot and reset password (owner)
- [ ] Sign out → /login → **Forgot password?** → enter admin@bugsentry.test → "If an account exists for that email, we've sent a link…".
- [ ] Try an email that has no account → exactly the same message (no account is revealed) and no email is sent.
- [ ] Open the reset link (Mailpit, or the API log) → set a new password twice → "Password updated ✓", and you're signed in.
- [ ] Sessions in other browsers/windows for this user are signed out on their next request.
- [ ] The old password no longer works; the new one does. The reset link can't be used twice.
- [ ] With Mailpit, a "Your BugSentry password was changed" notice arrives.

### 6.9 Restart keeps everything
- [ ] Stop the app (Ctrl+C) and start it again. You're still signed in, and the team, invites, findings, plan and invoices are unchanged.

## 7. Look at the stored data (optional)

Everything lives in `backend/data/db.json`:
```bash
jq '.users | map({email, role, orgId})' backend/data/db.json
jq '.invites | map({email, role, accepted: (.acceptedAt != null), revoked: (.revokedAt != null), tokenHash: (.tokenHash|.[0:12])})' backend/data/db.json
jq '.subscriptions | map({orgId, plan, status, seats})' backend/data/db.json
```
Invite tokens are stored only as SHA-256 hashes, and passwords only as PBKDF2 hashes.

## 8. Reset

Stop the app, then:
```bash
mv backend/data "backend/data.bak-$(date +%s)"
```
The next start creates a fresh, empty database.

## 8b. Test the production build (one program)

```bash
./scripts/build.sh
BUGSENTRY_ADDR=127.0.0.1:8090 BUGSENTRY_DATA=/tmp/bugsentry-prod BUGSENTRY_APP_URL=http://127.0.0.1:8090 ./build/bugsentry
```

Open http://127.0.0.1:8090. The web app and API come from the same binary, with no Node.js running.
Repeat the flows from section 6 against it.

## 9. Troubleshooting

| Symptom | Fix |
|---|---|
| `address already in use` on 8080 or 3000 | Another copy is running: `lsof -i :8080` (or `:3000`) and stop it |
| Web shows "Couldn't reach…" or API calls fail | Make sure the API is running; Next proxies `/api/*` to `http://127.0.0.1:8080` (`BUGSENTRY_API_ORIGIN` changes this) |
| No **Admin console** link | Your email isn't in `BUGSENTRY_ADMIN_EMAILS`. Fix `.env`, restart the API, **sign in again** |
| Invite email not in Mailpit | API log should say `email: SMTP via 127.0.0.1`. Check `docker ps` shows mailpit and that `SMTP_PORT=1025` |
| Invite link points to the wrong host | Set `BUGSENTRY_APP_URL` to the URL you open in the browser |
| "Sign in as … to accept" | You're signed in as someone else, or the invited email already has an account: sign in as the invited email |
| Can't find the verification or reset email | Without SMTP the link is in the API log (`email disabled — …`). Links expire (verify 48 h, reset 1 h) and only the newest one works |
| "Verify your email address first" | Open the verification link, or use **Resend link** in the yellow banner (once per minute) |
| Upgrade says you need more seats | Seats can't be lower than your current member count. Remove people on Team first |
| Everyone got signed out after a restart | `BUGSENTRY_SECRET` changed, or `backend/data/secret.key` was deleted |
