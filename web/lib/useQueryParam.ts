import { useSyncExternalStore } from "react";

// Reads a query-string value. Pages use ?id= / ?token= instead of dynamic
// route segments so the app can be exported as static files and served by the
// Go binary. The prerendered HTML has no URL, so `ready` is false until the
// page hydrates in the browser.
function subscribe(onChange: () => void) {
  window.addEventListener("popstate", onChange);
  return () => window.removeEventListener("popstate", onChange);
}

export function useQueryParam(name: string): { value: string | null; ready: boolean } {
  const search = useSyncExternalStore(subscribe, () => window.location.search, () => null);
  if (search === null) return { value: null, ready: false };
  return { value: new URLSearchParams(search).get(name), ready: true };
}
