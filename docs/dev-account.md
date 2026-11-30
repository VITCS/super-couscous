# Local dev test accounts

Used for local verification only (data lives in `backend/data/`, which is gitignored).

| Role | Email | Password |
|---|---|---|
| Platform admin | admin@bugsentry.test | sentry-admin-2026 |
| Regular user | demo@bugsentry.test | sentry-demo-2026 |
| Team member (joined by invite) | bob@bugsentry.test | bob-pass-2026 |
| Existing-account invitee | carol@bugsentry.test | carol-pass-2026 |
| Verify/reset test user | vera@bugsentry.test | vera-new-2026 (after reset) |
| Sandbox admin (`./scripts/sandbox.sh`, fresh each run) | admin@sandbox.test | sandbox-pass-2026 |

The admin account is an admin because its email is in `BUGSENTRY_ADMIN_EMAILS`
(set in `.claude/launch.json` for local runs). Create it by signing up with that email.

Delete `backend/data/` to reset everything.
