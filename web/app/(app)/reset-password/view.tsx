"use client";

import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api";
import { useQueryParam } from "@/lib/useQueryParam";

export default function ResetView() {
  const { value: token } = useQueryParam("token");
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(false);

  async function submit(e: React.FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const d = new FormData(e.currentTarget);
    const password = String(d.get("password"));
    if (password !== String(d.get("confirm"))) return setErr("The passwords don’t match.");
    setBusy(true);
    setErr(null);
    try {
      await api("/auth/reset-password", { method: "POST", json: { token, password } });
      setDone(true);
    } catch (e2) {
      setErr((e2 as Error).message);
      setBusy(false);
    }
  }

  return (
    <div className="auth">
      <form className="card auth__card" onSubmit={submit}>
        <Link href="/" style={{ justifySelf: "center" }}><img src="/assets/logo.svg" alt="BugSentry" /></Link>
        {done ? (
          <>
            <h1>Password updated ✓</h1>
            <p className="center muted">You’re signed in. For safety, every other session was signed out.</p>
            <Link className="btn btn--primary" href="/dashboard">Go to BugSentry</Link>
          </>
        ) : (
          <>
            <h1>Choose a new password</h1>
            {err && <div className="err" role="alert">{err}{/expired|used|valid/.test(err) && <> <Link href="/forgot-password">Request a new link</Link>.</>}</div>}
            <label className="field">New password <small>At least 8 characters</small><input className="input" type="password" name="password" minLength={8} autoComplete="new-password" required /></label>
            <label className="field">Confirm new password<input className="input" type="password" name="confirm" minLength={8} autoComplete="new-password" required /></label>
            <button className="btn btn--primary" disabled={busy}>{busy ? "Saving…" : "Set new password"}</button>
          </>
        )}
      </form>
    </div>
  );
}
