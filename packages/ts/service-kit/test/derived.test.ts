// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { createLogger, createService } from "../src/index.ts";
import { readJson, send } from "./helpers.ts";

const silentLogger = createLogger({ service: "derived", level: "error", write: () => {} });

describe("derived context values", () => {
  test("trustProxy reads client IP from X-Forwarded-For and X-Real-IP", async () => {
    const app = createService({
      name: "derived",
      version: "0.1.0",
      openapi: { enabled: false },
      trustProxy: true,
      logger: silentLogger,
    });
    app.get("/whoami", ({ clientIp, requestId }) => ({ clientIp, requestId }));

    const forwarded = await send(app, "/whoami", {
      headers: { "X-Forwarded-For": "203.0.113.9, 10.0.0.1", "X-Request-ID": "ip-1" },
    });
    expect(await readJson(forwarded)).toEqual({ clientIp: "203.0.113.9", requestId: "ip-1" });

    const realIp = await send(app, "/whoami", { headers: { "X-Real-IP": "198.51.100.7" } });
    expect(((await readJson(realIp)).clientIp as string) === "198.51.100.7").toBe(true);

    const none = await send(app, "/whoami");
    expect((await readJson(none)).clientIp).toBeNull();
  });

  test("without trustProxy forwarded headers are ignored", async () => {
    const app = createService({
      name: "derived",
      version: "0.1.0",
      openapi: { enabled: false },
      logger: silentLogger,
    });
    app.get("/whoami", ({ clientIp }) => ({ clientIp }));
    const response = await send(app, "/whoami", {
      headers: { "X-Forwarded-For": "203.0.113.9", "X-Real-IP": "203.0.113.10" },
    });
    expect(await readJson(response)).toEqual({ clientIp: null });
  });

  test("requestTimeoutMs 0 disables the timeout wrapper", async () => {
    const app = createService({
      name: "no-timeout",
      version: "0.1.0",
      openapi: { enabled: false },
      requestTimeoutMs: 0,
      logger: silentLogger,
    });
    app.get("/ok", () => ({ ok: true }));
    const response = await send(app, "/ok");
    expect(response.status).toBe(200);
  });

  test("rejects invalid service options", () => {
    expect(() => createService({ name: "", version: "1.0.0" })).toThrow(TypeError);
    expect(() => createService({ name: "svc", version: "" })).toThrow(TypeError);
    expect(() =>
      createService({
        name: "svc",
        version: "1.0.0",
        maxBodyBytes: -1,
        openapi: { enabled: false },
      }),
    ).toThrow(RangeError);
    expect(() =>
      createService({
        name: "svc",
        version: "1.0.0",
        requestTimeoutMs: -5,
        openapi: { enabled: false },
      }),
    ).toThrow(RangeError);
  });
});
