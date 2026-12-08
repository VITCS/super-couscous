# Self-hosted code hosts: Bitbucket Data Center, Gitea and Forgejo

These two sit next to GitHub (including Enterprise Server), GitLab (including self-managed) and Bitbucket
Cloud. A team connects each repository on **Integrations** and BugSentry reviews its pull requests the same way:
- a pass/fail status on the commit
- inline comments on added lines, for rules set to *Comment* or *Block*
- a summary
- follow-ups when an issue is fixed
- dismissals fed back to triage, with [labels](dismissal-labels.md)
- [on-demand reviews](on-demand-review.md)

If the server is on a private network, the BugSentry administrator must trust it first
([private-git-hosts.md](private-git-hosts.md)):

```bash
BUGSENTRY_TRUSTED_SCM_HOSTS=bitbucket.corp.example,gitea.corp.example
BUGSENTRY_SCM_CA_FILE=/etc/bugsentry/corp-ca.pem      # internal certificate authority, if any
BUGSENTRY_PUBLIC_API_URL=https://bugsentry.corp.example  # where the code host can reach BugSentry
```

## Bitbucket Server / Data Center

1. Create a bot user (recommended), give it **write** access to the repository, and create an **HTTP access
   token** for it. A repository- or project-level token also works. *Repository admin* additionally lets BugSentry
   create the webhook itself.
2. In BugSentry: **Integrations → Bitbucket Data Center → Connect a repository**. Enter:
   - the server URL (`https://bitbucket.example.com`)
   - the repository as `PROJECT/repository` (`~username/repository` for a personal repo)
   - the token
3. Webhook:
   - **Created automatically** when the API has `BUGSENTRY_PUBLIC_API_URL` set and the token can manage webhooks.
   - **Otherwise** BugSentry shows a URL and secret **once**. Add them under **Repository settings → Webhooks**, with the
     events *Pull request: Opened, Source branch updated, Reviewers updated, Comment added*.

| | |
|---|---|
| Status | Build status `BugSentry` on the commit (`INPROGRESS`, then `SUCCESSFUL` / `FAILED`) |
| Comments | Inline on added lines; one-line fixes as suggestions (Data Center 7.x+ renders them) |
| Fixed issues | Reply "✓ Fixed in …" and resolve the thread (thread resolving needs Data Center 7.x+) |
| Commands | Reply `/bugsentry false-positive / by-design / accepted-risk / ignore-file / reopen` to a BugSentry comment |
| On demand | Add BugSentry's user as a **reviewer**, or comment `/bugsentry review` |
| Who's trusted | Like Bitbucket Cloud, Bitbucket doesn't report a commenter's permission in webhooks. Commands, review requests and dismissal by resolving are accepted on **non-public** repositories only |
| Signature | `X-Hub-Signature: sha256=…` (HMAC of the body with the webhook secret) |

## Gitea and Forgejo (self-hosted, or Codeberg)

1. Create a bot account with **write** access to the repository. Create an access token for it (**User settings →
   Applications**) with `write:repository` and `read:user`. To let BugSentry add the webhook itself, the bot needs
   **admin** on the repository.
2. In BugSentry: **Integrations → Gitea / Forgejo → Connect a repository**. Enter:
   - the server URL (leave `https://codeberg.org` for Codeberg)
   - `owner/repository`
   - the token
3. Webhook:
   - **Created automatically** when possible.
   - **Otherwise** add a *Gitea* webhook under **Repository → Settings → Webhooks**: the URL and secret,
     content type JSON, and the events *Pull request, Pull request synchronized, Pull request comment, Pull request
     review requested*.

Forgejo sends `X-Forgejo-*` headers and Gitea sends `X-Gitea-*`. BugSentry accepts both.

| | |
|---|---|
| Status | Commit status `BugSentry` (`pending`, then `success` / `failure`) |
| Comments | One review with inline comments on added lines; the summary is the review body |
| Fixed issues | Gitea's API can't reply inside a review thread or resolve one. BugSentry posts "`path`: ✓ Fixed in …" on the conversation, and doesn't repeat it |
| Dismissals | **Resolve the conversation** on Gitea: at the next review BugSentry dismisses the finding if the resolver has write access. Or triage in BugSentry. `/bugsentry false-positive …` replies aren't available on Gitea, because its webhooks don't say which comment a reply belongs to |
| On demand | **Request a review** from the bot account, or comment `/bugsentry review` (requester needs write access) |
| Signature | `X-Gitea-Signature` / `X-Forgejo-Signature` (hex HMAC of the body) |

## How these were tested

Both integrations are built against the documented REST APIs (Bitbucket Data Center `rest/api/1.0` and
`rest/build-status/1.0`, Gitea/Forgejo `api/v1`). The automated tests run them end to end against emulators of those
APIs: connecting, reviews, fixed threads, dismissals, commands, on-demand requests and webhook signatures. They
haven't been run against a live Bitbucket Data Center or Gitea server yet. Try one repository first. If something is
off, the API log (`bitbucket server webhook …` / `gitea webhook …`) and the **Recent pull request scans** errors show
which call failed.

## Not covered (yet)

- **Azure DevOps Server / Services:** use `bugsentry diff` in CI ([change-scan-api.md](change-scan-api.md)) for now.
- **Gerrit, Phabricator, others:** `bugsentry diff` in CI.
