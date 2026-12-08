"use client";

import { useEffect, useState } from "react";
import { api, timeAgo } from "@/lib/api";

export type SCMProvider = "gitlab" | "bitbucket" | "bitbucket-server" | "gitea";
interface Conn { id: string; provider: SCMProvider; repo: string; webUrl: string; baseUrl: string; botName: string; private: boolean; hookManaged: boolean; webhookUrl: string; createdBy: string; createdAt: string; lastEventAt?: string }
interface ListResp { connections: Conn[]; autoWebhooks: boolean; canManage: boolean; trustedHosts?: string[]; httpAllowed?: boolean; allHostsAllowed?: boolean }
interface Created { id: string; repo: string; hookManaged: boolean; webhookUrl: string; webhookSecret?: string; hookError?: string }

interface Info {
  title: string;
  subtitle?: string;
  repoLabel: string;
  repoHint: string;
  tokenHint: string;
  manual: string;
  url?: { label: string; hint: string; placeholder: string; defaultValue?: string; required?: boolean };
}

const INFO: Record<SCMProvider, Info> = {
  gitlab: {
    title: "GitLab merge request reviews",
    subtitle: "gitlab.com or self-managed GitLab",
    repoLabel: "Project path",
    repoHint: "group/project",
    tokenHint: "Project access token with the api scope and Developer role (Settings → Access tokens)",
    manual: "Project → Settings → Webhooks: paste the URL and secret token, tick Merge request events and Comments.",
    url: { label: "GitLab URL", hint: "Leave as is for gitlab.com", placeholder: "https://gitlab.example.com", defaultValue: "https://gitlab.com" },
  },
  bitbucket: {
    title: "Bitbucket Cloud pull request reviews",
    subtitle: "bitbucket.org",
    repoLabel: "Repository",
    repoHint: "workspace/repository",
    tokenHint: "Repository access token with Pull requests: Write, Repositories: Read and Webhooks: Read and write (Repository settings → Access tokens)",
    manual: "Repository settings → Webhooks → Add webhook: paste the URL and secret, choose Pull request: Created, Updated, Comment created, Comment resolved, Comment reopened.",
  },
  "bitbucket-server": {
    title: "Bitbucket Data Center pull request reviews",
    subtitle: "Bitbucket Server / Data Center, self-hosted",
    repoLabel: "Repository",
    repoHint: "PROJECT/repository",
    tokenHint: "HTTP access token for the repository (or project) with Repository write permission; Repository admin also lets BugSentry add the webhook itself",
    manual: "Repository settings → Webhooks → Create webhook: paste the URL and secret, choose Pull request: Opened, Source branch updated, Reviewers updated, Comment added.",
    url: { label: "Bitbucket server URL", hint: "Your Bitbucket Data Center address", placeholder: "https://bitbucket.example.com", required: true },
  },
  gitea: {
    title: "Gitea / Forgejo pull request reviews",
    subtitle: "Self-hosted Gitea or Forgejo, or Codeberg",
    repoLabel: "Repository",
    repoHint: "owner/repository",
    tokenHint: "Access token of a bot account with write access, scopes write:repository and read:user (User settings → Applications)",
    manual: "Repository → Settings → Webhooks → Add webhook (Gitea): paste the URL and secret, content type JSON, events: Pull request, Pull request synchronized, Pull request comment, Pull request review requested.",
    url: { label: "Server URL", hint: "Leave as is for Codeberg", placeholder: "https://gitea.example.com", defaultValue: "https://codeberg.org" },
  },
};

export default function SCMConnections({ provider, onToast }: { provider: SCMProvider; onToast: (m: string) => void }) {
  const info = INFO[provider];
  const [data, setData] = useState<ListResp | null>(null);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [created, setCreated] = useState<Created | null>(null);
  const load = () => api<ListResp>("/integrations/scm").then(setData).catch((e) => setErr(e.message));
  useEffect(() => { load(); }, []);

  async function connect(e: React.FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    setErr(null);
    const d = Object.fromEntries(new FormData(e.currentTarget)) as Record<string, string>;
    try {
      const r = await api<Created>("/integrations/scm", { method: "POST", json: { provider, baseUrl: d.baseUrl ?? "", repo: d.repo, token: d.token } });
      setCreated(r);
      setOpen(false);
      onToast(`Connected ${r.repo}`);
      load();
    } catch (e2) {
      setErr((e2 as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function disconnect(c: Conn) {
    if (!window.confirm(`Disconnect ${c.repo}? BugSentry will stop reviewing its ${provider === "gitlab" ? "merge" : "pull"} requests${c.hookManaged ? " and remove its webhook" : ""}.`)) return;
    await api(`/integrations/scm/${c.id}`, { method: "DELETE" }).catch((e) => setErr((e as Error).message));
    onToast("Disconnected");
    load();
  }

  const conns = data?.connections.filter((c) => c.provider === provider) ?? [];
  return (
    <div className="card">
      <div className="card__head">
        <div><h2>{info.title}</h2>{info.subtitle && <div className="t-sub" style={{ fontFamily: "inherit" }}>{info.subtitle}</div>}</div>
        {data?.canManage && <button className="btn" onClick={() => { setOpen(!open); setCreated(null); }}>{open ? "Cancel" : `Connect ${provider === "gitlab" ? "a project" : "a repository"}`}</button>}
      </div>
      <div className="card__body" style={{ display: "grid", gap: 12 }}>
        {err && <div className="err">{err}</div>}
        {open && (
          <form onSubmit={connect} style={{ display: "grid", gap: 10, maxWidth: 560 }}>
            {info.url && <label className="field">{info.url.label} <small>{info.url.hint}</small><input className="input" name="baseUrl" type="url" placeholder={info.url.placeholder} defaultValue={info.url.defaultValue} required={info.url.required} /></label>}
            {info.url && provider !== "gitlab" && (
              <p className="muted" style={{ margin: 0 }}>
                {data?.allHostsAllowed
                  ? <>This BugSentry server runs in development mode: any host is allowed.</>
                  : data?.trustedHosts?.length
                  ? <>Servers on your internal network are allowed for: <span className="mono">{data.trustedHosts.join(", ")}</span>.</>
                  : <>A server on an internal network needs your BugSentry administrator to trust it first (<code>BUGSENTRY_TRUSTED_SCM_HOSTS</code>).</>}
              </p>
            )}
            {provider === "gitlab" && (
              <p className="muted" style={{ margin: 0 }}>
                {data?.allHostsAllowed
                  ? <>This BugSentry server runs in development mode: any host is allowed.</>
                  : data?.trustedHosts?.length
                  ? <>Self-hosted GitLab on your internal network is allowed for: <span className="mono">{data.trustedHosts.join(", ")}</span>{data.httpAllowed ? " (http allowed)" : ""}.</>
                  : <>Self-hosted GitLab on an internal network needs your BugSentry administrator to trust it first (<code>BUGSENTRY_TRUSTED_SCM_HOSTS</code>).</>}
              </p>
            )}
            <label className="field">{info.repoLabel}<input className="input mono" name="repo" placeholder={info.repoHint} required /></label>
            <label className="field">Access token <small>{info.tokenHint}. Stored encrypted.</small><input className="input mono" name="token" type="password" autoComplete="off" required /></label>
            <button className="btn btn--primary" disabled={busy} style={{ justifySelf: "start" }}>{busy ? "Checking…" : "Connect"}</button>
            {!data?.autoWebhooks && <p className="muted" style={{ margin: 0 }}>This server can’t create webhooks automatically (BUGSENTRY_PUBLIC_API_URL isn’t set), so you’ll get a URL and secret to add yourself.</p>}
          </form>
        )}
        {created && !created.hookManaged && (
          <div className="assist" style={{ display: "grid", gap: 6 }}>
            <b>Add this webhook to {created.repo}.</b> {info.manual} The secret is shown only once.
            {created.hookError && <span>(Automatic setup failed: {created.hookError})</span>}
            <div className="token">URL: {created.webhookUrl}</div>
            <div className="token">Secret: {created.webhookSecret}</div>
          </div>
        )}
        {conns.length === 0 && !open && <p className="muted" style={{ margin: 0 }}>Not connected.</p>}
        {conns.map((c) => (
          <div key={c.id} className="row" style={{ border: "1px solid var(--line)", borderRadius: 10, padding: "10px 14px" }}>
            <div>
              <a href={c.webUrl} target="_blank" rel="noreferrer"><b>{c.repo}</b></a> <span className="chip chip--ok">connected</span>{" "}
              {c.hookManaged ? <span className="chip">webhook managed</span> : <span className="chip chip--warn">manual webhook</span>}{" "}
              {!c.private && <span className="chip chip--warn" title="Triage from comments is disabled on public repositories">public</span>}
              <div className="t-sub">{c.botName ? `as ${c.botName} · ` : ""}by {c.createdBy} {timeAgo(c.createdAt)} · last event {timeAgo(c.lastEventAt)}</div>
            </div>
            <div className="spacer" />
            {data?.canManage && <button className="btn btn--sm btn--danger" onClick={() => disconnect(c)}>Disconnect</button>}
          </div>
        ))}
      </div>
    </div>
  );
}
