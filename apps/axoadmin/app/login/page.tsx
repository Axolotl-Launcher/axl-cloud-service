// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { Github } from "lucide-react";
import Image from "next/image";
import { headers } from "next/headers";
import { redirect } from "next/navigation";
import { ThemeToggle } from "@/components/theme-toggle";
import { Button } from "@/components/ui/button";
import { getAdminSession, githubOrganization } from "@/lib/auth/access";
import { githubConfig, returnPath } from "@/lib/auth/github";
import axolotl from "./axolotl.png";

export const metadata = {
  title: "登录 · AxoAdmin",
  robots: { index: false, follow: false },
  icons: { icon: axolotl.src },
};

const messages = new Map([
  ["cancelled", "已取消 GitHub 授权。你可以重新登录。"],
  ["expired", "登录请求已过期或缺少 Cookie。请在同一浏览器中重新登录。"],
  ["invalid_response", "GitHub 授权响应与登录请求不匹配，请重新登录。"],
  ["membership", "无法确认组织成员身份。请检查 GitHub 账号及组织对应用的授权。"],
  [
    "github_credentials",
    "GitHub 未接受应用凭据，请管理员核对 OAuth App 的 Client ID 和 Client Secret。",
  ],
  ["github_callback", "GitHub 回调地址与应用配置不符，请管理员核对回调地址。"],
  ["github_code", "GitHub 未接受本次授权码，请重新发起登录。"],
  ["github_email", "请先在 GitHub 验证主邮箱，再重新登录。"],
  ["github_exchange", "未能从 GitHub 换取登录令牌，请联系管理员检查授权配置。"],
  ["github_timeout", "连接 GitHub 超时，请稍后重试。"],
  ["github_network", "登录服务器无法连接 GitHub，请稍后重试。"],
  ["github_rate_limit", "GitHub 接口请求已达上限，请稍后重试。"],
  ["github_forbidden", "GitHub 拒绝访问，请检查组织对 OAuth 应用的授权和单点登录要求。"],
  ["github_token", "GitHub 未接受访问令牌，请重新授权。"],
  ["github_membership", "暂时无法从 GitHub 获取组织成员信息，请稍后重试。"],
  ["github_profile", "暂时无法获取 GitHub 账号信息，请稍后重试。"],
  ["session_store", "后台无法读写登录会话，请联系管理员检查数据库。"],
  ["unavailable", "暂时无法完成登录，请稍后重试。"],
  ["unconfigured", "登录服务尚未配置，请联系管理员。"],
]);

type Query = { next?: string | string[]; error?: string | string[]; ref?: string | string[] };

export default async function Login({ searchParams }: { searchParams: Promise<Query> }) {
  const { next, error, ref } = await searchParams;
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
        <Image
          src={axolotl}
          alt=""
          width={96}
          height={96}
          priority
          unoptimized
          className="mx-auto mb-5 size-24 rounded-3xl"
        />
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
            {typeof ref === "string" && /^[a-f0-9]{8}-[a-f0-9-]{27}$/.test(ref) && (
              <span className="mt-1 block text-xs text-muted-foreground">
                诊断编号 {ref.slice(0, 8)}
              </span>
            )}
          </p>
        )}
      </section>
    </main>
  );
}
