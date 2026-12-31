// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  OxynoteSyncInProgressError,
  type OxynoteSyncController,
  type OxynoteSyncStatus,
  type OxynoteSyncSummary,
} from "../src/oxynote-sync.ts";
import { adminRequest, createHarness, readJson, sendRequest } from "./helpers.ts";

function makeSummary(overrides: Partial<OxynoteSyncSummary> = {}): OxynoteSyncSummary {
  return {
    started_at: "2026-06-01T12:00:00.000Z",
    finished_at: "2026-06-01T12:00:01.000Z",
    ok: true,
    documents_scanned: 0,
    tagged_documents: 0,
    groups: [],
    counts: { created: 0, updated: 0, unchanged: 0, withdrawn: 0, rejected: 0 },
    ...overrides,
  };
}

class FakeController implements OxynoteSyncController {
  currentStatus: OxynoteSyncStatus;
  summary: OxynoteSyncSummary;
  runCalls = 0;

  constructor(enabled = true) {
    this.summary = makeSummary();
    this.currentStatus = {
      enabled,
      interval_seconds: 30,
      tag: "axl-announcement",
      last_run: null,
      running: false,
    };
  }

  async run(): Promise<OxynoteSyncSummary> {
    this.runCalls += 1;
    this.currentStatus.running = true;
    this.currentStatus.last_run = this.summary;
    this.currentStatus.running = false;
    return this.summary;
  }

  status(): OxynoteSyncStatus {
    return { ...this.currentStatus };
  }
}

function errorOf(body: Record<string, unknown>): Record<string, unknown> {
  return body.error as Record<string, unknown>;
}

describe("internal Oxynote sync endpoints", () => {
  test("report disabled status and 503 on sync when not configured", async () => {
    const harness = createHarness();
    const statusResponse = await adminRequest(harness, "GET", "/internal/oxynote/status");
    expect(statusResponse.status).toBe(200);
    expect(statusResponse.headers.get("cache-control")).toBe("no-store");
    expect(await readJson(statusResponse)).toEqual({
      enabled: false,
      interval_seconds: 0,
      tag: "axl-announcement",
      last_run: null,
      running: false,
    });

    const syncResponse = await adminRequest(harness, "POST", "/internal/oxynote/sync");
    expect(syncResponse.status).toBe(503);
    expect(errorOf(await readJson(syncResponse)).code).toBe("oxynote_sync_disabled");
  });

  test("require the admin bearer token", async () => {
    const harness = createHarness();
    for (const [method, path] of [
      ["GET", "/internal/oxynote/status"],
      ["POST", "/internal/oxynote/sync"],
    ] as const) {
      const missing = await sendRequest(harness.app, path, { method });
      expect(missing.status).toBe(401);
      expect(errorOf(await readJson(missing)).code).toBe("unauthorized");

      const wrong = await sendRequest(harness.app, path, {
        method,
        headers: { Authorization: "Bearer wrong" },
      });
      expect(wrong.status).toBe(401);

      const unconfigured = createHarness({ adminToken: "" });
      const unconfiguredResponse = await sendRequest(unconfigured.app, path, {
        method,
        headers: { Authorization: "Bearer anything" },
      });
      expect(unconfiguredResponse.status).toBe(503);
      expect(errorOf(await readJson(unconfiguredResponse)).code).toBe("auth_unconfigured");
    }
  });

  test("return status and run summary through an injected controller", async () => {
    const controller = new FakeController(true);
    controller.currentStatus.tag = "custom-tag";
    controller.currentStatus.interval_seconds = 45;
    const harness = createHarness({ oxynoteSync: controller });

    const initialStatus = await readJson(
      await adminRequest(harness, "GET", "/internal/oxynote/status"),
    );
    expect(initialStatus).toEqual({
      enabled: true,
      interval_seconds: 45,
      tag: "custom-tag",
      last_run: null,
      running: false,
    });

    const summary = makeSummary({
      documents_scanned: 2,
      tagged_documents: 1,
      counts: { created: 1, updated: 0, unchanged: 0, withdrawn: 0, rejected: 0 },
      groups: [{ key: "welcome", action: "created", announcement_id: "id-1", revision: 1 }],
    });
    controller.summary = summary;
    const syncResponse = await adminRequest(harness, "POST", "/internal/oxynote/sync");
    expect(syncResponse.status).toBe(200);
    expect(syncResponse.headers.get("cache-control")).toBe("no-store");
    expect(await syncResponse.json()).toEqual(summary);
    expect(controller.runCalls).toBe(1);

    const afterStatus = await readJson(
      await adminRequest(harness, "GET", "/internal/oxynote/status"),
    );
    expect(afterStatus.last_run).toEqual(summary);
    expect(afterStatus.running).toBe(false);
  });

  test("return 409 sync_in_progress for concurrent triggers", async () => {
    let release: (() => void) | undefined;
    let running = false;
    let calls = 0;
    const summary = makeSummary();
    const controller: OxynoteSyncController = {
      async run() {
        calls += 1;
        if (running) throw new OxynoteSyncInProgressError();
        running = true;
        await new Promise<void>((resolve) => {
          release = resolve;
        });
        running = false;
        return summary;
      },
      status() {
        return {
          enabled: true,
          interval_seconds: 60,
          tag: "axl-announcement",
          last_run: null,
          running,
        };
      },
    };
    const harness = createHarness({ oxynoteSync: controller });

    const firstPromise = adminRequest(harness, "POST", "/internal/oxynote/sync");
    await Promise.resolve();
    await Promise.resolve();
    const second = await adminRequest(harness, "POST", "/internal/oxynote/sync");
    expect(second.status).toBe(409);
    expect(errorOf(await readJson(second)).code).toBe("sync_in_progress");
    expect(calls).toBe(2);

    release?.();
    const first = await firstPromise;
    expect(first.status).toBe(200);
    expect(await first.json()).toEqual(summary);
  });

  test("return fatal run summaries with HTTP 200", async () => {
    const harness = createHarness();
    const failure = makeSummary({
      ok: false,
      error: { code: "mcp_http_error", message: "Oxynote MCP request failed with HTTP 401" },
    });
    const controller = new FakeController(true);
    controller.summary = failure;
    const withController = createHarness({ oxynoteSync: controller });
    const response = await adminRequest(withController, "POST", "/internal/oxynote/sync");
    expect(response.status).toBe(200);
    const body = await readJson(response);
    expect(body.ok).toBe(false);
    expect(body.error).toEqual(failure.error);
    expect(harness.app).toBeDefined();
  });
});
