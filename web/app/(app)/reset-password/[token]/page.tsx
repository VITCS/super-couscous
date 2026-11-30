import type { Metadata } from "next";
import { Suspense } from "react";
import ResetView from "./view";

export const metadata: Metadata = { title: "Choose a new password" };

export default function ResetPasswordPage() {
  return (
    <Suspense fallback={<div className="auth"><p className="muted">Loading…</p></div>}>
      <ResetView />
    </Suspense>
  );
}
