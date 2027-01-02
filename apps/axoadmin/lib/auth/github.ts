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
  reportLoginFailure,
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

function storageFailure(stage: "start" | "callback" | "session") {
  return redirectTo("/login?" + new URLSearchParams(reportLoginFailure(stage, "session_store")));
}

type GitHubStage = "exchange" | "membership" | "profile";

// GitHub also returns OAuth errors with HTTP 200. oauth4webapi includes that
// parsed response in the processing error. Only expose known error categories.
function exchangeFailure(error: unknown) {
  let code: unknown;
  if (error instanceof oauth.ResponseBodyError) code = error.error;
  if (error instanceof oauth.OperationProcessingError) {
    const parsed = z.object({ body: z.object({ error: z.string() }) }).safeParse(error.cause);
    if (parsed.success) code = parsed.data.body.error;
  }
  switch (code) {
    case "incorrect_client_credentials":
    case "invalid_client":
      return "github_credentials";
    case "redirect_uri_mismatch":
      return "github_callback";
    case "bad_verification_code":
    case "invalid_grant":
      return "github_code";
    case "unverified_user_email":
      return "github_email";
    default:
      return "github_exchange";
  }
}

function githubFailure(stage: GitHubStage, error: unknown, upstream?: Response) {
  const response = error instanceof oauth.WWWAuthenticateChallengeError ? error.response : upstream;
  const status = response?.status;
  let reason: string;
  if (error instanceof Error && (error.name === "TimeoutError" || error.name === "AbortError"))
    reason = "github_timeout";
  else if (!status && error instanceof TypeError) reason = "github_network";
  else if (
    status === 429 ||
    (status === 403 &&
      (response?.headers.get("x-ratelimit-remaining") === "0" ||
        response?.headers.has("retry-after")))
  )
    reason = "github_rate_limit";
  else if (stage === "exchange") reason = exchangeFailure(error);
  else if (status === 403) reason = "github_forbidden";
  else if (status === 401) reason = "github_token";
  else if (stage === "membership" && status === 404) reason = "membership";
  else reason = stage === "membership" ? "github_membership" : "github_profile";

  return redirectTo("/login?" + new URLSearchParams(reportLoginFailure(stage, reason, status)));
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
    return storageFailure("start");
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
  // Leave time to redirect before the gateway's default 10s response-header deadline.
  const signal = AbortSignal.timeout(9_000);
  let stage: GitHubStage = "exchange";
  let response: Response | undefined;
  try {
    response = await oauth.authorizationCodeGrantRequest(
      github,
      config.client,
      oauth.ClientSecretPost(config.secret),
      params,
      config.callback,
      verifier,
      { signal, headers: { "user-agent": "AxoAdmin" } },
    );
    const token = await oauth.processAuthorizationCodeResponse(github, config.client, response);
    const get = (path: string) =>
      oauth.protectedResourceRequest(
        token.access_token,
        "GET",
        new URL("https://api.github.com/user" + path),
        new Headers({ accept: "application/vnd.github+json", "user-agent": "AxoAdmin" }),
        null,
        { signal },
      );
    stage = "membership";
    response = undefined;
    response = await get("/memberships/orgs/" + config.org);
    if (!response.ok) return githubFailure(stage, null, response);
    const result = member.safeParse(await response.json());
    if (
      !result.success ||
      result.data.organization.login.toLowerCase() !== config.org.toLowerCase()
    )
      return redirectTo(
        "/login?" + new URLSearchParams(reportLoginFailure(stage, "membership", response.status)),
      );
    if (result.data.user) return result.data.user;
    // GitHub's membership response may omit the embedded user.
    stage = "profile";
    response = undefined;
    response = await get("");
    if (!response.ok) return githubFailure(stage, null, response);
    return profile.parse(await response.json());
  } catch (error) {
    return githubFailure(stage, error, response);
  }
}

async function completeLogin(request: Request) {
  const config = githubConfig();
  if (!config) return loginError("unconfigured");
  const browser = cookieHash(request.headers, flowCookie);
  if (!browser) return loginError("expired");
  // Atomically consume the attempt before contacting GitHub, including on denial.
  type Flow = { state: string; verifier: string; return_to: string };
  let flow: Flow | undefined;
  try {
    [flow] = await authDb()<Flow[]>`
      DELETE FROM axoadmin.oauth_flows WHERE browser_hash = ${browser} AND expires_at > now()
      RETURNING state, verifier, return_to`;
  } catch {
    return storageFailure("callback");
  }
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
  if (user instanceof NextResponse) return user;
  const token = randomToken();
  const previous = cookieHash(request.headers, sessionCookie);
  try {
    await authDb().begin(async (tx) => {
      await tx`DELETE FROM axoadmin.sessions WHERE expires_at <= now() OR token_hash = ${previous}`;
      await tx`INSERT INTO axoadmin.sessions (token_hash, github_id, login, organization, expires_at)
      VALUES (${tokenHash(token)}, ${user.id}, ${user.login}, ${config.org}, now() + ${sessionLifetime} * interval '1 second')`;
    });
  } catch {
    return storageFailure("session");
  }
  const response = redirectTo(returnPath(flow.return_to));
  response.cookies.set(sessionCookie, token, { ...cookieOptions, maxAge: sessionLifetime });
  return response;
}

export async function finishLogin(request: Request) {
  const response = await completeLogin(request).catch(() =>
    redirectTo("/login?" + new URLSearchParams(reportLoginFailure("internal", "unavailable"))),
  );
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
