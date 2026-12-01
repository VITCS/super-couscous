import type { Metadata } from "next";
import { Suspense } from "react";
import VerifyView from "./view";

export const metadata: Metadata = { title: "Verify your email" };

export default function VerifyEmailPage() {
  return (
    <Suspense fallback={<div className="auth"><p className="muted">Verifying…</p></div>}>
      <VerifyView />
    </Suspense>
  );
}
