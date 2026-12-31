// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { createService, readJson, send } from "./helpers.ts";

describe("health endpoints", () => {
  test("GET /healthz reports service liveness", async () => {
    const app = createService({
      name: "announcements",
      version: "1.2.3",
      openapi: { enabled: false },
    });
    const response = await send(app, "/healthz");
    expect(response.status).toBe(200);
    expect(response.headers.get("content-type")).toContain("application/json");
    expect(await readJson(response)).toEqual({
      status: "ok",
      service: "announcements",
      version: "1.2.3",
    });
  });

  test("GET /readyz runs readiness checks and returns ok", async () => {
    const calls: string[] = [];
    const app = createService({
      name: "announcements",
      version: "1.2.3",
      openapi: { enabled: false },
      readinessChecks: [
        {
          name: "database",
          check: () => {
            calls.push("database");
            return true;
          },
        },
        {
          name: "cache",
          check: async () => {
            calls.push("cache");
            return true;
          },
        },
      ],
    });
    const response = await send(app, "/readyz");
    expect(response.status).toBe(200);
    expect(await readJson(response)).toEqual({
      status: "ok",
      checks: [
        { name: "database", ok: true },
        { name: "cache", ok: true },
      ],
    });
    expect(calls).toEqual(["database", "cache"]);
  });

  test("GET /readyz returns 503 degraded when a check is false or throws", async () => {
    const app = createService({
      name: "announcements",
      version: "1.2.3",
      openapi: { enabled: false },
      readinessChecks: [
        { name: "database", check: () => false },
        {
          name: "queue",
          check: async () => {
            throw new Error("queue unavailable");
          },
        },
        { name: "disk", check: () => true },
      ],
    });
    const response = await send(app, "/readyz");
    expect(response.status).toBe(503);
    expect(await readJson(response)).toEqual({
      status: "degraded",
      checks: [
        { name: "database", ok: false },
        { name: "queue", ok: false },
        { name: "disk", ok: true },
      ],
    });
  });

  test("GET /readyz with no checks is ready", async () => {
    const app = createService({ name: "svc", version: "0.1.0", openapi: { enabled: false } });
    const response = await send(app, "/readyz");
    expect(response.status).toBe(200);
    expect(await readJson(response)).toEqual({ status: "ok", checks: [] });
  });
});
