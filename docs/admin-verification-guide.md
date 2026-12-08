# BugSentry end-to-end verification guide (admin)

Use this guide to verify every section of BugSentry by hand before a release. Each section lists
**steps**, the **expected result**, and a **data check** that confirms the change was stored by the
Go API (in `backend/data/db.json`). Tick each box as you go.

Allow about 45–60 minutes for a full pass. An automated version of the core API flow runs in
seconds — run it first (section 0.3), then do the manual pass for the UI.

---

## 0. Setup

### 0.1 Prerequisites
- Go 1.24+ (`go version`), Node 20+ (`node -v`), and `jq` (used by the data checks).
- Ports 8080 (API) and 3000 (web) free.

### 0.2 Start from a clean state
From the repository root:

```bash
mv backend/data backend/data.bak-$(date +%s) 2>/dev/null; true
```
```bash
BUGSENTRY_ADMIN_EMAILS=admin@bugsentry.test go -C backend run ./cmd/server
```
In a second terminal:
```bash
npm --prefix web install && npm --prefix web run dev
```

- [ ] API log shows `BugSentry API listening on http://127.0.0.1:8080`.
- [ ] http://localhost:3000 loads the marketing homepage.

`BUGSENTRY_ADMIN_EMAILS` decides who is a platform admin. It is checked at sign-up and on every
sign-in, so removing an email and signing in again removes admin access.

### 0.3 Automated checks (run first)
```bash
go -C backend test ./...
```
- [ ] `ok …/internal/engine` (scanner rules, redaction, reachability, autofix).
- [ ] `ok …/internal/api` (`TestEndToEnd`: auth, sample scan, triage memory, autofix, plan
      limits, CLI gating, upgrade/trial, renewal invoice, MRR, cancellation, admin APIs, org isolation, logout;
      `TestDodoPayments`: checkout request, webhook signature/replay, trial activation, change-plan,
      payment invoices, portal, cancel/resume, on_hold/renewed, cancellation, re-upgrade without trial).
- [ ] `ok …/internal/dodo` (Standard Webhooks signature verification).
- [ ] `ok …/internal/github` (app JWT, webhook signatures, diff parsing) and `TestGitHubPullRequestReview` in `internal/api`.
- [ ] `ok …/internal/scm` (commands, markers, multi-file diffs, SSRF-safe client) and, in `internal/api`, `TestGitHubThreadLifecycle`, `TestGitLabMergeRequestReview`, `TestBitbucketPullRequestReview`.

```bash
npm --prefix web run build
```
- [ ] Build finishes with no errors and lists all routes.

### 0.4 Data-check helper
All data checks below use this shell function. Define it once per terminal session:
```bash
db() { jq "$@" backend/data/db.json; }
```

### 0.5 Test accounts used in this guide
| Role | Email | Password |
|---|---|---|
| Platform admin | admin@bugsentry.test | sentry-admin-2026 |
| Customer A | alice@bugsentry.test | alice-pass-2026 |
| Customer B (isolation tests) | bob@bugsentry.test | bob-pass-2026 |

Use a private/incognito window for Customer B so sessions don't mix.

---

## 1. Marketing site and lead capture

| # | Steps | Expected |
|---|---|---|
| 1.1 | Open http://localhost:3000 | BugSentry homepage, violet/amber branding, hero "Catch the bug before it ships." |
| 1.2 | Hover **Platform**, **Use cases**, **Developers**, **Company** in the nav | Each opens a dropdown; Esc or clicking outside closes it |
| 1.3 | Click **Monitor / Contain / Block** in the Watchtower section | The panel content changes |
| 1.4 | Click the testimonial logos (Northwind, OrbitPay, Helixa) | The quote slides to the matching customer |
| 1.5 | Type `lead1@bugsentry.test` in the hero email box → **Get a demo** | Page scrolls to the demo form; the email is pre-filled |
| 1.6 | Fill First name `Lee`, Last name `Tester`, Company `Acme`, pick a team size → **Book my demo** | Form is replaced by "Thanks, Lee!" |
| 1.7 | Footer → enter `news1@bugsentry.test` → **Subscribe** | Toast "Subscribed! Watch your inbox." |
| 1.8 | Footer → enter `not-an-email` → **Subscribe** | The browser blocks it as an invalid email |
| 1.9 | Click **Pricing** in the nav | Goes to /pricing |

**Data check**
```bash
db '.leads | map({kind, email, fields})'
```
- [ ] One `demo` lead (lead1@…, with first/last/company/size) and one `newsletter` lead (news1@…).

---

## 2. Pricing page (public)

| # | Steps | Expected |
|---|---|---|
| 2.1 | Open http://localhost:3000/pricing while signed out | Three plans: Free $0, Team $40/developer/month, Enterprise "Custom" |
| 2.2 | Toggle **Annual · save 20%** | Team shows $32 per developer/month, "billed yearly ($384 per developer)" |
| 2.3 | Check each plan's limits table | Free: 3 projects, 50 scans, 3 custom rules, no CLI. Team: unlimited projects, 2,000 scans, unlimited rules, CLI yes. Enterprise: unlimited |
| 2.4 | Click Team's **Start 14-day trial** while signed out | Goes to /signup |
| 2.5 | Click Enterprise **Talk to sales** | Goes to the homepage demo form |

**API check:** `curl -s localhost:8080/api/plans | jq 'map({id, seatPriceMonthlyCents, maxScansPerPeriod})'`
- [ ] Values match the page.

---

## 3. Accounts: sign-up, sign-in, sign-out, admin role

| # | Steps | Expected |
|---|---|---|
| 3.1 | /signup → name `Alice`, team `Alice Co`, email alice@…, password `alice-pass-2026` → **Create account** | Lands on /projects with the welcome card. Sidebar shows org "Alice Co" and a **Billing · Free** chip. **No** "Admin console" link |
| 3.2 | Sign up again with the same email | Error "an account with this email already exists" |
| 3.3 | Sign up with password `short` | Browser or API error: at least 8 characters |
| 3.4 | Sidebar → **Sign out** | Back at /login |
| 3.5 | Sign in with a wrong password | "incorrect email or password" |
| 3.6 | Sign in correctly | Lands on /dashboard |
| 3.7 | Signed out, open http://localhost:3000/findings | Redirects to /login?next=/findings; after sign-in you return to /findings |
| 3.8 | In a new private window, sign up admin@bugsentry.test / `sentry-admin-2026`, team `BugSentry Ops` | Sidebar shows **Admin console** |
| 3.9 | As Alice, open http://localhost:3000/admin | Red banner "Your account isn't a platform admin"; no data loads (the API returns 403) |

**Data check**
```bash
db '.users | map({email, isAdmin, loginCount, lastLoginAt, passHash: (.passHash|length)})'
```
- [ ] Alice `isAdmin: false`, admin `isAdmin: true`, `loginCount` went up after 3.6.
- [ ] Passwords are stored only as a 64-char PBKDF2 hash (never plain text).
```bash
db '.subscriptions | map({orgId, plan, status})'
```
- [ ] Every org has a `free` / `active` subscription created at sign-up.

---

## 3a. Email verification and password reset

Walkthrough: [local-setup.md §6.1 and §6.8](local-setup.md#61-sign-up-verify-email-and-scan-owner). Then confirm:

| # | Check | Expected |
|---|---|---|
| 3a.1 | New sign-up | `emailVerified: false`, verification email (or API-log link) sent, yellow banner shown |
| 3a.2 | Unverified limits | Team invites, billing changes, the billing portal and API tokens return 403 `email_unverified`; scanning and triage still work |
| 3a.3 | Verification link | Works signed in or out; single use; expires after 48 hours; resend is limited to once per minute and replaces the old link |
| 3a.4 | Invited users | Accepting an invite marks the email verified (the link proved the inbox) |
| 3a.5 | Forgot password | Same response whether or not the email exists; one email per minute at most; link valid 1 hour |
| 3a.6 | Reset | Needs 8+ characters; link single use; signs in the user; **signs out every other session**; old password stops working; a "password was changed" email is sent |
| 3a.7 | Existing accounts | Accounts created before this feature are treated as verified |

**Data check**
```bash
db '.users | map({email, emailVerifiedAt, sessionVersion})'
db '.emailTokens | map({kind, email, used: (.usedAt != null), expiresAt})'
```
- [ ] Only `tokenHash` is stored for these links, never the raw token.

---

## 3b. Team invites, roles and seats

The step-by-step walkthrough is in [local-setup.md §6.2–6.5](local-setup.md#62-invite-a-new-teammate-owner--bob). Run it, then confirm:

| # | Check | Expected |
|---|---|---|
| 3b.1 | Free team seat limit | 10 seats; members + pending invites count toward it |
| 3b.2 | Team plan seat limit | Equals purchased seats; inviting past it gives 402 "All N seats are used or invited" |
| 3b.3 | Buying fewer seats than members | 400 "Your team has N members, so you need at least N seats" |
| 3b.4 | Members can't manage | Member → invite or billing change gives 403 |
| 3b.5 | Admins | Can invite members and remove members; can't grant admin/owner (403) |
| 3b.6 | Last owner | Can't be demoted or removed (409) |
| 3b.7 | Invite links | Single use; revoked → "revoked"; resend invalidates the old link; expire after 7 days |
| 3b.8 | Existing accounts | Must sign in as the invited email; someone else signed in → refused |
| 3b.9 | Removal | Removed person keeps their login in a new Free workspace and loses access to the team's projects (404) |
| 3b.10 | Email | With SMTP configured, the invite arrives in Mailpit with the accept link; without it, the link is shown to copy |

**Data check**
```bash
db '.users | map({email, role, orgId})'
db '.invites | map({email, role, acceptedAt, revokedAt, emailSent})'
db '[.usage[] | select(.kind|startswith("member_")) | .kind]'
```
- [ ] Only `tokenHash` is stored for invites (no raw tokens).

---

## 4. Projects and scanning (as Alice)

| # | Steps | Expected |
|---|---|---|
| 4.1 | /projects → **Scan the sample project** | Opens "acme-shop": about 28 open findings, 9 critical, "Would block a merge" count, lines scanned |
| 4.2 | **Files** tab → click `analytics/app.py` | File content shows with line numbers |
| 4.3 | **Scan history** tab | One scan, trigger `sample` |
| 4.4 | **Rescan** | Toast "Scan complete: 0 new, 0 fixed, … open"; history now has 2 scans |
| 4.5 | /projects → **New project** → name `pasted-demo` → **Paste code** (keep the starter text) → **Create and scan** | Project opens with 1 finding: "Unsafe YAML load" |
| 4.6 | Zip any small repo (`zip -r demo.zip somefolder`) → **New project** → **Upload .zip** → create | Project opens; node_modules/.git/vendor are skipped |
| 4.7 | Try creating a fourth project | Error: "The Free plan includes 3 projects…" (see section 9) |

**Data check**
```bash
db '[.projects[] | {name, source, fileCount}]'
db '[.usage[] | select(.kind=="scan") | {trigger, files, lines}]'
```
- [ ] Three projects with sources `sample`, `paste`, `upload`.
- [ ] One `scan` usage event per scan you ran (sample, rescan, paste, upload).

---

## 5. Findings, triage, memories and autofix (as Alice)

| # | Steps | Expected |
|---|---|---|
| 5.1 | /findings | Open findings across projects, most severe first. Filters: status, severity, product, search |
| 5.2 | Filter severity **Critical**, product **Secrets** | Only critical secrets (AWS key, Stripe key); the values are masked with `•` |
| 5.3 | Click "Prototype pollution in minimist" | Drawer: CVE link, Fixed in 1.2.6, **Not imported** (unreachable), "Triage assist" note. It also shows "likely noise" in the list |
| 5.4 | Reason `build tooling only`, tick **Remember this decision**, scope **This rule in this file** → **Ignore** | Toast "Ignored and remembered…"; finding leaves the Open list |
| 5.5 | Status **Ignored** | The minimist finding is there with your reason |
| 5.6 | Open acme-shop → **Rescan** | minimist stays ignored (triage survives rescans) |
| 5.7 | Open "Unsafe YAML load" (acme-shop) | Drawer shows code with the hit line highlighted and a **Suggested fix** diff `yaml.load → yaml.safe_load` |
| 5.8 | **Apply fix** | Toast "Fix applied and rescanned — 1 finding(s) resolved"; the project's stat cards update |
| 5.9 | **Files** → `analytics/app.py` | Line reads `cfg = yaml.safe_load(request.data)` |
| 5.10 | Status **Fixed** | The YAML finding is listed as fixed |
| 5.11 | Pick any open finding → **Mark fixed**, then open it from **Fixed** → **Reopen** | Moves to Fixed, then back to Open |
| 5.12 | /settings → **Triage memories** | The minimist memory is listed with its reason. **Forget** removes it (confirm dialog) |

**Data check**
```bash
db '[.findings[] | select(.status!="open") | {ruleId, status, triageReason, triagedBy}]'
db '.memories | map({ruleId, pathGlob, reason, hits})'
db '[.usage[] | select(.kind=="autofix")] | length'
```
- [ ] Statuses and reasons match what you did; `autofix` count ≥ 1.
- [ ] Secrets are stored redacted: `db '[.findings[] | select(.product=="secrets") | .match]'` shows `•` characters.

---

## 6. Dependencies (as Alice)

| # | Steps | Expected |
|---|---|---|
| 6.1 | /dependencies | Packages from package.json, requirements.txt and go.mod; malicious first, then by vulnerability count |
| 6.2 | Find `event-stream` | **Malicious** chip (critical finding, policy **block**) |
| 6.3 | Find `lodash` | 1 vulnerability, **Imported** (reachable) |
| 6.4 | Tick **Only show risky** | Packages with no known issues disappear |
| 6.5 | Click a "N vulnerabilities" chip | Opens Findings filtered to that package |

---

## 7. Rules, policies and custom rules (as Alice)

| # | Steps | Expected |
|---|---|---|
| 7.1 | /rules | 29 built-in rules with severity, languages, open count and a Policy dropdown. Critical rules default to **Block**, high to **Comment**, others to **Monitor** |
| 7.2 | Set `js.open-redirect` to **Block** | Toast confirms. On /findings the open-redirect finding's policy shows `block` |
| 7.3 | Set `python.flask-debug` to **Disabled** → rescan acme-shop | The Flask debug finding moves to Fixed ("No longer detected") |
| 7.4 | **New custom rule**: ID `alice.no-print`, languages python, pattern `print(...)`, message `Remove debug print`, severity Low → **Save** | Rule appears at the top with a **custom** chip |
| 7.5 | Create a rule with ID `X` | Validation error about the rule id format |
| 7.6 | Create a rule with no pattern and no regex, then one with Regex `(` | "needs at least one pattern or a regex", then an error naming the invalid regex |
| 7.7 | **Edit** and then **Delete** the custom rule | Changes persist; delete asks for confirmation |

**Data check**
```bash
db '.policies'
db '.customRules | map({id, orgId})'
```

---

## 8. Playground (public)

| # | Steps | Expected |
|---|---|---|
| 8.1 | Signed out, open /playground | Works without an account; shows the unsafe-YAML rule with 1 match on line 5 and a fix diff |
| 8.2 | Change the pattern to `yaml.$F(...)` → **Run** (or Ctrl/⌘+Enter) | 2 matches (load and safe_load) |
| 8.3 | Add pattern-not `yaml.safe_load(...)` → Run | Back to 1 match |
| 8.4 | Pattern `$X == $X`, code `if a == a: pass` then `if a == b: pass` | Matches only when both sides are the same |
| 8.5 | Clear Patterns and set Regex to `(` → Run | "Rule error" with the regex message |
| 8.6 | "Load a rule from the registry…" → `js.dom-xss-innerhtml` | JavaScript sample loads; line 8 is highlighted with a `textContent` fix |
| 8.7 | **JSON** tab | Shows the rule as JSON |
| 8.8 | Signed in as Alice → **Save as custom rule** | Saved (counts toward the plan's custom-rule limit) |

---

## 9. Plans, limits and usage metering (as Alice on Free)

| # | Steps | Expected |
|---|---|---|
| 9.1 | /billing | **Free**, status active, a 1-month period. Meters: Scans x/50, Projects x/3, Custom rules x/3. CLI uploads: "Team plan". No invoices |
| 9.2 | Create projects until you have 3, then try a 4th | HTTP 402 shown as "The Free plan includes 3 projects and you have 3. Upgrade…" |
| 9.3 | Create custom rules until you have 3, then a 4th | "The Free plan includes 3 custom rules…" |
| 9.4 | Settings → **Generate token**; then run the CLI upload (section 11) | Rejected: "Uploading scans from the CLI or CI needs the Team plan" |
| 9.5 | (Optional) Scan limit: while Alice is on Free, run the loop below against one of her projects (project id is in the URL `/projects/prj_…`) | Once 50 scans are used this period: "You've used all 50 scans in this billing period (resets …)" |

Scan-limit loop (uses Alice's API token from 9.4):
```bash
for i in $(seq 1 51); do curl -s -o /dev/null -w "%{http_code} " -X POST -H "Authorization: Bearer $TOKEN" localhost:8080/api/projects/<PROJECT_ID>/scan; done; echo
```
- [ ] The final codes are `402`.

**Data check**
```bash
db '[.usage[] | .kind] | group_by(.) | map({kind: .[0], count: length})'
```
- [ ] Counts for `scan`, `project_created`, `rule_created`, `autofix` match what you did.

---

## 10. Subscription lifecycle (Alice, then admin)

| # | Steps | Expected |
|---|---|---|
| 10.1 | /pricing → Team **Choose Team** (or /billing → **Upgrade to Team**) | Billing opens the upgrade card |
| 10.2 | Seats `5`, Monthly → total shows **$200 per month** → **Start Team** | Toast "Welcome to Team!". Status **trialing**, "Trial ends" in 14 days, next invoice $200, invoice row "Team plan · 14-day free trial" $0 |
| 10.3 | Check the meters | Projects and custom rules are now **Unlimited**; scans x/2,000; CLI **Included** |
| 10.4 | Create a 4th project | Now allowed |
| 10.5 | **Change seats** → 8 → **Update seats** | Seats 8, next invoice $320 (no prorated invoice during a trial) |
| 10.6 | Admin → /admin → Alice Co → **Manage** → **End period now** | Status **active**, new invoice $320 "renewal", the admin MRR card shows **$320** |
| 10.7 | Alice → **Change seats** → 10 → Update | A prorated invoice for +2 seats (≈ $80 × remaining fraction of the period) |
| 10.8 | Alice → **Cancel plan** → confirm | Banner "Your plan ends on … and moves to Free", with a **Keep Team** button. MRR contribution drops to $0 |
| 10.9 | **Keep Team** | Banner disappears; renewal resumes |
| 10.10 | Cancel again → admin **End period now** | Alice is back on **Free** (sidebar chip and /billing). Existing projects stay; creating new ones is limited again |
| 10.11 | Upgrade to Team again | Starts **active** immediately with a paid invoice — no second trial |
| 10.12 | Choose Enterprise via the API: `POST /api/billing/change {"plan":"enterprise"}` | 400 "Enterprise is set up by our sales team…" |

**Data check**
```bash
db '.subscriptions[] | select(.plan!="free") | {plan, status, seats, interval, currentPeriodEnd, cancelAtPeriodEnd}'
db '.invoices | map({description, amountCents, status})'
```
- [ ] One invoice per trial start, renewal, prorated seat increase and re-upgrade; amounts in cents.

> Section 10 runs in **manual mode** (no `DODO_API_KEY`): plan changes apply immediately and
> invoices are recorded without charging a card. With Dodo configured, use section 10b instead.
> There, upgrades go through Dodo checkout and webhooks drive the subscription, and "End period now"
> in /admin doesn't apply to Dodo-managed subscriptions.

---

## 10b. Real payments with Dodo Payments (test mode)

Do this section only when Dodo is configured (`docs/dodo-payments-setup.md`). The API log must say
`payments: Dodo Payments (test mode)`. The webhook endpoint must be reachable from the internet;
use a tunnel for local runs.

| # | Steps | Expected |
|---|---|---|
| 10b.1 | As a new Free user → /billing → **Upgrade to Team** → seats 3, Monthly → **Start Team** | Browser goes to `test.checkout.dodopayments.com/session/cks_…`; the order shows Team (monthly) × 3 and a 14-day trial |
| 10b.2 | On checkout click back / cancel | Returns to /billing with "Checkout was cancelled. You haven’t been charged." Plan still Free |
| 10b.3 | Upgrade again and pay with a Dodo **test card** (see Dodo's testing docs) | Returns to /billing showing "Payment received. Activating your plan…", then "You’re on Team now" within a few seconds |
| 10b.4 | Check /billing | Status **trialing**, 3 seats, Payment "Dodo Payments", a "$0 · 14-day free trial" invoice |
| 10b.5 | API log | `dodo webhook msg_… subscription.active sub=sub_… -> subscription trialing` |
| 10b.6 | Dodo dashboard → Webhooks → the event → **Resend** | API log shows `-> duplicate`; nothing changes |
| 10b.7 | **Change seats** → 5 → Update | Dodo dashboard shows a plan change on the subscription (quantity 5, prorated). After `subscription.plan_changed`, /billing shows 5 seats |
| 10b.8 | **Payment methods & receipts** | Opens Dodo's customer portal; **Return** brings you back to /billing |
| 10b.9 | **Cancel plan** | Dodo dashboard shows "cancels at next billing date"; /billing shows the end-of-period banner. **Keep Team** removes it in both places |
| 10b.10 | In Dodo, cancel the subscription immediately | After `subscription.cancelled`, the user is back on **Free** |
| 10b.11 | Upgrade again | Checkout reuses the same customer and has **no trial** |
| 10b.12 | `curl -s -o /dev/null -w '%{http_code}' -X POST localhost:8080/api/webhooks/dodo -H 'webhook-id: x' -H 'webhook-timestamp: 1' -H 'webhook-signature: v1,AAAA' -d '{}'` | `401` (bad signature rejected) |
| 10b.13 | /admin → Organizations | The org shows a green **Dodo** chip; Invoices lists the Dodo invoices with amounts matching the Dodo dashboard |

**Data check**
```bash
db '.subscriptions[] | select(.provider=="dodo") | {plan, status, seats, providerCustomerId, providerSubscriptionId, productId}'
db '[.invoices[] | select(.provider=="dodo") | {description, amountCents, status, providerRef}]'
db '.checkouts | map({id, plan, seats, trial})'
```
- [ ] IDs match the Dodo dashboard (`cus_…`, `sub_…`, `pay_…`, `cks_…`).
- [ ] Each `payment_id` appears once, even after resends.

---

## 10c. GitHub pull request reviews

Only when the GitHub App is configured. The walkthrough is in [github-app-setup.md §4](github-app-setup.md#4-local-testing). Confirm:

| # | Check | Expected |
|---|---|---|
| 10c.1 | Integrations without config | Card says the app isn't configured; no Connect button |
| 10c.2 | Connect | Owner/admin only, verified email required; GitHub install → callback → "GitHub connected ✓" with repo count |
| 10c.3 | Install link misuse | A callback URL from another team, older than 1 hour, or with an installation linked elsewhere is refused |
| 10c.4 | PR with a critical bug on an added line | `BugSentry` check **fails**; annotation level *failure*; inline comment says it blocks merging |
| 10c.5 | High-severity bug with autofix | Warning annotation and an inline comment with a **suggested change** that applies the fix |
| 10c.6 | Bug on an unchanged line, in `node_modules/`, or in a deleted file | Not reported |
| 10c.7 | Finding covered by a triage memory, or ignored in BugSentry | Not reported; check summary mentions skipped memories |
| 10c.8 | Push again | New check run; no duplicate comments |
| 10c.9 | Rule set to Monitor | Only a notice annotation; check passes |
| 10c.10 | Bad webhook signature (`curl -X POST …/api/webhooks/github -H 'X-Hub-Signature-256: sha256=00'`) | `401` |
| 10c.11 | Disconnect | Further PRs are acknowledged but not scanned ("installation not linked…") |
| 10c.12 | Plan limits | PR scans count toward scans per period; when exhausted the check is **neutral** with "Scan limit reached" |

**Data check**
```bash
db '.githubInstallations | map({id, account, orgId, repos})'
db '.prScans | map({repo, number, status, conclusion, blocking, comments, items: (.items|length)})'
db '[.usage[] | select(.trigger=="github_pr")] | length'
```

---

## 10d. Fixed threads, dismissals, GitLab and Bitbucket

Setup: [gitlab-bitbucket-setup.md](gitlab-bitbucket-setup.md). For each provider you've connected:

| # | Check | Expected |
|---|---|---|
| 10d.1 | Connect GitLab (project token) / Bitbucket (repository token) | Shows **connected**. With `BUGSENTRY_PUBLIC_API_URL` set the webhook is created automatically; otherwise a URL and secret are shown once |
| 10d.2 | Connect with a bad token, an `http://` URL, or a private IP | Refused with a clear message; nothing stored |
| 10d.3 | Connect the same repository twice | `409 already connected`, and **no second webhook** is left on GitLab/Bitbucket |
| 10d.4 | Open an MR/PR with the sample bugs | Status `BugSentry` = failed; inline comments on added lines; YAML comment has a suggestion |
| 10d.5 | Push a fix for one issue | That thread gets "✓ Fixed in <sha>" and is resolved; the PR scan row shows **1 auto-resolved** |
| 10d.6 | Someone with write/Developer access resolves another BugSentry thread, then push | Finding appears in **Settings → Dismissed in code review**; it isn't reported again; row shows **1 dismissed** |
| 10d.7 | Someone without write access (guest / outside collaborator) resolves a thread or replies `/bugsentry ignore` | Not dismissed; the command gets a "members only" reply; no duplicate comment is posted |
| 10d.8 | Member replies `/bugsentry ignore <reason>` | Reply "✓ Ignored in BugSentry…", thread resolved, entry in Dismissed list with the reason |
| 10d.9 | Member replies `/bugsentry ignore-file <reason>` | Also appears under **Triage memories** for that rule and file |
| 10d.10 | Unresolve on GitHub/Bitbucket, or `/bugsentry reopen`, or **Reopen** in Settings | Finding is reported again |
| 10d.11 | Scan a project containing a dismissed finding | That finding is **Ignored** with reason "Dismissed on <provider> by <person>: <reason>" |
| 10d.12 | Bitbucket public repository | Reviews still post; resolutions and commands are ignored (reply explains why) |
| 10d.13 | Disconnect | Webhook removed from GitLab/Bitbucket (when BugSentry created it); further events get 404 |

**Data check**
```bash
db '.scmConnections | map({provider, repo, private, hookId, botName, tokenEnc: (.tokenEnc|.[0:8]+"…")})'
db '.suppressions | map({source, by, reason, ruleId, path})'
db '.prScans | map({provider, repo, number, resolved, dismissed})'
```
- [ ] `tokenEnc` / `webhookSecretEnc` are ciphertext, never the raw token.

---

## 10e. On-demand reviews and private code hosts

Use the sandbox (`./scripts/sandbox.sh`, see [sandbox.md](sandbox.md)) for the code-host side.

| # | Steps | Expected |
|---|---|---|
| 10e.1 | Integrations → *When BugSentry reviews*, as a member | The two options are shown but disabled ("Owners and admins can change this") |
| 10e.2 | As owner, pick **Only when asked** | Toast confirms; the card marks it *current*; it's still set after a reload |
| 10e.3 | Sandbox GitHub → **Open pull request** | No new check. Webhooks log: `on-demand mode: comment /bugsentry review …` |
| 10e.4 | **Comment /bugsentry review (outsider)** | Conversation shows BugSentry's refusal; no check |
| 10e.5 | **Comment /bugsentry review (maintainer)** | BugSentry reacts :eyes:, then a failing check and review comments |
| 10e.6 | **Re-run the BugSentry check** | A second check run |
| 10e.7 | Sandbox GitLab → **Add bugsentry-bot as reviewer (Guest)**, then **(Developer)** | Guest: refusal note, no status. Developer: running → failed statuses and discussions |
| 10e.8 | **Push a fix** while it's a reviewer | A new review of the new commit; editing without a new commit doesn't re-review |
| 10e.9 | Integrations → Recent pull request scans | Rows say *asked with /bugsentry review by …*, *re-run by …*, *requested as reviewer by …* |
| 10e.10 | Switch back to **Every pull request**; open a PR | Reviewed automatically again |
| 10e.11 | On a server without `BUGSENTRY_ALLOW_PRIVATE_SCM`, connect GitLab with `https://10.0.0.5` | 400 that names `BUGSENTRY_TRUSTED_SCM_HOSTS` |
| 10e.12 | Restart with `BUGSENTRY_TRUSTED_SCM_HOSTS=10.0.0.0/8` | Startup log lists the trusted network; Connect form shows "allowed for: 10.0.0.0/8" |

---

## 10f. Dismissal labels

| # | Steps | Expected |
|---|---|---|
| 10f.1 | Open a finding → Triage | Choices *False positive / By design / Accepted risk*, with a one-line explanation of the selected one |
| 10f.2 | Choose **Accepted risk** without a reason | **Dismiss as accepted risk** stays disabled; *Review again in* defaults to 90 days |
| 10f.3 | Add a reason, pick 30 days, dismiss | Toast "Marked as accepted risk"; Findings → Dismissed shows "Accepted risk · review by <date in 30 days>" |
| 10f.4 | Dismiss another finding **By design** with *Remember this decision* | Settings → Triage memories shows the label; matching findings in the next scan are auto-triaged *By design* |
| 10f.5 | Findings → Dismissed → label filter | Counts per label; clicking one filters the list and adds `&resolution=…` to the URL |
| 10f.6 | (Test data) set the accepted risk's `resolutionExpires` in the past in `backend/data/db.json`, restart, open Findings | The finding is back under Open with "Accepted risk expired on …" |
| 10f.7 | In a PR thread: `/bugsentry accepted-risk` (no reason) | Reply asks for a reason; nothing is dismissed |
| 10f.8 | `/bugsentry accepted-risk 6m vendor patch pending`, then `/bugsentry by-design …` on another thread | Replies confirm the label (and the review date); Settings → Dismissed in code review shows both labels |

---

## 10g. Bitbucket Data Center and Gitea / Forgejo

Needs a real (or test) server reachable from BugSentry; on a private network set `BUGSENTRY_TRUSTED_SCM_HOSTS` first.

| # | Steps | Expected |
|---|---|---|
| 10g.1 | Integrations shows *Bitbucket Data Center* and *Gitea / Forgejo* cards | Each has a server URL field (Bitbucket requires it; Gitea defaults to Codeberg) |
| 10g.2 | Connect with a wrong URL | "BugSentry couldn't reach the server (…)", not a token error |
| 10g.3 | Connect with a wrong token | "… rejected the token or repository" |
| 10g.4 | Connect correctly | Connection listed; webhook created (or URL + secret shown once) |
| 10g.5 | Open a PR with a known bug (e.g. `yaml.load(x)`) | Build/commit status *BugSentry* fails or passes; inline comment on the added line; summary |
| 10g.6 | Push a fix | Bitbucket: thread reply "Fixed" and resolved. Gitea: conversation note "`app.py`: ✓ Fixed in …", once |
| 10g.7 | Bitbucket: reply `/bugsentry by-design …` | Reply confirms; Settings → Dismissed in code review shows *By design* |
| 10g.8 | Gitea: resolve a BugSentry conversation (as a writer), push again | The finding is dismissed (Settings lists it) |
| 10g.9 | Only when asked: add BugSentry as reviewer / request its review; comment `/bugsentry review` | A review runs; history shows how it was requested |

---

## 11. CLI and CI (Alice on Team)

```bash
go -C backend build -o bin/bugsentry ./cmd/bugsentry
mkdir -p /tmp/bs-cli && printf 'import os\nos.system("rm -rf " + path)\n' > /tmp/bs-cli/run.py
backend/bin/bugsentry scan /tmp/bs-cli; echo "exit=$?"
```
- [ ] Local scan prints "Shell command with shell=True … run.py:2" and exits 0 (high severity doesn't block).

```bash
export BUGSENTRY_TOKEN=<token from Settings> BUGSENTRY_URL=http://localhost:8080
backend/bin/bugsentry scan --upload --project cli-demo /tmp/bs-cli; echo "exit=$?"
```
- [ ] The upload succeeds; /projects lists **cli-demo** (source `cli`) and /admin usage shows a scan with trigger `cli`.
- [ ] Add a critical bug (`printf 'db.Query(fmt.Sprintf("x %%s", id))\n' > /tmp/bs-cli/main.go`) and rerun: exit code **1** (blocking).
- [ ] Settings → **Regenerate** token → the old token now gets 401.

**Pull-request check for any git host (change-scan API)**

```bash
cd /tmp && rm -rf bs-pr && git init -q -b main bs-pr && cd bs-pr
printf 'import os\nos.system("ls")\n' > app.py && git add . && git -c user.name=a -c user.email=a@x commit -qm base
git checkout -qb feature && printf '{\n  "dependencies": {\n    "event-stream": "3.3.6"\n  }\n}\n' > package.json
printf 'import subprocess\nsubprocess.call("tar " + n, shell=True)\n' > tool.py && git add . && git -c user.name=a -c user.email=a@x commit -qm change
BUGSENTRY_TOKEN=<new token> BUGSENTRY_URL=http://localhost:8080 ~/path/to/backend/bin/bugsentry diff --base main --title "Try API"; echo "exit=$?"
```
- [ ] It reports the malicious **event-stream** (critical, `block`) and the shell=True call in **tool.py** (high, `comment`). It doesn't report `app.py`, which is unchanged. Exit code **1**.
- [ ] `--format markdown` prints a "### BugSentry: 1 blocking issue(s) found" table. `--format sarif --output r.sarif` writes SARIF 2.1.0 with one `error` and one `warning`.
- [ ] /integrations → Recent pull request scans lists **API · cli** with *blocked*. /billing usage counts one scan per run; /admin usage shows trigger `api_change`.
- [ ] Without a token (`BUGSENTRY_TOKEN= … diff --base main`), the same findings come back offline. As a Free-plan user, the API answers **402**.

---

## 12. Dashboard (as Alice)

| # | Steps | Expected |
|---|---|---|
| 12.1 | /dashboard | Open findings, Blocking count, Noise filtered %, Mean time to fix |
| 12.2 | Compare with /findings | Counts match: open by severity, by product |
| 12.3 | Click a severity bar | Opens /findings filtered by that severity |
| 12.4 | Recent scans | Latest scans with trigger, new/fixed/blocking chips |

---

## 13. Admin console (as admin)

| # | Steps | Expected |
|---|---|---|
| 13.1 | /admin | Cards: MRR (+ invoiced this month), Orgs by plan, Users (+ active in 30 days), Scans this month (+ lines) |
| 13.2 | **Organizations** | Every org with plan, status, seats, scans used/limit, projects, MRR. Search "alice" filters the list |
| 13.3 | Manage → set Plan **Enterprise** → Save | Alice's /billing shows Enterprise, unlimited meters, "Managed by your account team" |
| 13.4 | Manage → Status **past_due** → Save | The org row and Alice's billing show `past_due` |
| 13.5 | **Users** | All users with admin/API-token chips, login count, last login |
| 13.6 | **Usage events** | Newest first: scan / project_created / rule_created / autofix, with org, trigger, files/lines |
| 13.7 | **Invoices** | All invoices across orgs, matching section 10 |
| 13.8 | **Leads** | The demo and newsletter leads from section 1 with their fields |

**Cross-check MRR by hand**
```bash
db '[.subscriptions[] | select(.status=="active" and (.cancelAtPeriodEnd|not)) | {plan, seats, interval}]'
```
- [ ] MRR = Σ(Team seats × $40 monthly, or × $32 for annual). Enterprise and Free add $0.

---

## 14. Security and isolation (Customer B)

| # | Steps | Expected |
|---|---|---|
| 14.1 | In a private window sign up bob@… | Bob sees no projects, findings or memories from Alice |
| 14.2 | Copy an Alice project URL `/project?id=prj_…` into Bob's window | "project not found" |
| 14.3 | `curl -s localhost:8080/api/findings` (no cookie) | 401 |
| 14.4 | Get a token for Bob: `T=$(curl -s -X POST localhost:8080/api/auth/login -d '{"email":"bob@bugsentry.test","password":"bob-pass-2026"}' \| jq -r .token)`, then `curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $T" localhost:8080/api/admin/overview` | `403` |
| 14.4b | Old-style links `/invite/<token>`, `/verify-email/<token>`, `/projects/<id>` (single binary) | 301 redirect to the `?token=` / `?id=` page |
| 14.5 | Paste-code project with a file path `../../etc/evil` | Saved inside the project as `etc/evil`, never outside `backend/data/projects/<id>/` |
| 14.6 | Visit `/login?next=//evil.example` and sign in | Lands on /dashboard, not the external site |
| 14.7 | Remove admin@ from `BUGSENTRY_ADMIN_EMAILS`, restart the API, sign in as admin | No Admin console link; /api/admin/* returns 403 |

```bash
ls backend/data/projects/*/etc 2>/dev/null; ls backend/data/etc 2>/dev/null || echo "no escape"
```

---

## 15. Persistence and restart

| # | Steps | Expected |
|---|---|---|
| 15.1 | Stop the API (Ctrl+C) and start it again with the same command | — |
| 15.2 | Refresh the browser | Still signed in (the session is signed by `backend/data/secret.key`); projects, findings, memories, subscription, invoices and usage are unchanged |
| 15.3 | Start with a different `BUGSENTRY_SECRET` | Everyone is signed out (old sessions are invalid); data is intact |

---

## Sign-off

| Section | Pass | Notes |
|---|---|---|
| 0 Automated checks | ☐ | |
| 1 Marketing & leads | ☐ | |
| 2 Pricing | ☐ | |
| 3 Accounts & admin role | ☐ | |
| 3a Email verification & reset | ☐ | |
| 3b Team invites & seats | ☐ | |
| 4 Projects & scanning | ☐ | |
| 5 Findings, triage, autofix | ☐ | |
| 6 Dependencies | ☐ | |
| 7 Rules & policies | ☐ | |
| 8 Playground | ☐ | |
| 9 Limits & usage | ☐ | |
| 10 Subscription lifecycle | ☐ | |
| 10b Dodo Payments (test mode) | ☐ | |
| 10c GitHub PR reviews | ☐ | |
| 10d Fixed threads, dismissals, GitLab, Bitbucket | ☐ | |
| 11 CLI & CI | ☐ | |
| 12 Dashboard | ☐ | |
| 13 Admin console | ☐ | |
| 14 Security & isolation | ☐ | |
| 15 Persistence | ☐ | |

Verified by: ____________  Date: ____________  Commit: ____________
