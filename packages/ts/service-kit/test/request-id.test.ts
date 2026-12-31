// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { getRequestId, isValidRequestId } from "../src/index.ts";
import { createService, readJson, send } from "./helpers.ts";

const UUID_V4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

function makeApp() {
  const app = createService({ name: "rid-svc", version: "0.1.0", openapi: { enabled: false } });
  app.get("/echo", ({ requestId }) => ({ requestId }));
  app.get("/helper", (ctx) => ({
    requestId: ctx.requestId,
    fromRequest: getRequestId(ctx.request),
    fromContext: getRequestId(ctx),
  }));
  return app;
}

describe("request IDs", () => {
  test("echoes a safe incoming X-Request-ID", async () => {
    const app = makeApp();
    const response = await send(app, "/echo", { headers: { "X-Request-ID": "req-abc_123:xyz" } });
    expect(response.status).toBe(200);
    expect(response.headers.get("x-request-id")).toBe("req-abc_123:xyz");
    expect(await readJson(response)).toEqual({ requestId: "req-abc_123:xyz" });
  });

  test("generates a UUID when X-Request-ID is missing", async () => {
    const app = makeApp();
    const response = await send(app, "/echo");
    const id = response.headers.get("x-request-id");
    expect(id).not.toBeNull();
    expect(id ?? "").toMatch(UUID_V4);
    expect(await readJson(response)).toEqual({ requestId: id });
  });

  test("ignores unsafe incoming X-Request-ID values", async () => {
    const app = makeApp();
    const unsafeValues = ["bad id", "x".repeat(129), "id-\\u00e9"];
    for (const value of unsafeValues) {
      const response = await send(app, "/echo", { headers: { "X-Request-ID": value } });
      const id = response.headers.get("x-request-id") ?? "";
      expect(id).not.toBe(value);
      expect(id).toMatch(UUID_V4);
      expect(await readJson(response)).toEqual({ requestId: id });
    }
  });

  test("isValidRequestId rejects control characters, whitespace and overlong values", () => {
    expect(isValidRequestId("abc-123")).toBe(true);
    expect(isValidRequestId("")).toBe(false);
    expect(isValidRequestId("a b")).toBe(false);
    expect(isValidRequestId("a\tb")).toBe(false);
    expect(isValidRequestId("a\nb")).toBe(false);
    expect(isValidRequestId("a\u0000b")).toBe(false);
    expect(isValidRequestId("id-\\u00e9")).toBe(false);
    expect(isValidRequestId("a".repeat(128))).toBe(true);
    expect(isValidRequestId("a".repeat(129))).toBe(false);
  });

  test("ignores an empty X-Request-ID header", async () => {
    const app = makeApp();
    const response = await send(app, "/echo", { headers: { "X-Request-ID": "" } });
    const id = response.headers.get("x-request-id") ?? "";
    expect(id).not.toBe("");
    expect(id).toMatch(UUID_V4);
  });

  test("accepts the maximum safe length (128 chars)", async () => {
    const app = makeApp();
    const value = "a".repeat(128);
    const response = await send(app, "/echo", { headers: { "X-Request-ID": value } });
    expect(response.headers.get("x-request-id")).toBe(value);
  });

  test("getRequestId reads derived context and bare Request", async () => {
    const app = makeApp();
    const response = await send(app, "/helper", { headers: { "X-Request-ID": "helper-id" } });
    expect(await readJson(response)).toEqual({
      requestId: "helper-id",
      fromRequest: "helper-id",
      fromContext: "helper-id",
    });
  });

  test("404 and error responses also carry the request ID", async () => {
    const app = makeApp();
    app.get("/boom", () => {
      throw new Error("internal failure");
    });

    const notFound = await send(app, "/missing", { headers: { "X-Request-ID": "nf-id" } });
    expect(notFound.status).toBe(404);
    expect(notFound.headers.get("x-request-id")).toBe("nf-id");
    const body = await readJson(notFound);
    expect((body.error as Record<string, unknown>).request_id).toBe("nf-id");

    const failure = await send(app, "/boom", { headers: { "X-Request-ID": "boom-id" } });
    expect(failure.status).toBe(500);
    expect(failure.headers.get("x-request-id")).toBe("boom-id");
    const failureBody = await readJson(failure);
    expect((failureBody.error as Record<string, unknown>).request_id).toBe("boom-id");
  });
});
