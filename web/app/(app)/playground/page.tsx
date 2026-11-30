"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import AppShell, { useToast } from "@/components/AppShell";
import { Diff } from "@/components/FindingsBrowser";
import RuleForm, { draftToRule, ruleToDraft, type RuleDraft } from "@/components/RuleForm";
import { api, type Fix, type Rule } from "@/lib/api";

interface Match {
  line: number;
  column: number;
  endLine: number;
  text: string;
  message: string;
  fix?: Fix;
}

const START: { draft: RuleDraft; lang: string; code: string } = {
  lang: "python",
  draft: {
    id: "unsafe-yaml-load",
    name: "Unsafe YAML load",
    message: "yaml.load can construct arbitrary objects. Use yaml.safe_load.",
    severity: "high",
    languages: ["python"],
    patterns: "yaml.load($X)",
    patternNot: "",
    patternRegex: "",
    fix: "yaml.safe_load($X)",
    cwe: "CWE-502",
    category: "code",
  },
  code: `import yaml

def read_config(path):
    with open(path) as f:
        cfg = yaml.load(f)          # flagged
    safe = yaml.safe_load(f)        # fine
    return cfg
`,
};

const SAMPLE_CODE: Record<string, string> = {
  python: START.code,
  javascript: `const express = require("express");
const app = express();

app.get("/hello", (req, res) => {
  res.send(req.query.name);
});

el.innerHTML = user.bio;
const q = await db.query(\`SELECT * FROM users WHERE id = \${req.params.id}\`);
`,
  go: `package main

func get(db *sql.DB, id string) {
	db.Query(fmt.Sprintf("SELECT * FROM t WHERE id = '%s'", id))
	_ = &tls.Config{InsecureSkipVerify: true}
}
`,
  java: `Statement st = conn.createStatement();
ResultSet rs = st.executeQuery("SELECT * FROM users WHERE name = '" + name + "'");
`,
};

export default function PlaygroundPage() {
  const toast = useToast();
  const [draft, setDraft] = useState<RuleDraft>(START.draft);
  const [lang, setLang] = useState(START.lang);
  const [code, setCode] = useState(START.code);
  const [view, setView] = useState<"structure" | "json">("structure");
  const [matches, setMatches] = useState<Match[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [ms, setMs] = useState<number | null>(null);
  const [registry, setRegistry] = useState<Rule[]>([]);
  const [loggedIn, setLoggedIn] = useState(false);

  const run = useCallback(async (d = draft, c = code, l = lang) => {
    setError(null);
    try {
      const r = await api<{ matches: Match[]; error?: string; durationMs: number }>("/playground/run", {
        method: "POST",
        json: { rule: { ...draftToRule(d), languages: [l] }, code: c, language: l },
      });
      if (r.error) {
        setError(r.error);
        setMatches(null);
      } else {
        setMatches(r.matches);
        setMs(r.durationMs);
      }
    } catch (e) {
      setError((e as Error).message);
    }
  }, [draft, code, lang]);

  useEffect(() => {
    fetch("/api/me").then((r) => setLoggedIn(r.ok)).catch(() => {});
    api<Rule[]>("/registry").then((rules) => {
      setRegistry(rules);
      const want = new URLSearchParams(window.location.search).get("rule");
      const r = rules.find((x) => x.id === want);
      if (r) loadRule(r);
      else run();
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  function loadRule(r: Rule) {
    const l = r.languages[0] === "*" ? "javascript" : r.languages[0];
    const d = ruleToDraft(r);
    const c = SAMPLE_CODE[l === "typescript" ? "javascript" : l] ?? code;
    setDraft(d);
    setLang(l);
    setCode(c);
    run(d, c, l);
  }

  async function saveRule() {
    try {
      await api("/rules", { method: "POST", json: { ...draftToRule(draft), languages: draft.languages.length ? draft.languages : [lang] } });
      toast.show("Saved to your organization’s rules");
    } catch (e) {
      toast.show((e as Error).message);
    }
  }

  const hitLines = useMemo(() => {
    const s = new Set<number>();
    matches?.forEach((m) => { for (let i = m.line; i <= m.endLine; i++) s.add(i); });
    return s;
  }, [matches]);
  const lineCount = code.split("\n").length;

  return (
    <AppShell
      publicPage
      title="Rule playground"
      subtitle="Write a pattern, run it against test code, and preview the autofix. Ctrl/⌘ + Enter runs."
      actions={<>
        <select className="select" style={{ width: 260 }} value="" onChange={(e) => { const r = registry.find((x) => x.id === e.target.value); if (r) loadRule(r); }} aria-label="Load a rule">
          <option value="">Load a rule from the registry…</option>
          {registry.filter((r) => r.category === "code").map((r) => <option key={r.id} value={r.id}>{r.id}</option>)}
        </select>
        {loggedIn && <button className="btn" onClick={saveRule}>Save as custom rule</button>}
        <button className="btn btn--primary" onClick={() => run()}>Run</button>
      </>}
    >
      <div className="pg" onKeyDown={(e) => { if ((e.metaKey || e.ctrlKey) && e.key === "Enter") { e.preventDefault(); run(); } }}>
        <div className="card">
          <div className="tabs">
            <button className={view === "structure" ? "is-active" : ""} onClick={() => setView("structure")}>Structure</button>
            <button className={view === "json" ? "is-active" : ""} onClick={() => setView("json")}>JSON</button>
          </div>
          <div className="card__body">
            {view === "structure" ? (
              <RuleForm draft={draft} onChange={setDraft} compact />
            ) : (
              <pre className="diff" style={{ margin: 0 }}>{JSON.stringify(draftToRule(draft), null, 2)}</pre>
            )}
          </div>
        </div>
        <div style={{ display: "grid", gap: 16 }}>
          <div className="card">
            <div className="card__head">
              <h2>Test code</h2>
              <select className="select" style={{ width: 150, height: 32 }} value={lang} onChange={(e) => { setLang(e.target.value); }} aria-label="Language">
                {["python", "javascript", "typescript", "go", "java", "ruby", "php"].map((l) => <option key={l}>{l}</option>)}
              </select>
            </div>
            <div className="card__body">
              <div className="editor">
                <div className="editor__lines" aria-hidden="true">
                  {Array.from({ length: lineCount }, (_, i) => <div key={i} className={hitLines.has(i + 1) ? "is-hit" : ""}>{i + 1}</div>)}
                </div>
                <textarea value={code} onChange={(e) => setCode(e.target.value)} spellCheck={false} rows={Math.max(16, lineCount + 2)} aria-label="Test code" />
              </div>
            </div>
          </div>
          <div className="card">
            <div className="card__head">
              <h2>{error ? "Rule error" : matches ? `${matches.length} match${matches.length === 1 ? "" : "es"}` : "Results"}</h2>
              {ms !== null && !error && <span className="muted">ran in {ms}ms</span>}
            </div>
            <div className="card__body" style={{ display: "grid", gap: 10 }}>
              {error && <div className="err mono">{error}</div>}
              {matches?.length === 0 && !error && <p className="muted" style={{ margin: 0 }}>No matches. Adjust the pattern or the test code.</p>}
              {matches?.map((m, i) => (
                <div key={i} className="match">
                  <div className="row"><span className="chip chip--brand">Line {m.line}{m.endLine > m.line ? `–${m.endLine}` : ""}</span><code>{m.text}</code></div>
                  <div className="muted">{m.message}</div>
                  {m.fix && <Diff text={m.fix.diff} />}
                </div>
              ))}
            </div>
          </div>
        </div>
      </div>
      {toast.node}
    </AppShell>
  );
}
