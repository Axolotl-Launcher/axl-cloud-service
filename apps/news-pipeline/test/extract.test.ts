// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  extractArticle,
  ExtractionError,
  resolveSafeUrl,
  sanitizeHtmlFragment,
  type ExtractionErrorCode,
} from "../src/extract.ts";
import { makeArticleHtml, TEST_ARTICLE_URL } from "./helpers.ts";

function expectExtractionError(fn: () => unknown, code: ExtractionErrorCode): void {
  let caught: unknown;
  try {
    fn();
  } catch (error) {
    caught = error;
  }
  expect(caught).toBeInstanceOf(ExtractionError);
  expect((caught as ExtractionError).code).toBe(code);
}

describe("extractArticle", () => {
  test("extracts and sanitizes article-section blocks", () => {
    const source = makeArticleHtml();
    const extracted = extractArticle(source, TEST_ARTICLE_URL);
    expect(extracted.textLength).toBeGreaterThanOrEqual(100);
    expect(extracted.html).not.toContain("<script");
    expect(extracted.html).not.toContain("window.evil");
    expect(extracted.html).not.toContain("window.headScript");
    expect(extracted.html).not.toContain("Copyright Mojang");
    expect(extracted.html).not.toContain("<nav");
    expect(extracted.html).not.toContain("<style");
    expect(extracted.html).not.toContain("class=");
    expect(extracted.html).not.toContain("onerror");
    expect(extracted.html).not.toContain("onclick");

    expect(extracted.html).toContain(
      '<a href="https://www.minecraft.net/en-us/article/community-roundup">community roundup</a>',
    );
    expect(extracted.html).toContain(
      '<a href="https://www.minecraft.net/en-us/article/other-story">the official hub</a>',
    );
    expect(extracted.html).toContain(
      '<img src="https://www.minecraft.net/content/dam/news/hero.jpg" alt="Hero">',
    );
    expect(extracted.html).toContain("<strong>Builders</strong>");
    expect(extracted.html).toContain("<em>new blocks</em>");
    expect(extracted.html).toContain("<pre><code>give @s diamond 64</code></pre>");
    expect(extracted.html).toContain("<ul><li>New biome</li><li>New mob</li></ul>");
    expect(extracted.html).toContain(
      '<a href="https://www.minecraft.net/en-us/article/gallery">Gallery</a>',
    );

    const kinds = extracted.blocks.map((block) => block.kind);
    expect(kinds).toContain("paragraph");
    expect(kinds).toContain("code");
    expect(kinds).toContain("list");
    expect(extracted.blocks.every((block) => block.html.startsWith("<"))).toBe(true);

    const again = extractArticle(source, TEST_ARTICLE_URL);
    expect(again.html).toBe(extracted.html);
  });

  test("drops unsafe URLs, event handlers, scripts and unsupported elements", () => {
    const paragraphs = [
      "Minecraft Live returns with a look at the Overworld, the Nether and the Ender Dragon for every player.",
      '<a href="javascript:alert(1)">Click safely</a> and <a href="https://user:' +
        "pass" +
        '@www.minecraft.net/x">no credentials</a> plus <a href="#fragment">fragment link</a>.',
      '<img src="data:image/png;base64,AAAA" alt="bad"><img src="mailto:a@b.c"><iframe src="https://example.com">frame</iframe><svg><text>svg text</text></svg>',
      '<span style="color:red" onclick="boom()">Styled span</span> and <b>bold</b> and <i>italic</i><br>line break<h1>Heading one</h1>',
    ];
    const source = makeArticleHtml({ paragraphs, extraTextHtml: "" });
    const extracted = extractArticle(source, TEST_ARTICLE_URL);
    const html = extracted.html;
    expect(html).not.toContain("javascript:");
    expect(html).not.toContain("data:image");
    expect(html).not.toContain("mailto:");
    expect(html).not.toContain("user:pass");
    expect(html).not.toContain("#fragment");
    expect(html).not.toContain("onclick");
    expect(html).not.toContain("style=");
    expect(html).not.toContain("iframe");
    expect(html).not.toContain("svg");
    expect(html).not.toContain("<h1");
    expect(html).toContain("Click safely");
    expect(html).toContain("no credentials");
    expect(html).toContain("fragment link");
    expect(html).not.toContain('<a href="javascript');
    expect(html).toContain("<strong>bold</strong>");
    expect(html).toContain("<em>italic</em>");
    expect(html).toContain("<br>");
    expect(html).toContain("Heading one");
    expect(html).toContain("Styled span");
  });

  test("fails with extraction_failed code conditions for short or empty content", () => {
    const short = makeArticleHtml({ paragraphs: ["Too short."], extraTextHtml: "" });
    expectExtractionError(() => extractArticle(short, TEST_ARTICLE_URL), "insufficient_content");

    const empty = makeArticleHtml({
      includeSection: false,
      paragraphs: [],
      extraTextHtml: "",
    });
    expectExtractionError(() => extractArticle(empty, TEST_ARTICLE_URL), "empty_content");

    expectExtractionError(
      () => extractArticle(makeArticleHtml(), TEST_ARTICLE_URL, { maxBytes: 50 }),
      "too_large",
    );
    expectExtractionError(() => extractArticle(makeArticleHtml(), "not-a-url"), "invalid_base_url");
  });

  test("falls back to article/main/body when no article-section is present", () => {
    const withoutSection = makeArticleHtml({ includeSection: false });
    const fromArticle = extractArticle(withoutSection, TEST_ARTICLE_URL);
    expect(fromArticle.html).toContain("Minecraft Live returns");
    expect(fromArticle.html).toContain("<pre><code>give @s diamond 64</code></pre>");
    expect(fromArticle.html).not.toContain("Copyright Mojang");
    expect(fromArticle.html).not.toContain("Home");

    const longText =
      "This standalone page contains a sufficiently long paragraph about Minecraft updates, new biomes, mobs and blocks so extraction succeeds without any article section markup at all.";
    const mainOnly = `<html><body><header>Header noise</header><main><h2>Update</h2><p>${longText}</p></main><footer>Footer noise</footer></body></html>`;
    const fromMain = extractArticle(mainOnly, TEST_ARTICLE_URL);
    expect(fromMain.html).toContain("<h2>Update</h2>");
    expect(fromMain.html).toContain(longText);
    expect(fromMain.html).not.toContain("Header noise");
    expect(fromMain.html).not.toContain("Footer noise");
    expect(fromMain.blocks[0]?.kind).toBe("heading");
  });
});

describe("resolveSafeUrl and sanitizeHtmlFragment", () => {
  test("resolves relative URLs and rejects unsafe schemes, credentials and fragments", () => {
    expect(resolveSafeUrl("/content/a.jpg", TEST_ARTICLE_URL)).toBe(
      "https://www.minecraft.net/content/a.jpg",
    );
    expect(resolveSafeUrl("//www.minecraft.net/x", TEST_ARTICLE_URL)).toBe(
      "https://www.minecraft.net/x",
    );
    expect(resolveSafeUrl("  ", TEST_ARTICLE_URL)).toBeUndefined();
    expect(resolveSafeUrl("javascript:alert(1)", TEST_ARTICLE_URL)).toBeUndefined();
    expect(resolveSafeUrl("data:text/html,hi", TEST_ARTICLE_URL)).toBeUndefined();
    expect(resolveSafeUrl("vbscript:msgbox(1)", TEST_ARTICLE_URL)).toBeUndefined();
    expect(resolveSafeUrl("https://www.minecraft.net/x#frag", TEST_ARTICLE_URL)).toBeUndefined();
    expect(
      resolveSafeUrl(`https://user:${"secret"}@www.minecraft.net/x`, TEST_ARTICLE_URL),
    ).toBeUndefined();
    expect(resolveSafeUrl("https://example.com/x", TEST_ARTICLE_URL)).toBe("https://example.com/x");
  });

  test("sanitizes translator output fragments and keeps allowed markup", () => {
    const dirty =
      '<p onclick="x()">Hello <a href="/en-us/article/next" style="color:red">next</a><script>bad()</script><img src="javascript:bad" alt="x"><img src="/img/a.png" alt="A" onerror="y()"></p>';
    const clean = sanitizeHtmlFragment(dirty, TEST_ARTICLE_URL);
    expect(clean).toBe(
      '<p>Hello <a href="https://www.minecraft.net/en-us/article/next">next</a><img src="https://www.minecraft.net/img/a.png" alt="A"></p>',
    );
  });
});
