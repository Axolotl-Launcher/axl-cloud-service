// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

/**
 * Tolerant, dependency-free HTML tokenizer/tree builder and serializer.
 *
 * It intentionally implements only what the news extractor and sanitizer need:
 * element/text nodes, comments and doctypes stripped, void elements, raw-text
 * elements (`script`/`style`/...) not parsed as markup, and a few common
 * implicit end-tag rules (`p`, `li`, `tr`, `td`/`th`). Attribute names are
 * lowercased; duplicate attributes keep the first value.
 */

export interface HtmlText {
  type: "text";
  text: string;
}

export interface HtmlElement {
  type: "element";
  tag: string;
  attrs: Record<string, string>;
  children: HtmlNode[];
}

export type HtmlNode = HtmlText | HtmlElement;

export const VOID_ELEMENTS: ReadonlySet<string> = new Set([
  "area",
  "base",
  "br",
  "col",
  "embed",
  "hr",
  "img",
  "input",
  "link",
  "meta",
  "param",
  "source",
  "track",
  "wbr",
]);

const RAW_TEXT_ELEMENTS: ReadonlySet<string> = new Set([
  "script",
  "style",
  "textarea",
  "title",
  "xmp",
  "iframe",
  "noembed",
  "noframes",
]);

const NAMED_ENTITIES: Record<string, string> = {
  amp: "&",
  apos: "'",
  quot: '"',
  lt: "<",
  gt: ">",
  nbsp: " ",
  rsquo: "\u2019",
  lsquo: "\u2018",
  mdash: "\u2014",
  ndash: "\u2013",
  hellip: "\u2026",
};

/** Maximum number of characters between `&` and `;` considered an entity. */
const MAX_ENTITY_LENGTH = 13;

function decodeEntityCode(code: string): string | undefined {
  if (code === "") return undefined;
  const named = NAMED_ENTITIES[code];
  if (named !== undefined) return named;
  if (!code.startsWith("#")) return undefined;
  let codePoint: number;
  if (code.startsWith("#x") || code.startsWith("#X")) {
    const hex = code.slice(2);
    if (!/^[0-9a-fA-F]{1,8}$/.test(hex)) return undefined;
    codePoint = Number.parseInt(hex, 16);
  } else {
    const decimal = code.slice(1);
    if (!/^[0-9]{1,10}$/.test(decimal)) return undefined;
    codePoint = Number.parseInt(decimal, 10);
  }
  if (!Number.isFinite(codePoint) || codePoint < 0x20 || codePoint > 0x10ffff) return undefined;
  if (codePoint >= 0x7f && codePoint <= 0x9f) return undefined;
  if (codePoint >= 0xd800 && codePoint <= 0xdfff) return undefined;
  try {
    return String.fromCodePoint(codePoint);
  } catch {
    return undefined;
  }
}

/**
 * Decodes the fixed Minecraft news entity set (`amp`, `apos`, `quot`, `lt`,
 * `gt`, `nbsp`, `rsquo`, `lsquo`, `mdash`, `ndash`, `hellip`), plus decimal
 * and hex numeric references. Unknown `&` sequences are kept verbatim.
 */
export function decodeHtmlEntities(input: string): string {
  if (!input.includes("&")) return input;
  let out = "";
  let rest = input;
  while (true) {
    const amp = rest.indexOf("&");
    if (amp === -1) {
      out += rest;
      break;
    }
    out += rest.slice(0, amp);
    const tail = rest.slice(amp + 1);
    const semi = tail.indexOf(";");
    if (semi !== -1 && semi <= MAX_ENTITY_LENGTH) {
      const decoded = decodeEntityCode(tail.slice(0, semi));
      if (decoded !== undefined) {
        out += decoded;
        rest = tail.slice(semi + 1);
        continue;
      }
    }
    out += "&";
    rest = tail;
  }
  return out;
}

export function escapeHtmlText(value: string): string {
  return value.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

export function escapeHtmlAttr(value: string): string {
  return value
    .replace(/&/g, "&amp;")
    .replace(/"/g, "&quot;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;");
}

export function createElement(tag: string, attrs: Record<string, string> = {}): HtmlElement {
  return { type: "element", tag, attrs, children: [] };
}

export function hasClass(element: HtmlElement, token: string): boolean {
  const raw = element.attrs["class"];
  if (raw === undefined) return false;
  const decoded = decodeHtmlEntities(raw);
  for (const part of decoded.split(/[\t\n\f\r ]+/)) {
    if (part === token) return true;
  }
  return false;
}

const BLOCK_CLOSES_P = new Set([
  "address",
  "article",
  "aside",
  "blockquote",
  "details",
  "div",
  "dl",
  "fieldset",
  "figcaption",
  "figure",
  "footer",
  "form",
  "h1",
  "h2",
  "h3",
  "h4",
  "h5",
  "h6",
  "header",
  "hr",
  "main",
  "nav",
  "ol",
  "p",
  "pre",
  "section",
  "table",
  "ul",
]);

function isAsciiWhitespace(char: string): boolean {
  return char === " " || char === "\t" || char === "\n" || char === "\r" || char === "\f";
}

interface ParsedTag {
  name: string;
  attrs: Record<string, string>;
  selfClosing: boolean;
  end: number;
}

function parseOpeningTag(source: string, start: number, name: string): ParsedTag | undefined {
  const len = source.length;
  let i = start + 1 + name.length;
  const attrs: Record<string, string> = {};
  while (i < len) {
    while (i < len && isAsciiWhitespace(source[i] ?? "")) i += 1;
    if (i >= len) return undefined;
    const char = source[i];
    if (char === ">") {
      return { name, attrs, selfClosing: false, end: i + 1 };
    }
    if (char === "/" && source[i + 1] === ">") {
      return { name, attrs, selfClosing: true, end: i + 2 };
    }
    if (char === "/") {
      i += 1;
      continue;
    }
    // Attribute name.
    let nameEnd = i;
    while (nameEnd < len) {
      const c = source[nameEnd] ?? "";
      if (isAsciiWhitespace(c) || c === "=" || c === ">" || c === "/") break;
      nameEnd += 1;
    }
    if (nameEnd === i) {
      i += 1;
      continue;
    }
    const attrName = source.slice(i, nameEnd).toLowerCase();
    i = nameEnd;
    while (i < len && isAsciiWhitespace(source[i] ?? "")) i += 1;
    let value = "";
    if (source[i] === "=") {
      i += 1;
      while (i < len && isAsciiWhitespace(source[i] ?? "")) i += 1;
      const quote = source[i];
      if (quote === '"' || quote === "'") {
        i += 1;
        const close = source.indexOf(quote, i);
        if (close === -1) {
          value = source.slice(i);
          i = len;
        } else {
          value = source.slice(i, close);
          i = close + 1;
        }
      } else {
        const valueStart = i;
        while (i < len) {
          const c = source[i] ?? "";
          if (isAsciiWhitespace(c) || c === ">") break;
          i += 1;
        }
        value = source.slice(valueStart, i);
      }
    }
    if (attrs[attrName] === undefined) {
      attrs[attrName] = decodeHtmlEntities(value);
    }
  }
  return undefined;
}

function closeTagInStack(stack: HtmlElement[], tag: string): void {
  for (let index = stack.length - 1; index >= 1; index -= 1) {
    if (stack[index]?.tag === tag) {
      stack.length = index;
      return;
    }
  }
}

function autoCloseFor(stack: HtmlElement[], opening: string): void {
  const top = stack[stack.length - 1];
  if (top === undefined) return;
  if (opening === "li") {
    for (let index = stack.length - 1; index >= 1; index -= 1) {
      const tag = stack[index]?.tag;
      if (tag === "li") {
        stack.length = index;
        break;
      }
      if (tag === "ul" || tag === "ol") break;
    }
  } else if (opening === "tr") {
    for (let index = stack.length - 1; index >= 1; index -= 1) {
      const tag = stack[index]?.tag;
      if (tag === "tr") {
        stack.length = index;
        break;
      }
      if (tag === "table" || tag === "thead" || tag === "tbody" || tag === "tfoot") break;
    }
  } else if (opening === "td" || opening === "th") {
    for (let index = stack.length - 1; index >= 1; index -= 1) {
      const tag = stack[index]?.tag;
      if (tag === "td" || tag === "th") {
        stack.length = index;
        break;
      }
      if (tag === "tr" || tag === "table") break;
    }
  }
  if (BLOCK_CLOSES_P.has(opening)) {
    for (let index = stack.length - 1; index >= 1; index -= 1) {
      const tag = stack[index]?.tag;
      if (tag === "p") {
        stack.length = index;
        break;
      }
      if (tag === "li" || tag === "td" || tag === "th" || tag === "blockquote" || tag === "div") {
        break;
      }
    }
  }
}

/** Parses an HTML document/fragment into a tree rooted at `#root`. */
export function parseHtml(source: string): HtmlElement {
  const root = createElement("#root");
  const stack: HtmlElement[] = [root];
  const len = source.length;
  const lowerSource = source.toLowerCase();
  let i = 0;

  const current = (): HtmlElement => stack[stack.length - 1] ?? root;
  const pushText = (text: string): void => {
    if (text === "") return;
    current().children.push({ type: "text", text });
  };

  while (i < len) {
    const lt = source.indexOf("<", i);
    if (lt === -1) {
      pushText(source.slice(i));
      break;
    }
    if (lt > i) pushText(source.slice(i, lt));

    if (source.startsWith("<!--", lt)) {
      const end = source.indexOf("-->", lt + 4);
      i = end === -1 ? len : end + 3;
      continue;
    }
    if (source.startsWith("<![CDATA[", lt)) {
      const end = source.indexOf("]]>", lt + 9);
      i = end === -1 ? len : end + 3;
      continue;
    }
    const next = source[lt + 1] ?? "";
    if (next === "!" || next === "?") {
      const end = source.indexOf(">", lt + 2);
      i = end === -1 ? len : end + 1;
      continue;
    }
    if (next === "/") {
      const match = /^<\/([a-zA-Z][a-zA-Z0-9:-]*)/.exec(source.slice(lt));
      const end = source.indexOf(">", lt + 2);
      if (match !== null) {
        closeTagInStack(stack, (match[1] ?? "").toLowerCase());
      }
      i = end === -1 ? len : end + 1;
      continue;
    }
    const match = /^<([a-zA-Z][a-zA-Z0-9:-]*)/.exec(source.slice(lt));
    if (match === null) {
      pushText("<");
      i = lt + 1;
      continue;
    }
    const tag = (match[1] ?? "").toLowerCase();
    const parsed = parseOpeningTag(source, lt, tag);
    if (parsed === undefined) {
      // Unterminated tag: treat the remainder as text.
      pushText(source.slice(lt));
      break;
    }
    autoCloseFor(stack, parsed.name);
    const element = createElement(parsed.name, parsed.attrs);
    current().children.push(element);
    i = parsed.end;
    if (VOID_ELEMENTS.has(parsed.name) || parsed.selfClosing) continue;
    if (RAW_TEXT_ELEMENTS.has(parsed.name)) {
      const closeMarker = `</${parsed.name}`;
      const closeIndex = lowerSource.indexOf(closeMarker, i);
      const rawEnd = closeIndex === -1 ? len : closeIndex;
      const rawText = source.slice(i, rawEnd);
      if (rawText !== "") element.children.push({ type: "text", text: rawText });
      if (closeIndex === -1) {
        i = len;
      } else {
        const closeEnd = source.indexOf(">", closeIndex);
        i = closeEnd === -1 ? len : closeEnd + 1;
      }
      continue;
    }
    stack.push(element);
  }
  return root;
}

export function serializeHtmlNode(node: HtmlNode): string {
  if (node.type === "text") return node.text;
  const tag = node.tag;
  if (tag === "#root") return serializeHtmlChildren(node.children);
  let out = `<${tag}`;
  for (const [name, value] of Object.entries(node.attrs)) {
    out += ` ${name}="${escapeHtmlAttr(value)}"`;
  }
  out += ">";
  if (VOID_ELEMENTS.has(tag)) return out;
  out += serializeHtmlChildren(node.children);
  out += `</${tag}>`;
  return out;
}

export function serializeHtmlChildren(children: readonly HtmlNode[]): string {
  let out = "";
  for (const child of children) out += serializeHtmlNode(child);
  return out;
}

function collectText(node: HtmlNode, out: string[]): void {
  if (node.type === "text") {
    out.push(decodeHtmlEntities(node.text));
    return;
  }
  for (const child of node.children) collectText(child, out);
}

/** Raw decoded text content of a node (whitespace preserved except entity decoding). */
export function textContent(node: HtmlNode): string {
  const parts: string[] = [];
  collectText(node, parts);
  return parts.join("");
}

/** Collapses HTML source to plain text with whitespace collapsed and trimmed. */
export function htmlToPlainText(html: string): string {
  const root = parseHtml(html);
  return textContent(root).replace(/\s+/g, " ").trim();
}

export function walkElements(
  node: HtmlNode,
  visit: (element: HtmlElement) => boolean | void,
): void {
  if (node.type !== "element") return;
  const descend = visit(node);
  if (descend === false) return;
  for (const child of node.children) walkElements(child, visit);
}
