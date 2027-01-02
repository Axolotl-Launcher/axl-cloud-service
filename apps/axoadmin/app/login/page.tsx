// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { Github } from "lucide-react";
import { headers } from "next/headers";
import { redirect } from "next/navigation";
import { ThemeToggle } from "@/components/theme-toggle";
import { Button } from "@/components/ui/button";
import { getAdminSession, githubOrganization } from "@/lib/auth/access";
import { githubConfig, returnPath } from "@/lib/auth/github";

export const metadata = { title: "登录 · AxoAdmin", robots: { index: false, follow: false } };

const messages = new Map([
  ["cancelled", "已取消 GitHub 授权。你可以重新登录。"],
  ["expired", "本次登录请求无效或已过期，请重新登录。"],
  ["membership", "无法确认组织成员身份。请检查 GitHub 账号及组织对应用的授权。"],
  ["unavailable", "暂时无法完成登录，请稍后重试。"],
  ["unconfigured", "登录服务尚未配置，请联系管理员。"],
]);

type Query = { next?: string | string[]; error?: string | string[] };

export default async function Login({ searchParams }: { searchParams: Promise<Query> }) {
  const { next, error } = await searchParams;
  const path = returnPath(typeof next === "string" ? next : null);
  const session = await getAdminSession(await headers()).catch(() => null);
  if (session) redirect(path);
  const ready = Boolean(githubConfig());
  const message = messages.get(!ready ? "unconfigured" : typeof error === "string" ? error : "");
  return (
    <main className="relative grid min-h-svh place-items-center px-6 py-16">
      <div className="absolute right-5 top-5">
        <ThemeToggle />
      </div>
      <section aria-labelledby="login-title" className="w-full max-w-xs text-center">
        <svg viewBox="0 0 100 64" aria-hidden="true" className="mx-auto mb-5 w-24" fill="none">
          <g stroke="#ed7296" strokeWidth="6" strokeLinecap="round">
            <path d="M30 35Q14 27 14 10M25 38Q12 37 5 28M26 41Q15 48 7 46" />
            <path d="M70 35Q86 27 86 10M75 38Q88 37 95 28M74 41Q85 48 93 46" />
          </g>
          <path
            d="M19 40C19 23 33 14 50 14S81 23 81 40Q81 58 50 58T19 40"
            fill="#ffd2dc"
            stroke="#ed7296"
            strokeWidth="2"
          />
          <g fill="#391e31">
            <circle cx="34" cy="36" r="3.4" />
            <circle cx="66" cy="36" r="3.4" />
          </g>
          <path d="M44 41Q50 47 56 41" stroke="#391e31" strokeWidth="2.6" strokeLinecap="round" />
          <path d="M28 43h5m34 0h5" stroke="#f695ae" strokeWidth="3.5" strokeLinecap="round" />
        </svg>
        <h1 id="login-title" className="text-3xl font-semibold tracking-tight">
          登录 AxoAdmin
        </h1>
        <p className="mt-3 text-sm leading-6 text-muted-foreground">
          仅限 <span className="font-medium text-foreground">{githubOrganization()}</span>{" "}
          组织成员访问
        </p>
        <form
          action={"/api/auth/github?next=" + encodeURIComponent(path)}
          method="post"
          className="mt-8"
        >
          <Button
            size="lg"
            className="h-11 w-full gap-2 rounded-xl"
            disabled={!ready}
            type="submit"
          >
            <Github aria-hidden="true" className="size-5" />
            使用 GitHub 登录
          </Button>
        </form>
        {message && (
          <p role="alert" className="mt-4 text-sm leading-6 text-destructive">
            {message}
          </p>
        )}
      </section>
    </main>
  );
}
