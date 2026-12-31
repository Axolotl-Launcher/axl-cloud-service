// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { createLogger, type LogLevel } from "../src/index.ts";
import { createService, readJson, send } from "./helpers.ts";

function capture(level: LogLevel = "debug", service = "log-svc") {
  const lines: string[] = [];
  const logger = createLogger({
    service,
    level,
    write: (line) => {
      lines.push(line);
    },
  });
  return {
    logger,
    lines,
    records(): Array<Record<string, unknown>> {
      return lines.map((line) => JSON.parse(line) as Record<string, unknown>);
    },
  };
}

describe("structured logger", () => {
  test("filters messages by level and writes one JSON object per line", () => {
    const captureInfo = capture("info");
    captureInfo.logger.debug("hidden-debug");
    captureInfo.logger.info("info-message", { answer: 42 });
    captureInfo.logger.warn("warn-message");
    captureInfo.logger.error("error-message", { error: new Error("failure") });

    expect(captureInfo.lines).toHaveLength(3);
    for (const line of captureInfo.lines) {
      expect(line.endsWith("\n")).toBe(true);
      expect(line.trim().split("\n")).toHaveLength(1);
    }
    const records = captureInfo.records();
    expect(records.map((record) => record.level)).toEqual(["info", "warn", "error"]);
    expect(records[0]).toMatchObject({
      level: "info",
      service: "log-svc",
      msg: "info-message",
      answer: 42,
    });
    expect(typeof records[0]?.ts).toBe("string");
    const loggedError = records[2]?.error as Record<string, unknown>;
    expect(loggedError.message).toBe("failure");
    expect(typeof loggedError.stack).toBe("string");

    const captureError = capture("error");
    expect(captureError.logger.isEnabled("warn")).toBe(false);
    expect(captureError.logger.isEnabled("error")).toBe(true);
    captureError.logger.warn("filtered");
    captureError.logger.error("kept");
    expect(captureError.records().map((record) => record.msg)).toEqual(["kept"]);
  });

  test("handles circular fields without throwing", () => {
    const { logger, lines } = capture("debug");
    const circular: Record<string, unknown> = { name: "loop" };
    circular.self = circular;
    logger.info("circular", { circular });
    expect(lines).toHaveLength(1);
    expect(lines[0]).toContain("[Circular]");
  });
});

describe("service access logging", () => {
  test("emits exactly one access log with required fields and no secrets or bodies", async () => {
    const { logger, lines, records } = capture("debug");
    const app = createService({
      name: "log-svc",
      version: "0.1.0",
      openapi: { enabled: false },
      logger,
    });
    app.post("/items", ({ body }) => ({ received: true, echo: body }));

    const response = await send(app, "/items", {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "X-Request-ID": "log-1",
        Authorization: "Bearer secret-token",
        Cookie: "session=cookie-secret",
      },
      body: JSON.stringify({ secret: "body-secret" }),
    });
    expect(response.status).toBe(200);
    const responseText = await response.text();
    const responseBytes = new TextEncoder().encode(responseText).byteLength;

    const access = records().filter((record) => record.msg === "http_request");
    expect(access).toHaveLength(1);
    expect(access[0]).toMatchObject({
      level: "info",
      service: "log-svc",
      method: "POST",
      path: "/items",
      route: "/items",
      status: 200,
      request_id: "log-1",
      error_code: null,
      content_length: responseBytes,
    });
    expect(typeof access[0]?.latency_ms).toBe("number");
    expect(access[0]?.latency_ms as number).toBeGreaterThanOrEqual(0);

    const allOutput = lines.join("");
    expect(allOutput).not.toContain("secret-token");
    expect(allOutput).not.toContain("cookie-secret");
    expect(allOutput).not.toContain("body-secret");
    expect(allOutput).not.toContain("Authorization");
    expect(allOutput).not.toContain("Cookie");
  });

  test("logs 404 and preflight requests once", async () => {
    const { logger, records } = capture("debug");
    const app = createService({
      name: "log-svc",
      version: "0.1.0",
      openapi: { enabled: false },
      corsPublic: true,
      logger,
    });
    app.get("/public", () => ({ ok: true }));

    await send(app, "/missing");
    await send(app, "/public", {
      method: "OPTIONS",
      headers: { Origin: "https://x", "Access-Control-Request-Method": "GET" },
    });
    await send(app, "/public");

    const access = records().filter((record) => record.msg === "http_request");
    expect(access).toHaveLength(3);
    expect(access[0]).toMatchObject({
      path: "/missing",
      status: 404,
      error_code: "not_found",
      level: "warn",
    });
    expect(access[1]).toMatchObject({
      method: "OPTIONS",
      path: "/public",
      status: 204,
      error_code: null,
    });
    expect(access[2]).toMatchObject({
      method: "GET",
      path: "/public",
      status: 200,
      error_code: null,
    });
  });

  test("rejects invalid logLevel option at startup", () => {
    expect(() =>
      createService({
        name: "svc",
        version: "1.0.0",
        logLevel: "verbose",
        openapi: { enabled: false },
      }),
    ).toThrow(/LOG_LEVEL/);
  });

  test("unhandled errors do not leak details in responses but are logged", async () => {
    const { logger, records } = capture("debug");
    const app = createService({
      name: "log-svc",
      version: "0.1.0",
      openapi: { enabled: false },
      logger,
    });
    app.get("/explode", () => {
      throw new Error("sensitive internal detail");
    });
    const response = await send(app, "/explode", { headers: { "X-Request-ID": "explode" } });
    expect(response.status).toBe(500);
    const body = await response.text();
    expect(body).not.toContain("sensitive internal detail");
    expect(JSON.parse(body) as unknown).toEqual({
      error: { code: "internal_error", message: "Internal server error", request_id: "explode" },
    });
    const unhandled = records().find((record) => record.msg === "unhandled_error");
    expect(unhandled?.request_id).toBe("explode");
    expect(unhandled?.error_code).toBe("internal_error");
    expect(JSON.stringify(unhandled)).toContain("sensitive internal detail");
    const access = records().filter((record) => record.msg === "http_request");
    expect(access).toHaveLength(1);
    expect(access[0]).toMatchObject({ status: 500, error_code: "internal_error", level: "error" });
  });

  test("404 responses use the envelope helper shape in async context", async () => {
    const app = createService({
      name: "svc",
      version: "0.1.0",
      openapi: { enabled: false },
      logger: createLogger({ service: "svc", level: "error", write: () => {} }),
    });
    const response = await send(app, "/nope");
    expect(response.status).toBe(404);
    expect((await readJson(response)).error).toBeDefined();
  });
});
