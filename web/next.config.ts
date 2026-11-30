import type { NextConfig } from "next";

// The Go API (backend/) listens here; the browser only ever talks to Next,
// which proxies /api/* so session cookies stay first-party.
const API_ORIGIN = process.env.BUGSENTRY_API_ORIGIN ?? "http://127.0.0.1:8080";

const nextConfig: NextConfig = {
  // separate build folders let the sandbox build run alongside `next dev`
  distDir: process.env.NEXT_DIST_DIR ?? ".next",
  cacheComponents: true,
  partialPrefetching: true,
  async rewrites() {
    return [{ source: "/api/:path*", destination: `${API_ORIGIN}/api/:path*` }];
  },
};

export default nextConfig;
