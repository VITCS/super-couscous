"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import AppShell, { SeverityBadge } from "@/components/AppShell";
import { api, SEVERITIES, timeAgo, type Scan } from "@/lib/api";

interface Dashboard {
  projects: number;
  scans: number;
  bySeverity: Record<string, number>;
  byProduct: Record<string, number>;
  byStatus: Record<string, number>;
  blocking: number;
  mttrHours: number;
  memoryHits: number;
  noiseFiltered: number;
  recentScans: Scan[];
}

const sevColor: Record<string, string> = { critical: "#e11d48", high: "#f97316", medium: "#eab308", low: "#06b6d4" };
const productLabel: Record<string, string> = { code: "Code (SAST)", deps: "Dependencies", secrets: "Secrets", malware: "Malware" };

function fmtHours(h: number) {
  if (!h) return "—";
  if (h < 1) return `${Math.max(1, Math.round(h * 60))}m`;
  if (h < 48) return `${h.toFixed(1)}h`;
  return `${(h / 24).toFixed(1)}d`;
}

export default function DashboardPage() {
  const [d, setD] = useState<Dashboard | null>(null);
  const [err, setErr] = useState<string | null>(null);
  useEffect(() => {
    api<Dashboard>("/dashboard").then(setD).catch((e) => setErr(e.message));
  }, []);

  const open = d ? SEVERITIES.reduce((n, s) => n + (d.bySeverity[s] ?? 0), 0) : 0;
  const maxSev = d ? Math.max(1, ...SEVERITIES.map((s) => d.bySeverity[s] ?? 0)) : 1;

  return (
    <AppShell title="Dashboard" subtitle="Your organization’s security posture at a glance" actions={<Link className="btn btn--primary" href="/projects">Scan a project</Link>}>
      {err && <div className="err">{err}</div>}
      {d && d.projects === 0 && (
        <div className="card empty">
          <h3>No projects yet</h3>
          <p>Upload a repository or load the sample project to see BugSentry in action.</p>
          <Link className="btn btn--primary" href="/projects">Add your first project</Link>
        </div>
      )}
      {d && d.projects > 0 && (
        <>
          <div className="stats">
            <div className="card stat"><b>{open}</b><span>Open findings</span></div>
            <div className="card stat"><b style={{ color: d.blocking ? "var(--critical)" : undefined }}>{d.blocking}</b><span>Blocking (policy: block)</span></div>
            <div className="card stat"><b>{Math.round(d.noiseFiltered * 100)}%</b><span>Noise filtered (ignored + memories)</span></div>
            <div className="card stat"><b>{fmtHours(d.mttrHours)}</b><span>Mean time to fix</span></div>
          </div>
          <div className="grid2">
            <div className="card">
              <div className="card__head"><h2>Open findings by severity</h2><Link href="/findings">View all</Link></div>
              <div className="card__body bars">
                {SEVERITIES.map((s) => (
                  <Link key={s} href={`/findings?severity=${s}`} className="bar" style={{ color: "inherit", textDecoration: "none" }}>
                    <SeverityBadge s={s} />
                    <div className="bar__track"><div className="bar__fill" style={{ width: `${((d.bySeverity[s] ?? 0) / maxSev) * 100}%`, background: sevColor[s] }} /></div>
                    <b>{d.bySeverity[s] ?? 0}</b>
                  </Link>
                ))}
              </div>
            </div>
            <div className="card">
              <div className="card__head"><h2>By product</h2><span className="muted">{d.memoryHits} auto-triaged by memories</span></div>
              <div className="card__body bars">
                {Object.keys(productLabel).map((p) => (
                  <Link key={p} href={`/findings?product=${p}`} className="bar" style={{ color: "inherit", textDecoration: "none", gridTemplateColumns: "110px 1fr 40px" }}>
                    <span>{productLabel[p]}</span>
                    <div className="bar__track"><div className="bar__fill" style={{ width: `${((d.byProduct[p] ?? 0) / Math.max(1, open)) * 100}%`, background: "var(--brand)" }} /></div>
                    <b>{d.byProduct[p] ?? 0}</b>
                  </Link>
                ))}
              </div>
            </div>
          </div>
          <div className="card">
            <div className="card__head"><h2>Recent scans</h2><span className="muted">{d.scans} scans across {d.projects} projects</span></div>
            <table className="table">
              <thead><tr><th>Project</th><th>Trigger</th><th>Result</th><th>Files</th><th>When</th></tr></thead>
              <tbody>
                {d.recentScans.map((s) => (
                  <tr key={s.id}>
                    <td><Link href={`/project?id=${s.projectId}`} className="t-title">{s.projectName}</Link></td>
                    <td><span className="chip">{s.trigger}</span></td>
                    <td className="row">
                      <span className="chip">{s.counts.open ?? 0} open</span>
                      {s.new > 0 && <span className="chip chip--warn">+{s.new} new</span>}
                      {s.fixed > 0 && <span className="chip chip--ok">{s.fixed} fixed</span>}
                      {s.blocking > 0 && <span className="chip chip--bad">{s.blocking} blocking</span>}
                    </td>
                    <td>{s.stats.files}</td>
                    <td className="muted">{timeAgo(s.createdAt)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </AppShell>
  );
}
