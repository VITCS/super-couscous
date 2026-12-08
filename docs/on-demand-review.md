# When BugSentry reviews: every pull request, or only when asked

Each team chooses on **Integrations → When BugSentry reviews**. Only owners and admins can change it.

| Mode | What happens |
|---|---|
| **Every pull request** (default) | BugSentry reviews each pull/merge request when it's opened and on every push |
| **Only when asked** | Nothing runs until someone requests a review. After that, BugSentry stays on the PR as a reviewer and reviews each new commit |

## Asking for a review

These work in both modes. In *Every pull request* mode they force a fresh review.

| Code host | How to ask | Who may ask |
|---|---|---|
| GitHub | Comment `/bugsentry review` on the pull request's conversation. BugSentry reacts 👀 and the check run follows | Owners, members and collaborators, or anyone with write access |
| GitHub | Click **Re-run** on the BugSentry check (or *Re-run all checks*) | Anyone GitHub lets re-run checks (write access) |
| GitLab | Add BugSentry's account (the project access token's bot user) as a **reviewer** | Developer role or higher |
| GitLab | Comment `/bugsentry review` | Developer role or higher |
| Bitbucket Cloud | Add BugSentry's account as a **reviewer** | Private repositories only (Bitbucket doesn't report commenters' permissions) |
| Bitbucket Cloud | Comment `/bugsentry review` (a top-level comment, not a reply) | Private repositories only |
| Bitbucket Data Center | Add BugSentry's user as a **reviewer**, or comment `/bugsentry review` | Non-public repositories only |
| Gitea / Forgejo | **Request a review** from the bot account, or comment `/bugsentry review` | Write access |
| Any other host | Run `bugsentry diff` in CI, see [change-scan-api.md](change-scan-api.md) | Whoever controls the CI job |

If someone without permission asks, BugSentry replies on the PR and doesn't run. Every review counts as one scan
on the plan.

While BugSentry is a reviewer in *Only when asked* mode, it reviews each new commit **once**. Other updates, such as
a title edit or new labels, don't trigger another review. Remove BugSentry as a reviewer to stop. A
`/bugsentry review` comment always runs a new review.

**Integrations → Recent pull request scans** shows how each review started: *asked with /bugsentry review by …*,
*re-run by …*, or *requested as reviewer by …*. Automatic reviews show no note.

## GitHub App settings for on-demand reviews

On top of the setup in [github-app-setup.md](github-app-setup.md), subscribe the app to these events:
- *Issue comment*, for `/bugsentry review`. If GitHub doesn't offer it, also grant **Issues: Read-only**.
- *Check run* and *Check suite*, for **Re-run**.

Pull requests: Read & write already covers the reply and the 👀 reaction.

GitHub doesn't allow requesting an app as a reviewer, which is why GitHub uses the comment and Re-run instead.

## API

```
GET /api/integrations/review-settings   -> {"mode": "auto" | "on_demand", "canManage": true}
PUT /api/integrations/review-settings   {"mode": "on_demand"}   (owners and admins)
```
