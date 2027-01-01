import type { Metadata } from "next";
import { headers } from "next/headers";
import "./globals.css";
import { AdminShell } from "@/components/layout/admin-shell";
import { ThemeProvider } from "@/components/theme-provider";
import { getAdminSession } from "@/lib/auth/access";

import { Toaster } from "@/components/ui/sonner";

export const metadata: Metadata = {
  title: "AxoAdmin · Axolotl 管理中心",
  description: "Axolotl 统一管理中心",
};

export default async function RootLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  let session = null;
  try {
    session = await getAdminSession(await headers());
  } catch {
    session = null;
  }
  return (
    <html lang="zh-CN" suppressHydrationWarning>
      <body>
        <ThemeProvider
          attribute="class"
          defaultTheme="system"
          enableSystem
          disableTransitionOnChange
        >
          <AdminShell session={session}>{children}</AdminShell>
          <Toaster richColors position="top-right" />
        </ThemeProvider>
      </body>
    </html>
  );
}
