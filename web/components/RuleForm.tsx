"use client";

import type { Rule, Severity } from "@/lib/api";

export const LANGS = ["python", "javascript", "typescript", "go", "java", "ruby", "php", "*"];

export interface RuleDraft {
  id: string;
  name: string;
  message: string;
  severity: Severity;
  languages: string[];
  patterns: string;
  patternNot: string;
  patternRegex: string;
  fix: string;
  cwe: string;
  category: "code" | "secrets";
}

export const emptyDraft: RuleDraft = {
  id: "my-rule",
  name: "",
  message: "BugSentry found a match",
  severity: "medium",
  languages: ["python"],
  patterns: "",
  patternNot: "",
  patternRegex: "",
  fix: "",
  cwe: "",
  category: "code",
};

const lines = (s: string) => s.split("\n").map((l) => l.trim()).filter(Boolean);

export function draftToRule(d: RuleDraft): Partial<Rule> {
  const r: Partial<Rule> = {
    id: d.id.trim(),
    name: d.name.trim() || d.id.trim(),
    message: d.message,
    severity: d.severity,
    languages: d.languages,
    category: d.category,
  };
  if (lines(d.patterns).length) r.patterns = lines(d.patterns);
  if (lines(d.patternNot).length) r.patternNot = lines(d.patternNot);
  if (d.patternRegex.trim()) r.patternRegex = d.patternRegex.trim();
  if (d.fix.trim()) r.fix = d.fix.trim();
  if (d.cwe.trim()) r.cwe = d.cwe.trim();
  return r;
}

export function ruleToDraft(r: Rule): RuleDraft {
  return {
    id: r.id,
    name: r.name,
    message: r.message,
    severity: r.severity,
    languages: r.languages,
    patterns: (r.patterns ?? []).join("\n"),
    patternNot: (r.patternNot ?? []).join("\n"),
    patternRegex: r.patternRegex ?? "",
    fix: r.fix ?? "",
    cwe: r.cwe ?? "",
    category: r.category,
  };
}

export default function RuleForm({ draft, onChange, lockId = false, compact = false }: { draft: RuleDraft; onChange: (d: RuleDraft) => void; lockId?: boolean; compact?: boolean }) {
  const set = <K extends keyof RuleDraft>(k: K, v: RuleDraft[K]) => onChange({ ...draft, [k]: v });
  const toggleLang = (l: string) => set("languages", draft.languages.includes(l) ? draft.languages.filter((x) => x !== l) : [...draft.languages, l]);
  return (
    <div style={{ display: "grid", gap: 12 }}>
      <div className="grid2">
        <label className="field">Rule ID<input className="input mono" value={draft.id} onChange={(e) => set("id", e.target.value)} disabled={lockId} /></label>
        <label className="field">Severity
          <select className="select" value={draft.severity} onChange={(e) => set("severity", e.target.value as Severity)}>
            <option value="critical">Critical</option><option value="high">High</option><option value="medium">Medium</option><option value="low">Low</option>
          </select>
        </label>
      </div>
      {!compact && <label className="field">Name<input className="input" value={draft.name} onChange={(e) => set("name", e.target.value)} placeholder="Short title shown on findings" /></label>}
      <div className="field">Languages
        <div className="row" style={{ gap: 6 }}>
          {LANGS.map((l) => (
            <button key={l} type="button" className={`chip ${draft.languages.includes(l) ? "chip--brand" : ""}`} style={{ border: 0, cursor: "pointer" }} onClick={() => toggleLang(l)}>
              {l === "*" ? "any file" : l}
            </button>
          ))}
        </div>
      </div>
      <label className="field">Patterns <small>One per line; any match fires. Use $VAR to capture an expression and ... for “anything”.</small>
        <textarea className="textarea" rows={3} value={draft.patterns} onChange={(e) => set("patterns", e.target.value)} placeholder="yaml.load($X)" spellCheck={false} />
      </label>
      <label className="field">Pattern not <small>A match is dropped when one of these describes all of it. In patterns, <code>{`"..."`}</code> means one string literal.</small>
        <textarea className="textarea" rows={2} value={draft.patternNot} onChange={(e) => set("patternNot", e.target.value)} placeholder={'yaml.load("...")'} spellCheck={false} />
      </label>
      <label className="field">Regex <small>Optional raw regular expression (RE2 syntax).</small>
        <input className="input mono" value={draft.patternRegex} onChange={(e) => set("patternRegex", e.target.value)} placeholder="(?i)password\s*=" spellCheck={false} />
      </label>
      <label className="field">Message<textarea className="textarea" rows={2} value={draft.message} onChange={(e) => set("message", e.target.value)} style={{ fontFamily: "inherit" }} /></label>
      <div className="grid2">
        <label className="field">Autofix <small>Replacement; may use $VARs</small><input className="input mono" value={draft.fix} onChange={(e) => set("fix", e.target.value)} placeholder="yaml.safe_load($X)" spellCheck={false} /></label>
        <label className="field">CWE<input className="input" value={draft.cwe} onChange={(e) => set("cwe", e.target.value)} placeholder="CWE-502" /></label>
      </div>
    </div>
  );
}
