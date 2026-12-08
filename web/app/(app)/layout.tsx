import type { Metadata } from "next";
import { fontVariables } from "@/lib/fonts";
import "./app.css";

export const metadata: Metadata = {
  title: { default: "BugSentry", template: "%s · BugSentry" },
  icons: { icon: "/favicon.svg" },
};

export default function AppRootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en" className={fontVariables}>
      <body>{children}</body>
    </html>
  );
}
