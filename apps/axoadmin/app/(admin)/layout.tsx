// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { headers } from "next/headers";
import { redirect } from "next/navigation";
import { AdminShell } from "@/components/layout/admin-shell";
import { getAdminSession } from "@/lib/auth/access";

export default async function AdminLayout({ children }: { children: React.ReactNode }) {
  const session = await getAdminSession(await headers()).catch(() => null);
  if (!session) redirect("/login");
  return <AdminShell session={session}>{children}</AdminShell>;
}
