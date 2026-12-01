import type { Metadata } from "next";
import { Suspense } from "react";
import InviteView from "./view";

export const metadata: Metadata = { title: "Join your team" };

export default function InvitePage() {
  return (
    <Suspense fallback={<div className="auth"><p className="muted">Loading invite…</p></div>}>
      <InviteView />
    </Suspense>
  );
}
