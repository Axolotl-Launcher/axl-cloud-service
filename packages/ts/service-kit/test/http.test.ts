// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { createHash } from "node:crypto";
import { Elysia } from "elysia";
import {
  cacheControl,
  isNotModified,
  strongEtag,
  sendConditional,
  withPublicCors,
} from "../src/index.ts";
import { createService, readJson, send } from "./helpers.ts";

describe("security headers", () => {
  test("are added to success, 404 and 500 responses", async () => {
    const app = createService({ name: "sec-svc", version: "0.1.0", openapi: { enabled: false } });
    app.get("/ok", () => ({ ok: true }));
    app.get("/fail", () => {
      throw new Error("boom");
    });

    for (const path of ["/ok", "/missing", "/fail"]) {
      const response = await send(app, path);
      expect(response.headers.get("x-content-type-options")).toBe("nosniff");
      expect(response.headers.get("x-frame-options")).toBe("DENY");
      expect(response.headers.get("referrer-policy")).toBe("no-referrer");
      expect(response.headers.get("x-request-id")).not.toBeNull();
    }
  });
});

describe("public CORS", () => {
  test("corsPublic adds ACAO on GET and handles preflight", async () => {
    const app = createService({
      name: "cors-svc",
      version: "0.1.0",
      openapi: { enabled: false },
      corsPublic: true,
    });
    app.get("/public", () => ({ ok: true }));
    app.post("/write", () => ({ ok: true }));

    const get = await send(app, "/public", { headers: { Origin: "https://client.example" } });
    expect(get.status).toBe(200);
    expect(get.headers.get("access-control-allow-origin")).toBe("*");

    const head = await send(app, "/public", { method: "HEAD" });
    expect(head.status).toBe(200);
    expect(head.headers.get("access-control-allow-origin")).toBe("*");

    const preflight = await send(app, "/public", {
      method: "OPTIONS",
      headers: {
        Origin: "https://client.example",
        "Access-Control-Request-Method": "GET",
        "Access-Control-Request-Headers": "X-Axl-Client, Content-Type, X-Evil",
      },
    });
    expect(preflight.status).toBe(204);
    expect(preflight.headers.get("access-control-allow-origin")).toBe("*");
    expect(preflight.headers.get("access-control-allow-methods")).toBe("GET, HEAD, OPTIONS");
    const allowHeaders = preflight.headers.get("access-control-allow-headers") ?? "";
    expect(allowHeaders).toContain("X-Axl-Client");
    expect(allowHeaders).toContain("Content-Type");
    expect(allowHeaders).toContain("Accept-Language");
    expect(allowHeaders).toContain("X-Axl-*");
    expect(allowHeaders).not.toContain("X-Evil");
    expect(preflight.headers.get("access-control-max-age")).toBe("86400");
    expect(preflight.headers.get("x-content-type-options")).toBe("nosniff");
    expect(preflight.headers.get("x-request-id")).not.toBeNull();
    expect(await preflight.text()).toBe("");

    const defaultPreflight = await send(app, "/public", {
      method: "OPTIONS",
      headers: {
        Origin: "https://client.example",
        "Access-Control-Request-Method": "GET",
      },
    });
    expect(defaultPreflight.status).toBe(204);
    expect(defaultPreflight.headers.get("access-control-allow-headers")).toContain("X-Axl-*");

    const write = await send(app, "/write", {
      method: "POST",
      headers: { Origin: "https://client.example" },
    });
    expect(write.headers.get("access-control-allow-origin")).toBeNull();
  });

  test("CORS headers are absent when corsPublic is disabled", async () => {
    const app = createService({ name: "nocors", version: "0.1.0", openapi: { enabled: false } });
    app.get("/public", () => ({ ok: true }));
    const response = await send(app, "/public", { headers: { Origin: "https://client.example" } });
    expect(response.headers.get("access-control-allow-origin")).toBeNull();
  });

  test("withPublicCors is reusable as a plugin", async () => {
    const app = new Elysia().use(withPublicCors).get("/pub", () => ({ ok: true }));
    const get = await app.handle(
      new Request("http://localhost/pub", { headers: { Origin: "https://x" } }),
    );
    expect(get.status).toBe(200);
    expect(get.headers.get("access-control-allow-origin")).toBe("*");

    const preflight = await app.handle(
      new Request("http://localhost/pub", {
        method: "OPTIONS",
        headers: { Origin: "https://x", "Access-Control-Request-Method": "GET" },
      }),
    );
    expect(preflight.status).toBe(204);
    expect(preflight.headers.get("access-control-allow-origin")).toBe("*");

    const second = new Elysia().get("/pub", () => ({ ok: true })).use(withPublicCors);
    const secondGet = await second.handle(
      new Request("http://localhost/pub", { headers: { Origin: "https://x" } }),
    );
    expect(secondGet.status).toBe(200);
    expect(secondGet.headers.get("access-control-allow-origin")).toBe("*");
  });
});

describe("cache and ETag helpers", () => {
  test("strongEtag hashes the value and quotes the digest", () => {
    const expected = `"${createHash("sha256").update("hello").digest("base64url")}"`;
    expect(strongEtag("hello")).toBe(expected);
    expect(strongEtag(new TextEncoder().encode("hello"))).toBe(expected);
    expect(strongEtag("other")).not.toBe(expected);
    expect(strongEtag("hello").startsWith('"')).toBe(true);
    expect(strongEtag("hello").endsWith('"')).toBe(true);
  });

  test("isNotModified handles lists, weak tags and wildcard", () => {
    expect(isNotModified(null, '"abc"')).toBe(false);
    expect(isNotModified(undefined, '"abc"')).toBe(false);
    expect(isNotModified('"abc"', '"abc"')).toBe(true);
    expect(isNotModified('W/"abc"', '"abc"')).toBe(true);
    expect(isNotModified('W/"abc"', 'W/"abc"')).toBe(true);
    expect(isNotModified('"x", W/"abc", "y"', '"abc"')).toBe(true);
    expect(isNotModified("*", '"abc"')).toBe(true);
    expect(isNotModified('"other"', '"abc"')).toBe(false);
    expect(isNotModified("", '"abc"')).toBe(false);
  });

  test("cacheControl builds directives and validates ranges", () => {
    expect(cacheControl({ public: true, maxAge: 60 })).toBe("public, max-age=60");
    expect(
      cacheControl({
        public: true,
        maxAge: 60,
        sMaxAge: 120,
        staleWhileRevalidate: 30,
        immutable: true,
      }),
    ).toBe("public, max-age=60, s-maxage=120, stale-while-revalidate=30, immutable");
    expect(cacheControl({})).toBe("");
    expect(() => cacheControl({ maxAge: -1 })).toThrow(RangeError);
  });

  test("sendConditional returns 304 on matching If-None-Match and 200 otherwise", async () => {
    const app = createService({ name: "etag-svc", version: "0.1.0", openapi: { enabled: false } });
    app.get("/conditional", ({ request }) =>
      sendConditional(
        request,
        { hello: "world" },
        {
          cacheControl: cacheControl({ public: true, maxAge: 60 }),
          vary: "Accept-Encoding",
        },
      ),
    );
    app.post("/conditional", ({ request }) => sendConditional(request, { hello: "world" }));

    const first = await send(app, "/conditional");
    expect(first.status).toBe(200);
    const etag = first.headers.get("etag") ?? "";
    expect(etag.startsWith('"')).toBe(true);
    expect(first.headers.get("cache-control")).toBe("public, max-age=60");
    expect(first.headers.get("vary")).toBe("Accept-Encoding");
    expect(first.headers.get("x-request-id")).not.toBeNull();
    expect(first.headers.get("x-content-type-options")).toBe("nosniff");
    expect(await readJson(first)).toEqual({ hello: "world" });

    const second = await send(app, "/conditional", { headers: { "If-None-Match": etag } });
    expect(second.status).toBe(304);
    expect(second.headers.get("etag")).toBe(etag);
    expect(second.headers.get("cache-control")).toBe("public, max-age=60");
    expect(second.headers.get("vary")).toBe("Accept-Encoding");
    expect(second.headers.get("x-request-id")).not.toBeNull();
    expect(await second.text()).toBe("");

    const weak = await send(app, "/conditional", { headers: { "If-None-Match": `W/${etag}` } });
    expect(weak.status).toBe(304);

    const mismatch = await send(app, "/conditional", { headers: { "If-None-Match": '"nope"' } });
    expect(mismatch.status).toBe(200);

    const post = await send(app, "/conditional", {
      method: "POST",
      headers: { "If-None-Match": etag },
    });
    expect(post.status).toBe(200);
  });
});
