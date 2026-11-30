"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import AppShell, { SeverityBadge, useToast } from "@/components/AppShell";
import RuleForm, { draftToRule, emptyDraft, ruleToDraft, type RuleDraft } from "@/components/RuleForm";
import { api, type Mode, type Rule } from "@/lib/api";

const MODES: { v: Mode; label: string; help: string }[] = [
  { v: "monitor", label: "Monitor", help: "Record findings only" },
  { v: "comment", label: "Comment", help: "Comment on pull requests" },
  { v: "block", label: "Block", help: "Fail CI and block merges" },
  { v: "disabled", label: "Disabled", help: "Don’t run this rule" },
];

export default function RulesPage() {
  const toast = useToast();
  const [rules, setRules] = useState<Rule[] | null>(null);
  const [q, setQ] = useState("");
  const [kind, setKind] = useState<"all" | "custom" | "code" | "secrets">("all");
  const [editing, setEditing] = useState<{ draft: RuleDraft; isNew: boolean } | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [formErr, setFormErr] = useState<string | null>(null);

  const load = () => api<Rule[]>("/rules").then(setRules).catch((e) => setErr(e.message));
  useEffect(() => { load(); }, []);

  async function setMode(r: Rule, mode: Mode) {
    setRules((rs) => rs?.map((x) => (x.id === r.id ? { ...x, mode } : x)) ?? null);
    try {
      await api(`/rules/${encodeURIComponent(r.id)}/mode`, { method: "PUT", json: { mode } });
      toast.show(`${r.name}: ${mode}`);
    } catch (e) {
      toast.show((e as Error).message);
      load();
    }
  }

  async function save() {
    if (!editing) return;
    setFormErr(null);
    const body = draftToRule(editing.draft);
    try {
      if (editing.isNew) await api("/rules", { method: "POST", json: body });
      else await api(`/rules/${encodeURIComponent(editing.draft.id)}`, { method: "PUT", json: body });
      setEditing(null);
      toast.show("Rule saved. It runs on the next scan.");
      load();
    } catch (e) {
      setFormErr((e as Error).message);
    }
  }

  async function remove(r: Rule) {
    if (!window.confirm(`Delete custom rule ${r.id}?`)) return;
    await api(`/rules/${encodeURIComponent(r.id)}`, { method: "DELETE" });
    load();
  }

  const shown = (rules ?? []).filter((r) => {
    if (kind === "custom" && !r.custom) return false;
    if ((kind === "code" || kind === "secrets") && r.category !== kind) return false;
    const s = q.toLowerCase();
    return !s || `${r.id} ${r.name} ${r.cwe ?? ""} ${r.languages.join(" ")}`.toLowerCase().includes(s);
  });

  return (
    <AppShell
      title="Rules & policies"
      subtitle="Choose what each rule does when it fires. Critical rules block by default; high-severity rules comment."
      actions={<><Link className="btn" href="/playground">Open playground</Link><button className="btn btn--primary" onClick={() => { setFormErr(null); setEditing({ draft: { ...emptyDraft }, isNew: true }); }}>New custom rule</button></>}
    >
      {err && <div className="err">{err}</div>}
      <div className="filters">
        <div className="seg">
          {(["all", "custom", "code", "secrets"] as const).map((k) => (
            <button key={k} className={kind === k ? "is-active" : ""} onClick={() => setKind(k)}>{{ all: "All rules", custom: "Custom", code: "Code", secrets: "Secrets" }[k]}</button>
          ))}
        </div>
        <input className="input" style={{ width: 260 }} placeholder="Search by id, name, CWE or language" value={q} onChange={(e) => setQ(e.target.value)} />
        <span className="muted">{shown.length} rules</span>
      </div>
      <div className="card">
        <table className="table">
          <thead><tr><th>Rule</th><th>Severity</th><th>Languages</th><th>Open</th><th>Policy</th><th /></tr></thead>
          <tbody>
            {shown.map((r) => (
              <tr key={r.id}>
                <td>
                  <div className="t-title">{r.name} {r.custom && <span className="chip chip--brand">custom</span>} {r.fix && <span className="chip chip--ok">autofix</span>}</div>
                  <div className="t-sub">{r.id}{r.cwe ? ` · ${r.cwe}` : ""}</div>
                </td>
                <td><SeverityBadge s={r.severity} /></td>
                <td className="t-sub">{r.languages.map((l) => (l === "*" ? "any" : l)).join(", ")}</td>
                <td>{r.findings ? <Link href={`/findings?q=${encodeURIComponent(r.id)}`}>{r.findings}</Link> : <span className="muted">0</span>}</td>
                <td>
                  <select className="select" style={{ width: 130, height: 32 }} value={r.mode} onChange={(e) => setMode(r, e.target.value as Mode)} title={MODES.find((m) => m.v === r.mode)?.help}>
                    {MODES.map((m) => <option key={m.v} value={m.v}>{m.label}</option>)}
                  </select>
                </td>
                <td className="row" style={{ justifyContent: "flex-end" }}>
                  <Link className="btn btn--sm" href={`/playground?rule=${encodeURIComponent(r.id)}`}>Try</Link>
                  {r.custom && <>
                    <button className="btn btn--sm" onClick={() => { setFormErr(null); setEditing({ draft: ruleToDraft(r), isNew: false }); }}>Edit</button>
                    <button className="btn btn--sm btn--danger" onClick={() => remove(r)}>Delete</button>
                  </>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {editing && (
        <div className="modal-bg" onClick={() => setEditing(null)}>
          <div className="card modal" onClick={(e) => e.stopPropagation()}>
            <div className="card__head"><h2>{editing.isNew ? "New custom rule" : `Edit ${editing.draft.id}`}</h2><button className="btn btn--ghost btn--sm" onClick={() => setEditing(null)}>Close</button></div>
            <div className="card__body" style={{ display: "grid", gap: 14 }}>
              {formErr && <div className="err">{formErr}</div>}
              <RuleForm draft={editing.draft} onChange={(draft) => setEditing({ ...editing, draft })} lockId={!editing.isNew} />
              <div className="row"><span className="muted">Tip: test patterns in the playground first.</span><div className="spacer" /><button className="btn btn--primary" onClick={save}>Save rule</button></div>
            </div>
          </div>
        </div>
      )}
      {toast.node}
    </AppShell>
  );
}
