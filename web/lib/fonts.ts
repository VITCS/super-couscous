import { Inter, JetBrains_Mono } from "next/font/google";

// Self-hosted at build time: the fonts ship with the app (including the
// embedded single-binary build), so pages make no requests to Google.
// Both are variable fonts, so one file covers every weight we use.
export const inter = Inter({ subsets: ["latin"], variable: "--font-inter", display: "swap" });
export const mono = JetBrains_Mono({ subsets: ["latin"], variable: "--font-mono", display: "swap" });

export const fontVariables = `${inter.variable} ${mono.variable}`;
