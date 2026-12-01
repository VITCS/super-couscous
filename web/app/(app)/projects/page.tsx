"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import AppShell, { useToast } from "@/components/AppShell";
import { api, timeAgo, type Project } from "@/lib/api";

const STARTER = `# Paste one or more files. Start each file with a line like:
# --- path/to/file.py
--- app.py
import yaml
from flask import request

def load():
    return yaml.load(request.data)
`;

function parsePasted(text: string) {
  const files: { path: string; content: string }[] = [];
  let cur: { path: string; lines: string[] } | null = null;
  for (const line of text.split("\n")) {
    const m = line.match(/^---\s+(\S.*)$/);
    if (m) {
      if (cur) files.push({ path: cur.path, content: cur.lines.join("\n") });
      cur = { path: m[1].trim(), lines: [] };
    } else if (cur) cur.lines.push(line);
  }
  if (cur) files.push({ path: cur.path, content: cur.lines.join("\n") });
  return files;
}

export default function ProjectsPage() {
  const router = useRouter();
  const toast = useToast();
  const [projects, setProjects] = useState<Project[] | null>(null);
  const [open, setOpen] = useState(false);
  const [tab, setTab] = useState<"upload" | "paste">("upload");
  const [name, setName] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [pasted, setPasted] = useState(STARTER);
  const [busy, setBusy] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [over, setOver] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);
  const [welcome, setWelcome] = useState(false);

  const load = () => api<Project[]>("/projects").then(setProjects).catch((e) => setErr(e.message));
  useEffect(() => {
    load();
    setWelcome(new URLSearchParams(window.location.search).has("welcome"));
  }, []);

  async function loadSample() {
    setBusy("Creating sample project and scanning…");
    try {
      const r = await api<{ project: Project }>("/projects/sample", { method: "POST" });
      router.push(`/project?id=${r.project.id}`);
    } catch (e) {
      setErr((e as Error).message);
      setBusy(null);
    }
  }

  async function create(e: React.FormEvent) {
    e.preventDefault();
    setErr(null);
    const files = tab === "paste" ? parsePasted(pasted) : [];
    if (tab === "upload" && !file) return setErr("Choose a .zip of your repository.");
    if (tab === "paste" && files.length === 0) return setErr("Start each file with a line like: --- path/to/file.py");
    try {
      setBusy("Creating project…");
      const p = await api<Project>("/projects", { method: "POST", json: { name, files } });
      if (tab === "upload" && file) {
        setBusy("Uploading…");
        const fd = new FormData();
        fd.append("file", file);
        await api(`/projects/${p.id}/upload`, { method: "POST", body: fd });
      }
      setBusy("Scanning…");
      await api(`/projects/${p.id}/scan`, { method: "POST" });
      router.push(`/project?id=${p.id}`);
    } catch (e2) {
      setErr((e2 as Error).message);
      setBusy(null);
    }
  }

  return (
    <AppShell
      title="Projects"
      subtitle="Repositories BugSentry scans for code, dependency and secret risks"
      actions={<><button className="btn" onClick={loadSample} disabled={!!busy}>Load sample project</button><button className="btn btn--primary" onClick={() => { setOpen(true); setErr(null); }}>New project</button></>}
    >
      {welcome && projects?.length === 0 && (
        <div className="card card__body row" style={{ background: "var(--brand-tint)", borderColor: "#d9d4ff" }}>
          <div><h2>Welcome to BugSentry 👋</h2><p className="muted" style={{ margin: "4px 0 0" }}>The quickest way to see it work is the sample project: a small store with real-looking bugs in TypeScript, Python and Go.</p></div>
          <div className="spacer" />
          <button className="btn btn--primary" onClick={loadSample} disabled={!!busy}>Scan the sample project</button>
        </div>
      )}
      {busy && !open && <div className="card card__body muted">{busy}</div>}
      {err && !open && <div className="err">{err}</div>}
      {projects && projects.length === 0 && !welcome && (
        <div className="card empty"><h3>No projects yet</h3><p>Create a project from a .zip, paste code, or load the sample.</p></div>
      )}
      {projects && projects.length > 0 && (
        <div className="card">
          <table className="table">
            <thead><tr><th>Project</th><th>Open findings</th><th>Source</th><th>Files</th><th>Last scan</th></tr></thead>
            <tbody>
              {projects.map((p) => (
                <tr key={p.id} className="clickable" onClick={() => router.push(`/project?id=${p.id}`)}>
                  <td><Link href={`/project?id=${p.id}`} className="t-title">{p.name}</Link></td>
                  <td className="row">
                    {(p.counts?.critical ?? 0) > 0 && <span className="sev sev--critical">{p.counts!.critical} critical</span>}
                    {(p.counts?.high ?? 0) > 0 && <span className="sev sev--high">{p.counts!.high} high</span>}
                    <span className="chip">{p.open ?? 0} total</span>
                  </td>
                  <td><span className="chip">{p.source}</span></td>
                  <td>{p.fileCount}</td>
                  <td className="muted">{timeAgo(p.lastScanAt)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {open && (
        <div className="modal-bg" onClick={() => !busy && setOpen(false)}>
          <form className="card modal" onClick={(e) => e.stopPropagation()} onSubmit={create}>
            <div className="card__head"><h2>New project</h2><button type="button" className="btn btn--ghost btn--sm" onClick={() => setOpen(false)} disabled={!!busy}>Close</button></div>
            <div className="card__body" style={{ display: "grid", gap: 14 }}>
              {err && <div className="err">{err}</div>}
              <label className="field">Project name<input className="input" value={name} onChange={(e) => setName(e.target.value)} placeholder="payments-api" required maxLength={80} /></label>
              <div className="seg">
                <button type="button" className={tab === "upload" ? "is-active" : ""} onClick={() => setTab("upload")}>Upload .zip</button>
                <button type="button" className={tab === "paste" ? "is-active" : ""} onClick={() => setTab("paste")}>Paste code</button>
              </div>
              {tab === "upload" ? (
                <div
                  className={`dropzone ${over ? "is-over" : ""}`}
                  onClick={() => inputRef.current?.click()}
                  onDragOver={(e) => { e.preventDefault(); setOver(true); }}
                  onDragLeave={() => setOver(false)}
                  onDrop={(e) => { e.preventDefault(); setOver(false); const f = e.dataTransfer.files[0]; if (f) { setFile(f); if (!name) setName(f.name.replace(/\.zip$/i, "")); } }}
                >
                  <input ref={inputRef} type="file" accept=".zip,application/zip" hidden onChange={(e) => { const f = e.target.files?.[0] ?? null; setFile(f); if (f && !name) setName(f.name.replace(/\.zip$/i, "")); }} />
                  {file ? <><b>{file.name}</b><div>{(file.size / 1024).toFixed(0)} KB · click to change</div></> : <><b>Drop a .zip of your repo here</b><div>or click to choose · node_modules, .git and vendor are skipped</div></>}
                </div>
              ) : (
                <textarea className="textarea" rows={12} value={pasted} onChange={(e) => setPasted(e.target.value)} spellCheck={false} />
              )}
              <div className="row"><span className="muted">{busy}</span><div className="spacer" /><button className="btn btn--primary" type="submit" disabled={!!busy}>Create and scan</button></div>
            </div>
          </form>
        </div>
      )}
      {toast.node}
    </AppShell>
  );
}
