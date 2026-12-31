// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { LEGACY_CACHE_CONTROL, LEGACY_CDN_CACHE_CONTROL } from "../src/app.ts";
import {
  createHarness,
  makeTranslation,
  readJson,
  seedAnnouncement,
  sendRequest,
} from "./helpers.ts";

describe("legacy GET /api/public/announcements", () => {
  test("filters by channel alias and exact/range versions and maps legacy fields", async () => {
    const harness = createHarness();
    const baseTime = "2026-06-01T10:00:00.000Z";

    const all = await seedAnnouncement(harness, {
      createdAt: baseTime,
      publishedAt: "2026-06-01T10:00:00.000Z",
      priority: "normal",
      type: "modal",
      translations: [
        makeTranslation({
          lang: "zh-CN",
          title: "全部公告",
          summary: "摘要",
          content_markdown: "正文",
          action_label: "打开",
          action_url: "https://axlmc.org/open",
        }),
      ],
    });
    const releaseOnly = await seedAnnouncement(harness, {
      createdAt: baseTime,
      publishedAt: "2026-06-01T10:01:00.000Z",
      priority: "high",
      targeting: { channels: ["release"] },
    });
    const betaOnly = await seedAnnouncement(harness, {
      createdAt: baseTime,
      publishedAt: "2026-06-01T10:02:00.000Z",
      priority: "critical",
      targeting: { channels: ["beta"] },
    });
    const exactVersion = await seedAnnouncement(harness, {
      createdAt: baseTime,
      publishedAt: "2026-06-01T10:03:00.000Z",
      priority: "normal",
      targeting: { version_range: "1.9.4" },
    });
    const rangeVersion = await seedAnnouncement(harness, {
      createdAt: baseTime,
      publishedAt: "2026-06-01T10:04:00.000Z",
      priority: "low",
      targeting: { version_range: ">=1.0.0 <2.0.0", channels: ["stable", "beta"] as never },
    });
    harness.clock.set("2026-06-01T12:00:00.000Z");

    const response = await sendRequest(
      harness.app,
      "/api/public/announcements?version=1.9.4&channel=stable",
    );
    expect(response.status).toBe(200);
    expect(response.headers.get("cache-control")).toBe(LEGACY_CACHE_CONTROL);
    expect(response.headers.get("cloudflare-cdn-cache-control")).toBe(LEGACY_CDN_CACHE_CONTROL);
    expect(response.headers.get("cdn-cache-control")).toBe(LEGACY_CDN_CACHE_CONTROL);
    expect(response.headers.get("access-control-allow-origin")).toBe("*");
    expect(response.headers.get("etag")).toStartWith('"');

    const body = await readJson(response);
    const announcements = body.announcements as Array<Record<string, unknown>>;
    expect(announcements.map((item) => item.id)).toEqual([
      releaseOnly.id,
      exactVersion.id,
      all.id,
      rangeVersion.id,
    ]);

    const legacyAll = announcements.find((item) => item.id === all.id);
    expect(legacyAll).toEqual({
      id: all.id,
      title: "全部公告",
      summary: "摘要",
      content: "正文",
      type: "modal",
      priority: "normal",
      starts_at: "2026-06-01T10:00:00.000Z",
      ends_at: null,
      target_version: null,
      target_channel: null,
      action_label: "打开",
      action_url: "https://axlmc.org/open",
      published_at: "2026-06-01T10:00:00.000Z",
      updated_at: "2026-06-01T10:00:00.000Z",
    });

    const legacyRelease = announcements.find((item) => item.id === releaseOnly.id);
    expect(legacyRelease?.target_channel).toBe("stable");
    expect(legacyRelease?.target_version).toBeNull();
    expect(legacyRelease?.type).toBe("notification");

    const legacyExact = announcements.find((item) => item.id === exactVersion.id);
    expect(legacyExact?.target_version).toBe("1.9.4");
    expect(legacyExact?.target_channel).toBeNull();

    // Beta query includes beta-only and untargeted/release-range announcements with beta channel.
    const betaResponse = await sendRequest(
      harness.app,
      "/api/public/announcements?version=1.9.4&channel=beta",
    );
    const betaBody = await readJson(betaResponse);
    const betaAnnouncements = betaBody.announcements as Array<Record<string, unknown>>;
    expect(betaAnnouncements.map((item) => item.id)).toEqual([
      betaOnly.id,
      exactVersion.id,
      all.id,
      rangeVersion.id,
    ]);
    expect(betaAnnouncements.find((item) => item.id === betaOnly.id)?.target_channel).toBe("beta");

    // Missing version excludes announcements with version predicates.
    const noVersion = await readJson(
      await sendRequest(harness.app, "/api/public/announcements?channel=stable"),
    );
    const noVersionIds = (noVersion.announcements as Array<Record<string, unknown>>).map(
      (item) => item.id,
    );
    expect(noVersionIds).toEqual([releaseOnly.id, all.id]);

    // Non-matching version excludes range/exact predicates.
    const otherVersion = await readJson(
      await sendRequest(harness.app, "/api/public/announcements?version=2.0.0&channel=stable"),
    );
    const otherIds = (otherVersion.announcements as Array<Record<string, unknown>>).map(
      (item) => item.id,
    );
    expect(otherIds).toEqual([releaseOnly.id, all.id]);

    // No channel excludes announcements that target a specific channel.
    const noChannel = await readJson(
      await sendRequest(harness.app, "/api/public/announcements?version=1.9.4"),
    );
    const noChannelIds = (noChannel.announcements as Array<Record<string, unknown>>).map(
      (item) => item.id,
    );
    expect(noChannelIds).toEqual([exactVersion.id, all.id]);
  });

  test("filters time windows and excludes drafts/withdrawn", async () => {
    const harness = createHarness();
    harness.clock.set("2026-06-01T00:00:00.000Z");

    const active = await seedAnnouncement(harness, {
      createdAt: "2026-06-01T00:00:00.000Z",
      publishedAt: "2026-06-01T00:00:00.000Z",
    });
    const future = await seedAnnouncement(harness, {
      createdAt: "2026-06-01T00:00:00.000Z",
      publishedAt: "2026-06-01T00:00:00.000Z",
      starts_at: "2026-06-02T00:00:00.000Z",
    });
    const expired = await seedAnnouncement(harness, {
      createdAt: "2026-06-01T00:00:00.000Z",
      publishedAt: "2026-06-01T00:00:00.000Z",
      ends_at: "2026-06-01T00:15:00.000Z",
    });
    const draft = await seedAnnouncement(harness, {
      createdAt: "2026-06-01T00:00:00.000Z",
      publish: false,
    });
    const withdrawn = await seedAnnouncement(harness, {
      createdAt: "2026-06-01T00:00:00.000Z",
      publishedAt: "2026-06-01T00:00:00.000Z",
    });
    await harness.repo.withdraw(withdrawn.id, {
      actor: "op",
      request_id: null,
      now: "2026-06-01T00:00:30.000Z",
    });

    harness.clock.set("2026-06-01T00:30:00.000Z");
    const first = await readJson(await sendRequest(harness.app, "/api/public/announcements"));
    const firstIds = (first.announcements as Array<Record<string, unknown>>).map((item) => item.id);
    expect(firstIds).toEqual([active.id]);
    expect(firstIds).not.toContain(future.id);
    expect(firstIds).not.toContain(expired.id);
    expect(firstIds).not.toContain(draft.id);
    expect(firstIds).not.toContain(withdrawn.id);

    harness.clock.set("2026-06-01T01:00:00.000Z");
    const second = await readJson(await sendRequest(harness.app, "/api/public/announcements"));
    const secondIds = (second.announcements as Array<Record<string, unknown>>).map(
      (item) => item.id,
    );
    expect(secondIds).toEqual([active.id]);

    harness.clock.set("2026-06-02T00:00:00.000Z");
    const third = await readJson(await sendRequest(harness.app, "/api/public/announcements"));
    const thirdIds = (third.announcements as Array<Record<string, unknown>>).map((item) => item.id);
    expect(new Set(thirdIds)).toEqual(new Set([future.id, active.id]));
  });

  test("sorts by priority then published_at desc and limits to 200", async () => {
    const harness = createHarness();
    harness.clock.set("2026-06-01T00:00:00.000Z");
    await seedAnnouncement(harness, {
      priority: "low",
      publishedAt: "2026-06-01T00:04:00.000Z",
    });
    await seedAnnouncement(harness, {
      priority: "critical",
      publishedAt: "2026-06-01T00:01:00.000Z",
    });
    await seedAnnouncement(harness, {
      priority: "normal",
      publishedAt: "2026-06-01T00:02:00.000Z",
    });
    await seedAnnouncement(harness, {
      priority: "critical",
      publishedAt: "2026-06-01T00:03:00.000Z",
    });
    await seedAnnouncement(harness, {
      priority: "high",
      publishedAt: "2026-06-01T00:00:00.000Z",
    });

    const response = await readJson(await sendRequest(harness.app, "/api/public/announcements"));
    const priorities = (response.announcements as Array<Record<string, unknown>>).map(
      (item) => `${item.priority}:${item.published_at}`,
    );
    expect(priorities).toEqual([
      "critical:2026-06-01T00:03:00.000Z",
      "critical:2026-06-01T00:01:00.000Z",
      "high:2026-06-01T00:00:00.000Z",
      "normal:2026-06-01T00:02:00.000Z",
      "low:2026-06-01T00:04:00.000Z",
    ]);

    const bulk = createHarness();
    bulk.clock.set("2026-07-01T00:00:00.000Z");
    for (let index = 0; index < 205; index += 1) {
      const stamp = new Date(Date.parse("2026-06-01T00:00:00.000Z") + index * 1000).toISOString();
      await seedAnnouncement(bulk, { createdAt: stamp, publishedAt: stamp });
    }
    const bulkResponse = await readJson(await sendRequest(bulk.app, "/api/public/announcements"));
    expect((bulkResponse.announcements as unknown[]).length).toBe(200);
  });

  test("returns ETag and 304 on If-None-Match", async () => {
    const harness = createHarness();
    await seedAnnouncement(harness);
    const first = await sendRequest(harness.app, "/api/public/announcements");
    expect(first.status).toBe(200);
    const etag = first.headers.get("etag");
    expect(etag).toStartWith('"');
    await first.text();

    const second = await sendRequest(harness.app, "/api/public/announcements", {
      headers: { "If-None-Match": etag ?? "" },
    });
    expect(second.status).toBe(304);
    expect(second.headers.get("etag")).toBe(etag);
    expect(second.headers.get("cache-control")).toBe(LEGACY_CACHE_CONTROL);
    expect(second.headers.get("access-control-allow-origin")).toBe("*");
    expect(await second.text()).toBe("");

    const weak = await sendRequest(harness.app, "/api/public/announcements", {
      headers: { "If-None-Match": `W/${etag}` },
    });
    expect(weak.status).toBe(304);
  });

  test("rejects invalid query parameters with the shared error envelope", async () => {
    const harness = createHarness();
    const badChannel = await sendRequest(harness.app, "/api/public/announcements?channel=nightly", {
      headers: { "X-Request-ID": "legacy-bad-1" },
    });
    expect(badChannel.status).toBe(400);
    expect(badChannel.headers.get("x-request-id")).toBe("legacy-bad-1");
    const body = await readJson(badChannel);
    expect(body).toEqual({
      error: {
        code: "validation_failed",
        message: "channel must be stable or beta",
        request_id: "legacy-bad-1",
      },
    });

    const longVersion = await sendRequest(
      harness.app,
      `/api/public/announcements?version=${"1".repeat(65)}`,
    );
    expect(longVersion.status).toBe(400);
    expect(((await readJson(longVersion)).error as Record<string, unknown>).code).toBe(
      "validation_failed",
    );
  });

  test("handles CORS preflight and HEAD", async () => {
    const harness = createHarness();
    await seedAnnouncement(harness);
    const preflight = await sendRequest(harness.app, "/api/public/announcements", {
      method: "OPTIONS",
      headers: {
        Origin: "https://launcher.example",
        "Access-Control-Request-Method": "GET",
        "Access-Control-Request-Headers": "Accept-Language",
      },
    });
    expect(preflight.status).toBe(204);
    expect(preflight.headers.get("access-control-allow-origin")).toBe("*");
    expect(preflight.headers.get("access-control-allow-methods")).toContain("GET");

    const head = await sendRequest(harness.app, "/api/public/announcements", {
      method: "HEAD",
    });
    expect(head.status).toBe(200);
    expect(head.headers.get("access-control-allow-origin")).toBe("*");
    expect(await head.text()).toBe("");
  });
});
