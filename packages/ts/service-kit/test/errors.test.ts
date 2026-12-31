// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { t } from "elysia";
import {
  ApiError,
  badRequest,
  conflict,
  createLogger,
  forbidden,
  internal,
  notFound,
  payloadTooLarge,
  sendError,
  serviceUnavailable,
  tooManyRequests,
  unauthorized,
} from "../src/index.ts";
import { createService, flushAfterResponse, readJson, send } from "./helpers.ts";

function makeApp() {
  const logs: string[] = [];
  const logger = createLogger({
    service: "errors-svc",
    level: "debug",
    write: (line) => {
      logs.push(line);
    },
  });
  const app = createService({
    name: "errors-svc",
    version: "0.1.0",
    openapi: { enabled: false },
    logger,
  });
  app.post("/validate", ({ body }) => ({ body }), {
    body: t.Object({ name: t.String() }),
  });
  app.get("/api-error", () => {
    throw new ApiError(409, "conflict", "Resource already exists", { details: { field: "slug" } });
  });
  app.get("/http-error", () => {
    throw tooManyRequests(3);
  });
  app.get("/boom", () => {
    throw new Error("secret detail boom");
  });
  return { app, logs };
}

describe("error envelopes", () => {
  test("unknown routes return 404 NOT_FOUND envelope", async () => {
    const { app } = makeApp();
    const response = await send(app, "/does-not-exist");
    expect(response.status).toBe(404);
    expect(response.headers.get("content-type")).toContain("application/json");
    const body = await readJson(response);
    expect(body).toEqual({
      error: {
        code: "not_found",
        message: "Not found",
        request_id: response.headers.get("x-request-id"),
      },
    });
  });

  test("validation failures return 400 validation_failed envelope", async () => {
    const { app } = makeApp();
    const response = await send(app, "/validate", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ name: 123 }),
    });
    expect(response.status).toBe(400);
    const body = await readJson(response);
    expect(body).toEqual({
      error: {
        code: "validation_failed",
        message: "Request validation failed",
        request_id: response.headers.get("x-request-id"),
      },
    });
  });

  test("malformed JSON returns 400 bad_request envelope", async () => {
    const { app } = makeApp();
    const response = await send(app, "/validate", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: "{not-json",
    });
    expect(response.status).toBe(400);
    const body = await readJson(response);
    expect((body.error as Record<string, unknown>).code).toBe("bad_request");
  });

  test("ApiError keeps status, code, message, details and custom headers", async () => {
    const { app } = makeApp();
    const response = await send(app, "/api-error", { headers: { "X-Request-ID": "apierr" } });
    expect(response.status).toBe(409);
    expect(response.headers.get("x-request-id")).toBe("apierr");
    expect(await readJson(response)).toEqual({
      error: {
        code: "conflict",
        message: "Resource already exists",
        request_id: "apierr",
        details: { field: "slug" },
      },
    });

    const limited = await send(app, "/http-error");
    expect(limited.status).toBe(429);
    expect(limited.headers.get("retry-after")).toBe("3");
    expect((await readJson(limited)) as unknown).toEqual({
      error: {
        code: "too_many_requests",
        message: "Too many requests",
        request_id: limited.headers.get("x-request-id"),
      },
    });
  });

  test("unknown errors return a generic 500 envelope and log the real error", async () => {
    const { app, logs } = makeApp();
    const response = await send(app, "/boom", { headers: { "X-Request-ID": "boom" } });
    expect(response.status).toBe(500);
    const text = await response.text();
    expect(text).not.toContain("secret detail boom");
    expect(text).not.toContain("at ");
    expect(JSON.parse(text) as unknown).toEqual({
      error: {
        code: "internal_error",
        message: "Internal server error",
        request_id: "boom",
      },
    });
    const parsed = logs.map((line) => JSON.parse(line) as Record<string, unknown>);
    const errorLog = parsed.find((entry) => entry.msg === "unhandled_error");
    expect(errorLog).toBeDefined();
    expect(errorLog?.request_id).toBe("boom");
    expect(errorLog?.error_code).toBe("internal_error");
    const loggedError = errorLog?.error as Record<string, unknown>;
    expect(loggedError.message).toBe("secret detail boom");
    expect(typeof loggedError.stack).toBe("string");
    const accessLogs = parsed.filter((entry) => entry.msg === "http_request");
    expect(accessLogs).toHaveLength(1);
    expect(accessLogs[0]?.status).toBe(500);
    expect(accessLogs[0]?.error_code).toBe("internal_error");
  });

  test("factories produce the expected statuses, codes and headers", () => {
    expect(badRequest("invalid_slug", "Bad slug")).toMatchObject({
      status: 400,
      code: "invalid_slug",
      message: "Bad slug",
    });
    expect(unauthorized()).toMatchObject({ status: 401, code: "unauthorized" });
    expect(forbidden()).toMatchObject({ status: 403, code: "forbidden" });
    expect(notFound()).toMatchObject({ status: 404, code: "not_found" });
    expect(conflict()).toMatchObject({ status: 409, code: "conflict" });
    const limited = tooManyRequests(7);
    expect(limited).toMatchObject({ status: 429, code: "too_many_requests" });
    expect(limited.headers["Retry-After"]).toBe("7");
    expect(payloadTooLarge()).toMatchObject({ status: 413, code: "payload_too_large" });
    expect(internal()).toMatchObject({ status: 500, code: "internal_error" });
    expect(serviceUnavailable()).toMatchObject({ status: 503, code: "service_unavailable" });
  });

  test("sendError works with a plain set object", async () => {
    const set: { status?: number | string; headers: Record<string, string | number> } = {
      status: 200,
      headers: {},
    };
    const response = sendError(set, "direct-rid", badRequest("bad_thing", "Bad thing"));
    expect(response.status).toBe(400);
    expect(set.status).toBe(400);
    expect(response.headers.get("x-request-id")).toBe("direct-rid");
    expect(await response.json()).toEqual({
      error: { code: "bad_thing", message: "Bad thing", request_id: "direct-rid" },
    });
    await flushAfterResponse();
  });
});
