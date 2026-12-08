import { defineConfig, globalIgnores } from "eslint/config";
import nextVitals from "eslint-config-next/core-web-vitals";
import nextTs from "eslint-config-next/typescript";

export default defineConfig([
  ...nextVitals,
  ...nextTs,
  {
    rules: {
      // Every image is an SVG under /public/assets, and the embedded build is a
      // static export where next/image can't optimize anyway.
      "@next/next/no-img-element": "off",
    },
  },
  globalIgnores([
    // build output (dev, sandbox and embedded builds)
    ".next/**",
    ".next-*/**",
    "out/**",
    "build/**",
    "next-env.d.ts",
  ]),
]);
