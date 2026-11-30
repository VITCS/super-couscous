"use client";

import Link from "next/link";
import { useState } from "react";
import { api } from "@/lib/api";

export default function AuthForm({ mode }: { mode: "login" | "signup" }) {
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const signup = mode === "signup";

  async function onSubmit(e: React.FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    const data = Object.fromEntries(new FormData(e.currentTarget)) as Record<string, string>;
    try {
      await api(`/auth/${mode}`, { method: "POST", json: data });
      const next = new URLSearchParams(window.location.search).get("next");
      // only allow same-site relative redirects
      window.location.href = next && next.startsWith("/") && !next.startsWith("//") ? next : signup ? "/projects?welcome=1" : "/dashboard";
    } catch (err) {
      setError((err as Error).message);
      setBusy(false);
    }
  }

  return (
    <div className="auth">
      <form className="card auth__card" onSubmit={onSubmit}>
        <Link href="/" style={{ justifySelf: "center" }}><img src="/assets/logo.svg" alt="BugSentry" /></Link>
        <h1>{signup ? "Start catching bugs for free" : "Welcome back"}</h1>
        {error && <div className="err" role="alert">{error}</div>}
        {signup && (
          <div className="grid2">
            <label className="field">Your name<input className="input" name="name" autoComplete="name" required /></label>
            <label className="field">Team name<input className="input" name="org" placeholder="Acme Inc." /></label>
          </div>
        )}
        <label className="field">Work email<input className="input" type="email" name="email" autoComplete="email" required /></label>
        <label className="field">
          <span className="row" style={{ justifyContent: "space-between" }}>
            <span>Password {signup && <small>At least 8 characters</small>}</span>
            {!signup && <Link href="/forgot-password" style={{ fontWeight: 400, fontSize: 13 }}>Forgot password?</Link>}
          </span>
          <input className="input" type="password" name="password" minLength={signup ? 8 : undefined} autoComplete={signup ? "new-password" : "current-password"} required />
        </label>
        <button className="btn btn--primary" disabled={busy} type="submit">{busy ? "Please wait…" : signup ? "Create account" : "Sign in"}</button>
        <p className="center muted">
          {signup ? <>Already have an account? <Link href="/login">Sign in</Link></> : <>New to BugSentry? <Link href="/signup">Create an account</Link></>}
        </p>
        <p className="center muted" style={{ fontSize: 12 }}>
          Just exploring? Try the <Link href="/playground">rule playground</Link> — no account needed.
        </p>
      </form>
    </div>
  );
}
