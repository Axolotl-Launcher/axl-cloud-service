// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { createLogger } from "../src/index.ts";
import { createService, readJson, send } from "./helpers.ts";

const silentLogger = createLogger({ service: "openapi-test", level: "error", write: () => {} });

describe("OpenAPI documentation", () => {
  test("is mounted at /openapi with JSON at /openapi/json by default", async () => {
    const app = createService({
      name: "announcements",
      version: "2.1.0",
      logger: silentLogger,
    });
    app.get("/ping", () => ({ pong: true }));

    const json = await send(app, "/openapi/json");
    expect(json.status).toBe(200);
    expect(json.headers.get("x-request-id")).not.toBeNull();
    expect(json.headers.get("x-content-type-options")).toBe("nosniff");
    const spec = await readJson(json);
    expect((spec.info as Record<string, unknown>).title).toBe("announcements");
    expect((spec.info as Record<string, unknown>).version).toBe("2.1.0");
    expect((spec.info as Record<string, unknown>).description).toBe("announcements service");
    expect(spec.openapi).toMatch(/^3\./);
    const paths = spec.paths as Record<string, unknown>;
    expect(paths["/ping"]).toBeDefined();
    expect(paths["/healthz"]).toBeDefined();
    expect(paths["/readyz"]).toBeDefined();
    expect(paths["/metrics"]).toBeDefined();

    const ui = await send(app, "/openapi");
    expect(ui.status).toBe(200);
    expect(ui.headers.get("content-type")).toContain("text/html");
    expect(await ui.text()).toContain("announcements");
  });

  test("supports custom title and description", async () => {
    const app = createService({
      name: "svc",
      version: "1.0.0",
      logger: silentLogger,
      openapi: {
        enabled: true,
        title: "Announcements API",
        description: "Public announcements service",
      },
    });
    const response = await send(app, "/openapi/json");
    expect(response.status).toBe(200);
    const spec = await readJson(response);
    expect(spec.info).toEqual({
      title: "Announcements API",
      description: "Public announcements service",
      version: "1.0.0",
    });
  });

  test("openapi disabled leaves /openapi/json as a 404 envelope", async () => {
    const app = createService({
      name: "svc",
      version: "1.0.0",
      openapi: { enabled: false },
      logger: silentLogger,
    });
    const response = await send(app, "/openapi/json");
    expect(response.status).toBe(404);
    const body = await readJson(response);
    expect((body.error as Record<string, unknown>).code).toBe("not_found");
  });
});
