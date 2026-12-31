// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  OxynoteContentError,
  assertSupportedOxynoteElements,
  extractOxynoteMetadata,
  parseOxynoteAnnouncementContent,
  parseOxynoteXml,
} from "../src/oxynote-content.ts";

const METADATA = {
  key: "welcome",
  lang: "zh-CN",
  placements: ["banner", "list"],
  priority: "normal",
  targeting: { all: true },
};

function wrap(body: string, metadata: Record<string, unknown> = METADATA): string {
  return `<pre language="axl-announcement">${JSON.stringify(metadata)}</pre>${body}`;
}

function expectContentError(fn: () => unknown, code: string, messagePart?: string): void {
  try {
    fn();
  } catch (error) {
    expect(error).toBeInstanceOf(OxynoteContentError);
    const contentError = error as OxynoteContentError;
    expect(contentError.code).toBe(code);
    if (messagePart !== undefined) expect(contentError.message).toContain(messagePart);
    return;
  }
  throw new Error(`expected OxynoteContentError(${code}) but no error was thrown`);
}

describe("Oxynote content XML parser and converter", () => {
  test("converts inline marks, entities, links and images", () => {
    const xml = wrap(
      "<p>Hello <b>bold</b> <i>italic</i> <s>strike</s> <u>under</u> " +
        "<code>x &lt; y</code> Tom &amp; Jerry &lt;3 " +
        '<a href="https://axlmc.org/docs?x=1&amp;y=2">Docs</a> ' +
        '<img src="https://cdn.axlmc.org/a.png" alt="Logo"/></p>',
    );
    const parsed = parseOxynoteAnnouncementContent(xml);
    expect(parsed.metadata).toEqual(METADATA);
    expect(parsed.markdown).toBe(
      "Hello **bold** *italic* ~~strike~~ under `x < y` Tom &amp; Jerry &lt;3 " +
        "[Docs](https://axlmc.org/docs?x=1&y=2) ![Logo](https://cdn.axlmc.org/a.png)",
    );
  });

  test("decodes metadata entities and removes the metadata block from the body", () => {
    const metadataJson =
      '{"key":"release-note","lang":"en","default_lang":"en","placements":["list"],' +
      '"priority":"high","targeting":{"version_range":">=1.0.0 &lt;2.0.0"}}';
    const xml = `<pre language="axl-announcement">${metadataJson}</pre><h1>Title</h1><p>Body</p>`;
    const parsed = parseOxynoteAnnouncementContent(xml);
    expect(parsed.metadata.targeting).toEqual({ version_range: ">=1.0.0 <2.0.0" });
    expect(parsed.markdown).toBe("# Title\n\nBody");
  });

  test("converts headings, lists, tasks, quotes, callouts, tables, code, mermaid and rules", () => {
    const body = [
      "<h1>One</h1>",
      "<h2>Two</h2>",
      "<h3>Three</h3>",
      "<p>Paragraph with <b>bold</b>.</p>",
      "<ul><li>First</li><li>Second<ul><li>Nested</li></ul></li></ul>",
      '<ol start="3"><li>Third</li><li>Fourth</li></ol>',
      '<tasks><task checked="true">Done</task><task>Todo</task></tasks>',
      "<blockquote><p>Quoted **text**</p><p>Second quote</p></blockquote>",
      '<callout icon="info"><p>Callout text</p></callout>',
      "<table><tr><td>H1</td><td>H2</td></tr><tr><td>A</td><td>B | C</td></tr></table>",
      '<pre language="ts">const x = 1 &lt; 2;</pre>',
      "<mermaid>graph TD; A--&gt;B;</mermaid>",
      "<hr/>",
      '<img src="https://cdn.axlmc.org/hero.png" alt="Hero"/>',
    ].join("");
    const parsed = parseOxynoteAnnouncementContent(wrap(body));
    expect(parsed.markdown).toBe(
      [
        "# One",
        "## Two",
        "### Three",
        "Paragraph with **bold**.",
        "- First\n- Second\n  - Nested",
        "3. Third\n4. Fourth",
        "- Done\n- Todo",
        "> Quoted **text**\n>\n> Second quote",
        "> Callout text",
        "| H1 | H2 |\n| --- | --- |\n| A | B \\| C |",
        "```ts\nconst x = 1 < 2;\n```",
        "```mermaid\ngraph TD; A-->B;\n```",
        "---",
        "![Hero](https://cdn.axlmc.org/hero.png)",
      ].join("\n\n"),
    );
  });

  test("renders nested blocks inside list items and raw pre without escaping code", () => {
    const xml = wrap(
      "<ul><li>Parent<p>More detail</p></li><li><p>Only paragraph</p></li></ul>" +
        '<pre language="weird language">a &amp; b &lt; c</pre>',
    );
    const parsed = parseOxynoteAnnouncementContent(xml);
    expect(parsed.markdown).toBe(
      "- Parent\n  More detail\n- Only paragraph\n\n```\na & b < c\n```",
    );
  });

  test("escapes ampersands and angle brackets outside code", () => {
    const xml = wrap("<p>Use &amp;&amp; and &lt;div&gt; literally &amp; safely</p>");
    const parsed = parseOxynoteAnnouncementContent(xml);
    expect(parsed.markdown).toBe("Use &amp;&amp; and &lt;div&gt; literally &amp; safely");
  });

  test("supports tables with thead/tbody wrappers and pads missing cells", () => {
    const xml = wrap(
      "<table><thead><tr><th>A</th><th>B</th></tr></thead>" +
        "<tbody><tr><td>1</td></tr></tbody></table>",
    );
    expect(parseOxynoteAnnouncementContent(xml).markdown).toBe(
      "| A | B |\n| --- | --- |\n| 1 |  |",
    );
  });

  test("rejects unsupported block elements and names the tag", () => {
    for (const tag of ["grid", "metrics", "logs", "figma", "split_doc"]) {
      const selfClosing = tag === "figma";
      const body = selfClosing
        ? '<figma file="abc"/>'
        : tag === "split_doc"
          ? "<split_doc><p>x</p></split_doc>"
          : `<${tag}><p>x</p></${tag}>`;
      expectContentError(
        () => parseOxynoteAnnouncementContent(wrap(body)),
        "unsupported_block",
        tag,
      );
    }
  });

  test("rejects the live split_doc sample with unsupported_block split_doc", () => {
    const fixture =
      '<split_doc id="doc-1"><left><h1 id="h1">Getting Started</h1>' +
      '<tasks id="t1"><task id="task-1">Create an account</task></tasks></left>' +
      '<right><p id="p1">Sidebar</p></right></split_doc>';
    expectContentError(
      () => parseOxynoteAnnouncementContent(fixture),
      "unsupported_block",
      "split_doc",
    );
  });

  test("rejects unsupported inline and unknown elements", () => {
    expectContentError(
      () => parseOxynoteAnnouncementContent(wrap("<p><span>text</span></p>")),
      "unsupported_block",
      "span",
    );
    expectContentError(
      () => parseOxynoteAnnouncementContent(wrap("<p><br/></p>")),
      "unsupported_block",
      "br",
    );
  });

  test("rejects unsafe links and images", () => {
    const unsafeUrls = [
      "javascript:alert(1)",
      "data:text/html,x",
      "ftp://example.com/file",
      "/relative/path",
      `https://user:${"pw"}@example.com/path`,
    ];
    for (const url of unsafeUrls) {
      const escaped = url.replace(/&/g, "&amp;").replace(/"/g, "&quot;");
      expectContentError(
        () => parseOxynoteAnnouncementContent(wrap(`<p><a href="${escaped}">x</a></p>`)),
        "unsupported_link",
      );
      expectContentError(
        () => parseOxynoteAnnouncementContent(wrap(`<p><img src="${escaped}" alt="x"/></p>`)),
        "unsupported_image",
      );
    }
    expectContentError(
      () => parseOxynoteAnnouncementContent(wrap("<p><a>missing href</a></p>")),
      "unsupported_link",
    );
    expectContentError(
      () => parseOxynoteAnnouncementContent(wrap('<p><img alt="no src"/></p>')),
      "unsupported_image",
    );
  });

  test("rejects malformed XML with invalid_content_xml", () => {
    for (const xml of [
      "<p>unclosed",
      "<p></b>",
      "<p attr=unquoted>x</p>",
      "<p><b>x</p></b>",
      '<p title="unterminated>x</p>',
    ]) {
      expectContentError(() => parseOxynoteAnnouncementContent(xml), "invalid_content_xml");
    }
  });

  test("requires the first top-level metadata pre with language axl-announcement", () => {
    expectContentError(
      () => extractOxynoteMetadata(parseOxynoteXml("<p>Hello</p>")),
      "invalid_metadata",
    );
    expectContentError(
      () => extractOxynoteMetadata(parseOxynoteXml('<pre language="json">{"key":"x"}</pre>')),
      "invalid_metadata",
    );
    expectContentError(
      () => extractOxynoteMetadata(parseOxynoteXml('<pre language="axl-announcement">{bad</pre>')),
      "invalid_metadata",
    );
    expectContentError(
      () => extractOxynoteMetadata(parseOxynoteXml('<pre language="axl-announcement">[]</pre>')),
      "invalid_metadata",
    );
    expectContentError(
      () =>
        extractOxynoteMetadata(
          parseOxynoteXml('<p>Before</p><pre language="axl-announcement">{"key":"x"}</pre>'),
        ),
      "invalid_metadata",
    );
  });

  test("assertSupportedOxynoteElements scans nested nodes", () => {
    const nodes = parseOxynoteXml('<p><a href="https://axlmc.org"><grid/></a></p>');
    expectContentError(() => assertSupportedOxynoteElements(nodes), "unsupported_block", "grid");
  });
});
