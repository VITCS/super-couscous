"use client";

import AppShell from "@/components/AppShell";
import FindingsBrowser from "@/components/FindingsBrowser";

export default function FindingsPage() {
  return (
    <AppShell title="Findings" subtitle="Everything BugSentry found across your projects, most severe first">
      <FindingsBrowser />
    </AppShell>
  );
}
