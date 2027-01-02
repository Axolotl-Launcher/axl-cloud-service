// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { execFileSync } from "node:child_process";
import { NextRequest } from "next/server";
import { calculatePKCECodeChallenge } from "oauth4webapi";
import { middleware } from "../middleware";
import { authDb, cookieHash, flowCookie, getAdminSession, sessionCookie } from "../lib/auth/access";
import { returnPath } from "../lib/auth/github";
import { POST as start } from "../app/api/auth/github/route";
import { GET as callback } from "../app/api/auth/github/callback/route";
import { POST as logout } from "../app/api/auth/logout/route";

const origin = "https://admin.example.org";
const issuer = "https://github.com/login/oauth";
const org = "Axolotl-Launcher";
const original = { ...process.env };
const testDb = process.env.TEST_DATABASE_URL;
const env = {
  AXOADMIN_ORIGIN: origin,
  AXOADMIN_GITHUB_CLIENT_ID: crypto.randomUUID(),
  AXOADMIN_GITHUB_CLIENT_SECRET: crypto.randomUUID(),
  AXOADMIN_GITHUB_ORG: org,
  ADMIN_DATABASE_URL: testDb ?? "",
  AXOADMIN_MOCK_AUTH: "false",
};
const request = (path, headers = {}, method = "GET") =>
  new NextRequest(origin + path, { headers, method });
const login = () => start(request("/api/auth/github?next=%2Fannouncements", { origin }, "POST"));

beforeAll(() => Object.assign(process.env, env));
afterAll(async () => {
  if (testDb) await authDb().end();
  for (const key of Object.keys(env)) {
    if (original[key] === undefined) delete process.env[key];
    else process.env[key] = original[key];
  }
});

test("anonymous requests cannot render the dashboard or a deep link", async () => {
  for (const path of [
    "/",
    "/announcements",
    "/sponsors/users/example",
    "/updates/1.2.3?channel=beta",
  ]) {
    const response = await middleware(
      request(path, { "cf-access-jwt-assertion": crypto.randomUUID() }),
    );
    expect(response.status).toBe(303);
    const destination = new URL(response.headers.get("location"));
    expect(destination.origin + destination.pathname).toBe(origin + "/login");
    expect(destination.searchParams.get("next") ?? "/").toBe(path);
  }
});

test("anonymous API requests return JSON with the request ID, never HTML", async () => {
  for (const path of [
    "/api/admin/session",
    "/api/admin/announcements",
    "/api/admin/sponsors/users",
    "/api/admin/analytics/overview",
    "/api/admin/analytics/traffic",
  ]) {
    const response = await middleware(request(path, { "x-request-id": "test-request" }));
    expect(response.status).toBe(401);
    expect(await response.json()).toMatchObject({
      error: { code: "UNAUTHENTICATED", request_id: "test-request" },
    });
    expect(response.headers.get("cache-control")).toBe("no-store");
  }
});

test("the login, callback, liveness and legacy public endpoints are reachable", async () => {
  for (const path of [
    "/login",
    "/api/auth/github",
    "/api/auth/github/callback",
    "/api/health",
    "/api/public/announcements",
  ]) {
    expect((await middleware(request(path))).headers.get("x-middleware-next")).toBe("1");
  }
});

test("return paths stay inside the UI", () => {
  expect(returnPath("/updates/1.2.3?channel=beta")).toBe("/updates/1.2.3?channel=beta");
  for (const path of [
    "https://example.org",
    "//example.org",
    "/\\example.org",
    "/login",
    "/api/auth/logout",
    "/x/..//example.org",
  ]) {
    expect(returnPath(path)).toBe("/");
  }
});

test("incomplete OAuth configuration never opens the console", async () => {
  delete process.env.AXOADMIN_GITHUB_CLIENT_SECRET;
  try {
    expect((await login()).headers.get("location")).toBe("/login?error=unconfigured");
  } finally {
    process.env.AXOADMIN_GITHUB_CLIENT_SECRET = env.AXOADMIN_GITHUB_CLIENT_SECRET;
  }
});

describe.skipIf(!testDb)("GitHub login with a real Postgres session store", () => {
  beforeAll(() => {
    execFileSync("node", ["scripts/migrate.mjs"], { env: { ...process.env, ...env } });
  });

  async function begin() {
    const response = await login();
    const url = new URL(response.headers.get("location"));
    expect(url.origin + url.pathname).toBe("https://github.com/login/oauth/authorize");
    expect(url.searchParams.get("scope")).toBe("read:org");
    expect(url.searchParams.get("redirect_uri")).toBe(origin + "/api/auth/github/callback");
    expect(url.searchParams.get("code_challenge_method")).toBe("S256");
    const state = url.searchParams.get("state");
    const challenge = url.searchParams.get("code_challenge");
    const cookie = flowCookie + "=" + response.cookies.get(flowCookie).value;
    const finish = (
      query = new URLSearchParams({ code: crypto.randomUUID(), state, iss: issuer }).toString(),
    ) => callback(request("/api/auth/github/callback?" + query, { cookie }));
    return { state, challenge, finish };
  }

  async function authorize(membership) {
    const { challenge, finish } = await begin();
    const realFetch = globalThis.fetch;
    const token = crypto.randomUUID();
    const requests = [];
    globalThis.fetch = async (url, init) => {
      requests.push({ url, init });
      if (url === "https://github.com/login/oauth/access_token")
        return Response.json({ access_token: token, token_type: "bearer", scope: "read:org" });
      return Response.json(membership);
    };
    let result;
    try {
      result = await finish();
    } finally {
      globalThis.fetch = realFetch;
    }
    expect(requests.length).toBe(2);
    expect(await calculatePKCECodeChallenge(requests[0].init.body.get("code_verifier"))).toBe(
      challenge,
    );
    expect(requests[1].url).toBe("https://api.github.com/user/memberships/orgs/" + org);
    expect(new Headers(requests[1].init.headers).get("authorization")).toBe("Bearer " + token);
    expect(result.headers.get("set-cookie")).not.toContain(token);
    expect(result.cookies.get(flowCookie).maxAge).toBe(0);
    return result;
  }

  test("GitHub issuer is checked before exchanging a code", async () => {
    const denied = await begin();
    const validIssuer = new URLSearchParams({
      error: "access_denied",
      state: denied.state,
      iss: issuer,
    });
    expect((await denied.finish(validIssuer.toString())).headers.get("location")).toBe(
      "/login?error=cancelled",
    );
    const other = await begin();
    const invalidIssuer = new URLSearchParams({
      code: crypto.randomUUID(),
      state: other.state,
      iss: "https://other.example.org/login/oauth",
    });
    const rejected = await other.finish(invalidIssuer.toString());
    expect(rejected.headers.get("location")).toBe("/login?error=invalid_response");
    expect(rejected.cookies.has(sessionCookie)).toBe(false);
  });

  test("only one callback can consume an attempt and cancellation cannot sign in", async () => {
    const { state, finish } = await begin();
    const denied = await finish("error=access_denied&state=" + state);
    expect(denied.headers.get("location")).toBe("/login?error=cancelled");
    expect((await finish()).headers.get("location")).toBe("/login?error=expired");
    const other = await begin();
    expect(
      (await other.finish("code=" + crypto.randomUUID() + "&state=" + state)).headers.get(
        "location",
      ),
    ).toBe("/login?error=invalid_response");
  });

  const user = { id: 1234, login: "test-admin" };
  const membership = { state: "active", organization: { login: org }, user };
  test("membership must be active and in the configured organization", async () => {
    for (const payload of [
      { ...membership, state: "pending" },
      { ...membership, organization: { login: "elsewhere" } },
    ]) {
      const response = await authorize(payload);
      expect(response.headers.get("location")).toBe("/login?error=membership");
      expect(response.cookies.has(sessionCookie)).toBe(false);
    }
  });

  test("members can open the original page and logout revokes the session", async () => {
    const response = await authorize(membership);
    expect(response.headers.get("location")).toBe("/announcements");
    const cookie = response.cookies.get(sessionCookie);
    expect(cookie.httpOnly).toBe(true);
    expect(cookie.sameSite).toBe("lax");
    const headers = new Headers({ origin, cookie: sessionCookie + "=" + cookie.value });
    const foreign = new Headers(headers);
    foreign.set("origin", "https://other.example.org");
    expect((await logout(request("/api/auth/logout", foreign, "POST"))).status).toBe(403);
    expect((await middleware(request("/api/admin/announcements", foreign, "POST"))).status).toBe(
      403,
    );
    expect(
      (await middleware(request("/api/admin/announcements", headers, "POST"))).headers.get(
        "x-middleware-next",
      ),
    ).toBe("1");
    expect((await getAdminSession(headers)).identity.name).toBe(user.login);
    expect(
      (await middleware(request("/announcements", headers))).headers.get("x-middleware-next"),
    ).toBe("1");
    expect(
      (await logout(request("/api/auth/logout", headers, "POST"))).cookies.get(sessionCookie)
        .maxAge,
    ).toBe(0);
    expect((await middleware(request("/api/admin/session", headers))).status).toBe(401);
  });

  test("a session past its server-side deadline no longer grants access", async () => {
    const response = await authorize(membership);
    const headers = new Headers({
      cookie: sessionCookie + "=" + response.cookies.get(sessionCookie).value,
    });
    const hash = cookieHash(headers, sessionCookie);
    const sql = authDb();
    await sql`UPDATE axoadmin.sessions SET expires_at = now() WHERE token_hash = ${hash}`;
    expect((await middleware(request("/announcements", headers))).status).toBe(303);
    await sql`DELETE FROM axoadmin.sessions WHERE token_hash = ${hash}`;
  });
});
