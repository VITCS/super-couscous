# Self-hosted code hosts on a private network

By default BugSentry refuses to connect to code-host URLs that resolve to private, loopback or link-local
addresses. Otherwise anyone who can connect a GitLab project could point the BugSentry server at internal
systems (server-side request forgery).

Enterprises usually run GitLab or GitHub Enterprise Server inside their own network. The **administrator of the
BugSentry server** (not each team) decides which internal hosts are trusted:

```bash
# host names, ".suffix" for every subdomain, IP addresses and CIDR networks, comma-separated
BUGSENTRY_TRUSTED_SCM_HOSTS=gitlab.corp.example,.git.corp.example,10.20.0.0/16

# internal certificate authority (PEM bundle), added to the system roots,
# used for GitLab connections and for GitHub Enterprise Server
BUGSENTRY_SCM_CA_FILE=/etc/bugsentry/corp-ca.pem

# only if a trusted host has no TLS at all (not recommended)
BUGSENTRY_TRUSTED_SCM_ALLOW_HTTP=1
```

The server logs what it trusts at startup, for example
`code hosts: trusting gitlab.corp.example, .git.corp.example, 10.20.0.0/16 on private networks`.

## How the trust works

- **By name:** a trusted name may resolve to any internal address. `.corp.example` matches `gitlab.corp.example` but not
  `corp.example` or `corp.example.evil.com`.
- **By network:** a trusted network allows any host name that resolves into it.
- **Pinned on every connection:** the check runs for each connection, including after redirects. BugSentry
  connects to the exact address it checked, so DNS can't change in between.
- **Metadata always blocked:** the cloud metadata address (169.254.169.254) is never allowed, even inside a trusted
  network.
- **https by default:** URLs must use https, unless `BUGSENTRY_TRUSTED_SCM_ALLOW_HTTP=1` and the host is trusted.
- **Visible to teams:** teams see the trusted hosts under *Integrations → GitLab → Connect a project*. If someone
  enters an internal URL that isn't trusted, the error tells them to ask the administrator.

## Per code host

| Code host | On a private network |
|---|---|
| GitLab self-managed | Trust the host, and add its CA if it's internal. Then teams connect projects as usual |
| GitHub Enterprise Server | Set `GITHUB_API_URL` / `GITHUB_WEB_URL` (the operator sets these, so they're trusted). Add `BUGSENTRY_SCM_CA_FILE` for an internal CA |
| Bitbucket Server / Data Center | Trust the host (and its CA). Then teams connect repositories, see [self-hosted-git.md](self-hosted-git.md) |
| Gitea / Forgejo | Trust the host (and its CA). Then teams connect repositories, see [self-hosted-git.md](self-hosted-git.md) |
| Gerrit, Azure DevOps Server, and others | `bugsentry diff` in CI ([change-scan-api.md](change-scan-api.md)) |

The code host must also reach BugSentry for webhooks. Set `BUGSENTRY_PUBLIC_API_URL` to an address the code host
can reach, which can be an internal one.

## Code stays inside your network

With BugSentry deployed on your own servers ([deploy.md](deploy.md)), code goes only from your code host to your
BugSentry server:
- No AI service, no telemetry, and fonts are self-hosted.
- The only outside connections are the ones you configure: the code host, plus optional SMTP and Dodo billing.
- PR reviews keep only findings (rule, file, line), not file contents.
- Access tokens are stored encrypted.

`BUGSENTRY_ALLOW_PRIVATE_SCM=1` still exists for local development. It turns all of these checks off, so never use
it in production.
