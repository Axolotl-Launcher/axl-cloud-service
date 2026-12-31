// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { V1_CACHE_CONTROL } from "../src/app.ts";
import type {
  RecommendedVersionResolveContext,
  RecommendedVersionResolver,
} from "../src/resolver.ts";
import {
  createHarness,
  makeTranslation,
  readJson,
  seedAnnouncement,
  sendRequest,
} from "./helpers.ts";

const NOW = "2026-06-01T12:00:00.000Z";

function makeResolver(
  handler: (context: RecommendedVersionResolveContext) => Promise<string | null> | string | null,
): { resolver: RecommendedVersionResolver; calls: RecommendedVersionResolveContext[] } {
  const calls: RecommendedVersionResolveContext[] = [];
  return {
    calls,
    resolver: {
      resolve: async (context) => {
        calls.push(context);
        return handler(context);
      },
    },
  };
}

describe("GET /v1/announcements", () => {
  test("validates client context query parameters", async () => {
    const harness = createHarness();
    harness.clock.set(NOW);

    const cases: Array<[string, string]> = [
      ["/v1/announcements", "invalid_client_context"],
      ["/v1/announcements?version=1.9.4", "invalid_client_context"],
      ["/v1/announcements?channel=stable", "invalid_client_context"],
      ["/v1/announcements?version=not-semver&channel=stable", "invalid_client_context"],
      ["/v1/announcements?version=1.9.4&channel=nightly", "invalid_client_context"],
      ["/v1/announcements?version=1.9.4&channel=stable&lang=zh_CN", "validation_failed"],
      ["/v1/announcements?version=1.9.4&channel=stable&priority=maybe", "validation_failed"],
      [`/v1/announcements?version=${"1".repeat(65)}&channel=stable`, "invalid_client_context"],
      [
        "/v1/announcements?version=1.9.4&channel=stable&platform=" + "p".repeat(33),
        "invalid_client_context",
      ],
      ["/v1/announcements?version=1.9.4&channel=stable&install_id=", "invalid_client_context"],
    ];
    for (const [path, expectedCode] of cases) {
      const response = await sendRequest(harness.app, path, {
        headers: { "X-Request-ID": "ctx-test" },
      });
      expect(response.status).toBe(400);
      const body = await readJson(response);
      expect(body).toEqual({
        error: {
          code: expectedCode,
          message: expect.any(String),
          request_id: "ctx-test",
        },
      });
    }
  });

  test("applies targeting predicates including channels, version, platform and package kind", async () => {
    const harness = createHarness();
    harness.clock.set(NOW);

    const all = await seedAnnouncement(harness, {
      priority: "low",
      publishedAt: "2026-06-01T10:00:00.000Z",
    });
    const release = await seedAnnouncement(harness, {
      priority: "normal",
      targeting: { channels: ["release"] },
      publishedAt: "2026-06-01T10:01:00.000Z",
    });
    const beta = await seedAnnouncement(harness, {
      priority: "normal",
      targeting: { channels: ["beta"] },
      publishedAt: "2026-06-01T10:02:00.000Z",
    });
    const canary = await seedAnnouncement(harness, {
      priority: "normal",
      targeting: { channels: ["canary"] },
      publishedAt: "2026-06-01T10:03:00.000Z",
    });
    const range = await seedAnnouncement(harness, {
      priority: "normal",
      targeting: { version_range: ">=1.9.0 <2.0.0" },
      publishedAt: "2026-06-01T10:04:00.000Z",
    });
    const windows = await seedAnnouncement(harness, {
      priority: "normal",
      targeting: { platforms: ["windows"] },
      publishedAt: "2026-06-01T10:05:00.000Z",
    });
    const installer = await seedAnnouncement(harness, {
      priority: "normal",
      targeting: { package_kinds: ["installer"] },
      publishedAt: "2026-06-01T10:06:00.000Z",
    });
    const combo = await seedAnnouncement(harness, {
      priority: "normal",
      targeting: {
        channels: ["release"],
        version_range: ">=1.9.0",
        platforms: ["windows"],
        package_kinds: ["installer"],
      },
      publishedAt: "2026-06-01T10:07:00.000Z",
    });
    const recommended = await seedAnnouncement(harness, {
      priority: "normal",
      targeting: { recommended_version_range: ">=1.10.0" },
      publishedAt: "2026-06-01T10:08:00.000Z",
    });
    // Excluded lifecycle states.
    await seedAnnouncement(harness, { publish: false });
    const withdrawn = await seedAnnouncement(harness, {});
    await harness.repo.withdraw(withdrawn.id, {
      actor: "op",
      request_id: null,
      now: NOW,
    });
    await seedAnnouncement(harness, { starts_at: "2026-06-02T00:00:00.000Z" });
    await seedAnnouncement(harness, { ends_at: "2026-06-01T11:00:00.000Z" });

    const fake = makeResolver(() => "1.10.0");
    const withResolver = createHarness({ repo: harness.repo, resolver: fake.resolver });
    withResolver.clock.set(NOW);

    const full = await readJson(
      await sendRequest(
        withResolver.app,
        "/v1/announcements?version=1.9.4&channel=stable&platform=windows&package_kind=installer",
      ),
    );
    const fullIds = (full.announcements as Array<Record<string, unknown>>).map((item) => item.id);
    expect(new Set(fullIds)).toEqual(
      new Set([all.id, release.id, range.id, windows.id, installer.id, combo.id, recommended.id]),
    );
    expect(fullIds).not.toContain(beta.id);
    expect(fullIds).not.toContain(canary.id);

    const noOptional = await readJson(
      await sendRequest(withResolver.app, "/v1/announcements?version=1.9.4&channel=stable"),
    );
    const noOptionalIds = (noOptional.announcements as Array<Record<string, unknown>>).map(
      (item) => item.id,
    );
    expect(new Set(noOptionalIds)).toEqual(new Set([all.id, release.id, range.id, recommended.id]));

    const betaFull = await readJson(
      await sendRequest(
        withResolver.app,
        "/v1/announcements?version=1.9.4&channel=beta&platform=windows&package_kind=installer",
      ),
    );
    const betaIds = (betaFull.announcements as Array<Record<string, unknown>>).map(
      (item) => item.id,
    );
    expect(new Set(betaIds)).toEqual(
      new Set([all.id, beta.id, range.id, windows.id, installer.id, recommended.id]),
    );

    const canaryFull = await readJson(
      await sendRequest(withResolver.app, "/v1/announcements?version=2.0.0&channel=canary"),
    );
    const canaryIds = (canaryFull.announcements as Array<Record<string, unknown>>).map(
      (item) => item.id,
    );
    // No platform/package_kind context: untargeted, canary-specific and recommended match.
    expect(new Set(canaryIds)).toEqual(new Set([all.id, canary.id, recommended.id]));
  });

  test("evaluates recommended_version_range with resolver, caching per request and excluding on failure", async () => {
    const harness = createHarness();
    harness.clock.set(NOW);
    const recommendedLow = await seedAnnouncement(harness, {
      priority: "high",
      targeting: { recommended_version_range: ">=1.10.0" },
      publishedAt: "2026-06-01T10:00:00.000Z",
    });
    const recommendedHigh = await seedAnnouncement(harness, {
      priority: "high",
      targeting: { recommended_version_range: ">=1.11.0" },
      publishedAt: "2026-06-01T10:01:00.000Z",
    });
    const regular = await seedAnnouncement(harness, {
      priority: "high",
      publishedAt: "2026-06-01T10:02:00.000Z",
    });

    const success = makeResolver(() => "1.10.5");
    const successHarness = createHarness({ repo: harness.repo, resolver: success.resolver });
    successHarness.clock.set(NOW);
    const successBody = await readJson(
      await sendRequest(
        successHarness.app,
        "/v1/announcements?version=1.9.4&channel=release&platform=windows&package_kind=installer&install_id=abc&priority=true",
      ),
    );
    const successIds = (successBody.announcements as Array<Record<string, unknown>>).map(
      (item) => item.id,
    );
    expect(successIds).toEqual([regular.id, recommendedLow.id]);
    expect(successIds).not.toContain(recommendedHigh.id);
    expect(success.calls).toHaveLength(1);
    expect(success.calls[0]).toEqual({
      version: "1.9.4",
      channel: "release",
      platform: "windows",
      package_kind: "installer",
      install_id: "abc",
      priority: true,
    });

    const lower = makeResolver(() => "1.9.0");
    const lowerHarness = createHarness({ repo: harness.repo, resolver: lower.resolver });
    lowerHarness.clock.set(NOW);
    const lowerBody = await readJson(
      await sendRequest(lowerHarness.app, "/v1/announcements?version=1.9.4&channel=stable"),
    );
    expect(
      (lowerBody.announcements as Array<Record<string, unknown>>).map((item) => item.id),
    ).toEqual([regular.id]);

    const nullResolver = makeResolver(() => null);
    const nullHarness = createHarness({ repo: harness.repo, resolver: nullResolver.resolver });
    nullHarness.clock.set(NOW);
    const nullBody = await readJson(
      await sendRequest(nullHarness.app, "/v1/announcements?version=1.9.4&channel=stable"),
    );
    expect(
      (nullBody.announcements as Array<Record<string, unknown>>).map((item) => item.id),
    ).toEqual([regular.id]);

    const failing = makeResolver(() => {
      throw new Error("upstream down");
    });
    const failingHarness = createHarness({ repo: harness.repo, resolver: failing.resolver });
    failingHarness.clock.set(NOW);
    const failingResponse = await sendRequest(
      failingHarness.app,
      "/v1/announcements?version=1.9.4&channel=stable",
    );
    expect(failingResponse.status).toBe(200);
    const failingBody = await readJson(failingResponse);
    expect(
      (failingBody.announcements as Array<Record<string, unknown>>).map((item) => item.id),
    ).toEqual([regular.id]);
    expect(failing.calls).toHaveLength(1);
  });

  test("does not call resolver when no recommended candidate matches basic targeting", async () => {
    const base = createHarness();
    base.clock.set(NOW);
    await seedAnnouncement(base, {
      targeting: { recommended_version_range: ">=1.10.0", channels: ["beta"] },
    });
    const fake = makeResolver(() => "1.10.0");
    const harness = createHarness({ repo: base.repo, resolver: fake.resolver });
    harness.clock.set(NOW);
    await sendRequest(harness.app, "/v1/announcements?version=1.9.4&channel=release");
    expect(fake.calls).toHaveLength(0);
  });

  test("resolves translations with fallback, renders sanitized content and exposes the contract shape", async () => {
    const harness = createHarness();
    harness.clock.set(NOW);
    const record = await seedAnnouncement(harness, {
      priority: "high",
      type: "notification",
      placements: ["banner"],
      targeting: { channels: ["release"], version_range: ">=1.0.0" },
      default_lang: "zh-CN",
      translations: [
        makeTranslation({
          lang: "zh-CN",
          title: "中文标题",
          summary: "中文摘要",
          content_markdown:
            "## 更新\n\n阅读 [指南](https://axlmc.org/guide) 和 <script>alert(1)</script>。",
          action_label: "查看",
          action_url: "https://axlmc.org/more",
        }),
        makeTranslation({
          lang: "en",
          title: "English title",
          summary: null,
          content_markdown: "Hello **world**",
        }),
      ],
      publishedAt: "2026-06-01T11:00:00.000Z",
    });

    const response = await sendRequest(
      harness.app,
      "/v1/announcements?version=1.9.4&channel=release&lang=en",
    );
    expect(response.status).toBe(200);
    expect(response.headers.get("cache-control")).toBe(V1_CACHE_CONTROL);
    expect(response.headers.get("access-control-allow-origin")).toBe("*");
    expect(response.headers.get("etag")).toStartWith('"');
    const body = await readJson(response);
    const announcements = body.announcements as Array<Record<string, unknown>>;
    expect(announcements).toHaveLength(1);
    const wire = announcements[0]!;
    expect(wire.id).toBe(record.id);
    expect(wire.revision).toBe(2);
    expect(wire.notify_revision).toBe(1);
    expect(wire.status).toBe("active");
    expect(wire.placements).toEqual(["banner"]);
    expect(wire.priority).toBe("high");
    expect(wire.type).toBe("notification");
    expect(wire.starts_at).toBe("2026-06-01T11:00:00.000Z");
    expect(wire.published_at).toBe("2026-06-01T11:00:00.000Z");
    expect("ends_at" in wire).toBe(false);
    expect(wire.updated_at).toBe("2026-06-01T11:00:00.000Z");
    expect("source" in wire).toBe(false);
    expect(wire.targeting).toEqual({ channels: ["release"], version_range: ">=1.0.0" });
    const translations = wire.translations as Array<Record<string, unknown>>;
    expect(translations).toHaveLength(2);
    expect(translations[0]).toMatchObject({
      lang: "zh-CN",
      title: "中文标题",
      summary: "中文摘要",
      content_markdown: expect.any(String),
      action_label: "查看",
      action_url: "https://axlmc.org/more",
    });
    expect(translations[1]).toMatchObject({ lang: "en", title: "English title" });
    expect("summary" in (translations[1] ?? {})).toBe(false);
    expect(wire.resolved).toEqual({
      lang: "en",
      title: "English title",
      content_html: "<p>Hello <strong>world</strong></p>",
      links: [],
    });

    const frBody = await readJson(
      await sendRequest(harness.app, "/v1/announcements?version=1.9.4&channel=release&lang=fr"),
    );
    const frWire = (frBody.announcements as Array<Record<string, unknown>>)[0]!;
    const frResolved = frWire.resolved as Record<string, unknown>;
    expect(frResolved.lang).toBe("zh-CN");
    expect(frResolved.title).toBe("中文标题");
    expect(frResolved.summary).toBe("中文摘要");
    expect(String(frResolved.content_html)).toContain('href="https://axlmc.org/guide"');
    expect(String(frResolved.content_html)).not.toContain("<script");
    expect(frResolved.links).toEqual([
      { url: "https://axlmc.org/guide", domain: "axlmc.org", label: "指南" },
    ]);

    const defaultBody = await readJson(
      await sendRequest(harness.app, "/v1/announcements?version=1.9.4&channel=release"),
    );
    const defaultWire = (defaultBody.announcements as Array<Record<string, unknown>>)[0]!;
    expect((defaultWire.resolved as Record<string, unknown>).lang).toBe("zh-CN");
  });

  test("sorts by priority and publication time, filters priority=true and caps at 200", async () => {
    const harness = createHarness();
    harness.clock.set(NOW);
    const low = await seedAnnouncement(harness, {
      priority: "low",
      publishedAt: "2026-06-01T10:04:00.000Z",
    });
    const criticalOld = await seedAnnouncement(harness, {
      priority: "critical",
      publishedAt: "2026-06-01T10:00:00.000Z",
    });
    const high = await seedAnnouncement(harness, {
      priority: "high",
      publishedAt: "2026-06-01T10:02:00.000Z",
    });
    const criticalNew = await seedAnnouncement(harness, {
      priority: "critical",
      publishedAt: "2026-06-01T10:03:00.000Z",
    });
    const normal = await seedAnnouncement(harness, {
      priority: "normal",
      publishedAt: "2026-06-01T10:01:00.000Z",
    });

    const ordered = await readJson(
      await sendRequest(harness.app, "/v1/announcements?version=1.0.0&channel=stable"),
    );
    expect(
      (ordered.announcements as Array<Record<string, unknown>>).map((item) => item.id),
    ).toEqual([criticalNew.id, criticalOld.id, high.id, normal.id, low.id]);

    const priorityOnly = await readJson(
      await sendRequest(
        harness.app,
        "/v1/announcements?version=1.0.0&channel=stable&priority=true",
      ),
    );
    expect(
      (priorityOnly.announcements as Array<Record<string, unknown>>).map((item) => item.id),
    ).toEqual([criticalNew.id, criticalOld.id, high.id]);

    const priorityFalse = await readJson(
      await sendRequest(
        harness.app,
        "/v1/announcements?version=1.0.0&channel=stable&priority=false",
      ),
    );
    expect((priorityFalse.announcements as unknown[]).length).toBe(5);

    const bulk = createHarness();
    bulk.clock.set("2026-07-01T00:00:00.000Z");
    for (let index = 0; index < 205; index += 1) {
      await seedAnnouncement(bulk, {
        publishedAt: new Date(Date.parse("2026-06-01T00:00:00.000Z") + index * 1000).toISOString(),
      });
    }
    const capped = await readJson(
      await sendRequest(bulk.app, "/v1/announcements?version=1.0.0&channel=stable"),
    );
    expect((capped.announcements as unknown[]).length).toBe(200);
  });

  test("serves strong ETag and 304 conditional responses", async () => {
    const harness = createHarness();
    harness.clock.set(NOW);
    await seedAnnouncement(harness, {
      translations: [
        makeTranslation({ lang: "zh-CN", title: "中文" }),
        makeTranslation({ lang: "en", title: "English" }),
      ],
    });
    const first = await sendRequest(harness.app, "/v1/announcements?version=1.9.4&channel=stable");
    expect(first.status).toBe(200);
    const etag = first.headers.get("etag");
    expect(etag).toStartWith('"');
    expect(first.headers.get("cache-control")).toBe(V1_CACHE_CONTROL);
    const body = await first.text();
    expect(body.length).toBeGreaterThan(0);

    const conditional = await sendRequest(
      harness.app,
      "/v1/announcements?version=1.9.4&channel=stable",
      { headers: { "If-None-Match": etag ?? "" } },
    );
    expect(conditional.status).toBe(304);
    expect(conditional.headers.get("etag")).toBe(etag);
    expect(conditional.headers.get("cache-control")).toBe(V1_CACHE_CONTROL);
    expect(conditional.headers.get("access-control-allow-origin")).toBe("*");
    expect(await conditional.text()).toBe("");

    const weak = await sendRequest(harness.app, "/v1/announcements?version=1.9.4&channel=stable", {
      headers: { "If-None-Match": `W/${etag}` },
    });
    expect(weak.status).toBe(304);

    const differentLang = await sendRequest(
      harness.app,
      "/v1/announcements?version=1.9.4&channel=stable&lang=en",
    );
    expect(differentLang.status).toBe(200);
    expect(differentLang.headers.get("etag")).not.toBe(etag);
    await differentLang.text();
  });
});
