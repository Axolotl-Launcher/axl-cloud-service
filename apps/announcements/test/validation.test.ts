// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  extractOperator,
  normalizeIsoDateTime,
  validateAnnouncementWrite,
} from "../src/validation.ts";
import { makeWriteBody } from "./helpers.ts";

function expectInvalid(input: unknown, fragment?: string): string[] {
  const result = validateAnnouncementWrite(input);
  expect(result.ok).toBe(false);
  if (result.ok) return [];
  if (fragment !== undefined) {
    expect(result.errors.join("; ")).toContain(fragment);
  }
  return result.errors;
}

function expectValid(input: unknown) {
  const result = validateAnnouncementWrite(input);
  if (!result.ok) throw new Error(`expected valid, got: ${result.errors.join("; ")}`);
  return result.value;
}

describe("announcement write validation", () => {
  test("normalizes a valid document and defaults", () => {
    const body = makeWriteBody();
    const value = expectValid(body);
    expect(value.placements).toEqual(["banner", "list"]);
    expect(value.priority).toBe("normal");
    expect(value.type).toBeNull();
    expect(value.default_lang).toBe("zh-CN");
    expect(value.notify_on_edit).toBe(false);
    expect(value.targeting).toEqual({ all: true });
    expect(value.starts_at).toBeNull();
    expect(value.ends_at).toBeNull();
    expect(value.translations[0]?.title).toBe("欢迎使用 Axolotl");
  });

  test("trims title, summary, content and validates lengths", () => {
    const body = makeWriteBody({
      translations: [
        {
          lang: "zh-CN",
          title: "  Title  ",
          summary: "  summary  ",
          content_markdown: "  body  ",
          action_label: "",
          action_url: null,
        },
      ],
    });
    const value = expectValid(body);
    expect(value.translations[0]?.title).toBe("Title");
    expect(value.translations[0]?.summary).toBe("summary");
    expect(value.translations[0]?.content_markdown).toBe("body");
    expect(value.translations[0]?.action_label).toBeNull();

    expectInvalid(
      makeWriteBody({
        translations: [{ lang: "zh-CN", title: "x".repeat(121), content_markdown: "ok" }],
      }),
      "at most 120",
    );
    expectInvalid(
      makeWriteBody({
        translations: [
          { lang: "zh-CN", title: "ok", summary: "x".repeat(301), content_markdown: "ok" },
        ],
      }),
      "at most 300",
    );
    expectInvalid(
      makeWriteBody({
        translations: [{ lang: "zh-CN", title: "ok", content_markdown: "x".repeat(20_001) }],
      }),
      "at most 20000",
    );
    expectInvalid(
      makeWriteBody({
        translations: [{ lang: "zh-CN", title: "   ", content_markdown: "ok" }],
      }),
      "title",
    );
    expectInvalid(
      makeWriteBody({
        translations: [{ lang: "zh-CN", title: "ok", content_markdown: "   " }],
      }),
      "content_markdown",
    );
  });

  test("validates action label/url pairing and URL safety", () => {
    expectInvalid(
      makeWriteBody({
        translations: [
          {
            lang: "zh-CN",
            title: "ok",
            content_markdown: "ok",
            action_label: "Only label",
          },
        ],
      }),
      "together",
    );
    expectInvalid(
      makeWriteBody({
        translations: [
          {
            lang: "zh-CN",
            title: "ok",
            content_markdown: "ok",
            action_url: "https://axlmc.org",
          },
        ],
      }),
      "together",
    );
    for (const url of [
      "javascript:alert(1)",
      "data:text/html,x",
      "ftp://axlmc.org/file",
      "https://user:{{PASSWORD_example}}@axlmc.org/path",
      "https://axlmc.org/path#fragment",
      "not-a-url",
      `https://axlmc.org/${"a".repeat(2050)}`,
    ]) {
      expectInvalid(
        makeWriteBody({
          translations: [
            {
              lang: "zh-CN",
              title: "ok",
              content_markdown: "ok",
              action_label: "Go",
              action_url: url,
            },
          ],
        }),
        "action_url",
      );
    }
    expectInvalid(
      makeWriteBody({
        translations: [
          {
            lang: "zh-CN",
            title: "ok",
            content_markdown: "ok",
            action_label: "x".repeat(81),
            action_url: "https://axlmc.org",
          },
        ],
      }),
      "at most 80",
    );
  });

  test("validates placements, priority and type", () => {
    expectInvalid(makeWriteBody({ placements: [] }), "placements");
    expectInvalid(makeWriteBody({ placements: ["banner", "banner"] }), "duplicate");
    expectInvalid(makeWriteBody({ placements: ["sidebar"] }), "placements[0]");
    expectInvalid(makeWriteBody({ priority: "urgent" }), "priority");
    expectInvalid(makeWriteBody({ type: "toast" }), "type");
    expect(expectValid(makeWriteBody({ type: "modal" })).type).toBe("modal");
  });

  test("validates targeting selectors and normalizes channels", () => {
    const value = expectValid(
      makeWriteBody({
        targeting: {
          channels: ["stable", "beta"],
          version_range: ">=1.0.0 <2.0.0",
          platforms: ["Windows", "linux"],
          package_kinds: ["installer"],
          recommended_version_range: "^1.10.0",
        },
      }),
    );
    expect(value.targeting.channels).toEqual(["release", "beta"]);
    expect(value.targeting.platforms).toEqual(["windows", "linux"]);

    expectInvalid(makeWriteBody({ targeting: { channels: ["stable", "release"] } }), "duplicate");
    expectInvalid(makeWriteBody({ targeting: { channels: ["nightly"] } }), "channels[0]");
    expectInvalid(makeWriteBody({ targeting: { platforms: ["android"] } }), "platforms[0]");
    expectInvalid(makeWriteBody({ targeting: { package_kinds: ["  "] } }), "package_kinds[0]");
    expectInvalid(makeWriteBody({ targeting: { version_range: "not a range" } }), "version_range");
    expectInvalid(
      makeWriteBody({ targeting: { recommended_version_range: ">=1.0" } }),
      "recommended_version_range",
    );
    expectInvalid(
      makeWriteBody({ targeting: { all: true, channels: ["release"] } }),
      "cannot be combined",
    );
    expectInvalid(makeWriteBody({ targeting: { all: "yes" } }), "targeting.all");
    expectInvalid(makeWriteBody({ targeting: { unknown: true } }), "unknown field");
    expect(expectValid(makeWriteBody({ targeting: {} })).targeting).toEqual({});
  });

  test("validates translations, language tags and default_lang", () => {
    expectInvalid(makeWriteBody({ translations: [] }), "translations");
    expectInvalid(
      makeWriteBody({
        translations: [
          { lang: "zh-CN", title: "a", content_markdown: "a" },
          { lang: "zh-cn", title: "b", content_markdown: "b" },
        ],
      }),
      "duplicate language",
    );
    expectInvalid(
      makeWriteBody({
        translations: [{ lang: "zh_CN", title: "a", content_markdown: "a" }],
      }),
      "BCP 47",
    );
    expectInvalid(
      makeWriteBody({
        translations: [{ lang: "en", title: "a", content_markdown: "a" }],
      }),
      "default_lang",
    );
    expect(
      expectValid(
        makeWriteBody({
          default_lang: "en",
          translations: [{ lang: "en", title: "a", content_markdown: "a" }],
        }),
      ).default_lang,
    ).toBe("en");
  });

  test("validates date-time windows", () => {
    expect(normalizeIsoDateTime("2026-06-01T12:00:00Z")).toBe("2026-06-01T12:00:00.000Z");
    expect(normalizeIsoDateTime("2026-06-01T20:00:00+08:00")).toBe("2026-06-01T12:00:00.000Z");
    expect(normalizeIsoDateTime("2026-02-30T12:00:00Z")).toBeUndefined();
    expect(normalizeIsoDateTime("2026-06-01T12:00:00")).toBeUndefined();

    const value = expectValid(
      makeWriteBody({
        starts_at: "2026-06-01T20:00:00+08:00",
        ends_at: "2026-06-02T00:00:00Z",
      }),
    );
    expect(value.starts_at).toBe("2026-06-01T12:00:00.000Z");
    expect(value.ends_at).toBe("2026-06-02T00:00:00.000Z");

    expectInvalid(
      makeWriteBody({
        starts_at: "2026-06-02T00:00:00Z",
        ends_at: "2026-06-02T00:00:00Z",
      }),
      "ends_at",
    );
    expectInvalid(
      makeWriteBody({
        starts_at: "2026-06-03T00:00:00Z",
        ends_at: "2026-06-02T00:00:00Z",
      }),
      "ends_at",
    );
    expectInvalid(makeWriteBody({ starts_at: "2026-06-01" }), "starts_at");
    expectInvalid({ ...makeWriteBody(), ends_at: 123 }, "ends_at");
  });

  test("rejects unknown fields at every level", () => {
    expectInvalid(makeWriteBody({ extra: true }), "unknown field");
    expectInvalid(
      makeWriteBody({
        translations: [{ lang: "zh-CN", title: "a", content_markdown: "a", unexpected: 1 }],
      }),
      "translations[0].unexpected",
    );
    expectInvalid(makeWriteBody({ targeting: { extra: "x" } }), "targeting.extra");
    expectInvalid(
      makeWriteBody({
        translations: [
          { lang: "zh-CN", title: "a", content_markdown: "a", action_url: null, action_label: 5 },
        ],
      }),
      "action_label",
    );
  });

  test("validates notify_on_edit type", () => {
    expectInvalid({ ...makeWriteBody(), notify_on_edit: "yes" }, "notify_on_edit");
    expect(expectValid(makeWriteBody({ notify_on_edit: true })).notify_on_edit).toBe(true);
  });
});

describe("operator extraction", () => {
  test("prefers header, then body operator, then admin default", () => {
    const headerRequest = new Request("http://localhost/", {
      headers: { "X-Axl-Operator": "  alice  " },
    });
    const fromHeader = extractOperator(headerRequest, { operator: "bob", title: "x" });
    expect(fromHeader.ok).toBe(true);
    if (fromHeader.ok) {
      expect(fromHeader.value.actor).toBe("alice");
      expect(fromHeader.value.body).toEqual({ title: "x" });
    }

    const bodyRequest = new Request("http://localhost/");
    const fromBody = extractOperator(bodyRequest, { operator: " bob ", title: "x" });
    expect(fromBody.ok).toBe(true);
    if (fromBody.ok) {
      expect(fromBody.value.actor).toBe("bob");
      expect(fromBody.value.body).toEqual({ title: "x" });
    }

    const defaultResult = extractOperator(bodyRequest, { title: "x" });
    expect(defaultResult.ok).toBe(true);
    if (defaultResult.ok) expect(defaultResult.value.actor).toBe("admin");

    expect(extractOperator(bodyRequest, { operator: 5 }).ok).toBe(false);
    expect(extractOperator(bodyRequest, { operator: " " }).ok).toBe(false);
  });
});
