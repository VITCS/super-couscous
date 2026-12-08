"use client";

import { useEffect, useState } from "react";
import { api } from "@/lib/api";

type Mode = "auto" | "on_demand";
interface Settings { mode: Mode; canManage: boolean }

const MODES: { v: Mode; title: string; text: string }[] = [
  { v: "auto", title: "Every pull request", text: "BugSentry reviews each pull request when it’s opened and on every push." },
  { v: "on_demand", title: "Only when asked", text: "BugSentry waits until someone requests a review, then re-reviews new commits while it’s still a reviewer." },
];

// When BugSentry reviews pull requests: automatically, or on request.
export default function ReviewMode({ onToast }: { onToast: (msg: string) => void }) {
  const [s, setS] = useState<Settings | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  useEffect(() => {
    api<Settings>("/integrations/review-settings").then(setS).catch((e) => setErr((e as Error).message));
  }, []);

  async function choose(mode: Mode) {
    if (!s || mode === s.mode) return;
    setBusy(true);
    setErr(null);
    try {
      setS(await api<Settings>("/integrations/review-settings", { method: "PUT", json: { mode } }));
      onToast(mode === "auto" ? "BugSentry will review every pull request" : "BugSentry will review pull requests when asked");
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="card">
      <div className="card__head"><h2>When BugSentry reviews</h2>{s && !s.canManage && <span className="muted">Owners and admins can change this</span>}</div>
      <div className="card__body" style={{ display: "grid", gap: 12 }}>
        {err && <div className="err">{err}</div>}
        <div style={{ display: "grid", gap: 10, gridTemplateColumns: "repeat(auto-fit, minmax(240px, 1fr))" }} role="radiogroup" aria-label="Review mode">
          {MODES.map((m) => {
            const active = s?.mode === m.v;
            return (
              <button key={m.v} type="button" role="radio" aria-checked={active} disabled={!s?.canManage || busy}
                onClick={() => choose(m.v)}
                style={{ textAlign: "left", padding: "12px 14px", borderRadius: 10, cursor: s?.canManage ? "pointer" : "default", background: active ? "var(--brand-tint)" : "transparent",
                  border: `1px solid ${active ? "var(--brand)" : "var(--line)"}`, color: "inherit", font: "inherit" }}>
                <b>{m.title}</b> {active && <span className="chip chip--brand">current</span>}
                <div className="t-sub" style={{ fontFamily: "inherit", marginTop: 4 }}>{m.text}</div>
              </button>
            );
          })}
        </div>
        <div className="muted" style={{ display: "grid", gap: 4 }}>
          <div>You can ask for a review in either mode. Only people with write access can ask:</div>
          <ul style={{ margin: 0, paddingLeft: 18 }}>
            <li><b>Any host:</b> comment <code>/bugsentry review</code> on the pull request.</li>
            <li><b>GitHub:</b> click <i>Re-run</i> on the BugSentry check.</li>
            <li><b>GitLab, Bitbucket, Bitbucket Data Center, Gitea and Forgejo:</b> add BugSentry’s account as a reviewer. While it stays a reviewer, it reviews each new commit.</li>
          </ul>
        </div>
      </div>
    </div>
  );
}
