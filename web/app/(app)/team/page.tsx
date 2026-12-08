"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import AppShell, { useToast } from "@/components/AppShell";
import { api, hardNavigate, timeAgo } from "@/lib/api";

interface Member { id: string; email: string; name: string; role: "owner" | "admin" | "member"; lastLoginAt?: string; createdAt: string }
interface PendingInvite { id: string; email: string; role: string; invitedBy: string; createdAt: string; expiresAt: string; emailSent: boolean }
interface TeamResponse {
  members: Member[];
  invites: PendingInvite[];
  plan: string;
  seats: { members: number; pending: number; limit: number };
  canManage: boolean;
  emailEnabled: boolean;
}

export default function TeamPage() {
  const toast = useToast();
  const [t, setT] = useState<TeamResponse | null>(null);
  const [me, setMe] = useState<{ id: string; role: string } | null>(null);
  const [email, setEmail] = useState("");
  const [role, setRole] = useState("member");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [lastLink, setLastLink] = useState<{ email: string; link: string; emailSent: boolean } | null>(null);

  const load = () => api<TeamResponse>("/team").then(setT).catch((e) => setErr(e.message));
  useEffect(() => {
    load();
    api<{ id: string; role: string }>("/me").then(setMe);
  }, []);

  async function invite(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setErr(null);
    try {
      const r = await api<{ email: string; link: string; emailSent: boolean }>("/team/invites", { method: "POST", json: { email, role } });
      setLastLink(r);
      setEmail("");
      toast.show(r.emailSent ? `Invite emailed to ${r.email}` : "Invite created. Copy the link below and send it.");
      load();
    } catch (e2) {
      setErr((e2 as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function act(fn: () => Promise<unknown>, msg: string) {
    setErr(null);
    try {
      await fn();
      toast.show(msg);
      load();
    } catch (e) {
      setErr((e as Error).message);
    }
  }

  async function resend(i: PendingInvite) {
    try {
      const r = await api<{ link: string; emailSent: boolean }>(`/team/invites/${i.id}/resend`, { method: "POST" });
      setLastLink({ email: i.email, ...r });
      toast.show(r.emailSent ? `Invite re-sent to ${i.email}` : "New link created; the old one no longer works.");
      load();
    } catch (e) {
      setErr((e as Error).message);
    }
  }

  async function copy(text: string) {
    await navigator.clipboard.writeText(text).catch(() => {});
    toast.show("Link copied");
  }

  const seats = t?.seats;
  const full = seats && seats.limit >= 0 && seats.members + seats.pending >= seats.limit;
  const isOwner = me?.role === "owner";
  const soleOwner = isOwner && (t?.members.filter((m) => m.role === "owner").length ?? 0) <= 1;

  return (
    <AppShell title="Team" subtitle="Everyone in your organization shares projects, findings, rules and policies">
      {err && <div className="err">{err}</div>}
      {t && seats && (
        <div className="grid2">
          <div className="card">
            <div className="card__head"><h2>Seats</h2><span className="chip" style={{ textTransform: "capitalize" }}>{t.plan} plan</span></div>
            <div className="card__body" style={{ display: "grid", gap: 10 }}>
              <div className="row"><b style={{ fontSize: 24 }}>{seats.members + seats.pending}</b><span className="muted">of {seats.limit < 0 ? "unlimited" : seats.limit} seats used ({seats.members} member{seats.members === 1 ? "" : "s"}, {seats.pending} pending)</span></div>
              {seats.limit >= 0 && (
                <div className="bar__track"><div className="bar__fill" style={{ width: `${Math.min(100, ((seats.members + seats.pending) / Math.max(1, seats.limit)) * 100)}%`, background: full ? "var(--critical)" : "var(--brand)" }} /></div>
              )}
              {full && t.canManage && (
                <p style={{ margin: 0 }}>All seats are taken. {t.plan === "free" ? <Link href="/billing">Upgrade to Team</Link> : <Link href="/billing">Add seats on Billing</Link>} to invite more people.</p>
              )}
            </div>
          </div>
          <div className="card">
            <div className="card__head"><h2>Invite people</h2>{!t.emailEnabled && <span className="muted">Email not configured: share the link</span>}</div>
            <div className="card__body">
              {t.canManage ? (
                <form onSubmit={invite} style={{ display: "grid", gap: 10 }}>
                  <div className="row" style={{ flexWrap: "nowrap" }}>
                    <input className="input" type="email" placeholder="teammate@company.com" value={email} onChange={(e) => setEmail(e.target.value)} required aria-label="Email to invite" />
                    <select className="select" style={{ width: 130 }} value={role} onChange={(e) => setRole(e.target.value)} aria-label="Role">
                      <option value="member">Member</option>
                      {isOwner && <option value="admin">Admin</option>}
                    </select>
                    <button className="btn btn--primary" disabled={busy || !!full}>Send invite</button>
                  </div>
                  <p className="muted" style={{ margin: 0 }}>Members scan, triage and write rules. Admins also manage people and billing. Links expire after 7 days.</p>
                </form>
              ) : (
                <p className="muted" style={{ margin: 0 }}>Only owners and admins can invite people.</p>
              )}
              {lastLink && (
                <div style={{ display: "grid", gap: 6, marginTop: 12 }}>
                  <span className="muted">Invite link for {lastLink.email}{lastLink.emailSent ? " (also emailed)" : ""}:</span>
                  <div className="row" style={{ flexWrap: "nowrap" }}><div className="token" style={{ flex: 1 }}>{lastLink.link}</div><button className="btn btn--sm" onClick={() => copy(lastLink.link)}>Copy</button></div>
                </div>
              )}
            </div>
          </div>
        </div>
      )}

      <div className="card">
        <div className="card__head"><h2>Members ({t?.members.length ?? 0})</h2></div>
        <table className="table">
          <thead><tr><th>Person</th><th>Role</th><th>Last active</th><th>Joined</th><th /></tr></thead>
          <tbody>
            {t?.members.map((m) => {
              const self = m.id === me?.id;
              return (
                <tr key={m.id}>
                  <td><div className="t-title">{m.name} {self && <span className="chip">you</span>}</div><div className="t-sub">{m.email}</div></td>
                  <td>
                    {t.canManage && !self && (isOwner || m.role === "member") ? (
                      <select className="select" style={{ width: 120, height: 32 }} value={m.role} onChange={(e) => act(() => api(`/team/members/${m.id}`, { method: "PUT", json: { role: e.target.value } }), `${m.name} is now ${e.target.value === "admin" ? "an admin" : `a ${e.target.value}`}`)}>
                        <option value="member">Member</option>
                        {isOwner && <option value="admin">Admin</option>}
                        {isOwner && <option value="owner">Owner</option>}
                      </select>
                    ) : (
                      <span className={`chip ${m.role === "owner" ? "chip--brand" : ""}`} style={{ textTransform: "capitalize" }}>{m.role}</span>
                    )}
                  </td>
                  <td className="muted">{timeAgo(m.lastLoginAt)}</td>
                  <td className="muted">{new Date(m.createdAt).toLocaleDateString()}</td>
                  <td style={{ textAlign: "right" }}>
                    {self && soleOwner ? (
                      <span className="muted" title="Make someone else an owner before leaving">Only owner</span>
                    ) : self ? (
                      <button className="btn btn--sm btn--danger" onClick={() => window.confirm("Leave this team? You'll move to your own new Free workspace and lose access to this team's projects.") && act(() => api(`/team/members/${m.id}`, { method: "DELETE" }).then(() => hardNavigate("/projects")), "You left the team")}>Leave</button>
                    ) : t.canManage && (isOwner || m.role === "member") ? (
                      <button className="btn btn--sm btn--danger" onClick={() => window.confirm(`Remove ${m.name}? They keep their account but lose access to this team.`) && act(() => api(`/team/members/${m.id}`, { method: "DELETE" }), `${m.name} removed`)}>Remove</button>
                    ) : null}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>

      {t && t.invites.length > 0 && (
        <div className="card">
          <div className="card__head"><h2>Pending invites ({t.invites.length})</h2><span className="muted">Pending invites hold a seat until they expire</span></div>
          <table className="table">
            <thead><tr><th>Email</th><th>Role</th><th>Invited by</th><th>Expires</th><th /></tr></thead>
            <tbody>
              {t.invites.map((i) => (
                <tr key={i.id}>
                  <td>{i.email} {i.emailSent && <span className="chip chip--ok">emailed</span>}</td>
                  <td style={{ textTransform: "capitalize" }}>{i.role}</td>
                  <td>{i.invitedBy}</td>
                  <td className="muted">{new Date(i.expiresAt).toLocaleDateString()}</td>
                  <td className="row" style={{ justifyContent: "flex-end" }}>
                    {t.canManage && <>
                      <button className="btn btn--sm" onClick={() => resend(i)}>{t.emailEnabled ? "Resend" : "New link"}</button>
                      <button className="btn btn--sm btn--danger" onClick={() => act(() => api(`/team/invites/${i.id}`, { method: "DELETE" }), "Invite revoked")}>Revoke</button>
                    </>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {toast.node}
    </AppShell>
  );
}
