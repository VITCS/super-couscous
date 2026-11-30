# Sandbox end-to-end test report

**Date:** 2026-11-30
**Build:** BugSentry `main` plus the fixes below
**How:** `./scripts/sandbox.sh` (see [sandbox.md](sandbox.md)): the real Go API and a production Next.js build,
against emulated GitHub, GitLab, Bitbucket, Dodo Payments and SMTP. Driven through the browser and the sandbox
controls, with every webhook delivery checked in the sandbox log.

## Result: all flows pass after 4 fixes

| # | Flow | Result | Evidence |
|---|---|---|---|
| 1 | Sign-up sends a verification email through SMTP; clicking it verifies | ✅ | Inbox "Verify your email…", then "Email verified ✓", banner gone |
| 2 | Sample project scan | ✅ | 28 open findings, 9 critical |
| 3 | Team invite by email, accept as a new user, shared data | ✅ | Invite email delivered; Bob joined as member, sees `acme-shop`; Bob changing billing → 403 |
| 4 | Dodo checkout → `subscription.active` webhook → Team trial | ✅ | Hosted checkout showed 3 seats, 14-day trial; Billing showed Team, trialing, "Dodo Payments", $0 trial invoice |
| 5 | Seat change through Dodo `change-plan`, with proration | ✅ | 3 → 5 seats; Dodo charged $79.99; BugSentry invoice `pay_sbx0007` $79.99 paid |
| 6 | Customer portal and return link | ✅ | Portal showed Visa •••• 4242, 5 seats and the receipt; "Return to BugSentry" went back to /billing |
| 7 | Cancel at period end, then Keep plan (`PATCH cancel_at_next_billing_date`) | ✅ | true, then false, both in Dodo and BugSentry |
| 8 | Dodo renewal / failed renewal / cancellation | ✅ | `renewed` → active and a $200 invoice; `on_hold` → past_due; `cancelled` → Free; all webhooks answered 200 |
| 9 | Re-upgrade after cancelling | ✅ | Checkout reused `cus_sbx0002`, annual, 2 seats, $768, **no second trial** |
| 10 | GitHub App install (signed state, app JWT, installation lookup) | ✅ | "GitHub connected ✓ — acme (1 repository)"; reconnecting the same installation also works |
| 11 | GitHub PR review | ✅ | Check **failure**, "2 blocking issue(s)"; 7 annotations (failure/warning/notice by policy); 6 review comments; suggestions for YAML and innerHTML; MD5 in `tests/` notice only |
| 12 | Fixed issue auto-resolved | ✅ | YAML thread: "✓ Fixed in abc0020. Resolving." (resolved by the bot) |
| 13 | Maintainer resolves a thread → dismissal | ✅ | `triage updated (resolved)`; next check had 1 blocking issue instead of 2 |
| 14 | Outsider resolves or `/bugsentry ignore`s | ✅ refused | "sender lacks write access" / "Only repository members can triage…" |
| 15 | Maintainer `/bugsentry ignore <reason>` | ✅ | "✓ Ignored in BugSentry…", thread resolved, reason stored |
| 16 | No duplicate comments across pushes | ✅ | Still 6 threads after 3 pushes |
| 17 | GitLab connect with automatic webhook, MR review | ✅ | Webhook managed; statuses running → failed; 4 diff discussions (the rest already dismissed org-wide) |
| 18 | GitLab Developer vs Guest | ✅ | Developer resolve / `/bugsentry ignore` dismissed; Guest refused ("Developer access or higher"); status turned **success** |
| 19 | Bitbucket connect (bot learned from its first comment), PR review | ✅ | INPROGRESS → SUCCESSFUL/FAILED; inline comments |
| 20 | Bitbucket resolve / reopen / resolve, and reply command | ✅ | `triage updated (resolved)`, `(reopened)`, `(resolved)`; `/bugsentry ignore` acknowledged and resolved |
| 21 | Settings → Dismissed in code review → **Reopen** | ✅ | The SQL finding came back on the next Bitbucket push (build FAILED) |
| 22 | Password reset through the inbox | ✅ | Reset link worked; old password 401, new 200; "password was changed" email |
| 23 | Marketing demo lead | ✅ | Listed in Admin → Leads |
| 24 | Admin console | ✅ | MRR $0 after cancellation, $279.98 invoiced this month; usage `scan:github_pr` 3, `gitlab_pr` 4, `bitbucket_pr` 4, `member_invited`/`joined`; 3 invoices; 1 lead |

## Issues found and fixed during the run

| # | Issue | Fix | Verified |
|---|---|---|---|
| 1 | **Billing:** after returning from checkout, the banner said "Activating your plan…" and would have ended on "Still waiting". The Dodo webhook usually lands before the page loads, so the poller never saw the plan *change*. | Treat "already on a paid, Dodo-managed plan" as success (`web/app/(app)/billing/page.tsx`) | Fresh run shows "You're on Team now. Thanks!" right away |
| 2 | **Billing (data):** after Dodo cancelled a subscription the org went to Free but stayed `provider: dodo`. Periods for Dodo plans only advance by webhook, so the **Free scan allowance would never reset**. | On `cancelled`/`expired`/`failed`, set the provider back to manual and keep the Dodo customer id for re-subscribing (`api/payments.go`), with a test assertion added | Fresh run: `plan free, provider manual, customer kept`; re-upgrade reuses the customer |
| 3 | **Rules:** `os.system(...)` findings were titled "Shell command with shell=True" | Renamed the rule to "OS command injection via shell" | `/api/registry` |
| 4 | **Sandbox (test tool):** the fake commit SHA was 38 characters, and slicing it panicked while holding a lock, which hung every emulated GitHub endpoint | Correct 40-character SHA; dashboards render under `recover` | Re-ran the GitHub flows |

## Not covered by the sandbox

- **Real third-party behaviour:** the emulators follow the public API documentation. Run section 10b
  (Dodo test mode), 10c (GitHub) and 10d (GitLab/Bitbucket) of the
  [admin verification guide](admin-verification-guide.md) once with real test accounts before launch.
- **Email deliverability** (SPF/DKIM, spam folders): the sandbox only proves BugSentry sends correct SMTP.
- **Load and concurrency** beyond the race-detector test run.
