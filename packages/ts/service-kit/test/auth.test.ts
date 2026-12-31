// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { createHmac } from "node:crypto";
import {
  ApiError,
  assertBearer,
  bearerGuard,
  requireBearer,
  timingSafeEqualStrings,
  verifyGitHubSignature,
  verifyWebhookRequest,
} from "../src/index.ts";
import { createService, readJson, send } from "./helpers.ts";

const SECRET = "webhook-secret";

function sign(body: string | Uint8Array, secret = SECRET): string {
  const hex = createHmac("sha256", secret).update(body).digest("hex");
  return `sha256=${hex}`;
}

describe("bearer authentication helpers", () => {
  test("requireBearer returns auth_unconfigured when token is missing", () => {
    for (const token of [undefined, null, ""]) {
      const error = requireBearer(new Request("http://localhost/"), token);
      expect(error).toBeInstanceOf(ApiError);
      expect(error?.status).toBe(503);
      expect(error?.code).toBe("auth_unconfigured");
    }
  });

  test("requireBearer rejects missing or invalid headers with 401 and WWW-Authenticate", () => {
    const missing = requireBearer(new Request("http://localhost/"), "secret");
    expect(missing?.status).toBe(401);
    expect(missing?.code).toBe("unauthorized");
    expect(missing?.headers["WWW-Authenticate"]).toBe("Bearer");

    const malformed = requireBearer(
      new Request("http://localhost/", { headers: { Authorization: "Basic abc" } }),
      "secret",
    );
    expect(malformed?.status).toBe(401);

    const wrong = requireBearer(
      new Request("http://localhost/", { headers: { Authorization: "Bearer nope" } }),
      "secret",
    );
    expect(wrong?.status).toBe(401);
    expect(wrong?.headers["WWW-Authenticate"]).toBe("Bearer");
  });

  test("requireBearer accepts valid tokens case-insensitively and with custom headers", () => {
    expect(
      requireBearer(
        new Request("http://localhost/", { headers: { Authorization: "Bearer secret" } }),
        "secret",
      ),
    ).toBeUndefined();
    expect(
      requireBearer(
        new Request("http://localhost/", { headers: { Authorization: "bearer secret" } }),
        "secret",
      ),
    ).toBeUndefined();
    expect(
      requireBearer(
        new Request("http://localhost/", { headers: { "X-Service-Token": "secret" } }),
        "secret",
        { headerName: "X-Service-Token" },
      ),
    ).toBeUndefined();
    expect(
      requireBearer(
        new Request("http://localhost/", { headers: { "X-Service-Token": "Bearer secret" } }),
        "secret",
        { headerName: "X-Service-Token" },
      ),
    ).toBeUndefined();
  });

  test("timingSafeEqualStrings compares equal and unequal values safely", () => {
    expect(timingSafeEqualStrings("secret", "secret")).toBe(true);
    expect(timingSafeEqualStrings("secret", "secreT")).toBe(false);
    expect(timingSafeEqualStrings("short", "much-longer-token")).toBe(false);
  });

  test("bearerGuard supports static tokens and per-request getters", () => {
    let configured: string | undefined;
    const guard = bearerGuard(() => configured);
    const request = new Request("http://localhost/", {
      headers: { Authorization: "Bearer dynamic" },
    });

    expect(guard(request)?.status).toBe(503);
    configured = "dynamic";
    expect(guard(request)).toBeUndefined();
    expect(guard({ request })).toBeUndefined();
    expect(guard(new Request("http://localhost/"))?.status).toBe(401);

    const staticGuard = bearerGuard("static");
    expect(staticGuard({ request: new Request("http://localhost/") })?.status).toBe(401);
  });

  test("assertBearer throws the ApiError", () => {
    expect(() => assertBearer(new Request("http://localhost/"), "secret")).toThrow(ApiError);
    expect(() =>
      assertBearer(
        new Request("http://localhost/", { headers: { Authorization: "Bearer secret" } }),
        "secret",
      ),
    ).not.toThrow();
  });

  test("integrates with Elysia beforeHandle and returns envelopes", async () => {
    let configured: string | undefined;
    const guard = bearerGuard(() => configured);
    const app = createService({ name: "auth-svc", version: "0.1.0", openapi: { enabled: false } });
    app.get("/admin", () => ({ ok: true }), {
      beforeHandle: (ctx) => {
        const error = guard(ctx);
        if (error !== undefined) throw error;
      },
    });

    const unconfigured = await send(app, "/admin");
    expect(unconfigured.status).toBe(503);
    expect(((await readJson(unconfigured)).error as Record<string, unknown>).code).toBe(
      "auth_unconfigured",
    );

    configured = "admin-token";

    const missing = await send(app, "/admin");
    expect(missing.status).toBe(401);
    expect(missing.headers.get("www-authenticate")).toBe("Bearer");
    expect(((await readJson(missing)).error as Record<string, unknown>).code).toBe("unauthorized");

    const wrong = await send(app, "/admin", { headers: { Authorization: "Bearer nope" } });
    expect(wrong.status).toBe(401);

    const valid = await send(app, "/admin", { headers: { Authorization: "Bearer admin-token" } });
    expect(valid.status).toBe(200);
    expect(await readJson(valid)).toEqual({ ok: true });
  });
});

describe("GitHub webhook signatures", () => {
  test("verifyGitHubSignature accepts valid signatures for strings and bytes", () => {
    const body = '{"action":"published"}';
    const signature = sign(body);
    expect(verifyGitHubSignature(body, signature, SECRET)).toBe(true);
    expect(verifyGitHubSignature(new TextEncoder().encode(body), signature, SECRET)).toBe(true);
  });

  test("verifyGitHubSignature rejects invalid inputs", () => {
    const body = '{"action":"published"}';
    const signature = sign(body);
    expect(verifyGitHubSignature(body, sign(body, "other-secret"), SECRET)).toBe(false);
    expect(verifyGitHubSignature(`${body} `, signature, SECRET)).toBe(false);
    expect(verifyGitHubSignature(body, null, SECRET)).toBe(false);
    expect(verifyGitHubSignature(body, signature.replace("sha256=", "sha1="), SECRET)).toBe(false);
    expect(verifyGitHubSignature(body, "sha256=not-hex", SECRET)).toBe(false);
    expect(verifyGitHubSignature(body, signature, "")).toBe(false);
  });

  test("verifyWebhookRequest reads a clone and leaves the request body readable", async () => {
    const body = JSON.stringify({ ref: "refs/heads/main" });
    const request = new Request("http://localhost/webhook", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-hub-signature-256": sign(body),
      },
      body,
    });
    expect(await verifyWebhookRequest(request, SECRET)).toBe(true);
    expect(await request.text()).toBe(body);

    const invalid = new Request("http://localhost/webhook", {
      method: "POST",
      headers: { "x-hub-signature-256": sign(body, "wrong") },
      body,
    });
    expect(await verifyWebhookRequest(invalid, SECRET)).toBe(false);

    const unsigned = new Request("http://localhost/webhook", { method: "POST", body });
    expect(await verifyWebhookRequest(unsigned, SECRET)).toBe(false);
  });

  test("verifies inside an Elysia route registered with parse: none", async () => {
    const app = createService({ name: "hooks", version: "0.1.0", openapi: { enabled: false } });
    app.post(
      "/webhook",
      async ({ request }) => {
        const valid = await verifyWebhookRequest(request, SECRET);
        if (!valid) throw new ApiError(401, "invalid_signature", "Invalid webhook signature");
        const payload = (await request.json()) as Record<string, unknown>;
        return { valid, payload };
      },
      { parse: "none" },
    );

    const body = JSON.stringify({ action: "opened" });
    const ok = await send(
      app,
      new Request("http://localhost/webhook", {
        method: "POST",
        headers: { "content-type": "application/json", "x-hub-signature-256": sign(body) },
        body,
      }),
    );
    expect(ok.status).toBe(200);
    expect(await readJson(ok)).toEqual({ valid: true, payload: { action: "opened" } });

    const bad = await send(
      app,
      new Request("http://localhost/webhook", {
        method: "POST",
        headers: { "content-type": "application/json", "x-hub-signature-256": "sha256=bad" },
        body,
      }),
    );
    expect(bad.status).toBe(401);
    expect(((await readJson(bad)).error as Record<string, unknown>).code).toBe("invalid_signature");
  });
});
