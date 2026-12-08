"use client";

import Link from "next/link";
import { useCallback, useEffect, useState } from "react";
import { SeverityBadge, useToast } from "@/components/AppShell";
import { api, RESOLUTIONS, resolutionLabel, reviewDate, SEVERITIES, timeAgo, type Finding, type Resolution, type Scan } from "@/lib/api";

interface ListResponse {
  findings: Finding[];
  facets: { status: Record<string, number>; severity: Record<string, number>; product: Record<string, number>; resolution?: Record<string, number> };
  total: number;
}

const STATUSES = [
  { v: "open", label: "Open" },
  { v: "provisionally_ignored", label: "Auto-triaged" },
  { v: "ignored", label: "Dismissed" },
  { v: "fixed", label: "Fixed" },
  { v: "all", label: "All" },
];
const PRODUCTS = [
  { v: "", label: "All products" },
  { v: "code", label: "Code" },
  { v: "deps", label: "Dependencies" },
  { v: "secrets", label: "Secrets" },
  { v: "malware", label: "Malware" },
];
const REVIEW_PERIODS = [{ d: 30, label: "30 days" }, { d: 90, label: "90 days" }, { d: 180, label: "6 months" }, { d: 365, label: "1 year" }, { d: 0, label: "No review date" }];

/** The dismissal label of a finding, with an accepted risk's review date. */
export function ResolutionChip({ f }: { f: Pick<Finding, "resolution" | "resolutionExpires" | "status"> }) {
  if (f.status !== "ignored" && f.status !== "provisionally_ignored") return null;
  const label = resolutionLabel(f.resolution);
  const due = reviewDate(f.resolutionExpires);
  if (!label) return <span className="chip">dismissed</span>;
  return (
    <span className={`chip ${f.resolution === "accepted_risk" ? "chip--warn" : ""}`}>
      {label}{due ? ` · review ${due.overdue ? "overdue" : `by ${due.text}`}` : ""}
    </span>
  );
}

const MODE_LABEL: Record<string, string> = { block: "Blocks merge", comment: "PR comment", monitor: "Monitor only", disabled: "Disabled" };

export function CodeSnippet({ f }: { f: Finding }) {
  const lines = f.snippet.split("\n");
  return (
    <div className="code">
      {lines.map((l, i) => {
        const n = f.snippetStart + i;
        return (
          <div key={i} className={`code__line ${n >= f.line && n <= f.endLine ? "is-hit" : ""}`}>
            <span className="code__ln">{n}</span>
            <span>{l || " "}</span>
          </div>
        );
      })}
    </div>
  );
}

export function Diff({ text }: { text: string }) {
  return (
    <div className="diff">
      {text.trimEnd().split("\n").map((l, i) => (
        <span key={i} className={l.startsWith("+ ") ? "add" : l.startsWith("- ") ? "del" : "meta"}>{l}</span>
      ))}
    </div>
  );
}

function Drawer({ f, onChanged, onClose }: { f: Finding; onChanged: (msg: string) => void; onClose: () => void }) {
  const [reason, setReason] = useState("");
  const [remember, setRemember] = useState(false);
  const [scope, setScope] = useState("file");
  const [label, setLabel] = useState<Resolution>("false_positive");
  const [reviewDays, setReviewDays] = useState(90);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  async function triage(status: string) {
    setBusy(true);
    setErr(null);
    try {
      const json = status === "ignored" ? { status, reason, remember, scope, resolution: label, reviewInDays: reviewDays } : { status, reason, remember, scope };
      await api(`/findings/${f.id}/triage`, { method: "POST", json });
      onChanged(status === "ignored" ? `Marked as ${resolutionLabel(label)?.toLowerCase()}${remember ? " and remembered for future scans" : ""}` : status === "fixed" ? "Marked as fixed" : "Finding reopened");
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function applyFix() {
    setBusy(true);
    setErr(null);
    try {
      const r = await api<{ scan: Scan }>(`/findings/${f.id}/apply-fix`, { method: "POST" });
      onChanged(`Fix applied and rescanned — ${r.scan.fixed} finding(s) resolved`);
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  const isDep = f.product === "deps" || f.product === "malware";
  return (
    <div className="card drawer">
      <div className="drawer__section">
        <div className="row"><SeverityBadge s={f.severity} /><span className="chip">{f.product}</span><span className="chip">{MODE_LABEL[f.mode] ?? f.mode}</span><div className="spacer" /><button className="btn btn--ghost btn--sm" onClick={onClose}>Close</button></div>
        <h2 style={{ fontSize: 18 }}>{f.title}</h2>
        <p style={{ margin: 0 }}>{f.message}</p>
        {f.likelyFalsePositive && f.status === "open" && <div className="assist"><b>Triage assist:</b> {f.assistNote}</div>}
        {f.triageReason && f.status !== "open" && <div className="assist" style={{ background: "var(--line-2)", borderColor: "var(--line)", color: "var(--text-2)" }}>{f.triagedBy ? <b>{f.triagedBy}: </b> : null}{f.triageReason}</div>}
        {(f.status === "ignored" || f.status === "provisionally_ignored") && <div><ResolutionChip f={f} /></div>}
      </div>
      <div className="drawer__section">
        <dl className="kv">
          <dt>Location</dt><dd className="mono">{f.path}:{f.line}</dd>
          <dt>Rule</dt><dd className="mono">{f.ruleId}</dd>
          {f.cwe && (<><dt>CWE</dt><dd><a href={`https://cwe.mitre.org/data/definitions/${f.cwe.replace("CWE-", "")}.html`} target="_blank" rel="noreferrer">{f.cwe}</a></dd></>)}
          {f.owasp && (<><dt>OWASP</dt><dd>{f.owasp}</dd></>)}
          {isDep && (<>
            <dt>Package</dt><dd className="mono">{f.package}@{f.version} ({f.ecosystem})</dd>
            {f.advisory && f.advisory.startsWith("CVE") && (<><dt>Advisory</dt><dd><a href={`https://nvd.nist.gov/vuln/detail/${f.advisory}`} target="_blank" rel="noreferrer">{f.advisory}</a></dd></>)}
            <dt>Fixed in</dt><dd>{f.fixedIn || "No fixed version"}</dd>
            <dt>Reachable</dt><dd>{f.reachable ? <span className="chip chip--bad">Imported by your code</span> : <span className="chip chip--ok">Not imported</span>}</dd>
          </>)}
          <dt>First seen</dt><dd>{timeAgo(f.firstSeen)}</dd>
          <dt>Status</dt><dd>{f.status.replace("_", " ")}</dd>
        </dl>
      </div>
      {!isDep && (
        <div className="drawer__section">
          <h2>Code</h2>
          <CodeSnippet f={f} />
        </div>
      )}
      {f.fix && (
        <div className="drawer__section">
          <div className="row"><h2>Suggested fix</h2><div className="spacer" />{f.status === "open" && <button className="btn btn--primary btn--sm" onClick={applyFix} disabled={busy}>Apply fix</button>}</div>
          <Diff text={f.fix.diff} />
        </div>
      )}
      <div className="drawer__section">
        <h2>Triage</h2>
        {err && <div className="err">{err}</div>}
        {f.status === "open" ? (
          <>
            <div className="seg" role="radiogroup" aria-label="Dismiss as">
              {RESOLUTIONS.map((r) => (
                <button key={r.v} type="button" role="radio" aria-checked={label === r.v} className={label === r.v ? "is-active" : ""} onClick={() => setLabel(r.v)} aria-describedby="dismiss-hint">{r.label}</button>
              ))}
            </div>
            <p id="dismiss-hint" className="muted" style={{ margin: 0 }}>{RESOLUTIONS.find((r) => r.v === label)?.hint}</p>
            <textarea className="textarea" rows={2} aria-label={label === "accepted_risk" ? "Reason (required)" : "Reason"} value={reason} onChange={(e) => setReason(e.target.value)} style={{ fontFamily: "inherit" }} maxLength={500}
              placeholder={label === "accepted_risk" ? "Required: who accepted it, and what limits the risk (e.g. internal only, behind VPN; fix planned in Q3)" : label === "by_design" ? "Why it’s intended (e.g. admins may run shell commands here)" : "Why? (e.g. input is validated upstream)"} />
            {label === "accepted_risk" && (
              <label className="row" style={{ gap: 8 }}>Review again in
                <select className="select" style={{ width: 170 }} aria-label="Review again in" value={reviewDays} onChange={(e) => setReviewDays(Number(e.target.value))}>
                  {REVIEW_PERIODS.map((p) => <option key={p.d} value={p.d}>{p.label}</option>)}
                </select>
                <span className="muted">It reopens automatically then.</span>
              </label>
            )}
            <label className="row" style={{ gap: 8 }}><input type="checkbox" checked={remember} onChange={(e) => setRemember(e.target.checked)} />Remember this decision for future scans</label>
            {remember && (
              <select className="select" value={scope} onChange={(e) => setScope(e.target.value)}>
                <option value="file">This rule in this file</option>
                <option value="directory">This rule in this directory</option>
                <option value="rule">This rule everywhere</option>
              </select>
            )}
            <div className="row">
              <button className="btn" onClick={() => triage("ignored")} disabled={busy || (label === "accepted_risk" && !reason.trim())}>Dismiss as {resolutionLabel(label)?.toLowerCase()}</button>
              <button className="btn" onClick={() => triage("fixed")} disabled={busy}>Mark fixed</button>
            </div>
          </>
        ) : (
          <button className="btn" onClick={() => triage("open")} disabled={busy}>Reopen</button>
        )}
      </div>
    </div>
  );
}

export default function FindingsBrowser({ projectId, refreshKey = 0, onChange }: { projectId?: string; refreshKey?: number; onChange?: () => void }) {
  const toast = useToast();
  const [filters, setFilters] = useState({ status: "open", severity: "", product: "", q: "", resolution: "" });
  const [ready, setReady] = useState(false);
  const [data, setData] = useState<ListResponse | null>(null);
  const [selected, setSelected] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);

  // initial filters from the URL, read once after hydration (the static HTML has no URL)
  useEffect(() => {
    const p = new URLSearchParams(window.location.search);
    // eslint-disable-next-line react-hooks/set-state-in-effect -- one-time sync from the URL
    setFilters((f) => ({ status: p.get("status") ?? f.status, severity: p.get("severity") ?? "", product: p.get("product") ?? "", q: p.get("q") ?? "", resolution: p.get("resolution") ?? "" }));
    setSelected(p.get("finding"));
    setReady(true);
  }, []);

  const load = useCallback(async () => {
    const qs = new URLSearchParams();
    Object.entries(filters).forEach(([k, v]) => v && qs.set(k, v));
    if (projectId) qs.set("project", projectId);
    try {
      setData(await api<ListResponse>(`/findings?${qs}`));
      setErr(null);
    } catch (e) {
      setErr((e as Error).message);
    }
  }, [filters, projectId]);

  useEffect(() => {
    if (!ready) return;
    // eslint-disable-next-line react-hooks/set-state-in-effect -- fetch; state is set when the request resolves
    load();
    // keep parameters the page owns (e.g. /project?id=…), rewrite only ours
    const qs = new URLSearchParams(window.location.search);
    for (const k of ["status", "severity", "product", "q", "resolution", "finding", "welcome"]) qs.delete(k);
    Object.entries(filters).forEach(([k, v]) => v && k !== "status" && qs.set(k, v));
    if (filters.status !== "open") qs.set("status", filters.status);
    if (selected) qs.set("finding", selected);
    const s = qs.toString();
    window.history.replaceState(null, "", s ? `?${s}` : window.location.pathname);
  }, [filters, ready, load, selected, refreshKey]);

  const set = (k: keyof typeof filters, v: string) => setFilters((f) => ({ ...f, [k]: v, ...(k === "status" ? { resolution: "" } : {}) }));
  const current = data?.findings.find((f) => f.id === selected) ?? null;

  return (
    <>
      <div className="filters">
        <div className="seg">
          {STATUSES.map((s) => (
            <button key={s.v} className={filters.status === s.v ? "is-active" : ""} onClick={() => set("status", s.v)}>
              {s.label}{s.v !== "all" && data ? ` ${data.facets.status[s.v] ?? 0}` : ""}
            </button>
          ))}
        </div>
        <select className="select" style={{ width: 150 }} value={filters.severity} onChange={(e) => set("severity", e.target.value)} aria-label="Severity">
          <option value="">All severities</option>
          {SEVERITIES.map((s) => <option key={s} value={s}>{s[0].toUpperCase() + s.slice(1)}</option>)}
        </select>
        <select className="select" style={{ width: 160 }} value={filters.product} onChange={(e) => set("product", e.target.value)} aria-label="Product">
          {PRODUCTS.map((p) => <option key={p.v} value={p.v}>{p.label}</option>)}
        </select>
        <input className="input" style={{ width: 240 }} placeholder="Search rule, file or package" value={filters.q} onChange={(e) => set("q", e.target.value)} />
      </div>
      {(filters.status === "ignored" || filters.status === "provisionally_ignored") && (
        <div className="filters">
          <div className="seg" aria-label="Dismissal label">
            {[{ v: "", label: "All labels" }, ...RESOLUTIONS.map((r) => ({ v: r.v as string, label: r.label })), { v: "unlabeled", label: "No label" }].map((r) => {
              const n = r.v ? data?.facets.resolution?.[r.v] ?? 0 : undefined;
              if (r.v === "unlabeled" && !n) return null;
              return <button key={r.v} className={filters.resolution === r.v ? "is-active" : ""} onClick={() => set("resolution", r.v)}>{r.label}{n !== undefined ? ` ${n}` : ""}</button>;
            })}
          </div>
        </div>
      )}
      {err && <div className="err">{err}</div>}
      <div className={current ? "split" : ""}>
        <div className="card">
          {data && data.findings.length === 0 ? (
            <div className="empty"><h3>Nothing here</h3><p>{filters.status === "open" ? "No open findings match these filters. 🎉" : "No findings match these filters."}</p></div>
          ) : (
            <table className="table">
              <thead><tr><th>Severity</th><th>Finding</th><th>Product</th><th>Policy</th><th>Seen</th></tr></thead>
              <tbody>
                {data?.findings.map((f) => (
                  <tr key={f.id} className={`clickable ${selected === f.id ? "is-selected" : ""}`} onClick={() => setSelected(f.id)}>
                    <td><SeverityBadge s={f.severity} /></td>
                    <td>
                      <div className="t-title">{f.title} {f.likelyFalsePositive && f.status === "open" && <span className="chip chip--warn" title={f.assistNote}>likely noise</span>} <ResolutionChip f={f} /></div>
                      <div className="t-sub">{f.path}:{f.line}{f.fix ? " · autofix available" : ""}</div>
                    </td>
                    <td><span className="chip">{f.product}</span></td>
                    <td><span className={`chip ${f.mode === "block" ? "chip--bad" : ""}`}>{f.mode}</span></td>
                    <td className="muted">{timeAgo(f.lastSeen)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
        {current && (
          <Drawer
            key={current.id} // a fresh form for each finding
            f={current}
            onClose={() => setSelected(null)}
            onChanged={(msg) => { toast.show(msg); load(); onChange?.(); }}
          />
        )}
      </div>
      {!projectId && data && data.total > 0 && <p className="muted">Showing {data.total} finding(s). <Link href="/rules">Change what blocks merges →</Link></p>}
      {toast.node}
    </>
  );
}
