"use client";

import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api";

export default function ForgotPasswordPage() {
  const [done, setDone] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  async function submit(e: React.FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setBusy(true);
    setErr(null);
    try {
      const email = String(new FormData(e.currentTarget).get("email"));
      const r = await api<{ message: string }>("/auth/forgot-password", { method: "POST", json: { email } });
      setDone(r.message);
    } catch (e2) {
      setErr((e2 as Error).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="auth">
      <form className="card auth__card" onSubmit={submit}>
        <Link href="/" style={{ justifySelf: "center" }}><img src="/assets/logo.svg" alt="BugSentry" /></Link>
        <h1>Reset your password</h1>
        {done ? (
          <>
            <p className="center">{done}</p>
            <p className="center muted">The link works once and expires in 1 hour. Check your spam folder if it doesn’t arrive.</p>
          </>
        ) : (
          <>
            <p className="center muted">Enter your account email and we’ll send you a link to choose a new password.</p>
            {err && <div className="err" role="alert">{err}</div>}
            <label className="field">Email<input className="input" type="email" name="email" autoComplete="email" required /></label>
            <button className="btn btn--primary" disabled={busy}>{busy ? "Sending…" : "Send reset link"}</button>
          </>
        )}
        <p className="center muted"><Link href="/login">Back to sign in</Link></p>
      </form>
    </div>
  );
}
