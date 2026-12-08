"use client";

import { Fragment, useCallback, useEffect, useState } from "react";
import AppShell, { useToast, useUser } from "@/components/AppShell";
import { api, money, timeAgo, type Invoice, type Subscription } from "@/lib/api";

interface Overview {
  users: number;
  activeUsers30d: number;
  orgs: number;
  projects: number;
  byPlan: Record<string, number>;
  byStatus: Record<string, number>;
  mrrCents: number;
  revenueThisMonthCents: number;
  usageThisMonth: Record<string, number>;
  linesScannedThisMonth: number;
  leads: Record<string, number>;
  openFindings: number;
}
interface OrgRow { id: string; name: string; createdAt: string; subscription: Subscription; members: string[]; projects: number; scansThisPeriod: number; scanLimit: number; openFindings: number; mrrCents: number }
interface UserRow { id: string; email: string; name: string; orgName: string; isAdmin: boolean; hasApiToken: boolean; loginCount: number; lastLoginAt?: string; createdAt: string }
interface Lead { id: string; kind: string; email: string; fields?: Record<string, string>; createdAt: string }
interface UsageRow { id: string; orgName: string; kind: string; trigger?: string; files?: number; lines?: number; at: string }

type Tab = "orgs" | "users" | "usage" | "invoices" | "leads";

function OrgEditor({ org, onSaved }: { org: OrgRow; onSaved: (m: string) => void }) {
  const [plan, setPlan] = useState(org.subscription.plan);
  const [seats, setSeats] = useState(org.subscription.seats);
  const [status, setStatus] = useState(org.subscription.status);
  const [err, setErr] = useState<string | null>(null);
  async function save(extra: Record<string, unknown> = {}, msg = "Subscription updated") {
    setErr(null);
    try {
      await api(`/admin/orgs/${org.id}/subscription`, { method: "PUT", json: { plan, seats, status, ...extra } });
      onSaved(msg);
    } catch (e) {
      setErr((e as Error).message);
    }
  }
  return (
    <div className="card__body" style={{ display: "grid", gap: 12, background: "#fbfbfe", borderTop: "1px solid var(--line-2)" }}>
      {err && <div className="err">{err}</div>}
      <div className="row">
        <label className="field">Plan<select className="select" value={plan} onChange={(e) => setPlan(e.target.value)}><option value="free">Free</option><option value="team">Team</option><option value="enterprise">Enterprise</option></select></label>
        <label className="field">Seats<input className="input" type="number" min={1} value={seats} onChange={(e) => setSeats(Math.max(1, Number(e.target.value) || 1))} style={{ width: 100 }} /></label>
        <label className="field">Status<select className="select" value={status} onChange={(e) => setStatus(e.target.value as Subscription["status"])}><option>active</option><option>trialing</option><option>past_due</option><option>canceled</option></select></label>
        <button className="btn btn--primary" style={{ alignSelf: "end" }} onClick={() => save()}>Save</button>
        <button className="btn" style={{ alignSelf: "end" }} title="Ends the current billing period now so you can test renewal, trial conversion and scheduled cancellation" onClick={() => save({ endPeriodNow: true }, "Period ended and rolled over")}>End period now</button>
      </div>
      <div className="muted">Members: {org.members.join(", ") || "—"} · Period {new Date(org.subscription.currentPeriodStart).toLocaleDateString()} – {new Date(org.subscription.currentPeriodEnd).toLocaleDateString()}{org.subscription.cancelAtPeriodEnd ? " · cancels at period end" : ""}</div>
    </div>
  );
}

export default function AdminPage() {
  const user = useUserSafe();
  const toast = useToast();
  const [ov, setOv] = useState<Overview | null>(null);
  const [tab, setTab] = useState<Tab>("orgs");
  const [orgs, setOrgs] = useState<OrgRow[]>([]);
  const [users, setUsers] = useState<UserRow[]>([]);
  const [usage, setUsage] = useState<UsageRow[]>([]);
  const [invoices, setInvoices] = useState<Invoice[]>([]);
  const [leads, setLeads] = useState<Lead[]>([]);
  const [open, setOpen] = useState<string | null>(null);
  const [q, setQ] = useState("");
  const [err, setErr] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const [o, a, u, us, inv, l] = await Promise.all([
        api<Overview>("/admin/overview"),
        api<OrgRow[]>(`/admin/orgs?q=${encodeURIComponent(q)}`),
        api<UserRow[]>("/admin/users"),
        api<UsageRow[]>("/admin/usage"),
        api<Invoice[]>("/admin/invoices"),
        api<Lead[]>("/admin/leads"),
      ]);
      setOv(o); setOrgs(a); setUsers(u); setUsage(us); setInvoices(inv); setLeads(l);
    } catch (e) {
      setErr((e as Error).message);
    }
  }, [q]);
  // eslint-disable-next-line react-hooks/set-state-in-effect -- fetch on mount; state is set when the request resolves
  useEffect(() => { load(); }, [load]);

  return (
    <AppShell title="Admin console" subtitle="Platform-wide customers, subscriptions, usage and leads">
      {user && !user.isAdmin && <div className="err">Your account isn’t a platform admin. Add your email to BUGSENTRY_ADMIN_EMAILS and sign in again.</div>}
      {err && <div className="err">{err}</div>}
      {ov && (
        <div className="stats">
          <div className="card stat"><b>{money(ov.mrrCents)}</b><span>MRR · {money(ov.revenueThisMonthCents)} invoiced this month</span></div>
          <div className="card stat"><b>{ov.orgs}</b><span>Orgs · {Object.entries(ov.byPlan).map(([k, v]) => `${v} ${k}`).join(" · ")}</span></div>
          <div className="card stat"><b>{ov.users}</b><span>Users · {ov.activeUsers30d} active in 30 days</span></div>
          <div className="card stat"><b>{(ov.usageThisMonth.scan ?? 0).toLocaleString()}</b><span>Scans this month · {ov.linesScannedThisMonth.toLocaleString()} lines</span></div>
        </div>
      )}
      <div className="card">
        <div className="tabs">
          {(["orgs", "users", "usage", "invoices", "leads"] as Tab[]).map((t) => (
            <button key={t} className={tab === t ? "is-active" : ""} onClick={() => setTab(t)}>
              {{ orgs: `Organizations (${orgs.length})`, users: `Users (${users.length})`, usage: "Usage events", invoices: `Invoices (${invoices.length})`, leads: `Leads (${leads.length})` }[t]}
            </button>
          ))}
        </div>
        {tab === "orgs" && (
          <>
            <div className="card__body"><input className="input" style={{ maxWidth: 320 }} placeholder="Search org name or member email" value={q} onChange={(e) => setQ(e.target.value)} /></div>
            <table className="table">
              <thead><tr><th>Organization</th><th>Plan</th><th>Scans (period)</th><th>Projects</th><th>MRR</th><th /></tr></thead>
              <tbody>
                {orgs.map((o) => (
                  <Fragment key={o.id}>
                    <tr>
                      <td><div className="t-title">{o.name}</div><div className="t-sub">{o.members[0] ?? o.id}</div></td>
                      <td><span className="chip chip--brand" style={{ textTransform: "capitalize" }}>{o.subscription.plan}</span> <span className="chip">{o.subscription.status}</span> {o.subscription.provider === "dodo" && <span className="chip chip--ok" title={o.subscription.providerSubscriptionId}>Dodo</span>} {o.subscription.plan !== "free" && <span className="muted">{o.subscription.seats} seats</span>}</td>
                      <td>{o.scansThisPeriod} / {o.scanLimit < 0 ? "∞" : o.scanLimit}</td>
                      <td>{o.projects}</td>
                      <td>{money(o.mrrCents)}</td>
                      <td><button className="btn btn--sm" onClick={() => setOpen(open === o.id ? null : o.id)}>{open === o.id ? "Close" : "Manage"}</button></td>
                    </tr>
                    {open === o.id && <tr><td colSpan={6} style={{ padding: 0 }}><OrgEditor key={`${o.subscription.plan}-${o.subscription.status}-${o.subscription.seats}-${o.subscription.currentPeriodEnd}`} org={o} onSaved={(m) => { toast.show(m); load(); }} /></td></tr>}
                  </Fragment>
                ))}
              </tbody>
            </table>
          </>
        )}
        {tab === "users" && (
          <table className="table">
            <thead><tr><th>User</th><th>Organization</th><th>Logins</th><th>Last login</th><th>Joined</th></tr></thead>
            <tbody>{users.map((u) => (
              <tr key={u.id}>
                <td><div className="t-title">{u.name} {u.isAdmin && <span className="chip chip--brand">admin</span>} {u.hasApiToken && <span className="chip">API token</span>}</div><div className="t-sub">{u.email}</div></td>
                <td>{u.orgName}</td><td>{u.loginCount}</td><td className="muted">{timeAgo(u.lastLoginAt)}</td><td className="muted">{new Date(u.createdAt).toLocaleDateString()}</td>
              </tr>
            ))}</tbody>
          </table>
        )}
        {tab === "usage" && (
          <table className="table">
            <thead><tr><th>When</th><th>Organization</th><th>Event</th><th>Trigger</th><th>Files / lines</th></tr></thead>
            <tbody>{usage.map((e) => (
              <tr key={e.id}><td className="muted">{new Date(e.at).toLocaleString()}</td><td>{e.orgName}</td><td><span className="chip">{e.kind}</span></td><td>{e.trigger ?? "—"}</td><td>{e.files ? `${e.files} / ${e.lines?.toLocaleString()}` : "—"}</td></tr>
            ))}</tbody>
          </table>
        )}
        {tab === "invoices" && (
          <table className="table">
            <thead><tr><th>Date</th><th>Organization</th><th>Description</th><th>Amount</th><th>Status</th></tr></thead>
            <tbody>{invoices.map((i) => (
              <tr key={i.id}><td className="muted">{new Date(i.createdAt).toLocaleDateString()}</td><td>{i.orgName}</td><td>{i.description}</td><td><b>{money(i.amountCents)}</b></td><td><span className="chip chip--ok">{i.status}</span></td></tr>
            ))}</tbody>
          </table>
        )}
        {tab === "leads" && (
          leads.length === 0 ? <div className="empty"><p>No leads yet. Submit the demo or newsletter form on the homepage.</p></div> : (
            <table className="table">
              <thead><tr><th>When</th><th>Form</th><th>Email</th><th>Details</th></tr></thead>
              <tbody>{leads.map((l) => (
                <tr key={l.id}><td className="muted">{new Date(l.createdAt).toLocaleString()}</td><td><span className="chip">{l.kind}</span></td><td>{l.email}</td><td className="t-sub">{Object.entries(l.fields ?? {}).map(([k, v]) => `${k}: ${v}`).join(" · ") || "—"}</td></tr>
              ))}</tbody>
            </table>
          )
        )}
      </div>
      {toast.node}
    </AppShell>
  );
}

// useUser is only available inside AppShell's provider; the page renders the
// shell itself, so read the user lazily from the API instead.
function useUserSafe() {
  const ctx = useUser();
  const [u, setU] = useState(ctx);
  useEffect(() => {
    if (!ctx) fetch("/api/me").then((r) => (r.ok ? r.json() : null)).then(setU).catch(() => {});
  }, [ctx]);
  return u;
}
