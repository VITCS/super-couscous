"use client";

import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { createContext, useContext, useEffect, useState } from "react";
import { api, ApiError, hardNavigate, type User } from "@/lib/api";

const UserCtx = createContext<User | null>(null);
export const useUser = () => useContext(UserCtx);

const icons: Record<string, React.ReactNode> = {
  dashboard: <path d="M3 13h8V3H3zM13 21h8V11h-8zM3 21h8v-6H3zM13 3v6h8V3z" />,
  projects: <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />,
  findings: <><path d="M12 2 4 5v6c0 5 3.4 9.4 8 11 4.6-1.6 8-6 8-11V5z" /><path d="M12 8v4M12 16h.01" /></>,
  deps: <><circle cx="6" cy="6" r="3" /><circle cx="18" cy="18" r="3" /><circle cx="18" cy="6" r="3" /><path d="M8.6 7.5 15.4 16.5M9 6h6" /></>,
  rules: <path d="M4 6h16M4 12h16M4 18h10" />,
  playground: <><path d="m8 9-4 3 4 3M16 9l4 3-4 3M13.5 5l-3 14" /></>,
  integrations: <><path d="M9 7H6a4 4 0 0 0 0 8h3M15 7h3a4 4 0 0 1 0 8h-3M8 11h8" /></>,
  team: <><circle cx="9" cy="8" r="3.5" /><path d="M2.5 20c.8-3.5 3.4-5.5 6.5-5.5s5.7 2 6.5 5.5" /><circle cx="17" cy="9" r="2.5" /><path d="M16 14.6c2.6-.3 4.8 1.3 5.5 4.4" /></>,
  settings: <><circle cx="12" cy="12" r="3" /><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z" /></>,
};

const NAV = [
  { group: "Overview", items: [{ href: "/dashboard", label: "Dashboard", icon: "dashboard" }, { href: "/projects", label: "Projects", icon: "projects" }] },
  { group: "Security", items: [{ href: "/findings", label: "Findings", icon: "findings" }, { href: "/dependencies", label: "Dependencies", icon: "deps" }] },
  { group: "Detection", items: [{ href: "/rules", label: "Rules & policies", icon: "rules" }, { href: "/playground", label: "Playground", icon: "playground" }] },
  { group: "Connect", items: [{ href: "/integrations", label: "Integrations", icon: "integrations" }] },
];

export default function AppShell({
  title,
  subtitle,
  actions,
  children,
  publicPage = false,
}: {
  title: string;
  subtitle?: React.ReactNode;
  actions?: React.ReactNode;
  children: React.ReactNode;
  publicPage?: boolean;
}) {
  const pathname = usePathname();
  const router = useRouter();
  const [user, setUser] = useState<User | null>(null);
  const [checked, setChecked] = useState(false);

  useEffect(() => {
    let alive = true;
    fetch("/api/me", { credentials: "same-origin" })
      .then(async (r) => {
        if (!alive) return;
        if (r.ok) setUser(await r.json());
        else if (!publicPage) router.replace(`/login?next=${encodeURIComponent(pathname)}`);
      })
      .catch(() => {})
      .finally(() => alive && setChecked(true));
    return () => {
      alive = false;
    };
  }, [pathname, publicPage, router]);

  async function logout() {
    await api("/auth/logout", { method: "POST" }).catch((e: ApiError) => e);
    hardNavigate("/login");
  }

  if (!publicPage && !user) {
    return <div className="auth"><p className="muted">{checked ? "Redirecting to sign in…" : "Loading…"}</p></div>;
  }

  return (
    <UserCtx.Provider value={user}>
      <div className="shell">
        <aside className="side">
          <Link href={user ? "/dashboard" : "/"} className="side__logo"><img src="/assets/logo-light.svg" alt="BugSentry" /></Link>
          {user && <div className="side__org">Organization<b>{user.orgName}</b></div>}
          {NAV.map((g) => (
            <div key={g.group} style={{ display: "contents" }}>
              <div className="side__group">{g.group}</div>
              {g.items.map((it) => (
                <Link key={it.href} href={it.href} className={`nav ${pathname.startsWith(it.href) ? "is-active" : ""}`}>
                  <svg viewBox="0 0 24 24">{icons[it.icon]}</svg>
                  {it.label}
                </Link>
              ))}
            </div>
          ))}
          <div className="side__foot">
            {user ? (
              <>
                {user.isAdmin && (
                  <Link href="/admin" className={`nav ${pathname.startsWith("/admin") ? "is-active" : ""}`}>
                    <svg viewBox="0 0 24 24"><path d="M12 2 4 5v6c0 5 3.4 9.4 8 11 4.6-1.6 8-6 8-11V5z" /><path d="m9 12 2 2 4-4" /></svg>Admin console
                  </Link>
                )}
                <Link href="/team" className={`nav ${pathname.startsWith("/team") ? "is-active" : ""}`}>
                  <svg viewBox="0 0 24 24">{icons.team}</svg>Team
                </Link>
                <Link href="/billing" className={`nav ${pathname.startsWith("/billing") ? "is-active" : ""}`}>
                  <svg viewBox="0 0 24 24"><rect x="2" y="5" width="20" height="14" rx="2" /><path d="M2 10h20" /></svg>Billing <span className="chip" style={{ marginLeft: "auto", textTransform: "capitalize" }}>{user.plan}</span>
                </Link>
                <Link href="/settings" className={`nav ${pathname.startsWith("/settings") ? "is-active" : ""}`}>
                  <svg viewBox="0 0 24 24">{icons.settings}</svg>Settings
                </Link>
                <div className="side__user">{user.email}</div>
                <button onClick={logout}>Sign out</button>
              </>
            ) : (
              <Link href="/login" className="nav">Sign in / Sign up free</Link>
            )}
          </div>
        </aside>
        <main className="main">
          {user && !user.emailVerified && <VerifyBanner email={user.email} />}
          <div className="topbar">
            <div>
              <h1>{title}</h1>
              {subtitle && <p>{subtitle}</p>}
            </div>
            {actions && <div className="row">{actions}</div>}
          </div>
          <div className="content">{children}</div>
        </main>
      </div>
    </UserCtx.Provider>
  );
}

function VerifyBanner({ email }: { email: string }) {
  const [state, setState] = useState<"idle" | "sending" | "sent" | "wait" | "error">("idle");
  async function resend() {
    setState("sending");
    const r = await fetch("/api/auth/resend-verification", { method: "POST" });
    setState(r.ok ? "sent" : r.status === 429 ? "wait" : "error");
  }
  return (
    <div className="verify-banner" role="status">
      <span>Please verify <b>{email}</b>. Until then you can’t invite people, change billing or create API tokens.</span>
      <span className="spacer" />
      {state === "sent" ? <span>New link sent. Check your inbox.</span>
        : state === "wait" ? <span>Link sent recently. Try again in a minute.</span>
        : state === "error" ? <span>Couldn’t send. Try again later.</span>
        : <button className="btn btn--sm" onClick={resend} disabled={state === "sending"}>Resend link</button>}
    </div>
  );
}

export function SeverityBadge({ s }: { s: string }) {
  return <span className={`sev sev--${s}`}>{s}</span>;
}

export function useToast() {
  const [msg, setMsg] = useState<string | null>(null);
  useEffect(() => {
    if (!msg) return;
    const t = setTimeout(() => setMsg(null), 2800);
    return () => clearTimeout(t);
  }, [msg]);
  return { show: setMsg, node: msg ? <div className="toast" role="status">{msg}</div> : null };
}
