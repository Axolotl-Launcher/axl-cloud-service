// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { renderAnnouncementMarkdown } from "../src/markdown.ts";

describe("markdown renderer", () => {
  test("renders headings, paragraphs, line breaks, emphasis and inline code", () => {
    const rendered = renderAnnouncementMarkdown(
      "# Heading\n\nHello **bold** and *italic* and `code`.\nSecond line\n\n### Third",
    );
    expect(rendered.html).toContain("<h1>Heading</h1>");
    expect(rendered.html).toContain("<strong>bold</strong>");
    expect(rendered.html).toContain("<em>italic</em>");
    expect(rendered.html).toContain("<code>code</code>");
    expect(rendered.html).toContain("<code>code</code>.<br>Second line");
    expect(rendered.html).toContain("<h3>Third</h3>");
  });

  test("renders fenced code blocks without interpreting their content", () => {
    const rendered = renderAnnouncementMarkdown(
      "```ts\nconst html = '<script>alert(1)</script>';\n```\n\nAfter",
    );
    expect(rendered.html).toContain('<pre><code class="language-ts">');
    expect(rendered.html).toContain("&lt;script&gt;alert(1)&lt;/script&gt;");
    expect(rendered.html).not.toContain("<script>");
    expect(rendered.html).toContain("<p>After</p>");
  });

  test("renders blockquotes and lists", () => {
    const rendered = renderAnnouncementMarkdown(
      "> Quoted **text**\n\n- one\n- two\n\n1. first\n2. second",
    );
    expect(rendered.html).toContain("<blockquote><p>Quoted <strong>text</strong></p></blockquote>");
    expect(rendered.html).toContain("<ul><li>one</li><li>two</li></ul>");
    expect(rendered.html).toContain("<ol><li>first</li><li>second</li></ol>");
  });

  test("renders links, images, autolinks and extracts deduplicated links with domains", () => {
    const rendered = renderAnnouncementMarkdown(
      "See [Docs](https://axlmc.org/docs) and [Docs again](https://axlmc.org/docs).\n" +
        "Image ![Logo](https://cdn.axlmc.org/logo.png) and <https://example.com/auto>.\n" +
        "Bare https://bare.example/path.",
    );
    expect(rendered.html).toContain(
      '<a href="https://axlmc.org/docs" rel="noopener noreferrer">Docs</a>',
    );
    expect(rendered.html).toContain('<img src="https://cdn.axlmc.org/logo.png" alt="Logo"');
    expect(rendered.html).toContain("https://example.com/auto");
    expect(rendered.html).toContain("https://bare.example/path");
    expect(rendered.links).toEqual([
      { url: "https://axlmc.org/docs", domain: "axlmc.org", label: "Docs" },
      { url: "https://example.com/auto", domain: "example.com" },
      { url: "https://bare.example/path", domain: "bare.example" },
    ]);
  });

  test("escapes raw HTML and dangerous URLs", () => {
    const rendered = renderAnnouncementMarkdown(
      "<script>alert('xss')</script>\n\n" +
        "<img src=x onerror=alert(1)>\n\n" +
        "[bad](javascript:alert(1)) [data](data:text/html,<script>x</script>)\n\n" +
        "[creds](https://user:secret@example.com/path) ![img](javascript:alert(2))\n\n" +
        "<javascript:alert(3)>",
    );
    expect(rendered.html).not.toContain("<script");
    expect(rendered.html).not.toContain("<img");
    expect(rendered.html).not.toContain("<a ");
    expect(rendered.html).toContain("&lt;script&gt;alert(&#39;xss&#39;)&lt;/script&gt;");
    expect(rendered.html).toContain("&lt;img src=x onerror=alert(1)&gt;");
    expect(rendered.html).toContain("bad");
    expect(rendered.html).toContain("data");
    expect(rendered.html).not.toContain('href="javascript:');
    expect(rendered.html).not.toContain('href="data:');
    expect(rendered.links).toEqual([]);
  });

  test("decodes HTML entities in plain text before escaping output", () => {
    const rendered = renderAnnouncementMarkdown("Tom &amp; Jerry &lt;3 &lt;b&gt;safe&lt;/b&gt;");
    expect(rendered.html).toBe("<p>Tom &amp; Jerry &lt;3 &lt;b&gt;safe&lt;/b&gt;</p>");
  });

  test("escapes attributes and text in links", () => {
    const rendered = renderAnnouncementMarkdown('[x](https://example.com/?a=1&b="2")');
    expect(rendered.html).toContain("&amp;b=");
    expect(rendered.html).not.toContain('b="2"');
    expect(rendered.links).toHaveLength(1);
    expect(rendered.links[0]?.domain).toBe("example.com");
  });

  test("does not link non-http autolinks and strips markdown in labels", () => {
    const rendered = renderAnnouncementMarkdown(
      "<mailto:a@example.com> <ftp://example.com/file> [**Bold** label](https://axlmc.org)",
    );
    expect(rendered.links).toEqual([
      { url: "https://axlmc.org", domain: "axlmc.org", label: "Bold label" },
    ]);
    expect(rendered.html).toContain("<strong>Bold</strong> label");
    expect(rendered.html).not.toContain('href="mailto:');
  });
});
