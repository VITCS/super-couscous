"use client";

import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { api } from "@/lib/api";
import { useQueryParam } from "@/lib/useQueryParam";

// GitHub redirects here (the app's "Setup URL") after installation with
// ?installation_id=…&setup_action=install&state=…
export default function GitHubCallbackPage() {
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const once = useRef(false);
  const { value: installation, ready } = useQueryParam("installation_id");
  const { value: state } = useQueryParam("state");
  const { value: setupAction } = useQueryParam("setup_action");
  const id = Number(installation);
  // problems we can tell from the URL alone
  const urlProblem = !ready ? null
    : setupAction === "request" ? "Your GitHub organization owner needs to approve the installation. Once approved, connect again from Integrations."
    : !id ? "GitHub didn’t send an installation id. Start again from the Integrations page."
    : null;

  useEffect(() => {
    if (!ready || urlProblem || once.current) return; // the state token is single-use
    once.current = true;
    api<{ account: string; repos: string[] }>("/integrations/github/link", { method: "POST", json: { installationId: id, state: state ?? "" } })
      .then((r) => setMsg({ ok: true, text: `Connected ${r.account} (${r.repos?.length ?? 0} repositor${r.repos?.length === 1 ? "y" : "ies"}). New pull requests will be reviewed automatically.` }))
      .catch((e) => setMsg({ ok: false, text: (e as Error).message }));
  }, [ready, urlProblem, id, state]);
  const shown = urlProblem ? { ok: false, text: urlProblem } : msg;
  return (
    <div className="auth">
      <div className="card auth__card">
        <Link href="/" style={{ justifySelf: "center" }}><img src="/assets/logo.svg" alt="BugSentry" /></Link>
        <h1>{!shown ? "Connecting GitHub…" : shown.ok ? "GitHub connected ✓" : "Couldn’t connect GitHub"}</h1>
        {shown && (shown.ok ? <p className="center muted">{shown.text}</p> : <div className="err">{shown.text}</div>)}
        <Link className="btn btn--primary" href="/integrations">Back to Integrations</Link>
      </div>
    </div>
  );
}
