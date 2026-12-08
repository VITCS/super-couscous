"use client";

import { useRouter } from "next/navigation";
import { useCallback, useEffect, useRef, useState } from "react";
import AppShell, { useToast } from "@/components/AppShell";
import FindingsBrowser from "@/components/FindingsBrowser";
import DependencyTable from "@/components/DependencyTable";
import { api, timeAgo, type Project, type Scan } from "@/lib/api";
import { useQueryParam } from "@/lib/useQueryParam";

export default function ProjectView() {
  const { value: idParam, ready } = useQueryParam("id");
  const id = idParam ?? "";
  const router = useRouter();
  const toast = useToast();
  const [project, setProject] = useState<Project | null>(null);
  const [files, setFiles] = useState<string[]>([]);
  const [scans, setScans] = useState<Scan[]>([]);
  const [tab, setTab] = useState<"findings" | "deps" | "scans" | "files">("findings");
  const [busy, setBusy] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const [err, setErr] = useState<string | null>(null);
  const [viewing, setViewing] = useState<{ path: string; content: string } | null>(null);
  const zipRef = useRef<HTMLInputElement>(null);

  const load = useCallback(async () => {
    if (!id) return;
    try {
      const r = await api<{ project: Project; files: string[] }>(`/projects/${id}`);
      setProject(r.project);
      setFiles(r.files);
      setScans(await api<Scan[]>(`/projects/${id}/scans`));
    } catch (e) {
      setErr((e as Error).message);
    }
  }, [id]);
  // eslint-disable-next-line react-hooks/set-state-in-effect -- fetch on mount; state is set when the request resolves
  useEffect(() => { load(); }, [load]);

  async function rescan() {
    setBusy(true);
    try {
      const s = await api<Scan>(`/projects/${id}/scan`, { method: "POST" });
      toast.show(`Scan complete: ${s.new} new, ${s.fixed} fixed, ${s.counts.open ?? 0} open`);
      setRefresh((n) => n + 1);
      await load();
    } catch (e) {
      toast.show((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function uploadZip(f: File) {
    setBusy(true);
    try {
      const fd = new FormData();
      fd.append("file", f);
      await api(`/projects/${id}/upload`, { method: "POST", body: fd });
      await rescan();
    } catch (e) {
      toast.show((e as Error).message);
      setBusy(false);
    }
  }

  async function remove() {
    if (!project || !window.confirm(`Delete “${project.name}” and all of its findings? This cannot be undone.`)) return;
    await api(`/projects/${id}`, { method: "DELETE" });
    router.push("/projects");
  }

  async function openFile(path: string) {
    const r = await api<{ path: string; content: string }>(`/projects/${id}/file?path=${encodeURIComponent(path)}`);
    setViewing(r);
  }

  const last = scans[0];
  return (
    <AppShell
      title={project?.name ?? "Project"}
      subtitle={project ? <>{project.fileCount} files · last scanned {timeAgo(project.lastScanAt)}{last ? ` in ${last.stats.durationMs}ms` : ""}</> : null}
      actions={<>
        <input ref={zipRef} type="file" accept=".zip" hidden onChange={(e) => e.target.files?.[0] && uploadZip(e.target.files[0])} />
        <button className="btn" onClick={() => zipRef.current?.click()} disabled={busy}>Upload new version</button>
        <button className="btn btn--primary" onClick={rescan} disabled={busy}>{busy ? "Scanning…" : "Rescan"}</button>
      </>}
    >
      {ready && !id && <div className="err">No project selected. <a href="/projects">Back to projects</a></div>}
      {err && <div className="err">{err}</div>}
      {last && (
        <div className="stats">
          <div className="card stat"><b>{last.counts.open ?? 0}</b><span>Open findings</span></div>
          <div className="card stat"><b style={{ color: last.counts.critical ? "var(--critical)" : undefined }}>{last.counts.critical ?? 0}</b><span>Critical</span></div>
          <div className="card stat"><b>{last.blocking}</b><span>Would block a merge</span></div>
          <div className="card stat"><b>{last.stats.lines.toLocaleString()}</b><span>Lines scanned · {last.stats.rules} rules</span></div>
        </div>
      )}
      <div className="card">
        <div className="tabs">
          {(["findings", "deps", "scans", "files"] as const).map((t) => (
            <button key={t} className={tab === t ? "is-active" : ""} onClick={() => setTab(t)}>
              {{ findings: "Findings", deps: "Dependencies", scans: `Scan history (${scans.length})`, files: `Files (${files.length})` }[t]}
            </button>
          ))}
        </div>
        {tab === "scans" && (
          <table className="table">
            <thead><tr><th>When</th><th>Trigger</th><th>New</th><th>Fixed</th><th>Open</th><th>Duration</th></tr></thead>
            <tbody>{scans.map((s) => (
              <tr key={s.id}><td>{new Date(s.createdAt).toLocaleString()}</td><td><span className="chip">{s.trigger}</span></td><td>{s.new}</td><td>{s.fixed}</td><td>{s.counts.open ?? 0}</td><td>{s.stats.durationMs}ms</td></tr>
            ))}</tbody>
          </table>
        )}
        {tab === "files" && (
          <div className="card__body" style={{ display: "grid", gridTemplateColumns: viewing ? "280px 1fr" : "1fr", gap: 16 }}>
            <div style={{ display: "grid", gap: 2, alignContent: "start" }}>
              {files.map((f) => <button key={f} className="btn btn--ghost btn--sm mono" style={{ justifyContent: "flex-start", fontWeight: viewing?.path === f ? 600 : 400 }} onClick={() => openFile(f)}>{f}</button>)}
            </div>
            {viewing && (
              <div className="code">{viewing.content.split("\n").map((l, i) => (
                <div key={i} className="code__line"><span className="code__ln">{i + 1}</span><span>{l || " "}</span></div>
              ))}</div>
            )}
          </div>
        )}
      </div>
      {tab === "findings" && <FindingsBrowser projectId={id} refreshKey={refresh} onChange={load} />}
      {tab === "deps" && <DependencyTable projectId={id} />}
      <div><button className="btn btn--danger btn--sm" onClick={remove}>Delete project</button></div>
      {toast.node}
    </AppShell>
  );
}
