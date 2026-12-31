// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  decodeHtmlEntities,
  hasClass,
  parseHtml,
  serializeHtmlNode,
  textContent,
  type HtmlElement,
  type HtmlNode,
} from "./html.ts";
import type { BodyBlockKind, ExtractedArticle, ExtractedBlock } from "./types.ts";

/** Default minimum visible text length required for a usable article body. */
export const MIN_ARTICLE_TEXT_LENGTH = 100;
/** Default maximum normalized output size (2 MiB, mirrors Project-Sundial `body.rs`). */
export const MAX_EXTRACTED_BYTES = 2 * 1024 * 1024;
/** Maximum sanitizer recursion depth (mirrors `body.rs`). */
export const MAX_SANITIZE_DEPTH = 64;

export type ExtractionErrorCode =
  | "empty_content"
  | "insufficient_content"
  | "too_large"
  | "invalid_base_url";

export class ExtractionError extends Error {
  readonly code: ExtractionErrorCode;

  constructor(code: ExtractionErrorCode, message: string) {
    super(message);
    this.name = "ExtractionError";
    this.code = code;
  }
}

/** Tags removed together with their entire subtree (never unwrapped). */
const DROP_WITH_SUBTREE: ReadonlySet<string> = new Set([
  "script",
  "style",
  "noscript",
  "template",
  "iframe",
  "object",
  "embed",
  "applet",
  "svg",
  "math",
  "canvas",
  "video",
  "audio",
  "source",
  "track",
  "link",
  "meta",
  "base",
  "title",
  "head",
  "nav",
  "header",
  "footer",
  "aside",
  "form",
  "input",
  "button",
  "select",
  "option",
  "optgroup",
  "textarea",
  "label",
  "dialog",
  "menu",
  "area",
  "map",
  "param",
  "col",
  "colgroup",
  "xml",
]);

/** Tags kept in sanitized output (besides `a`, `img`, `br` handled separately). */
const ALLOWED_TAGS: ReadonlySet<string> = new Set([
  "p",
  "h2",
  "h3",
  "h4",
  "ul",
  "ol",
  "li",
  "blockquote",
  "pre",
  "code",
  "strong",
  "em",
  "figure",
  "figcaption",
  "table",
  "thead",
  "tbody",
  "tfoot",
  "tr",
  "td",
  "th",
]);

const TAG_ALIASES: Record<string, string> = { b: "strong", i: "em" };

/** Top-level tags that become their own translation block. */
const BLOCK_TAGS: ReadonlySet<string> = new Set([
  "p",
  "h2",
  "h3",
  "h4",
  "ul",
  "ol",
  "li",
  "blockquote",
  "pre",
  "figure",
  "table",
]);

function blockKindForTag(tag: string): BodyBlockKind {
  switch (tag) {
    case "h2":
    case "h3":
    case "h4":
      return "heading";
    case "ul":
    case "ol":
    case "li":
      return "list";
    case "blockquote":
      return "quote";
    case "figure":
      return "figure";
    case "pre":
      return "code";
    case "table":
      return "table";
    default:
      return "paragraph";
  }
}

/**
 * Returns true when a URL carries userinfo. Compares the serialized href
 * against a reconstruction without credentials, avoiding a direct dependency
 * on URL userinfo accessors.
 */
export function hasUrlCredentials(url: URL): boolean {
  const withoutCredentials = `${url.protocol}//${url.host}${url.pathname}${url.search}${url.hash}`;
  return url.href !== withoutCredentials;
}

/**
 * Resolves a possibly relative URL against `baseUrl`. Rejects empty values,
 * non-HTTP(S) schemes (`javascript:`, `data:`, ...), embedded credentials and
 * fragments. Returns the absolute URL string, or `undefined` when unsafe.
 */
export function resolveSafeUrl(raw: string | undefined, baseUrl: string): string | undefined {
  if (raw === undefined) return undefined;
  const trimmed = raw.trim();
  if (trimmed === "") return undefined;
  let url: URL;
  try {
    url = new URL(trimmed, baseUrl);
  } catch {
    return undefined;
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return undefined;
  if (hasUrlCredentials(url)) return undefined;
  if (url.hash !== "") return undefined;
  return url.href;
}

interface SanitizeContext {
  baseUrl: string;
  preserveWhitespace: boolean;
}

function isVisibleText(text: string): boolean {
  return decodeHtmlEntities(text).trim() !== "";
}

function hasVisibleContent(nodes: readonly HtmlNode[]): boolean {
  for (const node of nodes) {
    if (node.type === "text") {
      if (isVisibleText(node.text)) return true;
      continue;
    }
    if (node.tag === "img") return true;
    if (node.tag === "br") continue;
    if (hasVisibleContent(node.children)) return true;
  }
  return false;
}

function sanitizeNodeList(
  nodes: readonly HtmlNode[],
  context: SanitizeContext,
  depth: number,
): HtmlNode[] {
  if (depth >= MAX_SANITIZE_DEPTH) return [];
  const out: HtmlNode[] = [];
  for (const node of nodes) {
    if (node.type === "text") {
      let text = node.text;
      if (!context.preserveWhitespace) text = text.replace(/\s+/g, " ");
      if (text !== "") out.push({ type: "text", text });
      continue;
    }
    const tag = node.tag.toLowerCase();
    if (DROP_WITH_SUBTREE.has(tag)) continue;
    if (tag === "img") {
      const src = resolveSafeUrl(node.attrs["src"], context.baseUrl);
      if (src === undefined) continue;
      const attrs: Record<string, string> = { src };
      const alt = node.attrs["alt"];
      if (alt !== undefined) attrs["alt"] = alt;
      const title = node.attrs["title"];
      if (title !== undefined) attrs["title"] = title;
      out.push({ type: "element", tag: "img", attrs, children: [] });
      continue;
    }
    if (tag === "br") {
      out.push({ type: "element", tag: "br", attrs: {}, children: [] });
      continue;
    }
    if (tag === "a") {
      const href = resolveSafeUrl(node.attrs["href"], context.baseUrl);
      const children = sanitizeNodeList(node.children, context, depth + 1);
      if (href === undefined) {
        if (hasVisibleContent(children)) out.push(...children);
        continue;
      }
      if (!hasVisibleContent(children)) continue;
      const attrs: Record<string, string> = { href };
      const title = node.attrs["title"];
      if (title !== undefined) attrs["title"] = title;
      out.push({ type: "element", tag: "a", attrs, children });
      continue;
    }
    const normalizedTag = TAG_ALIASES[tag] ?? tag;
    if (ALLOWED_TAGS.has(normalizedTag)) {
      const childContext: SanitizeContext = {
        baseUrl: context.baseUrl,
        preserveWhitespace:
          context.preserveWhitespace || normalizedTag === "pre" || normalizedTag === "code",
      };
      const children = sanitizeNodeList(node.children, childContext, depth + 1);
      if (!hasVisibleContent(children)) continue;
      out.push({ type: "element", tag: normalizedTag, attrs: {}, children });
      continue;
    }
    // Unknown or non-allowlisted formatting wrappers (div, span, section,
    // h1/h5/h6, u/s/sup/sub, picture, ...) are unwrapped so their text and
    // allowed children survive.
    out.push(...sanitizeNodeList(node.children, context, depth + 1));
  }
  return out;
}

/** Sanitizes a fragment (translated block or article content) to allowed markup. */
export function sanitizeHtmlFragment(html: string, baseUrl: string): string {
  const root = parseHtml(html);
  const context: SanitizeContext = { baseUrl, preserveWhitespace: false };
  const nodes = sanitizeNodeList(root.children, context, 0);
  return serializeHtmlNode({ type: "element", tag: "#root", attrs: {}, children: nodes }).trim();
}

function trimEdgeWhitespace(nodes: HtmlNode[]): HtmlNode[] {
  let start = 0;
  let end = nodes.length;
  while (start < end) {
    const node = nodes[start];
    if (node === undefined) break;
    if (node.type !== "text" || isVisibleText(node.text)) break;
    start += 1;
  }
  while (end > start) {
    const node = nodes[end - 1];
    if (node === undefined) break;
    if (node.type !== "text" || isVisibleText(node.text)) break;
    end -= 1;
  }
  return nodes.slice(start, end);
}

function nodesToBlocks(nodes: readonly HtmlNode[]): HtmlElement[] {
  const blocks: HtmlElement[] = [];
  let pending: HtmlNode[] = [];
  const flush = (): void => {
    const trimmed = trimEdgeWhitespace(pending);
    pending = [];
    if (!hasVisibleContent(trimmed)) return;
    blocks.push({ type: "element", tag: "p", attrs: {}, children: trimmed });
  };
  for (const node of nodes) {
    if (node.type === "element" && BLOCK_TAGS.has(node.tag)) {
      flush();
      if (hasVisibleContent(node.children)) blocks.push(node);
    } else {
      pending.push(node);
    }
  }
  flush();
  return blocks;
}

function findFirstElement(root: HtmlElement, tags: ReadonlySet<string>): HtmlElement | undefined {
  const queue: HtmlElement[] = [root];
  while (queue.length > 0) {
    const current = queue.shift();
    if (current === undefined) break;
    for (const child of current.children) {
      if (child.type !== "element") continue;
      if (tags.has(child.tag)) return child;
      queue.push(child);
    }
  }
  return undefined;
}

function collectSectionBlocks(root: HtmlElement): HtmlElement[] {
  const blocks: HtmlElement[] = [];
  const visit = (element: HtmlElement, insideSection: boolean): void => {
    for (const child of element.children) {
      if (child.type !== "element") continue;
      const inside = insideSection || hasClass(child, "article-section");
      if (inside && (hasClass(child, "article-text") || hasClass(child, "article-media"))) {
        blocks.push(child);
        continue;
      }
      visit(child, inside);
    }
  };
  visit(root, false);
  return blocks;
}

export interface ExtractArticleOptions {
  minTextLength?: number | undefined;
  maxBytes?: number | undefined;
}

/**
 * Extracts the main Minecraft article body from a full HTML document.
 *
 * Mirrors Project-Sundial `news/body.rs`: content blocks are the
 * `article-section` descendants carrying class `article-text` or
 * `article-media`, sanitized and normalized. When the page carries no such
 * blocks, falls back to `<article>`, then `<main>`, then `<body>`. Throws
 * {@link ExtractionError} when the result has insufficient visible text.
 */
export function extractArticle(
  sourceHtml: string,
  baseUrl: string,
  options: ExtractArticleOptions = {},
): ExtractedArticle {
  const minTextLength = options.minTextLength ?? MIN_ARTICLE_TEXT_LENGTH;
  const maxBytes = options.maxBytes ?? MAX_EXTRACTED_BYTES;
  let parsedBase: URL;
  try {
    parsedBase = new URL(baseUrl);
  } catch {
    throw new ExtractionError("invalid_base_url", "Article base URL is not a valid URL");
  }
  if (parsedBase.protocol !== "http:" && parsedBase.protocol !== "https:") {
    throw new ExtractionError("invalid_base_url", "Article base URL must be http(s)");
  }

  const root = parseHtml(sourceHtml);
  const context: SanitizeContext = { baseUrl: parsedBase.href, preserveWhitespace: false };

  let blocks: HtmlElement[] = [];
  const sectionBlocks = collectSectionBlocks(root);
  if (sectionBlocks.length > 0) {
    const rawNodes = sectionBlocks.flatMap((block) => block.children);
    blocks = nodesToBlocks(sanitizeNodeList(rawNodes, context, 0));
  }
  if (blocks.length === 0) {
    const candidates: Array<HtmlElement | undefined> = [
      findFirstElement(root, new Set(["article"])),
      findFirstElement(root, new Set(["main"])),
      findFirstElement(root, new Set(["body"])),
      root,
    ];
    for (const candidate of candidates) {
      if (candidate === undefined) continue;
      const sanitized = sanitizeNodeList(candidate.children, context, 0);
      blocks = nodesToBlocks(sanitized);
      if (blocks.length > 0) break;
    }
  }

  const extractedBlocks: ExtractedBlock[] = [];
  const htmlParts: string[] = [];
  const textParts: string[] = [];
  for (const block of blocks) {
    const html = serializeHtmlNode(block).trim();
    if (html === "") continue;
    extractedBlocks.push({ kind: blockKindForTag(block.tag), html });
    htmlParts.push(html);
    textParts.push(textContent(block));
  }
  if (extractedBlocks.length === 0) {
    throw new ExtractionError("empty_content", "No article content blocks were found");
  }
  const html = htmlParts.join("\n");
  const byteLength = new TextEncoder().encode(html).byteLength;
  if (byteLength > maxBytes) {
    throw new ExtractionError("too_large", "Extracted article body exceeds the size cap");
  }
  const visibleText = textParts.join(" ").replace(/\s+/g, " ").trim();
  if (visibleText.length < minTextLength) {
    throw new ExtractionError(
      "insufficient_content",
      `Extracted article text is too short (${visibleText.length} < ${minTextLength})`,
    );
  }
  return { html, blocks: extractedBlocks, textLength: visibleText.length };
}

/** Extracts serialized blocks plus kinds from already-sanitized body HTML. */
export function splitSanitizedBody(html: string, baseUrl: string): ExtractedBlock[] {
  const root = parseHtml(html);
  const context: SanitizeContext = { baseUrl, preserveWhitespace: false };
  const sanitized = sanitizeNodeList(root.children, context, 0);
  return nodesToBlocks(sanitized).map((block) => ({
    kind: blockKindForTag(block.tag),
    html: serializeHtmlNode(block).trim(),
  }));
}
