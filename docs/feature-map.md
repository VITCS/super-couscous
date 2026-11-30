# BugSentry feature map (derived with REA)

Source: REA captures of the reference product's public pages (homepage and rule playground),
taken 2026-11-30. Observed = seen in captured UI/network; Inferred = from chunk names or marketing copy.

| Area | Evidence | Observed / inferred | BugSentry implementation |
|---|---|---|---|
| Rule editor: rule id, language, severity, message, pattern | Playground accessibility tree (`textbox "Enter a pattern here..."`, `combobox "Language"`, severity combobox, `textbox "Message"`) | Observed | `/app/playground`, `POST /api/playground/run` |
| Structure vs YAML editing | Tabs `Structure`, `YAML` | Observed | Structure form + JSON rule view |
| Autofix on a rule | `button "Add fix"` | Observed | `fix` template with `$VAR` substitution, diff preview |
| Test code + Run + match highlight | `textbox "Test code"`, `button "Run"`, chunks `Match`, `makeHighlight` | Observed | Inline highlighted matches in the playground |
| Rule library / registry | `heading "Library"`, `link "Registry"`, `textbox "Search rules"` | Observed | `/app/rules`, `GET /api/rules` |
| Rule boards (policies) | chunks `ruleboard_client`, `useRuleBoards` | Inferred | Per-rule mode: monitor / comment / block |
| Orgs and auth | chunks `auth_client`, `useOrg`, `useUser`, `/api/auth/authenticate` endpoint candidate | Observed (endpoint candidate) | Signup/login, one org per user, bearer tokens |
| Entitlements | chunk `entitlements_client` | Inferred | Not implemented (single free tier) |
| CWE metadata | chunk `cweNames` | Inferred | `cwe` / `owasp` fields on every rule |
| SAST, SCA, secrets in one platform | Homepage copy | Inferred | Code, deps, secrets scanners in one engine |
| AI triage / noise filtering, "memories" | Homepage copy | Inferred | Triage statuses + team rules (memories) auto-applied on scan |
| Reachability for dependencies | Homepage copy | Inferred | Vulnerable package marked reachable if imported in scanned code |
| Malware protection | Homepage copy | Inferred | Known-malicious package list checked during dependency scan |
| CLI / CI | Homepage copy | Inferred | `bugsentry scan` CLI, non-zero exit on blocking findings |

Not observed (login required): findings dashboard, triage UI, project pages. Those are designed
from the marketing copy, not copied from the real app.
