"use client";

import AppShell from "@/components/AppShell";
import DependencyTable from "@/components/DependencyTable";

export default function DependenciesPage() {
  return (
    <AppShell title="Dependencies" subtitle="Open-source packages from your latest scans, with known vulnerabilities, malware and reachability">
      <DependencyTable />
    </AppShell>
  );
}
