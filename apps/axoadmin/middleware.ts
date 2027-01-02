// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { NextResponse, type NextRequest } from "next/server";
import {
  AdminAuthError,
  authFailure,
  getAdminSession,
  publicOrigin,
  reportLoginFailure,
} from "@/lib/auth/access";

export const config = {
  runtime: "nodejs",
  matcher: ["/((?!_next/static/|_next/image|_next/webpack-hmr).*)"],
};

const publicRoutes = new Set([
  "/login",
  "/api/auth/github",
  "/api/auth/github/callback",
  "/api/auth/logout",
  "/api/health",
  "/api/public/announcements",
]);

export async function middleware(request: NextRequest) {
  const { pathname, searchParams } = request.nextUrl;
  if (publicRoutes.has(pathname)) return NextResponse.next();
  const isApi = pathname.startsWith("/api/");
  const origin = publicOrigin();
  try {
    await getAdminSession(request.headers);
  } catch (error) {
    if (isApi) return authFailure(error, request.headers);
    const login = new URL("/login", origin ?? request.nextUrl.origin);
    const query = new URLSearchParams(searchParams);
    query.delete("_rsc");
    if (pathname !== "/" || query.size)
      login.searchParams.set("next", pathname + (query.size ? "?" + query : ""));
    if (!(error instanceof AdminAuthError && error.status === 401)) {
      const failure = reportLoginFailure("session_read", "session_store");
      login.searchParams.set("error", failure.error);
      login.searchParams.set("ref", failure.ref);
    }
    return NextResponse.redirect(login, { status: 303, headers: { "cache-control": "no-store" } });
  }
  if (isApi && !["GET", "HEAD", "OPTIONS"].includes(request.method)) {
    const source = request.headers.get("origin");
    if (source !== null && source !== (origin ?? request.nextUrl.origin)) {
      return authFailure(
        new AdminAuthError("FORBIDDEN", "不允许跨站修改数据", 403),
        request.headers,
      );
    }
  }
  const response = NextResponse.next();
  response.headers.set("cache-control", "private, no-store");
  return response;
}
