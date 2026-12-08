"use client";

import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { api } from "@/lib/api";
import { useQueryParam } from "@/lib/useQueryParam";

export default function VerifyView() {
  const { value: token, ready } = useQueryParam("token");
  const [state, setState] = useState<{ ok: boolean; msg: string } | null>(null);
  const once = useRef(false);

  useEffect(() => {
    if (!ready || !token || once.current) return; // the link is single-use; don't double-submit in dev strict mode
    once.current = true;
    api<{ email: string }>("/auth/verify-email", { method: "POST", json: { token } })
      .then((r) => setState({ ok: true, msg: `${r.email} is verified.` }))
      .catch((e) => setState({ ok: false, msg: (e as Error).message }));
  }, [token, ready]);

  const result = ready && !token ? { ok: false, msg: "This verification link is incomplete." } : state;

  return (
    <div className="auth">
      <div className="card auth__card">
        <Link href="/" style={{ justifySelf: "center" }}><img src="/assets/logo.svg" alt="BugSentry" /></Link>
        {!result && <p className="center muted">Verifying your email…</p>}
        {result?.ok && (<>
          <h1>Email verified ✓</h1>
          <p className="center muted">{result.msg} You now have full access.</p>
          <Link className="btn btn--primary" href="/dashboard">Go to BugSentry</Link>
        </>)}
        {result && !result.ok && (<>
          <h1>Couldn’t verify</h1>
          <div className="err">{result.msg}</div>
          <p className="center muted">Sign in and use <b>Resend link</b> in the yellow banner to get a new one.</p>
          <Link className="btn" href="/dashboard">Go to BugSentry</Link>
        </>)}
      </div>
    </div>
  );
}
