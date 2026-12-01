"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { api, type Dependency } from "@/lib/api";

export default function DependencyTable({ projectId }: { projectId?: string }) {
  const [deps, setDeps] = useState<Dependency[] | null>(null);
  const [onlyRisky, setOnlyRisky] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  useEffect(() => {
    api<Dependency[]>(`/dependencies${projectId ? `?project=${projectId}` : ""}`).then(setDeps).catch((e) => setErr(e.message));
  }, [projectId]);
  const rows = (deps ?? []).filter((d) => !onlyRisky || d.vulns > 0 || d.malicious);
  const risky = (deps ?? []).filter((d) => d.vulns > 0 || d.malicious).length;
  return (
    <div className="card">
      <div className="card__head">
        <h2>{deps?.length ?? 0} dependencies · {risky} with known issues</h2>
        <label className="row" style={{ gap: 8 }}><input type="checkbox" checked={onlyRisky} onChange={(e) => setOnlyRisky(e.target.checked)} />Only show risky</label>
      </div>
      {err && <div className="card__body err">{err}</div>}
      {deps && deps.length === 0 ? (
        <div className="empty"><h3>No manifests found</h3><p>BugSentry reads package.json, requirements.txt and go.mod.</p></div>
      ) : (
        <table className="table">
          <thead><tr><th>Package</th><th>Risk</th><th>Reachability</th><th>Ecosystem</th>{!projectId && <th>Project</th>}<th>Manifest</th></tr></thead>
          <tbody>
            {rows.map((d) => (
              <tr key={`${d.projectId}-${d.manifest}-${d.name}`}>
                <td><div className="t-title mono">{d.name}</div><div className="t-sub">{d.version || "unpinned"}{d.direct ? "" : " · dev/indirect"}</div></td>
                <td className="row">
                  {d.malicious && <span className="chip chip--bad">Malicious</span>}
                  {d.vulns > 0 && <Link className="chip chip--warn" href={`/findings?product=deps&q=${encodeURIComponent(d.name)}`}>{d.vulns} vulnerab{d.vulns === 1 ? "ility" : "ilities"}</Link>}
                  {!d.malicious && d.vulns === 0 && <span className="chip chip--ok">No known issues</span>}
                </td>
                <td>{d.reachable ? <span className="chip chip--brand">Imported</span> : <span className="chip">Not imported</span>}</td>
                <td><span className="chip">{d.ecosystem}</span></td>
                {!projectId && <td><Link href={`/project?id=${d.projectId}`}>{d.projectName}</Link></td>}
                <td className="t-sub">{d.manifest}:{d.line}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
