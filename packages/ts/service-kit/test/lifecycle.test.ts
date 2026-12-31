// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { createLogger, type Logger } from "../src/index.ts";
import { createService, readJson, send } from "./helpers.ts";

function captureLogger(): { logger: Logger; records: () => Array<Record<string, unknown>> } {
  const lines: string[] = [];
  const logger = createLogger({
    service: "lifecycle",
    level: "debug",
    write: (line) => {
      lines.push(line);
    },
  });
  return {
    logger,
    records: () => lines.map((line) => JSON.parse(line) as Record<string, unknown>),
  };
}

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

describe("body size limit", () => {
  test("accepts bodies at or below maxBodyBytes and returns 413 above it", async () => {
    const { logger } = captureLogger();
    const app = createService({
      name: "body-svc",
      version: "0.1.0",
      openapi: { enabled: false },
      maxBodyBytes: 32,
      logger,
    });
    app.post("/echo", ({ body }) => ({ body }));

    const smallBody = JSON.stringify({ message: "hi" });
    expect(new TextEncoder().encode(smallBody).byteLength).toBeLessThanOrEqual(32);
    const ok = await send(app, "/echo", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: smallBody,
    });
    expect(ok.status).toBe(200);
    expect(await readJson(ok)).toEqual({ body: { message: "hi" } });

    const largeBody = JSON.stringify({ message: "x".repeat(64) });
    const rejected = await send(app, "/echo", {
      method: "POST",
      headers: { "content-type": "application/json", "X-Request-ID": "too-big" },
      body: largeBody,
    });
    expect(rejected.status).toBe(413);
    expect(rejected.headers.get("x-request-id")).toBe("too-big");
    expect(rejected.headers.get("x-content-type-options")).toBe("nosniff");
    expect(await readJson(rejected)).toEqual({
      error: {
        code: "payload_too_large",
        message: "Payload too large",
        request_id: "too-big",
      },
    });
  });

  test("rejects oversized declared Content-Length early", async () => {
    const app = createService({
      name: "body-svc",
      version: "0.1.0",
      openapi: { enabled: false },
      maxBodyBytes: 10,
      logger: captureLogger().logger,
    });
    app.post("/echo", ({ body }) => ({ body }));
    const response = await send(
      app,
      new Request("http://localhost/echo", {
        method: "POST",
        headers: { "content-type": "text/plain", "content-length": "100" },
        body: "tiny",
      }),
    );
    expect(response.status).toBe(413);
  });

  test("defaults to a 1 MiB limit", async () => {
    const app = createService({
      name: "default-limit",
      version: "0.1.0",
      openapi: { enabled: false },
      logger: captureLogger().logger,
    });
    app.post("/echo", ({ body }) => ({ received: Boolean(body) }));
    const body = "x".repeat(1024 * 1024 + 1);
    const response = await send(app, "/echo", {
      method: "POST",
      headers: { "content-type": "text/plain" },
      body,
    });
    expect(response.status).toBe(413);
    expect(((await readJson(response)).error as Record<string, unknown>).code).toBe(
      "payload_too_large",
    );
  });
});

describe("request timeout", () => {
  test("returns a 504 envelope and logs once when a handler exceeds requestTimeoutMs", async () => {
    const { logger, records } = captureLogger();
    const app = createService({
      name: "timeout-svc",
      version: "0.1.0",
      openapi: { enabled: false },
      requestTimeoutMs: 20,
      logger,
    });
    app.get("/slow", async () => {
      await delay(70);
      return { ok: true };
    });
    app.get("/fast", () => ({ ok: true }));

    const slow = await send(app, "/slow", { headers: { "X-Request-ID": "slow-1" } });
    expect(slow.status).toBe(504);
    expect(slow.headers.get("x-request-id")).toBe("slow-1");
    expect(slow.headers.get("x-content-type-options")).toBe("nosniff");
    expect(await readJson(slow)).toEqual({
      error: {
        code: "request_timeout",
        message: "Request timed out",
        request_id: "slow-1",
      },
    });

    const fast = await send(app, "/fast");
    expect(fast.status).toBe(200);
    expect(await readJson(fast)).toEqual({ ok: true });

    await delay(90);
    const slowLogs = records().filter(
      (record) => record.msg === "http_request" && record.path === "/slow",
    );
    expect(slowLogs).toHaveLength(1);
    expect(slowLogs[0]).toMatchObject({
      status: 504,
      error_code: "request_timeout",
      request_id: "slow-1",
      level: "error",
    });
  });

  test("timeout applies when listening through Bun.serve", async () => {
    const app = createService({
      name: "listen-timeout",
      version: "0.1.0",
      openapi: { enabled: false },
      requestTimeoutMs: 25,
      logger: captureLogger().logger,
    });
    app.get("/slow", async () => {
      await delay(80);
      return { ok: true };
    });
    app.listen({ port: 0, hostname: "127.0.0.1" });
    const server = app.server as unknown as { port: number } | null;
    try {
      expect(server).not.toBeNull();
      const port = server?.port;
      const response = await fetch(`http://127.0.0.1:${port}/slow`, {
        headers: { "X-Request-ID": "listen-slow" },
      });
      expect(response.status).toBe(504);
      expect(response.headers.get("x-request-id")).toBe("listen-slow");
      expect(await response.json()).toEqual({
        error: { code: "request_timeout", message: "Request timed out", request_id: "listen-slow" },
      });
    } finally {
      await app.stop();
    }
    await delay(100);
  });
});
