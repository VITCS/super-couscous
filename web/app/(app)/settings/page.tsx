"use client";

import { useEffect, useState } from "react";
import AppShell, { useUser, useToast } from "@/components/AppShell";
import { api, resolutionLabel, reviewDate, timeAgo, type Memory } from "@/lib/api";

function TokenCard() {
  const user = useUser();
  const [token, setToken] = useState<string | null>(null);
  const toast = useToast();
  async function rotate() {
    if (user?.hasApiToken && !window.confirm("Generate a new token? The current one stops working immediately.")) return;
    const r = await api<{ token: string }>("/me/api-token", { method: "POST" });
    setToken(r.token);
  }
  return (
    <div className="card">
      <div className="card__head"><h2>CLI &amp; CI token</h2><button className="btn btn--sm" onClick={rotate}>{user?.hasApiToken || token ? "Regenerate" : "Generate token"}</button></div>
      <div className="card__body" style={{ display: "grid", gap: 12 }}>
        <p className="muted" style={{ margin: 0 }}>Use a token to scan from your terminal or CI. Uploaded scans use your organization’s rules, policies and memories, and the CLI exits with code 1 when blocking findings exist.</p>
        {token && (
          <>
            <div className="token">{token}</div>
            <div className="row"><button className="btn btn--sm" onClick={() => { navigator.clipboard.writeText(token); toast.show("Copied"); }}>Copy</button><span className="muted">Shown once. Store it as a CI secret.</span></div>
          </>
        )}
        <pre className="diff" style={{ margin: 0 }}>{`export BUGSENTRY_TOKEN=<your token>
export BUGSENTRY_URL=http://localhost:8080
bugsentry scan --upload --project my-service .`}</pre>
      </div>
      {toast.node}
    </div>
  );
}

interface Suppression { id: string; fingerprint: string; ruleId?: string; path?: string; reason: string; source: string; by: string; link?: string; createdAt: string; resolution?: string; expires?: string }

function LabelCell({ resolution, expires }: { resolution?: string; expires?: string }) {
  const due = reviewDate(expires);
  return <td>{resolutionLabel(resolution) ? <span className={`chip ${resolution === "accepted_risk" ? "chip--warn" : ""}`}>{resolutionLabel(resolution)}</span> : <span className="muted">—</span>}{due && <div className="t-sub">review {due.overdue ? "overdue" : `by ${due.text}`}</div>}</td>;
}

export default function SettingsPage() {
  const [memories, setMemories] = useState<Memory[] | null>(null);
  const [sups, setSups] = useState<Suppression[] | null>(null);
  const load = () => { api<Memory[]>("/memories").then(setMemories); api<Suppression[]>("/suppressions").then(setSups); };
  useEffect(() => { load(); }, []);

  async function reopen(s: Suppression) {
    if (!window.confirm("Reopen this finding? It will be reported again in scans and code reviews.")) return;
    await api(`/suppressions/${s.id}`, { method: "DELETE" });
    load();
  }

  async function forget(m: Memory) {
    if (!window.confirm("Forget this memory? Matching findings will reopen on the next scan.")) return;
    await api(`/memories/${m.id}`, { method: "DELETE" });
    load();
  }

  return (
    <AppShell title="Settings" subtitle="Tokens and the triage memories your team has taught BugSentry">
      <TokenCard />
      <div className="card">
        <div className="card__head"><h2>Triage memories</h2><span className="muted">Created when you dismiss a finding with “Remember this decision”</span></div>
        {memories && memories.length === 0 ? (
          <div className="empty"><h3>No memories yet</h3><p>Dismiss a finding and tick “Remember this decision” to auto-triage similar findings in future scans.</p></div>
        ) : (
          <table className="table">
            <thead><tr><th>Rule</th><th>Applies to</th><th>Label</th><th>Reason</th><th>Auto-triaged</th><th>Created</th><th /></tr></thead>
            <tbody>
              {memories?.map((m) => (
                <tr key={m.id}>
                  <td className="t-sub">{m.ruleId}</td>
                  <td className="t-sub">{m.pathGlob === "**" ? "everywhere" : m.pathGlob}</td>
                  <LabelCell resolution={m.resolution} expires={m.expires} />
                  <td>{m.reason}</td>
                  <td>{m.hits}</td>
                  <td className="muted">{m.createdBy} · {timeAgo(m.createdAt)}</td>
                  <td><button className="btn btn--sm btn--danger" onClick={() => forget(m)}>Forget</button></td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      <div className="card">
        <div className="card__head"><h2>Dismissed in code review</h2><span className="muted">Resolved threads and <code>/bugsentry false-positive</code>, <code>by-design</code> or <code>accepted-risk</code> replies on GitHub, GitLab, Bitbucket and Gitea</span></div>
        {sups && sups.length === 0 ? (
          <div className="empty"><p>Nothing dismissed from code reviews yet.</p></div>
        ) : (
          <table className="table">
            <thead><tr><th>Finding</th><th>Where</th><th>Label</th><th>Reason</th><th>By</th><th /></tr></thead>
            <tbody>
              {sups?.map((s) => (
                <tr key={s.id}>
                  <td><div className="t-sub">{s.ruleId ?? s.fingerprint.slice(0, 12)}</div><div className="t-sub">{s.path}</div></td>
                  <td>{s.link ? <a href={s.link} target="_blank" rel="noreferrer">{({ github: "GitHub", gitlab: "GitLab", bitbucket: "Bitbucket", "bitbucket-server": "Bitbucket Data Center", gitea: "Gitea" } as Record<string, string>)[s.source] ?? s.source}</a> : s.source}</td>
                  <LabelCell resolution={s.resolution} expires={s.expires} />
                  <td>{s.reason || "—"}</td>
                  <td className="muted">{s.by} · {timeAgo(s.createdAt)}</td>
                  <td><button className="btn btn--sm" onClick={() => reopen(s)}>Reopen</button></td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </AppShell>
  );
}
