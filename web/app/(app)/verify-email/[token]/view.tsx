"use client";

import Link from "next/link";
import { useParams } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { api } from "@/lib/api";

export default function VerifyView() {
  const { token } = useParams<{ token: string }>();
  const [state, setState] = useState<{ ok: boolean; msg: string } | null>(null);
  const once = useRef(false);

  useEffect(() => {
    if (once.current) return; // the link is single-use; don't double-submit in dev strict mode
    once.current = true;
    api<{ email: string }>("/auth/verify-email", { method: "POST", json: { token } })
      .then((r) => setState({ ok: true, msg: `${r.email} is verified.` }))
      .catch((e) => setState({ ok: false, msg: (e as Error).message }));
  }, [token]);

  return (
    <div className="auth">
      <div className="card auth__card">
        <Link href="/" style={{ justifySelf: "center" }}><img src="/assets/logo.svg" alt="BugSentry" /></Link>
        {!state && <p className="center muted">Verifying your email…</p>}
        {state?.ok && (<>
          <h1>Email verified ✓</h1>
          <p className="center muted">{state.msg} You now have full access.</p>
          <Link className="btn btn--primary" href="/dashboard">Go to BugSentry</Link>
        </>)}
        {state && !state.ok && (<>
          <h1>Couldn’t verify</h1>
          <div className="err">{state.msg}</div>
          <p className="center muted">Sign in and use <b>Resend link</b> in the yellow banner to get a new one.</p>
          <Link className="btn" href="/dashboard">Go to BugSentry</Link>
        </>)}
      </div>
    </div>
  );
}
