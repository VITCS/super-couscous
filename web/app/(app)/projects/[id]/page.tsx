import { Suspense } from "react";
import ProjectView from "./view";

export default function ProjectPage() {
  return (
    <Suspense fallback={<div className="auth"><p className="muted">Loading project…</p></div>}>
      <ProjectView />
    </Suspense>
  );
}
