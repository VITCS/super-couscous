import type { Metadata } from "next";
import { fontVariables } from "@/lib/fonts";
import "./marketing.css";

export const metadata: Metadata = { icons: { icon: "/favicon.svg" } };

export default function MarketingLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en" className={fontVariables}>
      <body>{children}</body>
    </html>
  );
}
