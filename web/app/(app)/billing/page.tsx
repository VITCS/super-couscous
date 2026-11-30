"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import AppShell, { useToast } from "@/components/AppShell";
import { api, limit, money, type Billing, type Plan } from "@/lib/api";

function Meter({ label, used, max }: { label: string; used: number; max: number }) {
  const pct = max < 0 ? 0 : Math.min(100, (used / Math.max(1, max)) * 100);
  const color = pct >= 100 ? "var(--critical)" : pct >= 80 ? "#f59e0b" : "var(--brand)";
  return (
    <div style={{ display: "grid", gap: 6 }}>
      <div className="row"><b>{label}</b><div className="spacer" /><span className="muted">{used.toLocaleString()} / {limit(max)}</span></div>
      <div className="bar__track"><div className="bar__fill" style={{ width: `${max < 0 ? 4 : pct}%`, background: color }} /></div>
    </div>
  );
}

const fmtDate = (s?: string) => (s ? new Date(s).toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" }) : "—");

export default function BillingPage() {
  const toast = useToast();
  const [b, setB] = useState<Billing | null>(null);
  const [plans, setPlans] = useState<Plan[]>([]);
  const [choice, setChoice] = useState<{ plan: string; seats: number; interval: "month" | "year" } | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  const load = () => api<Billing>("/billing").then((x) => { setB(x); return x; });
  useEffect(() => {
    Promise.all([load(), api<Plan[]>("/plans").then(setPlans)]).then(([x]) => {
      const q = new URLSearchParams(window.location.search);
      const plan = q.get("plan");
      if (plan && plan !== "free") setChoice({ plan, seats: Math.max(1, x.subscription.seats), interval: q.get("interval") === "year" ? "year" : "month" });
    }).catch((e) => setErr(e.message));
  }, []);

  async function change(body: { plan: string; seats?: number; interval?: string }, msg: string) {
    setBusy(true);
    setErr(null);
    try {
      setB(await api<Billing>("/billing/change", { method: "POST", json: body }));
      setChoice(null);
      toast.show(msg);
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function resume() {
    setB(await api<Billing>("/billing/resume", { method: "POST" }));
    toast.show("Your plan will renew");
  }

  const sub = b?.subscription;
  const chosen = plans.find((p) => p.id === choice?.plan);
  const total = chosen && choice ? (choice.interval === "year" ? chosen.seatPriceAnnualCents * 12 : chosen.seatPriceMonthlyCents) * choice.seats : 0;

  return (
    <AppShell title="Billing" subtitle="Your plan, what you’ve used this period, and invoices" actions={<Link className="btn" href="/pricing">Compare plans</Link>}>
      {err && <div className="err">{err}</div>}
      {b && sub && (
        <>
          <div className="grid2">
            <div className="card">
              <div className="card__head"><h2>Current plan</h2><span className={`chip ${sub.status === "active" ? "chip--ok" : sub.status === "trialing" ? "chip--brand" : "chip--bad"}`}>{sub.status}</span></div>
              <div className="card__body" style={{ display: "grid", gap: 12 }}>
                <div><b style={{ fontSize: 26 }}>{b.plan.name}</b> {b.plan.id !== "free" && <span className="muted">· {sub.seats} seat{sub.seats === 1 ? "" : "s"} · billed {sub.interval}ly</span>}</div>
                <dl className="kv">
                  <dt>Period</dt><dd>{fmtDate(sub.currentPeriodStart)} – {fmtDate(sub.currentPeriodEnd)}</dd>
                  {sub.status === "trialing" && (<><dt>Trial ends</dt><dd>{fmtDate(sub.trialEndsAt)}</dd></>)}
                  <dt>Next invoice</dt><dd>{b.nextInvoiceCents ? `${money(b.nextInvoiceCents)} on ${fmtDate(sub.currentPeriodEnd)}` : "—"}</dd>
                  <dt>Payment</dt><dd>Not connected (manual billing)</dd>
                </dl>
                {sub.cancelAtPeriodEnd && (
                  <div className="assist">Your plan ends on {fmtDate(sub.currentPeriodEnd)} and moves to Free. <button className="btn btn--sm" onClick={resume}>Keep {b.plan.name}</button></div>
                )}
                <div className="row">
                  {b.plan.id === "free" && <button className="btn btn--primary" onClick={() => setChoice({ plan: "team", seats: 3, interval: "month" })}>Upgrade to Team</button>}
                  {b.plan.id === "team" && !sub.cancelAtPeriodEnd && <>
                    <button className="btn" onClick={() => setChoice({ plan: "team", seats: sub.seats, interval: sub.interval })}>Change seats</button>
                    <button className="btn btn--danger" disabled={busy} onClick={() => window.confirm("Cancel Team? You keep it until the end of this period, then move to Free.") && change({ plan: "free" }, "Cancellation scheduled")}>Cancel plan</button>
                  </>}
                  {b.plan.id === "enterprise" && <span className="muted">Managed by your account team.</span>}
                </div>
              </div>
            </div>
            <div className="card">
              <div className="card__head"><h2>Usage this period</h2><span className="muted">{b.usage.linesScanned.toLocaleString()} lines scanned</span></div>
              <div className="card__body" style={{ display: "grid", gap: 16 }}>
                <Meter label="Scans" used={b.usage.scans} max={b.plan.maxScansPerPeriod} />
                <Meter label="Projects" used={b.usage.projects} max={b.plan.maxProjects} />
                <Meter label="Custom rules" used={b.usage.customRules} max={b.plan.maxCustomRules} />
                <div className="row"><b>CLI / CI uploads</b><div className="spacer" />{b.plan.cliUpload ? <span className="chip chip--ok">Included</span> : <span className="chip">Team plan</span>}</div>
              </div>
            </div>
          </div>

          {choice && chosen && (
            <div className="card">
              <div className="card__head"><h2>{b.plan.id === chosen.id ? "Change seats" : `Upgrade to ${chosen.name}`}</h2><button className="btn btn--ghost btn--sm" onClick={() => setChoice(null)}>Close</button></div>
              <div className="card__body" style={{ display: "grid", gap: 14, maxWidth: 520 }}>
                <label className="field">Developer seats<input className="input" type="number" min={1} max={chosen.maxSeats > 0 ? chosen.maxSeats : undefined} value={choice.seats} onChange={(e) => setChoice({ ...choice, seats: Math.max(1, Number(e.target.value) || 1) })} /></label>
                <div className="seg" style={{ justifySelf: "start" }}>
                  <button className={choice.interval === "month" ? "is-active" : ""} onClick={() => setChoice({ ...choice, interval: "month" })}>Monthly {money(chosen.seatPriceMonthlyCents)}/seat</button>
                  <button className={choice.interval === "year" ? "is-active" : ""} onClick={() => setChoice({ ...choice, interval: "year" })}>Annual {money(chosen.seatPriceAnnualCents)}/seat/mo</button>
                </div>
                <div className="row"><b style={{ fontSize: 20 }}>{money(total)}</b><span className="muted">per {choice.interval}{chosen.trialDays && b.plan.id !== chosen.id ? ` after a ${chosen.trialDays}-day free trial (if you haven’t had one)` : ""}</span></div>
                <button className="btn btn--primary" style={{ justifySelf: "start" }} disabled={busy} onClick={() => change(choice, b.plan.id === chosen.id ? "Seats updated" : `Welcome to ${chosen.name}!`)}>
                  {b.plan.id === chosen.id ? "Update seats" : `Start ${chosen.name}`}
                </button>
                <p className="muted" style={{ margin: 0 }}>No card is charged: payments aren’t connected yet. The plan and invoice are recorded so limits and admin reporting work.</p>
              </div>
            </div>
          )}

          <div className="card">
            <div className="card__head"><h2>Invoices</h2></div>
            {b.invoices.length === 0 ? <div className="empty"><p>No invoices yet. Free plans aren’t invoiced.</p></div> : (
              <table className="table">
                <thead><tr><th>Date</th><th>Description</th><th>Period</th><th>Amount</th><th>Status</th></tr></thead>
                <tbody>{b.invoices.map((i) => (
                  <tr key={i.id}><td>{fmtDate(i.createdAt)}</td><td>{i.description}</td><td className="muted">{fmtDate(i.periodStart)} – {fmtDate(i.periodEnd)}</td><td><b>{money(i.amountCents)}</b></td><td><span className="chip chip--ok">{i.status}</span></td></tr>
                ))}</tbody>
              </table>
            )}
          </div>
        </>
      )}
      {toast.node}
    </AppShell>
  );
}
