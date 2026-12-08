# Dismissal labels: false positive, by design, accepted risk

When a finding isn't going to be fixed, BugSentry records **why**. That keeps reports honest: noise to tune
away is kept apart from intended behaviour and from real risks someone chose to live with.

| Label | Meaning | Rules |
|---|---|---|
| **False positive** | The scanner is wrong: this isn't a vulnerability | Reason optional (recommended) |
| **By design** | Intended behaviour, not a bug (e.g. admins may run shell commands) | Reason optional (recommended) |
| **Accepted risk** | A real risk the team accepts for now | **Reason required**. Review date: 30 days, **90 days (default)**, 6 months, 1 year or none |

When an accepted risk's review date passes, the finding **reopens by itself** with the reason "Accepted risk
expired on …: review it again":
- It reopens the next time anyone looks at findings, the dashboard or a scan, so the team decides again.
- In pull-request reviews, an expired dismissal stops applying and the finding is reported on changed lines again.

## In the app

Open a finding → **Triage**. Choose the label, write the reason, and for an accepted risk choose when to review it.
Then click **Dismiss as …**.

- **Remember this decision:** saves a team memory that carries the same label, and the same review date for an accepted
  risk. Matching findings in future scans are auto-triaged with that label, and an accepted-risk memory stops
  matching after its review date.
- **Findings → Dismissed:** shows each finding's label, and the review date or *review overdue*. Filter by
  label with **All labels / False positive / By design / Accepted risk** (counts included). Links keep the filter:
  `/findings?status=ignored&resolution=accepted_risk`.
- **Settings:** both *Triage memories* and *Dismissed in code review* show the label and review date.
- **Reopen** clears the label.

## In pull/merge request reviews

Reply to a BugSentry comment:

| Command | Label |
|---|---|
| `/bugsentry false-positive <reason>` (or `fp`, or `ignore`) | False positive |
| `/bugsentry by-design <reason>` | By design |
| `/bugsentry accepted-risk [30d / 90d / 6m / 1y / no-review] <reason>` (or `accept-risk`) | Accepted risk (default review 90 days; a reason is required) |
| `/bugsentry ignore-file <reason>` | False positive, remembered for that rule in that file |
| `/bugsentry reopen` | Clears the dismissal so the label can be changed |

BugSentry confirms in the thread, for example "✓ Marked as **accepted risk** in BugSentry. Future scans won't
report this finding until Mar 8, 2027, when it reopens for review." The same write-access checks apply as for
other commands. Resolving a thread without a command records a dismissal with **no label**, shown as
*dismissed*.

## API

```
POST /api/findings/{id}/triage
{"status": "ignored", "resolution": "accepted_risk", "reason": "internal only, behind VPN", "reviewInDays": 90,
 "remember": false, "scope": "file"}

GET /api/findings?status=ignored&resolution=by_design      (resolution: false_positive | by_design | accepted_risk | unlabeled)
    -> facets.resolution: {"false_positive": 3, "by_design": 1, "accepted_risk": 2}
```

`resolution` defaults to `false_positive` when it's left out. Findings carry `resolution` and, for an accepted risk,
`resolutionExpires`. Memories and code-review dismissals carry `resolution` and `expires`.
