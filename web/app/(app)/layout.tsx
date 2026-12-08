import type { Metadata } from "next";
import "./app.css";

export const metadata: Metadata = {
  title: { default: "BugSentry", template: "%s · BugSentry" },
  icons: { icon: "/favicon.svg" },
};

export default function AppRootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en">
      <head>
        <link rel="preconnect" href="https://fonts.googleapis.com" />
        <link rel="preconnect" href="https://fonts.gstatic.com" crossOrigin="" />
        {/* eslint-disable-next-line @next/next/no-page-custom-font -- matches the marketing layout; moving both to next/font is a separate change */}
        <link
          href="https://fonts.googleapis.com/css2?family=Inter:wght@400;500;600;700&family=JetBrains+Mono:wght@400;500&display=swap"
          rel="stylesheet"
        />
      </head>
      <body>{children}</body>
    </html>
  );
}
