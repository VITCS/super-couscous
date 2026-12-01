"use client";

import { useEffect, useState } from "react";

// Reads a query-string value after mount. Pages use ?id= / ?token= instead of
// dynamic route segments so the app can be exported as static files and served
// by the Go binary.
export function useQueryParam(name: string): { value: string | null; ready: boolean } {
  const [state, setState] = useState<{ value: string | null; ready: boolean }>({ value: null, ready: false });
  useEffect(() => {
    setState({ value: new URLSearchParams(window.location.search).get(name), ready: true });
  }, [name]);
  return state;
}
