// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import * as oauth from "oauth4webapi";
import { NextResponse } from "next/server";
import { z } from "zod";
import { adminDatabaseUrl } from "@/lib/db";
import {
  AdminAuthError,
  authDb,
  authFailure,
  cookieHash,
  cookieOptions,
  flowCookie,
  githubOrganization,
  publicOrigin,
  randomToken,
  sessionCookie,
  sessionLifetime,
  tokenHash,
} from "./access";

// https://github.com/.well-known/oauth-authorization-server/login/oauth
const github = {
  issuer: "https://github.com/login/oauth",
  authorization_endpoint: "https://github.com/login/oauth/authorize",
  token_endpoint: "https://github.com/login/oauth/access_token",
};
const responseHeaders = { "cache-control": "no-store", "referrer-policy": "no-referrer" };

export function githubConfig() {
  const origin = publicOrigin();
  const clientId = process.env.AXOADMIN_GITHUB_CLIENT_ID?.trim();
  const secret = process.env.AXOADMIN_GITHUB_CLIENT_SECRET?.trim();
  const org = githubOrganization();
  if (
    !origin ||
    !clientId ||
    !secret ||
    !adminDatabaseUrl() ||
    !/^[a-z0-9][a-z0-9-]{0,38}$/i.test(org)
  )
    return null;
  return {
    origin,
    org,
    client: { client_id: clientId },
    secret,
    callback: origin + "/api/auth/github/callback",
  };
}

type Config = NonNullable<ReturnType<typeof githubConfig>>;

// Only resume local UI paths. In particular, never redirect to a second login flow.
export function returnPath(value?: string | null) {
  if (
    !value ||
    value.length > 2048 ||
    !value.startsWith("/") ||
    value.startsWith("//") ||
    value.includes("\\")
  )
    return "/";
  const base = "https://localhost";
  try {
    const url = new URL(value, base);
    if (url.origin !== base || /^\/(?:\/|(?:api|login|_next)(?:\/|$))/.test(url.pathname))
      return "/";
    return url.pathname + url.search;
  } catch {
    return "/";
  }
}

function redirectTo(location: string) {
  return new NextResponse(null, { status: 303, headers: { ...responseHeaders, location } });
}

function loginError(reason: string) {
  return redirectTo("/login?error=" + reason);
}

function forbidden(request: Request) {
  return authFailure(new AdminAuthError("FORBIDDEN", "请从管理后台发起请求", 403), request.headers);
}

// Use a same-origin POST so link prefetching cannot initiate an OAuth flow.
export async function startLogin(request: Request) {
  const config = githubConfig();
  if (!config) return loginError("unconfigured");
  if (request.headers.get("origin") !== config.origin) return forbidden(request);
  const state = oauth.generateRandomState();
  const verifier = oauth.generateRandomCodeVerifier();
  const browser = randomToken();
  const returnTo = returnPath(new URL(request.url).searchParams.get("next"));
  const url = new URL(github.authorization_endpoint);
  url.search = new URLSearchParams({
    client_id: config.client.client_id,
    redirect_uri: config.callback,
    response_type: "code",
    scope: "read:org",
    state,
    code_challenge_method: "S256",
    code_challenge: await oauth.calculatePKCECodeChallenge(verifier),
  }).toString();
  try {
    const sql = authDb();
    await sql`DELETE FROM axoadmin.oauth_flows WHERE expires_at <= now()`;
    await sql`INSERT INTO axoadmin.oauth_flows (browser_hash, state, verifier, return_to)
      VALUES (${tokenHash(browser)}, ${state}, ${verifier}, ${returnTo})`;
  } catch {
    return loginError("unavailable");
  }
  const response = redirectTo(url.href);
  response.cookies.set(flowCookie, browser, { ...cookieOptions, maxAge: 600 });
  return response;
}

const profile = z.object({ id: z.number().int().positive().safe(), login: z.string().min(1) });
const member = z.object({
  state: z.literal("active"),
  organization: z.object({ login: z.string() }),
  user: profile.nullish(),
});

async function lookupMember(config: Config, params: URLSearchParams, verifier: string) {
  const signal = AbortSignal.timeout(10_000);
  const exchange = await oauth.authorizationCodeGrantRequest(
    github,
    config.client,
    oauth.ClientSecretPost(config.secret),
    params,
    config.callback,
    verifier,
    { signal },
  );
  const token = await oauth.processAuthorizationCodeResponse(github, config.client, exchange);
  const get = (path: string) =>
    oauth.protectedResourceRequest(
      token.access_token,
      "GET",
      new URL("https://api.github.com/user" + path),
      new Headers({ accept: "application/vnd.github+json", "user-agent": "AxoAdmin" }),
      null,
      { signal },
    );
  const membership = await get("/memberships/orgs/" + config.org);
  if (membership.status === 404) return null;
  if (!membership.ok) throw new Error("GitHub membership unavailable");
  const result = member.safeParse(await membership.json());
  if (!result.success || result.data.organization.login.toLowerCase() !== config.org.toLowerCase())
    return null;
  if (result.data.user) return result.data.user;
  // GitHub's membership response may omit the embedded user.
  const current = await get("");
  if (!current.ok) throw new Error("GitHub profile unavailable");
  return profile.parse(await current.json());
}

async function completeLogin(request: Request) {
  const config = githubConfig();
  if (!config) return loginError("unconfigured");
  const browser = cookieHash(request.headers, flowCookie);
  if (!browser) return loginError("expired");
  const sql = authDb();
  // Atomically consume the attempt before contacting GitHub, including on denial.
  const [flow] = await sql<{ state: string; verifier: string; return_to: string }[]>`
    DELETE FROM axoadmin.oauth_flows WHERE browser_hash = ${browser} AND expires_at > now()
    RETURNING state, verifier, return_to`;
  if (!flow) return loginError("expired");
  let params: URLSearchParams;
  try {
    params = oauth.validateAuthResponse(github, config.client, new URL(request.url), flow.state);
    if (!params.get("code")) return loginError("invalid_response");
  } catch (error) {
    if (error instanceof oauth.AuthorizationResponseError && error.error === "access_denied")
      return loginError("cancelled");
    return loginError("invalid_response");
  }
  const user = await lookupMember(config, params, flow.verifier);
  if (!user) return loginError("membership");
  const token = randomToken();
  const previous = cookieHash(request.headers, sessionCookie);
  await sql.begin(async (tx) => {
    await tx`DELETE FROM axoadmin.sessions WHERE expires_at <= now() OR token_hash = ${previous}`;
    await tx`INSERT INTO axoadmin.sessions (token_hash, github_id, login, organization, expires_at)
      VALUES (${tokenHash(token)}, ${user.id}, ${user.login}, ${config.org}, now() + ${sessionLifetime} * interval '1 second')`;
  });
  const response = redirectTo(returnPath(flow.return_to));
  response.cookies.set(sessionCookie, token, { ...cookieOptions, maxAge: sessionLifetime });
  return response;
}

export async function finishLogin(request: Request) {
  const response = await completeLogin(request).catch(() => loginError("unavailable"));
  response.cookies.set(flowCookie, "", { ...cookieOptions, maxAge: 0 });
  return response;
}

export async function logout(request: Request) {
  const origin = publicOrigin();
  if (!origin || request.headers.get("origin") !== origin) return forbidden(request);
  const hash = cookieHash(request.headers, sessionCookie);
  const browser = cookieHash(request.headers, flowCookie);
  try {
    if (hash) await authDb()`DELETE FROM axoadmin.sessions WHERE token_hash = ${hash}`;
    if (browser) await authDb()`DELETE FROM axoadmin.oauth_flows WHERE browser_hash = ${browser}`;
  } catch (error) {
    return authFailure(error, request.headers);
  }
  const response = redirectTo("/login");
  response.cookies.set(sessionCookie, "", { ...cookieOptions, maxAge: 0 });
  response.cookies.set(flowCookie, "", { ...cookieOptions, maxAge: 0 });
  return response;
}
