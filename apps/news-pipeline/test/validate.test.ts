// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  ALLOWED_PRODUCT_NAMES,
  DEFAULT_VALIDATION_LIMITS,
  extractCodeTexts,
  extractImageUrls,
  extractLinkUrls,
  extractVisibleText,
  stripAllowedLatinTerms,
  validateTranslation,
} from "../src/validate.ts";
import type { Block } from "../src/types.ts";

const SOURCE_BODY = [
  '<p>Minecraft Live returns with news about Creepers and the Nether. <a href="https://www.minecraft.net/en-us/article/next">Read more</a></p>',
  "<ul><li>New biome</li></ul>",
  "<pre><code>give @s diamond 64</code></pre>",
  '<p><img src="https://www.minecraft.net/img/a.jpg" alt="A"></p>',
].join("\n");

const SOURCE_BLOCKS: Block[] = [
  { id: "title", kind: "title", html: "Minecraft Live returns with news" },
  {
    id: "summary",
    kind: "summary",
    html: "Minecraft Live returns with news about Creepers and the Nether.",
  },
  {
    id: "b0",
    kind: "paragraph",
    html: '<p>Minecraft Live returns with news about Creepers and the Nether. <a href="https://www.minecraft.net/en-us/article/next">Read more</a></p>',
  },
  { id: "b1", kind: "list", html: "<ul><li>New biome</li></ul>" },
  { id: "b2", kind: "code", html: "<pre><code>give @s diamond 64</code></pre>" },
  {
    id: "b3",
    kind: "paragraph",
    html: '<p><img src="https://www.minecraft.net/img/a.jpg" alt="A"></p>',
  },
];

function validTranslated(): Block[] {
  return [
    { id: "title", kind: "title", html: "《我的世界》直播带来苦力怕与下界的新消息" },
    {
      id: "summary",
      kind: "summary",
      html: "《我的世界》直播带来关于苦力怕、下界与全新生物群系的最新消息。",
    },
    {
      id: "b0",
      kind: "paragraph",
      html: '<p>《我的世界》直播带来关于苦力怕、下界与全新生物群系的最新消息，玩家可以在主世界探索并阅读更多内容。<a href="https://www.minecraft.net/en-us/article/next">阅读更多</a></p>',
    },
    { id: "b1", kind: "list", html: "<ul><li>全新生物群系</li></ul>" },
    { id: "b2", kind: "code", html: "<pre><code>give @s diamond 64</code></pre>" },
    {
      id: "b3",
      kind: "paragraph",
      html: '<p><img src="https://www.minecraft.net/img/a.jpg" alt="A"></p>',
    },
  ];
}

function errorsFor(translated: Block[], limits?: Record<string, number>): string[] {
  const result = validateTranslation({
    sourceBlocks: SOURCE_BLOCKS,
    translatedBlocks: translated,
    limits,
  });
  if (result.ok) expect(result.errors).toEqual([]);
  return result.errors;
}

describe("validateTranslation", () => {
  test("accepts a structurally faithful zh-CN translation", () => {
    const result = validateTranslation({
      sourceBlocks: SOURCE_BLOCKS,
      translatedBlocks: validTranslated(),
    });
    expect(result.ok).toBe(true);
    expect(result.errors).toEqual([]);
  });

  test("rejects changed, dropped or extra link URLs", () => {
    const changed = validTranslated();
    changed[2] = {
      id: "b0",
      kind: "paragraph",
      html: '<p>《我的世界》直播带来关于苦力怕、下界与全新生物群系的最新消息，玩家可以在主世界探索并阅读更多内容。<a href="https://evil.example/next">阅读更多</a></p>',
    };
    expect(errorsFor(changed)).toContain("link_urls_changed");

    const dropped = validTranslated();
    dropped[2] = {
      id: "b0",
      kind: "paragraph",
      html: "<p>《我的世界》直播带来关于苦力怕、下界与全新生物群系的最新消息，玩家可以在主世界探索并阅读更多内容，阅读更多。</p>",
    };
    expect(errorsFor(dropped)).toContain("link_urls_changed");
  });

  test("rejects changed image URLs", () => {
    const changed = validTranslated();
    changed[5] = {
      id: "b3",
      kind: "paragraph",
      html: '<p><img src="https://www.minecraft.net/img/b.jpg" alt="A"></p>',
    };
    expect(errorsFor(changed)).toContain("image_urls_changed");
  });

  test("rejects changed or removed code blocks", () => {
    const changed = validTranslated();
    changed[4] = { id: "b2", kind: "code", html: "<pre><code>give @s diamond 32</code></pre>" };
    expect(errorsFor(changed)).toContain("code_blocks_changed");

    const removed = validTranslated();
    removed[4] = { id: "b2", kind: "code", html: "<p>代码已移除</p>" };
    expect(errorsFor(removed)).toContain("code_blocks_changed");
  });

  test("rejects leftover English in body and title", () => {
    const englishBody = validTranslated();
    englishBody[2] = SOURCE_BLOCKS[2]!;
    const errors = errorsFor(englishBody);
    expect(errors).toContain("leftover_english");

    const englishTitle = validTranslated();
    englishTitle[0] = { id: "title", kind: "title", html: "Minecraft Live returns with news" };
    expect(errorsFor(englishTitle)).toContain("leftover_english_title");
  });

  test("allows product names in Latin script", () => {
    const translated = validTranslated();
    translated[0] = { id: "title", kind: "title", html: "Minecraft Java 版与 Realms 全新更新" };
    translated[2] = {
      id: "b0",
      kind: "paragraph",
      html: '<p>Minecraft Live 带来关于苦力怕、下界与全新生物群系的最新消息，Minecraft Realms 与 Java 版玩家可以在主世界探索并阅读更多内容。<a href="https://www.minecraft.net/en-us/article/next">阅读更多</a></p>',
    };
    expect(errorsFor(translated)).toEqual([]);
  });

  test("rejects translations that are too short or too long", () => {
    const tooShort = validTranslated();
    tooShort[2] = {
      id: "b0",
      kind: "paragraph",
      html: '<p>短<a href="https://www.minecraft.net/en-us/article/next">读</a></p>',
    };
    tooShort[3] = { id: "b1", kind: "list", html: "<ul><li>短</li></ul>" };
    expect(errorsFor(tooShort)).toContain("length_ratio_out_of_bounds");

    const tooLong = validTranslated();
    tooLong[2] = {
      id: "b0",
      kind: "paragraph",
      html: `<p>${"非".repeat(400)}<a href="https://www.minecraft.net/en-us/article/next">阅读更多</a></p>`,
    };
    expect(errorsFor(tooLong)).toContain("length_ratio_out_of_bounds");
  });

  test("enforces title, summary and body length/structure rules", () => {
    const emptyTitle = validTranslated();
    emptyTitle[0] = { id: "title", kind: "title", html: "   " };
    expect(errorsFor(emptyTitle)).toContain("title_empty");

    const longTitle = validTranslated();
    longTitle[0] = { id: "title", kind: "title", html: "标".repeat(301) };
    expect(errorsFor(longTitle)).toContain("title_too_long");

    const emptySummary = validTranslated();
    emptySummary[1] = { id: "summary", kind: "summary", html: "" };
    expect(errorsFor(emptySummary)).toContain("summary_empty");

    const longSummary = validTranslated();
    longSummary[1] = { id: "summary", kind: "summary", html: "摘".repeat(1001) };
    expect(errorsFor(longSummary)).toContain("summary_too_long");

    const emptyBody = validTranslated();
    for (const id of ["b0", "b1", "b2", "b3"]) {
      const block = emptyBody.find((item) => item.id === id);
      if (block !== undefined) block.html = "";
    }
    const errors = errorsFor(emptyBody);
    expect(errors).toContain("body_empty");
    expect(errors).toContain("length_ratio_out_of_bounds");
  });

  test("detects missing, unexpected and duplicate block ids", () => {
    const missing = validTranslated().filter((block) => block.id !== "b2");
    expect(errorsFor(missing)).toContain("missing_translated_ids:b2");

    const extra = validTranslated();
    extra.push({ id: "b9", kind: "paragraph", html: "<p>额外内容</p>" });
    expect(errorsFor(extra)).toContain("unexpected_translated_ids:b9");

    const duplicate = validTranslated();
    duplicate.push({ id: "b1", kind: "list", html: "<ul><li>重复内容</li></ul>" });
    expect(errorsFor(duplicate)).toContain("duplicate_translated_ids:b1");
  });

  test("exposes limits, extractors and configurable thresholds", () => {
    expect(DEFAULT_VALIDATION_LIMITS.titleMaxLength).toBe(300);
    expect(DEFAULT_VALIDATION_LIMITS.summaryMaxLength).toBe(1000);
    expect(DEFAULT_VALIDATION_LIMITS.minLengthRatio).toBe(0.3);
    expect(DEFAULT_VALIDATION_LIMITS.maxLengthRatio).toBe(2.5);
    expect(DEFAULT_VALIDATION_LIMITS.maxLeftoverEnglishRatio).toBeLessThan(0.5);
    expect(extractLinkUrls(SOURCE_BODY)).toEqual(["https://www.minecraft.net/en-us/article/next"]);
    expect(extractImageUrls(SOURCE_BODY)).toEqual(["https://www.minecraft.net/img/a.jpg"]);
    expect(extractCodeTexts(SOURCE_BODY)).toEqual(["give @s diamond 64", "give @s diamond 64"]);
    expect(extractVisibleText("<p>Hello &amp; <strong>world</strong></p>")).toBe("Hello & world");
    expect(ALLOWED_PRODUCT_NAMES).toContain("Minecraft");
    expect(stripAllowedLatinTerms("Minecraft Update")).toBe("  Update");
    const strict = validTranslated();
    strict[0] = { id: "title", kind: "title", html: "Minecraft Java 版更新" };
    // "Minecraft"/"Java" are stripped, remaining text has Han characters plus no Latin.
    expect(errorsFor(strict)).toEqual([]);
    const strictBody = validTranslated();
    strictBody[2] = {
      id: "b0",
      kind: "paragraph",
      html: '<p>OK 这是中文内容<a href="https://www.minecraft.net/en-us/article/next">阅读更多</a></p>',
    };
    // Lowering the allowed ratio makes leftover Latin fail.
    expect(errorsFor(strictBody, { maxLeftoverEnglishRatio: 0.01 })).toContain("leftover_english");
  });
});
