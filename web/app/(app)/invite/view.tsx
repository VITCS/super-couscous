"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { api } from "@/lib/api";
import { useQueryParam } from "@/lib/useQueryParam";

interface InviteInfo { orgName: string; email: string; role: string; invitedBy: string; state: "pending" | "accepted" | "revoked" | "expired"; expiresAt: string; accountExists: boolean }

export default function InviteView() {
  const { value: tokenParam, ready } = useQueryParam("token");
  const token = tokenParam ?? "";
  const [info, setInfo] = useState<InviteInfo | null>(null);
  const [me, setMe] = useState<{ email: string } | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!ready) return;
    if (!token) {
      setErr("This invite link is incomplete.");
      return;
    }
    api<InviteInfo>(`/invites/${token}`).then(setInfo).catch((e) => setErr(e.message));
    fetch("/api/me").then((r) => (r.ok ? r.json() : null)).then(setMe).catch(() => {});
  }, [token, ready]);

  async function accept(body?: Record<string, string>) {
    setBusy(true);
    setErr(null);
    try {
      await api(`/invites/${token}/accept`, { method: "POST", json: body ?? {} });
      window.location.href = "/projects";
    } catch (e) {
      setErr((e as Error).message);
      setBusy(false);
    }
  }

  async function signOutAndSignIn() {
    await fetch("/api/auth/logout", { method: "POST" });
    window.location.href = `/login?next=${encodeURIComponent(`/invite?token=${token}`)}`;
  }

  const here = `/invite?token=${token}`;
  const signedInAsInvitee = me && info && me.email.toLowerCase() === info.email.toLowerCase();

  return (
    <div className="auth">
      <div className="card auth__card">
        <Link href="/" style={{ justifySelf: "center" }}><img src="/assets/logo.svg" alt="BugSentry" /></Link>
        {!info && !err && <p className="center muted">Loading invite…</p>}
        {!info && err && <><h1>Invite not found</h1><p className="center muted">{err}</p></>}
        {info && (
          <>
            <h1>Join {info.orgName}</h1>
            <p className="center muted">{info.invitedBy} invited <b>{info.email}</b> to join as {info.role === "admin" ? "an admin" : "a member"}.</p>
            {err && <div className="err" role="alert">{err}</div>}
            {info.state !== "pending" ? (
              <div className="err">This invite has {info.state === "expired" ? "expired" : info.state === "revoked" ? "been revoked" : "already been used"}. Ask {info.invitedBy} for a new one.</div>
            ) : signedInAsInvitee ? (
              <>
                <p className="center" style={{ margin: 0 }}>You’re signed in as {me!.email}. Joining moves you to this team’s workspace.</p>
                <button className="btn btn--primary" disabled={busy} onClick={() => accept()}>{busy ? "Joining…" : `Join ${info.orgName}`}</button>
              </>
            ) : me ? (
              <>
                <p className="center" style={{ margin: 0 }}>You’re signed in as {me.email}, but this invite is for {info.email}.</p>
                <button className="btn" onClick={signOutAndSignIn}>Sign in as {info.email}</button>
              </>
            ) : info.accountExists ? (
              <Link className="btn btn--primary" href={`/login?next=${encodeURIComponent(here)}`}>Sign in as {info.email} to accept</Link>
            ) : (
              <form style={{ display: "grid", gap: 12 }} onSubmit={(e) => { e.preventDefault(); const d = Object.fromEntries(new FormData(e.currentTarget)) as Record<string, string>; accept(d); }}>
                <label className="field">Email<input className="input" value={info.email} disabled /></label>
                <label className="field">Your name<input className="input" name="name" autoComplete="name" required /></label>
                <label className="field">Password <small>At least 8 characters</small><input className="input" type="password" name="password" minLength={8} autoComplete="new-password" required /></label>
                <button className="btn btn--primary" disabled={busy}>{busy ? "Joining…" : "Create account and join"}</button>
              </form>
            )}
          </>
        )}
      </div>
    </div>
  );
}
