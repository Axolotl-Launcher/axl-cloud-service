// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { createLogger, createMetricsRegistry, METRICS_CONTENT_TYPE } from "../src/index.ts";
import { createService, send } from "./helpers.ts";

const silentLogger = createLogger({ service: "metrics-svc", level: "error", write: () => {} });

describe("metrics", () => {
  test("registry tracks counters and duration sums per label set", () => {
    const registry = createMetricsRegistry();
    expect(registry.size).toBe(0);
    registry.observe({
      service: "svc",
      method: "get",
      route: "/items/:id",
      status: 200,
      durationMs: 10,
    });
    registry.observe({
      service: "svc",
      method: "GET",
      route: "/items/:id",
      status: 200,
      durationMs: 20,
    });
    registry.observe({
      service: "svc",
      method: "GET",
      route: "raw/path",
      status: "404",
      durationMs: 5,
    });
    expect(registry.size).toBe(2);

    const text = registry.render();
    expect(text).toContain("# TYPE axl_http_requests_total counter");
    expect(text).toContain("# TYPE axl_http_request_duration_seconds_sum counter");
    expect(text).toContain("# TYPE axl_http_request_duration_seconds_count counter");
    expect(text).toContain(
      'axl_http_requests_total{service="svc",method="GET",route="/items/:id",status="200"} 2',
    );
    expect(text).toContain(
      'axl_http_request_duration_seconds_sum{service="svc",method="GET",route="/items/:id",status="200"} 0.03',
    );
    expect(text).toContain(
      'axl_http_request_duration_seconds_count{service="svc",method="GET",route="/items/:id",status="200"} 2',
    );
    expect(text).toContain('route="unmatched",status="404"} 1');

    registry.reset();
    expect(registry.size).toBe(0);
  });

  test("GET /metrics exposes Prometheus text format with normalized route labels", async () => {
    const app = createService({
      name: "metrics-svc",
      version: "0.2.0",
      openapi: { enabled: false },
      logger: silentLogger,
    });
    app.get("/items/:id", ({ params }) => ({ id: params.id }));
    app.get("/broken", () => {
      throw new Error("nope");
    });

    await send(app, "/items/1");
    await send(app, "/items/2");
    await send(app, "/missing-route");
    await send(app, "/broken");
    await send(app, "/healthz");

    const response = await send(app, "/metrics");
    expect(response.status).toBe(200);
    expect(response.headers.get("content-type")).toBe(METRICS_CONTENT_TYPE);
    expect(response.headers.get("cache-control")).toBe("no-store");
    expect(response.headers.get("x-request-id")).not.toBeNull();
    expect(response.headers.get("x-content-type-options")).toBe("nosniff");
    const text = await response.text();

    const itemLabels = 'service="metrics-svc",method="GET",route="/items/:id",status="200"';
    expect(text).toContain(`axl_http_requests_total{${itemLabels}} 2`);
    expect(text).toContain(`axl_http_request_duration_seconds_count{${itemLabels}} 2`);
    expect(text).toMatch(
      new RegExp(
        `axl_http_request_duration_seconds_sum\\{${itemLabels.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}\\} [0-9.eE+-]+`,
      ),
    );
    expect(text).toContain('route="unmatched",status="404"} 1');
    expect(text).toContain('route="/healthz",status="200"} 1');
    expect(text).toContain('route="/broken",status="500"} 1');
    expect(text).not.toContain('route="/items/1"');
    expect(text).not.toContain("missing-route");
    expect(text.startsWith("# HELP axl_http_requests_total")).toBe(true);
  });

  test("preflight requests are counted once with OPTIONS method", async () => {
    const app = createService({
      name: "cors-metrics",
      version: "0.2.0",
      openapi: { enabled: false },
      corsPublic: true,
      logger: silentLogger,
    });
    app.get("/public", () => ({ ok: true }));
    await send(app, "/public", {
      method: "OPTIONS",
      headers: { Origin: "https://x", "Access-Control-Request-Method": "GET" },
    });
    const metrics = await send(app, "/metrics");
    const text = await metrics.text();
    expect(text).toContain('method="OPTIONS"');
    expect(text).toContain('route="/public",status="204"} 1');
  });
});
