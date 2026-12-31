// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { parseHttpUrl } from "./url.ts";

export class OxynoteContentError extends Error {
  readonly code: string;

  constructor(code: string, message: string) {
    super(message);
    this.name = "OxynoteContentError";
    this.code = code;
  }
}

export interface XmlTextNode {
  kind: "text";
  text: string;
}

export interface XmlElementNode {
  kind: "element";
  name: string;
  attrs: Record<string, string>;
  children: XmlNode[];
}

export type XmlNode = XmlTextNode | XmlElementNode;

const NAMED_XML_ENTITIES: Readonly<Record<string, string>> = {
  amp: "&",
  lt: "<",
  gt: ">",
  quot: '"',
  apos: "'",
  nbsp: "\u00a0",
};

const XML_ENTITY_RE = /^&(?:#x([0-9A-Fa-f]+)|#([0-9]+)|([A-Za-z][A-Za-z0-9]*));/;

function decodeEntityMatch(match: RegExpExecArray): string | undefined {
  const hex = match[1];
  const decimal = match[2];
  const named = match[3];
  if (named !== undefined) {
    return NAMED_XML_ENTITIES[named];
  }
  const codePoint =
    hex !== undefined ? Number.parseInt(hex, 16) : Number.parseInt(decimal ?? "", 10);
  if (
    !Number.isFinite(codePoint) ||
    codePoint <= 0 ||
    codePoint > 0x10ffff ||
    (codePoint >= 0xd800 && codePoint <= 0xdfff)
  ) {
    throw new OxynoteContentError("invalid_content_xml", "invalid numeric character reference");
  }
  return String.fromCodePoint(codePoint);
}

function decodeXmlEntities(value: string): string {
  if (!value.includes("&")) return value;
  let output = "";
  let index = 0;
  while (index < value.length) {
    const ampersand = value.indexOf("&", index);
    if (ampersand === -1) {
      output += value.slice(index);
      break;
    }
    output += value.slice(index, ampersand);
    const match = XML_ENTITY_RE.exec(value.slice(ampersand));
    if (match === null) {
      output += "&";
      index = ampersand + 1;
      continue;
    }
    const decoded = decodeEntityMatch(match);
    output += decoded ?? match[0];
    index = ampersand + match[0].length;
  }
  return output;
}

function isNameStart(ch: string | undefined): boolean {
  return ch !== undefined && /[A-Za-z_:]/.test(ch);
}

function isNameChar(ch: string | undefined): boolean {
  return ch !== undefined && /[A-Za-z0-9_.:-]/.test(ch);
}

function isWhitespace(ch: string | undefined): boolean {
  return ch === " " || ch === "\t" || ch === "\n" || ch === "\r";
}

function parseXmlError(message: string): OxynoteContentError {
  return new OxynoteContentError("invalid_content_xml", message);
}

/**
 * Small strict XML tokenizer/tree parser for Oxynote content. Decodes XML
 * entities, skips comments/processing instructions, and accepts CDATA.
 */
export function parseOxynoteXml(xml: string): XmlNode[] {
  const input = xml.replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n");
  const root: XmlElementNode = { kind: "element", name: "#root", attrs: {}, children: [] };
  const stack: XmlElementNode[] = [root];
  let index = 0;
  const current = (): XmlElementNode => {
    const top = stack[stack.length - 1];
    if (top === undefined) throw parseXmlError("invalid XML stack");
    return top;
  };

  while (index < input.length) {
    const ch = input[index];
    if (ch !== "<") {
      const nextTag = input.indexOf("<", index);
      const end = nextTag === -1 ? input.length : nextTag;
      const rawText = input.slice(index, end);
      if (rawText !== "") {
        current().children.push({ kind: "text", text: decodeXmlEntities(rawText) });
      }
      index = end;
      continue;
    }

    if (input.startsWith("<!--", index)) {
      const end = input.indexOf("-->", index + 4);
      if (end === -1) throw parseXmlError("unterminated XML comment");
      index = end + 3;
      continue;
    }
    if (input.startsWith("<![CDATA[", index)) {
      const end = input.indexOf("]]>", index + 9);
      if (end === -1) throw parseXmlError("unterminated CDATA section");
      current().children.push({ kind: "text", text: input.slice(index + 9, end) });
      index = end + 3;
      continue;
    }
    if (input.startsWith("<?", index)) {
      const end = input.indexOf("?>", index + 2);
      if (end === -1) throw parseXmlError("unterminated processing instruction");
      index = end + 2;
      continue;
    }
    if (input.startsWith("<!", index)) {
      throw parseXmlError("unsupported XML declaration");
    }
    if (input.startsWith("</", index)) {
      let cursor = index + 2;
      if (!isNameStart(input[cursor])) throw parseXmlError("invalid closing tag name");
      const start = cursor;
      while (isNameChar(input[cursor])) cursor += 1;
      const name = input.slice(start, cursor);
      while (isWhitespace(input[cursor])) cursor += 1;
      if (input[cursor] !== ">") throw parseXmlError(`malformed closing tag </${name}>`);
      if (stack.length <= 1) throw parseXmlError(`unexpected closing tag </${name}>`);
      const open = stack.pop();
      if (open === undefined || open.name !== name) {
        throw parseXmlError(`mismatched closing tag </${name}>`);
      }
      index = cursor + 1;
      continue;
    }

    // Opening tag.
    let cursor = index + 1;
    if (!isNameStart(input[cursor])) throw parseXmlError("invalid opening tag name");
    const nameStart = cursor;
    while (isNameChar(input[cursor])) cursor += 1;
    const name = input.slice(nameStart, cursor);
    const attrs: Record<string, string> = {};
    let selfClosing = false;

    while (cursor < input.length) {
      while (isWhitespace(input[cursor])) cursor += 1;
      const next = input[cursor];
      if (next === ">") {
        cursor += 1;
        break;
      }
      if (next === "/") {
        if (input[cursor + 1] !== ">") throw parseXmlError(`malformed self-closing tag <${name}>`);
        selfClosing = true;
        cursor += 2;
        break;
      }
      if (!isNameStart(next)) throw parseXmlError(`malformed attributes in <${name}>`);
      const attrStart = cursor;
      while (isNameChar(input[cursor])) cursor += 1;
      const attrName = input.slice(attrStart, cursor);
      while (isWhitespace(input[cursor])) cursor += 1;
      let attrValue = "";
      if (input[cursor] === "=") {
        cursor += 1;
        while (isWhitespace(input[cursor])) cursor += 1;
        const quote = input[cursor];
        if (quote !== '"' && quote !== "'") {
          throw parseXmlError(`attribute ${attrName} in <${name}> must be quoted`);
        }
        cursor += 1;
        const valueStart = cursor;
        const valueEnd = input.indexOf(quote, cursor);
        if (valueEnd === -1) throw parseXmlError(`unterminated attribute ${attrName} in <${name}>`);
        attrValue = decodeXmlEntities(input.slice(valueStart, valueEnd));
        cursor = valueEnd + 1;
      }
      attrs[attrName] = attrValue;
    }

    const element: XmlElementNode = { kind: "element", name, attrs, children: [] };
    current().children.push(element);
    if (!selfClosing && (name === "pre" || name === "mermaid")) {
      // Code blocks keep raw text (entities still decoded) so angle brackets
      // inside code do not need to be XML-escaped.
      const closingPrefix = `</${name}`;
      let closeStart = input.indexOf(closingPrefix, cursor);
      let closeCursor = -1;
      while (closeStart !== -1) {
        let candidate = closeStart + closingPrefix.length;
        while (isWhitespace(input[candidate])) candidate += 1;
        if (input[candidate] === ">") {
          closeCursor = candidate;
          break;
        }
        closeStart = input.indexOf(closingPrefix, closeStart + closingPrefix.length);
      }
      if (closeStart === -1 || closeCursor === -1) {
        throw parseXmlError(`unclosed XML element <${name}>`);
      }
      element.children.push({
        kind: "text",
        text: decodeXmlEntities(input.slice(cursor, closeStart)),
      });
      index = closeCursor + 1;
      continue;
    }
    if (!selfClosing) stack.push(element);
    index = cursor;
  }

  if (stack.length > 1) {
    const unclosed = stack[stack.length - 1];
    throw parseXmlError(`unclosed XML element <${unclosed?.name ?? "unknown"}>`);
  }
  return root.children;
}

const ALLOWED_ELEMENT_NAMES = new Set([
  "p",
  "h1",
  "h2",
  "h3",
  "ul",
  "ol",
  "li",
  "tasks",
  "task",
  "blockquote",
  "callout",
  "table",
  "tr",
  "td",
  "th",
  "thead",
  "tbody",
  "pre",
  "mermaid",
  "hr",
  "img",
  "b",
  "i",
  "u",
  "s",
  "code",
  "a",
]);

function assertSupportedNode(node: XmlNode): void {
  if (node.kind === "text") return;
  if (!ALLOWED_ELEMENT_NAMES.has(node.name)) {
    throw new OxynoteContentError(
      "unsupported_block",
      `unsupported Oxynote block element: <${node.name}>`,
    );
  }
  for (const child of node.children) assertSupportedNode(child);
}

/** Rejects any element outside the supported Oxynote subset. */
export function assertSupportedOxynoteElements(nodes: readonly XmlNode[]): void {
  for (const node of nodes) assertSupportedNode(node);
}

function collectText(nodes: readonly XmlNode[]): string {
  let output = "";
  for (const node of nodes) {
    if (node.kind === "text") output += node.text;
    else output += collectText(node.children);
  }
  return output;
}

function firstMeaningfulIndex(nodes: readonly XmlNode[]): number {
  for (let index = 0; index < nodes.length; index += 1) {
    const node = nodes[index];
    if (node === undefined) continue;
    if (node.kind === "element") return index;
    if (node.text.trim() !== "") return index;
  }
  return -1;
}

export interface OxynoteDocumentParts {
  metadata: Record<string, unknown>;
  body: XmlNode[];
}

/**
 * Extracts the required first top-level `<pre language="axl-announcement">`
 * JSON metadata block and returns the remaining body nodes.
 */
export function extractOxynoteMetadata(nodes: readonly XmlNode[]): OxynoteDocumentParts {
  const firstIndex = firstMeaningfulIndex(nodes);
  const first = firstIndex === -1 ? undefined : nodes[firstIndex];
  if (
    first === undefined ||
    first.kind !== "element" ||
    first.name !== "pre" ||
    first.attrs.language !== "axl-announcement"
  ) {
    throw new OxynoteContentError(
      "invalid_metadata",
      'first top-level block must be <pre language="axl-announcement">',
    );
  }
  const rawJson = collectText(first.children).trim();
  let parsed: unknown;
  try {
    parsed = JSON.parse(rawJson) as unknown;
  } catch {
    throw new OxynoteContentError("invalid_metadata", "metadata block is not valid JSON");
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    throw new OxynoteContentError("invalid_metadata", "metadata block must be a JSON object");
  }
  return {
    metadata: parsed as Record<string, unknown>,
    body: nodes.slice(firstIndex + 1),
  };
}

function escapeMarkdownText(text: string): string {
  return text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

function escapeMarkdownAlt(text: string): string {
  return text.replace(/\\/g, "\\\\").replace(/\]/g, "\\]");
}

function inlineCode(raw: string): string {
  const content = raw.replace(/\r\n?/g, "\n").replace(/\n/g, " ");
  let maxRun = 0;
  let currentRun = 0;
  for (const ch of content) {
    if (ch === "`") {
      currentRun += 1;
      if (currentRun > maxRun) maxRun = currentRun;
    } else {
      currentRun = 0;
    }
  }
  const fence = "`".repeat(maxRun + 1);
  const pad = content.startsWith("`") || content.endsWith("`") ? " " : "";
  return `${fence}${pad}${content}${pad}${fence}`;
}

function fencedCode(raw: string, language: string | undefined): string {
  const content = raw.replace(/\r\n?/g, "\n");
  let maxRun = 0;
  let currentRun = 0;
  for (const ch of content) {
    if (ch === "`") {
      currentRun += 1;
      if (currentRun > maxRun) maxRun = currentRun;
    } else {
      currentRun = 0;
    }
  }
  const fence = "`".repeat(Math.max(3, maxRun + 1));
  const safeLanguage =
    language !== undefined && /^[A-Za-z0-9_+-]{1,32}$/.test(language.trim()) ? language.trim() : "";
  return `${fence}${safeLanguage}\n${content}\n${fence}`;
}

function renderImage(node: XmlElementNode): string {
  const src = node.attrs.src;
  if (src === undefined || parseHttpUrl(src) === null) {
    throw new OxynoteContentError(
      "unsupported_image",
      "image src must be an absolute http(s) URL without credentials",
    );
  }
  const alt = node.attrs.alt ?? "";
  return `![${escapeMarkdownAlt(alt)}](${src})`;
}

function renderInline(nodes: readonly XmlNode[]): string {
  let output = "";
  for (const node of nodes) {
    if (node.kind === "text") {
      output += escapeMarkdownText(node.text);
      continue;
    }
    switch (node.name) {
      case "b":
        output += `**${renderInline(node.children)}**`;
        break;
      case "i":
        output += `*${renderInline(node.children)}*`;
        break;
      case "s":
        output += `~~${renderInline(node.children)}~~`;
        break;
      case "u":
        output += renderInline(node.children);
        break;
      case "code":
        output += inlineCode(collectText(node.children));
        break;
      case "a": {
        const href = node.attrs.href;
        if (href === undefined || parseHttpUrl(href) === null) {
          throw new OxynoteContentError(
            "unsupported_link",
            "link href must be an absolute http(s) URL without credentials",
          );
        }
        const text = renderInline(node.children);
        output += `[${text.trim() === "" ? href : text}](${href})`;
        break;
      }
      case "img":
        output += renderImage(node);
        break;
      default:
        throw new OxynoteContentError(
          "unsupported_block",
          `unsupported inline element: <${node.name}>`,
        );
    }
  }
  return output;
}

const BLOCK_TAGS = new Set([
  "p",
  "h1",
  "h2",
  "h3",
  "ul",
  "ol",
  "tasks",
  "blockquote",
  "callout",
  "table",
  "pre",
  "mermaid",
  "hr",
]);

function renderListItem(element: XmlElementNode, marker: string): string {
  const children = element.children;
  let firstBlock = children.findIndex(
    (child) => child.kind === "element" && BLOCK_TAGS.has(child.name),
  );
  if (firstBlock === -1) firstBlock = children.length;
  const leading = children.slice(0, firstBlock);
  const nested = children.slice(firstBlock);
  const leadingText = renderInline(leading).trim();
  const nestedMarkdown = nested.length > 0 ? renderBlocks(nested) : "";
  const indent = " ".repeat(marker.length);

  if (leadingText !== "" && nestedMarkdown !== "") {
    const nestedLines = nestedMarkdown
      .split("\n")
      .map((line) => (line === "" ? "" : `${indent}${line}`))
      .join("\n");
    return `${marker}${leadingText}\n${nestedLines}`;
  }
  if (leadingText !== "") return `${marker}${leadingText}`;
  if (nestedMarkdown !== "") {
    const lines = nestedMarkdown.split("\n");
    const firstLine = lines[0] ?? "";
    const rest = lines.slice(1).map((line) => (line === "" ? "" : `${indent}${line}`));
    return `${marker}${firstLine}${rest.length > 0 ? `\n${rest.join("\n")}` : ""}`;
  }
  return marker.trimEnd();
}

function parseOrderedStart(raw: string | undefined): number {
  if (raw === undefined) return 1;
  const trimmed = raw.trim();
  if (!/^-?\d+$/.test(trimmed)) return 1;
  const parsed = Number(trimmed);
  return Number.isSafeInteger(parsed) ? parsed : 1;
}

function renderList(element: XmlElementNode, ordered: boolean): string {
  const start = ordered ? parseOrderedStart(element.attrs.start) : 1;
  const items: string[] = [];
  let itemIndex = 0;
  for (const child of element.children) {
    if (child.kind === "text") {
      if (child.text.trim() === "") continue;
      throw new OxynoteContentError("invalid_content_xml", "list item text must be inside <li>");
    }
    if (child.name !== "li") {
      throw new OxynoteContentError(
        "invalid_content_xml",
        `list element <${element.name}> cannot contain <${child.name}>`,
      );
    }
    const marker = ordered ? `${start + itemIndex}. ` : "- ";
    itemIndex += 1;
    items.push(renderListItem(child, marker));
  }
  return items.join("\n");
}

function renderTasks(element: XmlElementNode): string {
  const items: string[] = [];
  for (const child of element.children) {
    if (child.kind === "text") {
      if (child.text.trim() === "") continue;
      throw new OxynoteContentError("invalid_content_xml", "task text must be inside <task>");
    }
    if (child.name !== "task") {
      throw new OxynoteContentError(
        "invalid_content_xml",
        `tasks element cannot contain <${child.name}>`,
      );
    }
    items.push(renderListItem(child, "- "));
  }
  return items.join("\n");
}

function renderCell(cell: XmlElementNode): string {
  return renderInline(cell.children).trim().replace(/\|/g, "\\|").replace(/\r?\n/g, "<br>");
}

function renderTable(element: XmlElementNode): string {
  const rowElements: XmlElementNode[] = [];
  for (const child of element.children) {
    if (child.kind === "text") {
      if (child.text.trim() === "") continue;
      throw new OxynoteContentError("invalid_content_xml", "table text must be inside rows");
    }
    if (child.name === "tr") {
      rowElements.push(child);
    } else if (child.name === "thead" || child.name === "tbody") {
      for (const row of child.children) {
        if (row.kind === "text") {
          if (row.text.trim() === "") continue;
          throw new OxynoteContentError("invalid_content_xml", "table row text is invalid");
        }
        if (row.name !== "tr") {
          throw new OxynoteContentError("invalid_content_xml", `unexpected <${row.name}> in table`);
        }
        rowElements.push(row);
      }
    } else {
      throw new OxynoteContentError("invalid_content_xml", `unexpected <${child.name}> in table`);
    }
  }

  const rows: string[][] = [];
  for (const row of rowElements) {
    const cells: string[] = [];
    for (const cell of row.children) {
      if (cell.kind === "text") {
        if (cell.text.trim() === "") continue;
        throw new OxynoteContentError("invalid_content_xml", "table cell text is invalid");
      }
      if (cell.name !== "td" && cell.name !== "th") {
        throw new OxynoteContentError(
          "invalid_content_xml",
          `unexpected <${cell.name}> in table row`,
        );
      }
      cells.push(renderCell(cell));
    }
    rows.push(cells);
  }
  if (rows.length === 0) return "";
  const columnCount = rows.reduce((maximum, row) => Math.max(maximum, row.length), 0);
  if (columnCount === 0) return "";
  const padded = rows.map((row) => {
    const copy = [...row];
    while (copy.length < columnCount) copy.push("");
    return copy;
  });
  const header = padded[0] ?? [];
  const separator = Array.from({ length: columnCount }, () => "---");
  const lines = [
    `| ${header.join(" | ")} |`,
    `| ${separator.join(" | ")} |`,
    ...padded.slice(1).map((row) => `| ${row.join(" | ")} |`),
  ];
  return lines.join("\n");
}

function prefixBlockquote(markdown: string): string {
  return markdown
    .split("\n")
    .map((line) => (line === "" ? ">" : `> ${line}`))
    .join("\n");
}

function renderBlock(node: XmlNode): string | undefined {
  if (node.kind === "text") {
    if (node.text.trim() === "") return undefined;
    return escapeMarkdownText(node.text.trim());
  }
  switch (node.name) {
    case "p": {
      const text = renderInline(node.children).trim();
      return text === "" ? undefined : text;
    }
    case "h1":
    case "h2":
    case "h3": {
      const level = Number(node.name.slice(1));
      const text = renderInline(node.children).trim();
      return `${"#".repeat(level)} ${text}`.trimEnd();
    }
    case "ul":
      return renderList(node, false);
    case "ol":
      return renderList(node, true);
    case "tasks":
      return renderTasks(node);
    case "blockquote":
    case "callout": {
      const inner = renderBlocks(node.children);
      return inner === "" ? undefined : prefixBlockquote(inner);
    }
    case "table": {
      const table = renderTable(node);
      return table === "" ? undefined : table;
    }
    case "pre":
      return fencedCode(collectText(node.children), node.attrs.language);
    case "mermaid":
      return fencedCode(collectText(node.children), "mermaid");
    case "hr":
      return "---";
    case "img":
      return renderImage(node);
    default:
      throw new OxynoteContentError(
        "unsupported_block",
        `unsupported Oxynote block element: <${node.name}>`,
      );
  }
}

function renderBlocks(nodes: readonly XmlNode[]): string {
  const blocks: string[] = [];
  for (const node of nodes) {
    const rendered = renderBlock(node);
    if (rendered !== undefined && rendered !== "") blocks.push(rendered);
  }
  return blocks.join("\n\n");
}

/** Converts body XML nodes into the supported Markdown subset. */
export function convertOxynoteMarkdown(nodes: readonly XmlNode[]): string {
  assertSupportedOxynoteElements(nodes);
  return renderBlocks(nodes);
}

export interface OxynoteParsedAnnouncement {
  metadata: Record<string, unknown>;
  markdown: string;
}

/** Parses a complete Oxynote announcement document (metadata block + body). */
export function parseOxynoteAnnouncementContent(xml: string): OxynoteParsedAnnouncement {
  const nodes = parseOxynoteXml(xml);
  let parts: OxynoteDocumentParts;
  try {
    parts = extractOxynoteMetadata(nodes);
  } catch (error) {
    if (error instanceof OxynoteContentError && error.code === "invalid_metadata") {
      assertSupportedOxynoteElements(nodes);
    }
    throw error;
  }
  const markdown = convertOxynoteMarkdown(parts.body);
  return { metadata: parts.metadata, markdown };
}
