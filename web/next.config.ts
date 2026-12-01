import type { NextConfig } from "next";

// BUGSENTRY_EMBED=1 builds a static export (web/.next-embed) that the Go server embeds
// and serves on the same origin as /api, so production is one binary.
const embed = process.env.BUGSENTRY_EMBED === "1";

// In development the Go API runs separately; Next proxies /api/* to it so
// session cookies stay first-party.
const API_ORIGIN = process.env.BUGSENTRY_API_ORIGIN ?? "http://127.0.0.1:8080";

const nextConfig: NextConfig = embed
  ? {
      output: "export",
      // own build folder so a release build never touches a running `next dev`
      distDir: ".next-embed",
      // Static files are served by Go; keep URLs like /billing (Go also tries .html).
      trailingSlash: false,
    }
  : {
      // separate build folders let the sandbox build run alongside `next dev`
      distDir: process.env.NEXT_DIST_DIR ?? ".next",
      cacheComponents: true,
      partialPrefetching: true,
      async rewrites() {
        return [{ source: "/api/:path*", destination: `${API_ORIGIN}/api/:path*` }];
      },
    };

export default nextConfig;
