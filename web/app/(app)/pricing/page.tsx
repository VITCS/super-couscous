"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import AppShell from "@/components/AppShell";
import { api, limit, money, type Plan } from "@/lib/api";

export default function PricingPage() {
  const [plans, setPlans] = useState<Plan[]>([]);
  const [annual, setAnnual] = useState(false);
  const [loggedIn, setLoggedIn] = useState(false);
  useEffect(() => {
    api<Plan[]>("/plans").then(setPlans);
    fetch("/api/me").then((r) => setLoggedIn(r.ok)).catch(() => {});
  }, []);

  return (
    <AppShell publicPage title="Pricing" subtitle="Start free. Upgrade when your team needs more scans, projects and CI enforcement.">
      <div className="row">
        <div className="seg">
          <button className={!annual ? "is-active" : ""} onClick={() => setAnnual(false)}>Monthly</button>
          <button className={annual ? "is-active" : ""} onClick={() => setAnnual(true)}>Annual · save 20%</button>
        </div>
      </div>
      <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(260px, 1fr))", gap: 16 }}>
        {plans.map((p) => {
          const price = annual ? p.seatPriceAnnualCents : p.seatPriceMonthlyCents;
          const cta = p.contactSales ? { href: "/#contact", label: "Talk to sales" } : loggedIn ? { href: `/billing?plan=${p.id}&interval=${annual ? "year" : "month"}`, label: p.id === "free" ? "Current default" : "Choose " + p.name } : { href: "/signup", label: p.id === "free" ? "Start free" : `Start ${p.trialDays}-day trial` };
          return (
            <div key={p.id} className="card" style={{ padding: 24, display: "grid", gap: 14, alignContent: "start", borderColor: p.id === "team" ? "var(--brand)" : undefined, boxShadow: p.id === "team" ? "0 10px 30px rgba(91,75,240,.15)" : undefined }}>
              <div className="row"><h2 style={{ fontSize: 20 }}>{p.name}</h2>{p.id === "team" && <span className="chip chip--brand">Most popular</span>}</div>
              <p className="muted" style={{ margin: 0 }}>{p.tagline}</p>
              <div>
                {p.contactSales ? <b style={{ fontSize: 30 }}>Custom</b> : <><b style={{ fontSize: 34, letterSpacing: "-0.03em" }}>{money(price)}</b> <span className="muted">{price ? "per developer / month" : "forever"}</span></>}
                {annual && price > 0 && <div className="muted">billed yearly ({money(price * 12)} per developer)</div>}
              </div>
              <Link className={`btn ${p.id === "team" ? "btn--primary" : ""}`} href={cta.href}>{cta.label}</Link>
              <ul style={{ margin: 0, paddingLeft: 18, display: "grid", gap: 6 }}>{p.features.map((f) => <li key={f}>{f}</li>)}</ul>
              <dl className="kv" style={{ borderTop: "1px solid var(--line-2)", paddingTop: 12 }}>
                <dt>Projects</dt><dd>{limit(p.maxProjects)}</dd>
                <dt>Scans / month</dt><dd>{limit(p.maxScansPerPeriod)}</dd>
                <dt>Custom rules</dt><dd>{limit(p.maxCustomRules)}</dd>
                <dt>CLI / CI upload</dt><dd>{p.cliUpload ? "Yes" : "—"}</dd>
              </dl>
            </div>
          );
        })}
      </div>
      <p className="muted">Prices in USD, per developer seat. Payments are processed securely by Dodo Payments; cancel anytime and keep access until the end of your billing period.</p>
    </AppShell>
  );
}
