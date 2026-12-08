"use client";

import Link from "next/link";
import { Fragment, useEffect, useState } from "react";
import AppShell, { SeverityBadge, useToast } from "@/components/AppShell";
import ReviewMode from "@/components/ReviewMode";
import SCMConnections from "@/components/SCMConnections";
import { api, timeAgo } from "@/lib/api";

interface PRItem { ruleId: string; title: string; severity: string; path: string; line: number; mode: string; hasFix: boolean }
interface PRScan { id: string; provider?: string; source?: string; ref?: string; trigger?: string; requestedBy?: string; resolved?: number; dismissed?: number; repo: string; number: number; title: string; author: string; url: string; headSha: string; status: string; conclusion?: string; filesScanned: number; comments: number; blocking: number; items: PRItem[]; error?: string; createdAt: string }
interface Install { id: number; account: string; repos: string[]; linkedBy: string; linkedAt: string }
interface Status { configured: boolean; appSlug: string; installations: Install[]; prScans: PRScan[]; canManage: boolean }

const WORKFLOW = `name: BugSentry
on:
  pull_request:
  push:
    branches: [main]
permissions:
  contents: read
  security-events: write   # upload SARIF to code scanning
jobs:
  scan:
    runs-on: ubuntu-latest
    env:
      BUGSENTRY_TOKEN: \${{ secrets.BUGSENTRY_TOKEN }}
      BUGSENTRY_URL: \${{ vars.BUGSENTRY_URL }}
    steps:
      - uses: actions/checkout@v7
        with: { fetch-depth: 0 }   # the diff needs the base branch
      - uses: actions/setup-go@v7
        with: { go-version: "1.24" }
      - run: go install github.com/VITCS/super-couscous/backend/cmd/bugsentry@main
      - name: Check the pull request's changes
        if: github.event_name == 'pull_request'
        run: bugsentry diff --format sarif --output bugsentry.sarif
      - uses: github/codeql-action/upload-sarif@v4
        if: always() && github.event_name == 'pull_request'
        with: { sarif_file: bugsentry.sarif }
      - name: Full scan of main
        if: github.event_name == 'push'
        run: bugsentry scan --upload --project "\${{ github.repository }}" .`;

const ANY_CI = `# Jenkins, Azure Pipelines, Gitea/Forgejo, CircleCI, Buildkite, TeamCity…
# needs: git history for the target branch, BUGSENTRY_URL and BUGSENTRY_TOKEN
git fetch origin "$TARGET_BRANCH"
bugsentry diff --base "origin/$TARGET_BRANCH" \\
  --format markdown --output bugsentry.md   # exit 1 = a blocking issue was added
# post bugsentry.md as a PR comment, or use --format sarif / json`;

const CURL = `curl -sS -X POST "$BUGSENTRY_URL/api/changes/scan?format=json" \\
  -H "Authorization: Bearer $BUGSENTRY_TOKEN" -H "Content-Type: application/json" \\
  -d '{"repo":"acme/api","number":42,"diff":"<git diff base...head>",
       "files":[{"path":"app.py","content":"<new file content>"}]}'
# → {"conclusion":"failure|success","summary":"…markdown…","findings":[…]}`;

function prLabel(p: PRScan) {
  const label = p.number > 0 ? `${p.repo}${p.provider === "gitlab" ? "!" : "#"}${p.number}` : p.repo || p.ref || "change";
  return p.url ? <a href={p.url} target="_blank" rel="noreferrer" onClick={(e) => e.stopPropagation()}>{label}</a> : <b>{label}</b>;
}

const PROVIDER_LABEL: Record<string, string> = { github: "GitHub", gitlab: "GitLab", bitbucket: "Bitbucket", "bitbucket-server": "Bitbucket DC", gitea: "Gitea" };

const TRIGGER: Record<string, string> = { command: "asked with /bugsentry review", rerun: "re-run", reviewer: "requested as reviewer" };

function triggerNote(p: PRScan) {
  const how = p.trigger ? TRIGGER[p.trigger] : undefined;
  if (!how) return null;
  return <> · <span title="On-demand review">{how}{p.requestedBy ? ` by ${p.requestedBy}` : ""}</span></>;
}

function conclusionChip(s: PRScan) {
  if (s.status === "running") return <span className="chip chip--brand">running</span>;
  if (s.status === "failed") return <span className="chip chip--bad" title={s.error}>error</span>;
  if (s.status === "skipped") return <span className="chip chip--warn" title={s.error}>skipped</span>;
  if (s.conclusion === "failure") return <span className="chip chip--bad">blocked</span>;
  return <span className="chip chip--ok">passed</span>;
}

export default function IntegrationsPage() {
  const toast = useToast();
  const [s, setS] = useState<Status | null>(null);
  const [open, setOpen] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const load = () => api<Status>("/integrations/github").then(setS).catch((e) => setErr(e.message));
  useEffect(() => {
    load();
    const t = setInterval(load, 10000); // PR scans arrive by webhook
    return () => clearInterval(t);
  }, []);

  async function connect() {
    setBusy(true);
    setErr(null);
    try {
      const r = await api<{ url: string }>("/integrations/github/install", { method: "POST" });
      window.location.href = r.url;
    } catch (e) {
      setErr((e as Error).message);
      setBusy(false);
    }
  }

  async function disconnect(i: Install) {
    if (!window.confirm(`Disconnect ${i.account}? BugSentry will stop reviewing its pull requests. To remove access completely, also uninstall the app on GitHub.`)) return;
    await api(`/integrations/github/installations/${i.id}`, { method: "DELETE" }).catch((e) => setErr((e as Error).message));
    toast.show("Disconnected");
    load();
  }

  return (
    <AppShell title="Integrations" subtitle="Review every pull request automatically, where your team already works">
      {err && <div className="err">{err}</div>}
      <ReviewMode onToast={toast.show} />

      <div className="card">
        <div className="card__head">
          <div className="row" style={{ gap: 10 }}>
            <svg viewBox="0 0 16 16" width="22" height="22" aria-hidden="true"><path fill="currentColor" d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.013 8.013 0 0016 8c0-4.42-3.58-8-8-8z" /></svg>
            <h2>GitHub pull request reviews</h2>
          </div>
          {s?.configured && s.canManage && <button className="btn btn--primary" onClick={connect} disabled={busy}>{s.installations.length ? "Add another account" : "Connect GitHub"}</button>}
        </div>
        <div className="card__body" style={{ display: "grid", gap: 12 }}>
          <p className="muted" style={{ margin: 0 }}>
            Works the same on GitHub (and GitHub Enterprise Server), GitLab (and self-managed), Bitbucket Cloud, Bitbucket Data Center, and Gitea or Forgejo. When a pull request is opened or updated, BugSentry scans the changed files and reports issues only on lines the pull request adds:
            a <b>BugSentry</b> check (fails when a rule’s policy is <i>Block</i>), line annotations, and inline review comments with one-click suggested fixes
            for rules set to <i>Comment</i> or <i>Block</i>. Your rules, policies and triage memories apply. Each PR scan counts toward your plan’s scans.
            When an issue is fixed, BugSentry replies “Fixed” and resolves its thread. When someone with write access resolves a thread or replies <code>/bugsentry ignore &lt;reason&gt;</code>, the finding is dismissed in BugSentry too (<code>/bugsentry ignore-file</code> remembers the rule for that file, <code>/bugsentry reopen</code> undoes it).
          </p>
          {s && !s.configured && (
            <div className="assist">The GitHub App isn’t configured on this server yet. An administrator needs to create it and set <code>GITHUB_APP_ID</code>, <code>GITHUB_APP_SLUG</code>, <code>GITHUB_WEBHOOK_SECRET</code> and the private key. See <code>docs/github-app-setup.md</code>.</div>
          )}
          {s?.configured && !s.canManage && s.installations.length === 0 && <p className="muted" style={{ margin: 0 }}>Ask an owner or admin of your team to connect GitHub.</p>}
          {s?.installations.map((i) => (
            <div key={i.id} className="row" style={{ border: "1px solid var(--line)", borderRadius: 10, padding: "10px 14px" }}>
              <div>
                <b>{i.account}</b> <span className="chip chip--ok">connected</span>
                <div className="t-sub">{i.repos.length ? i.repos.join(", ") : "no repositories selected"} · by {i.linkedBy} {timeAgo(i.linkedAt)}</div>
              </div>
              <div className="spacer" />
              {s.canManage && <button className="btn btn--sm btn--danger" onClick={() => disconnect(i)}>Disconnect</button>}
            </div>
          ))}
        </div>
      </div>

      <SCMConnections provider="gitlab" onToast={toast.show} />
      <SCMConnections provider="bitbucket" onToast={toast.show} />
      <SCMConnections provider="bitbucket-server" onToast={toast.show} />
      <SCMConnections provider="gitea" onToast={toast.show} />

      <div className="card">
        <div className="card__head"><h2>Recent pull request scans</h2><span className="muted">Updates automatically</span></div>
        {!s || s.prScans.length === 0 ? (
          <div className="empty"><p>No pull requests scanned yet. Open or push to a pull request in a connected repository, or run <code>bugsentry diff</code> from any CI.</p></div>
        ) : (
          <table className="table">
            <thead><tr><th>Pull request</th><th>Result</th><th>Issues</th><th>Files</th><th>When</th></tr></thead>
            <tbody>
              {s.prScans.map((p) => (
                <Fragment key={p.id}>
                  <tr className="clickable" onClick={() => setOpen(open === p.id ? null : p.id)}>
                    <td><div className="t-title"><span className="chip">{p.provider === "api" ? `API${p.source ? " · " + p.source : ""}` : PROVIDER_LABEL[p.provider ?? "github"] ?? p.provider}</span> {prLabel(p)} {p.title}</div><div className="t-sub">{[p.author, p.ref, p.headSha.slice(0, 7)].filter(Boolean).join(" · ")}{triggerNote(p)}</div></td>
                    <td>{conclusionChip(p)}</td>
                    <td className="row">{p.items.length} {p.blocking > 0 && <span className="chip chip--bad">{p.blocking} blocking</span>} {p.comments > 0 && <span className="chip">{p.comments} comments</span>} {(p.resolved ?? 0) > 0 && <span className="chip chip--ok">{p.resolved} auto-resolved</span>} {(p.dismissed ?? 0) > 0 && <span className="chip chip--warn">{p.dismissed} dismissed</span>}</td>
                    <td>{p.filesScanned}</td>
                    <td className="muted">{timeAgo(p.createdAt)}</td>
                  </tr>
                  {open === p.id && (
                    <tr><td colSpan={5} style={{ background: "#fbfbfe" }}>
                      {p.error && <div className="err" style={{ marginBottom: 8 }}>{p.error}</div>}
                      {p.items.length === 0 ? <span className="muted">No issues on changed lines.</span> : (
                        <div style={{ display: "grid", gap: 6 }}>{p.items.map((it, k) => (
                          <div key={k} className="row"><SeverityBadge s={it.severity} /> <b>{it.title}</b> <span className="t-sub">{it.path}:{it.line}</span> <span className="chip">{it.mode}</span> {it.hasFix && <span className="chip chip--ok">suggested fix</span>}</div>
                        ))}</div>
                      )}
                    </td></tr>
                  )}
                </Fragment>
              ))}
            </tbody>
          </table>
        )}
      </div>

      <div className="card">
        <div className="card__head"><h2>Any git host or CI: change-scan API</h2><Link href="/settings">Create a token</Link></div>
        <div className="card__body" style={{ display: "grid", gap: 10 }}>
          <p className="muted" style={{ margin: 0 }}>
            No app to install. <code>bugsentry diff</code> sends the pull request&rsquo;s diff and changed files to BugSentry, which applies your rules, policies and triage memories and reports issues only on added lines.
            The command exits 1 when a blocking issue is added, so the CI job fails. You can save the report as SARIF, JSON or Markdown, and each run appears in the scan history above (Team plan).
            Save your token as the <code>BUGSENTRY_TOKEN</code> secret and this server&rsquo;s URL as <code>BUGSENTRY_URL</code>. Without a token, <code>bugsentry diff</code> runs offline with the built-in rules.
          </p>
          <div className="row"><b className="mono">Any CI</b><div className="spacer" /><button className="btn btn--sm" onClick={() => { navigator.clipboard.writeText(ANY_CI).catch(() => {}); toast.show("Copied"); }}>Copy</button></div>
          <pre className="diff" style={{ margin: 0 }}>{ANY_CI}</pre>
          <div className="row"><b className="mono">.github/workflows/bugsentry.yml</b><div className="spacer" /><button className="btn btn--sm" onClick={() => { navigator.clipboard.writeText(WORKFLOW).catch(() => {}); toast.show("Copied"); }}>Copy</button></div>
          <pre className="diff" style={{ margin: 0 }}>{WORKFLOW}</pre>
          <div className="row"><b className="mono">Raw API: POST /api/changes/scan</b><div className="spacer" /><button className="btn btn--sm" onClick={() => { navigator.clipboard.writeText(CURL).catch(() => {}); toast.show("Copied"); }}>Copy</button></div>
          <pre className="diff" style={{ margin: 0 }}>{CURL}</pre>
        </div>
      </div>
      {toast.node}
    </AppShell>
  );
}
