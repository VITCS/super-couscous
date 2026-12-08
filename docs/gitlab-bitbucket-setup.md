# GitLab and Bitbucket merge/pull request reviews

BugSentry reviews GitLab merge requests and Bitbucket Cloud pull requests the same way as GitHub
(see [github-app-setup.md](github-app-setup.md)):

| | GitHub | GitLab | Bitbucket Cloud |
|---|---|---|---|
| Connected by | GitHub App install | Project access token | Repository access token |
| Pass/fail signal | `BugSentry` check run + line annotations | `BugSentry` commit status (pipeline widget) | `BugSentry` build status |
| Inline comments | Review comments with ```` ```suggestion ```` | Diff discussions with ```` ```suggestion:-0+0 ```` | Inline comments with ```` ```suggestion ```` |
| Fixed issues | Reply "Fixed in abc1234" + resolve thread | Reply + resolve discussion | Reply + resolve comment |
| Dismiss by resolving | Thread resolved by someone with **write** access | Discussion resolved by someone with **Developer+** access | Comment resolved, **private repos only** |
| `/bugsentry` commands | Members, owners, collaborators | Developer+ | Private repos only |
| Webhook auth | `X-Hub-Signature-256` HMAC | `X-Gitlab-Token` secret | `X-Hub-Signature` HMAC |

## Commands (reply to a BugSentry comment)

| Command | Effect |
|---|---|
| `/bugsentry false-positive <reason>` (or `ignore`, `fp`) | Dismisses this finding everywhere in BugSentry (PR scans and project scans) as a **false positive**. The thread is resolved. |
| `/bugsentry by-design <reason>` | Same, labelled **by design** |
| `/bugsentry accepted-risk [90d] <reason>` | Same, labelled **accepted risk**. A reason is required. It reopens after the review period (default 90 days; `30d`, `6m`, `1y`, `no-review`) |
| `/bugsentry ignore-file <reason>` | Also saves a team **memory**, so the rule is ignored for that whole file from now on. |
| `/bugsentry reopen` | Undoes a dismissal, and the thread is unresolved. |

Labels are explained in [dismissal-labels.md](dismissal-labels.md). Resolving a BugSentry thread yourself
dismisses it with no label, and unresolving it (GitHub, Bitbucket) reopens it. Dismissals appear in **Settings → Dismissed in code review**, with who did it, the reason and a link,
and each can be reopened there. Only people with write access count, so contributors on public projects
can't silence findings on their own pull requests.

## GitLab

1. In the GitLab project: **Settings → Access tokens → Add new token**.
   - Role **Developer**, scope **api**, with an expiry.
   - The token's bot user is who BugSentry comments as.
   - Self-managed GitLab works too (`https://gitlab.example.com`). On a private network, the BugSentry
     administrator must trust it first, see [private-git-hosts.md](private-git-hosts.md).
2. In BugSentry: **Integrations → GitLab → Connect a project**. Enter the GitLab URL, the project path
   (`group/project`) and the token.
3. Webhook:
   - If the API has `BUGSENTRY_PUBLIC_API_URL` set, BugSentry creates the webhook itself (Merge request
     and Comments events, with a secret token).
   - Otherwise BugSentry shows a URL and secret **once**. Add them under **Settings → Webhooks** and tick
     *Merge request events* and *Comments*.

## Bitbucket Cloud

1. In the repository: **Repository settings → Security → Access tokens → Create**. Grant:
   - Pull requests: **Write**
   - Repositories: **Read**
   - Webhooks: **Read and write**
2. In BugSentry: **Integrations → Bitbucket → Connect a repository**. Enter `workspace/repository` and the token.
3. Webhook:
   - With `BUGSENTRY_PUBLIC_API_URL` set, BugSentry creates it with a signing secret.
   - Otherwise add it under **Repository settings → Webhooks** with the shown URL and secret, and the events
     *Pull request: Created, Updated, Comment created, Comment resolved, Comment reopened*.

On **public** Bitbucket repositories, BugSentry still reviews pull requests but ignores resolutions and
`/bugsentry` commands. Bitbucket doesn't tell us whether the commenter can write to the repository.

## Server settings

```bash
BUGSENTRY_PUBLIC_API_URL=https://api.bugsentry.example   # lets BugSentry create webhooks automatically
```

Tokens and webhook secrets are stored **encrypted** (AES-256-GCM, with a key derived from
`BUGSENTRY_SECRET` / `backend/data/secret.key`). Rotating that secret means reconnecting.

User-supplied GitLab URLs must be `https://` and can't resolve to loopback, private, link-local or cloud
metadata addresses. This protects the server from being used to reach internal systems. For an internal
GitLab, the administrator trusts it with `BUGSENTRY_TRUSTED_SCM_HOSTS` (and `BUGSENTRY_SCM_CA_FILE` for an
internal certificate authority), see [private-git-hosts.md](private-git-hosts.md).
For local testing only, `BUGSENTRY_ALLOW_PRIVATE_SCM=1` turns the check off. **Never in production.**

## Reviews on request

Teams can switch to *Only when asked*. Then add BugSentry's account as a reviewer, or comment
`/bugsentry review`, to get a review. See [on-demand-review.md](on-demand-review.md).

## Local testing

The webhook must reach your machine, so use a tunnel and point `BUGSENTRY_PUBLIC_API_URL` at it:

```bash
cloudflared tunnel --url http://localhost:8080
```

Then follow section **10d** of the [admin verification guide](admin-verification-guide.md) with a throwaway project or repository.
The automated tests (`TestGitLabMergeRequestReview`, `TestBitbucketPullRequestReview`,
`TestGitHubThreadLifecycle`) cover the same flows against fake GitLab, Bitbucket and GitHub servers.

## Limits

- Bitbucket Server / Data Center and Gitea / Forgejo: see [self-hosted-git.md](self-hosted-git.md). Azure DevOps isn't supported yet.
- GitLab and Bitbucket statuses carry a short summary only. Per-line detail is in the inline comments.
- On GitLab, "dismiss by resolving" is picked up at the next scan (GitLab doesn't send a webhook when a
  discussion is resolved). `/bugsentry` commands apply immediately.
