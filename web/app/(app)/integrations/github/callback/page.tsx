"use client";

import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { api } from "@/lib/api";

// GitHub redirects here (the app's "Setup URL") after installation with
// ?installation_id=…&setup_action=install&state=…
export default function GitHubCallbackPage() {
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const once = useRef(false);
  useEffect(() => {
    if (once.current) return;
    once.current = true;
    const q = new URLSearchParams(window.location.search);
    const id = Number(q.get("installation_id"));
    const state = q.get("state") ?? "";
    if (q.get("setup_action") === "request") {
      setMsg({ ok: false, text: "Your GitHub organization owner needs to approve the installation. Once approved, connect again from Integrations." });
      return;
    }
    if (!id) {
      setMsg({ ok: false, text: "GitHub didn’t send an installation id. Start again from the Integrations page." });
      return;
    }
    api<{ account: string; repos: string[] }>("/integrations/github/link", { method: "POST", json: { installationId: id, state } })
      .then((r) => setMsg({ ok: true, text: `Connected ${r.account} (${r.repos?.length ?? 0} repositor${r.repos?.length === 1 ? "y" : "ies"}). New pull requests will be reviewed automatically.` }))
      .catch((e) => setMsg({ ok: false, text: (e as Error).message }));
  }, []);
  return (
    <div className="auth">
      <div className="card auth__card">
        <Link href="/" style={{ justifySelf: "center" }}><img src="/assets/logo.svg" alt="BugSentry" /></Link>
        <h1>{!msg ? "Connecting GitHub…" : msg.ok ? "GitHub connected ✓" : "Couldn’t connect GitHub"}</h1>
        {msg && (msg.ok ? <p className="center muted">{msg.text}</p> : <div className="err">{msg.text}</div>)}
        <Link className="btn btn--primary" href="/integrations">Back to Integrations</Link>
      </div>
    </div>
  );
}
