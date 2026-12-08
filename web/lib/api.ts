// Typed client for the BugSentry Go API (proxied by Next at /api/*).

export type Severity = "critical" | "high" | "medium" | "low";
export type Status = "open" | "ignored" | "fixed" | "provisionally_ignored";
export type Mode = "monitor" | "comment" | "block" | "disabled";

export interface User {
  id: string;
  email: string;
  name: string;
  orgId: string;
  orgName: string;
  hasApiToken: boolean;
  isAdmin: boolean;
  plan: string;
  role: "owner" | "admin" | "member";
  emailVerified: boolean;
}

export interface Plan {
  id: string;
  name: string;
  tagline: string;
  seatPriceMonthlyCents: number;
  seatPriceAnnualCents: number;
  contactSales: boolean;
  maxProjects: number;
  maxScansPerPeriod: number;
  maxCustomRules: number;
  maxSeats: number;
  cliUpload: boolean;
  trialDays: number;
  features: string[];
}

export interface Subscription {
  orgId: string;
  plan: string;
  status: "active" | "trialing" | "canceled" | "past_due";
  interval: "month" | "year";
  seats: number;
  currentPeriodStart: string;
  currentPeriodEnd: string;
  trialEndsAt?: string;
  cancelAtPeriodEnd: boolean;
  provider: string;
  providerCustomerId?: string;
  providerSubscriptionId?: string;
}

export interface Invoice {
  id: string;
  orgId: string;
  orgName?: string;
  plan: string;
  interval: string;
  seats: number;
  amountCents: number;
  currency: string;
  status: string;
  periodStart: string;
  periodEnd: string;
  description: string;
  createdAt: string;
}

export interface Billing {
  subscription: Subscription;
  plan: Plan;
  usage: { scans: number; projects: number; customRules: number; members: number; linesScanned: number };
  invoices: Invoice[];
  nextInvoiceCents: number;
  paymentsProvider: "dodo" | "manual";
  seats: { members: number; pending: number; limit: number };
}

export const money = (cents: number) => `$${(cents / 100).toLocaleString(undefined, { minimumFractionDigits: cents % 100 ? 2 : 0 })}`;
export const limit = (n: number) => (n < 0 ? "Unlimited" : n.toLocaleString());

export interface Fix {
  original: string;
  replacement: string;
  diff: string;
}

export interface Finding {
  id: string;
  projectId: string;
  scanId: string;
  ruleId: string;
  title: string;
  message: string;
  severity: Severity;
  product: "code" | "secrets" | "deps" | "malware";
  path: string;
  line: number;
  column: number;
  endLine: number;
  snippet: string;
  snippetStart: number;
  match: string;
  fix?: Fix;
  cwe?: string;
  owasp?: string;
  fingerprint: string;
  likelyFalsePositive: boolean;
  assistNote?: string;
  package?: string;
  version?: string;
  ecosystem?: string;
  fixedIn?: string;
  advisory?: string;
  reachable?: boolean;
  status: Status;
  triageReason?: string;
  triagedBy?: string;
  resolution?: Resolution;
  resolutionExpires?: string;
  mode: Mode;
  firstSeen: string;
  lastSeen: string;
}

export interface ScanStats {
  files: number;
  lines: number;
  rules: number;
  durationMs: number;
}

export interface Scan {
  id: string;
  projectId: string;
  status: string;
  trigger: string;
  stats: ScanStats;
  counts: Record<string, number>;
  new: number;
  fixed: number;
  blocking: number;
  createdAt: string;
  projectName?: string;
}

export interface Project {
  id: string;
  name: string;
  source: string;
  fileCount: number;
  createdAt: string;
  lastScanId?: string;
  lastScanAt?: string;
  open?: number;
  counts?: Record<string, number>;
}

export interface Rule {
  id: string;
  name: string;
  message: string;
  severity: Severity;
  languages: string[];
  patterns?: string[];
  patternRegex?: string;
  patternNot?: string[];
  fix?: string;
  cwe?: string;
  owasp?: string;
  category: "code" | "secrets";
  custom: boolean;
  mode?: Mode;
  findings?: number;
}

export interface Dependency {
  name: string;
  version: string;
  ecosystem: string;
  manifest: string;
  line: number;
  direct: boolean;
  vulns: number;
  malicious: boolean;
  reachable: boolean;
  projectId: string;
  projectName: string;
}

export interface Memory {
  id: string;
  ruleId: string;
  pathGlob: string;
  reason: string;
  createdBy: string;
  createdAt: string;
  hits: number;
  resolution?: Resolution;
  expires?: string;
}

/** Why a finding was dismissed. */
export type Resolution = "false_positive" | "by_design" | "accepted_risk";

export const RESOLUTIONS: { v: Resolution; label: string; hint: string }[] = [
  { v: "false_positive", label: "False positive", hint: "The scanner is wrong: this isn't a vulnerability." },
  { v: "by_design", label: "By design", hint: "It's intended behaviour, not a bug." },
  { v: "accepted_risk", label: "Accepted risk", hint: "It's a real risk the team accepts for now, until a review date." },
];

export const resolutionLabel = (r?: string) => RESOLUTIONS.find((x) => x.v === r)?.label;

/** Chip for a dismissal label, with the accepted-risk review date. */
export function reviewDate(expires?: string): { text: string; overdue: boolean } | null {
  if (!expires) return null;
  const d = new Date(expires);
  return { text: d.toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" }), overdue: d.getTime() < Date.now() };
}

export class ApiError extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

export async function api<T = unknown>(path: string, init: RequestInit & { json?: unknown } = {}): Promise<T> {
  const { json, ...rest } = init;
  const headers = new Headers(rest.headers);
  if (json !== undefined) headers.set("Content-Type", "application/json");
  const res = await fetch(`/api${path}`, {
    ...rest,
    headers,
    body: json !== undefined ? JSON.stringify(json) : rest.body,
    credentials: "same-origin",
  });
  if (res.status === 204) return undefined as T;
  const body = await res.json().catch(() => ({}));
  if (!res.ok) {
    if (res.status === 401 && typeof window !== "undefined" && !path.startsWith("/auth/")) {
      hardNavigate(`/login?next=${encodeURIComponent(window.location.pathname)}`);
    }
    throw new ApiError(res.status, (body as { error?: string }).error ?? `Request failed (${res.status})`);
  }
  return body as T;
}

/**
 * Full page load to an app path. Used when the signed-in user or team changes
 * (sign in/out, joining or leaving a team), so no state from the previous
 * session survives, unlike a client-side router.push.
 */
export function hardNavigate(path: string) {
  window.location.href = path;
}

export const SEVERITIES: Severity[] = ["critical", "high", "medium", "low"];

export function timeAgo(iso?: string): string {
  if (!iso) return "never";
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return `${Math.floor(s / 86400)}d ago`;
}
