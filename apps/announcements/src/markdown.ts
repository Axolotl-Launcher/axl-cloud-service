// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { ResolvedLink } from "./model.ts";
import { parseHttpUrl } from "./url.ts";

export interface RenderedMarkdown {
  html: string;
  links: ResolvedLink[];
}

interface RenderContext {
  links: ResolvedLink[];
  indexByUrl: Map<string, number>;
}

/** Escapes text for HTML text or double-quoted attribute contexts. */
export function escapeHtml(value: string): string {
  return value
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

function escapeAttribute(value: string): string {
  return escapeHtml(value);
}

function addLink(
  context: RenderContext,
  rawUrl: string,
  label: string | undefined,
): string | undefined {
  const safe = parseHttpUrl(rawUrl);
  if (safe === null) return undefined;
  const existingIndex = context.indexByUrl.get(safe.url);
  if (existingIndex !== undefined) {
    const existing = context.links[existingIndex];
    if (
      existing !== undefined &&
      existing.label === undefined &&
      label !== undefined &&
      label !== ""
    ) {
      existing.label = label;
    }
    return safe.url;
  }
  const link: ResolvedLink = { url: safe.url, domain: safe.domain };
  if (label !== undefined && label !== "") link.label = label;
  context.indexByUrl.set(safe.url, context.links.length);
  context.links.push(link);
  return safe.url;
}

function findMatchingDelimiter(
  input: string,
  openerIndex: number,
  openChar: string,
  closeChar: string,
): number {
  let depth = 0;
  for (let index = openerIndex; index < input.length; index += 1) {
    const ch = input[index];
    if (ch === "\\") {
      index += 1;
      continue;
    }
    if (ch === openChar) depth += 1;
    else if (ch === closeChar) {
      depth -= 1;
      if (depth === 0) return index;
    }
  }
  return -1;
}

function plainLabel(raw: string): string {
  return raw
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/[*_`~]/g, "")
    .replace(/\s+/g, " ")
    .trim();
}

function parseLinkDestination(raw: string): string {
  let destination = raw.trim();
  if (destination.startsWith("<") && destination.endsWith(">")) {
    destination = destination.slice(1, -1).trim();
  } else {
    const whitespace = destination.search(/\s/);
    if (whitespace !== -1) destination = destination.slice(0, whitespace);
  }
  return destination;
}

function trimBareUrlTrailing(url: string): string {
  let candidate = url.replace(/[.,;:!?]+$/, "");
  while (candidate.endsWith(")")) {
    const opens = (candidate.match(/\(/g) ?? []).length;
    const closes = (candidate.match(/\)/g) ?? []).length;
    if (closes > opens) candidate = candidate.slice(0, -1);
    else break;
  }
  return candidate;
}

function isWordChar(ch: string | undefined): boolean {
  return ch !== undefined && /[A-Za-z0-9]/.test(ch);
}

function renderInline(input: string, context: RenderContext, allowLinks: boolean): string {
  let output = "";
  let index = 0;
  const length = input.length;

  while (index < length) {
    const ch = input[index] ?? "";

    if (ch === "\n") {
      output += "<br>";
      index += 1;
      continue;
    }

    if (ch === "\\" && index + 1 < length) {
      const next = input[index + 1] ?? "";
      if ("\\`*_{}[]()#+-.!>~|<".includes(next)) {
        output += escapeHtml(next);
        index += 2;
        continue;
      }
    }

    if (ch === "`") {
      let runLength = 1;
      while (input[index + runLength] === "`") runLength += 1;
      const marker = "`".repeat(runLength);
      const closeIndex = input.indexOf(marker, index + runLength);
      if (closeIndex !== -1) {
        const code = input.slice(index + runLength, closeIndex);
        output += `<code>${escapeHtml(code.replace(/\n/g, " "))}</code>`;
        index = closeIndex + runLength;
        continue;
      }
      output += escapeHtml(marker);
      index += runLength;
      continue;
    }

    if (allowLinks && ch === "!" && input[index + 1] === "[") {
      const bracketStart = index + 1;
      const bracketEnd = findMatchingDelimiter(input, bracketStart, "[", "]");
      if (bracketEnd !== -1 && input[bracketEnd + 1] === "(") {
        const parenStart = bracketEnd + 1;
        const parenEnd = findMatchingDelimiter(input, parenStart, "(", ")");
        if (parenEnd !== -1) {
          const altRaw = input.slice(bracketStart + 1, bracketEnd);
          const alt = plainLabel(altRaw);
          const destination = parseLinkDestination(input.slice(parenStart + 1, parenEnd));
          const safe = parseHttpUrl(destination);
          if (safe !== null) {
            output += `<img src="${escapeAttribute(safe.url)}" alt="${escapeAttribute(alt)}">`;
          } else {
            output += escapeHtml(alt);
          }
          index = parenEnd + 1;
          continue;
        }
      }
    }

    if (allowLinks && ch === "[") {
      const bracketEnd = findMatchingDelimiter(input, index, "[", "]");
      if (bracketEnd !== -1 && input[bracketEnd + 1] === "(") {
        const parenStart = bracketEnd + 1;
        const parenEnd = findMatchingDelimiter(input, parenStart, "(", ")");
        if (parenEnd !== -1) {
          const labelRaw = input.slice(index + 1, bracketEnd);
          const destination = parseLinkDestination(input.slice(parenStart + 1, parenEnd));
          const label = plainLabel(labelRaw);
          const renderedLabel = renderInline(labelRaw, context, false);
          const safe = parseHttpUrl(destination);
          if (safe !== null) {
            addLink(context, safe.url, label === "" ? undefined : label);
            output += `<a href="${escapeAttribute(safe.url)}" rel="noopener noreferrer">${renderedLabel === "" ? escapeHtml(safe.url) : renderedLabel}</a>`;
          } else {
            output += renderedLabel;
          }
          index = parenEnd + 1;
          continue;
        }
      }
    }

    if (allowLinks && ch === "<") {
      const slice = input.slice(index);
      const autolink = /^<(https?:\/\/[^\s<>]+)>/i.exec(slice);
      if (autolink !== null) {
        const candidate = autolink[1] ?? "";
        const safe = parseHttpUrl(candidate);
        if (safe !== null) {
          addLink(context, safe.url, undefined);
          output += `<a href="${escapeAttribute(safe.url)}" rel="noopener noreferrer">${escapeHtml(safe.url)}</a>`;
          index += autolink[0].length;
          continue;
        }
      }
    }

    if (allowLinks && (ch === "h" || ch === "H")) {
      const slice = input.slice(index);
      const bare = /^https?:\/\/[^\s<>"']+/i.exec(slice);
      if (bare !== null) {
        const rawMatch = bare[0];
        const candidate = trimBareUrlTrailing(rawMatch);
        if (candidate.length > 0) {
          const safe = parseHttpUrl(candidate);
          if (safe !== null) {
            addLink(context, safe.url, undefined);
            output += `<a href="${escapeAttribute(safe.url)}" rel="noopener noreferrer">${escapeHtml(safe.url)}</a>`;
            index += candidate.length;
            continue;
          }
        }
      }
    }

    if (ch === "*" || ch === "_") {
      const isUnderscore = ch === "_";
      const previous = index > 0 ? input[index - 1] : undefined;
      const next = input[index + 1];
      const canOpenUnderscore =
        !isUnderscore || (!isWordChar(previous) && next !== undefined && !/\s/.test(next));
      const doubleMarker = ch + ch;
      if (canOpenUnderscore && input.startsWith(doubleMarker, index)) {
        const closeIndex = input.indexOf(doubleMarker, index + 2);
        if (closeIndex > index + 2) {
          const inner = input.slice(index + 2, closeIndex);
          output += `<strong>${renderInline(inner, context, allowLinks)}</strong>`;
          index = closeIndex + 2;
          continue;
        }
      }
      if (canOpenUnderscore && next !== undefined && !/\s/.test(next)) {
        let closeIndex = -1;
        for (let cursor = index + 1; cursor < length; cursor += 1) {
          if (input[cursor] !== ch) continue;
          const before = input[cursor - 1];
          const after = input[cursor + 1];
          if (isEscaped(input, cursor)) continue;
          if (isUnderscore && isWordChar(after)) continue;
          if (before !== undefined && /\s/.test(before)) continue;
          closeIndex = cursor;
          break;
        }
        if (closeIndex > index + 1) {
          const inner = input.slice(index + 1, closeIndex);
          output += `<em>${renderInline(inner, context, allowLinks)}</em>`;
          index = closeIndex + 1;
          continue;
        }
      }
    }

    if (ch === "&") {
      const entity = decodeEntityAt(input, index);
      if (entity !== undefined) {
        output += escapeHtml(entity.text);
        index += entity.length;
        continue;
      }
    }

    output += escapeHtml(ch);
    index += 1;
  }

  return output;
}

const NAMED_HTML_ENTITIES: Readonly<Record<string, string>> = {
  amp: "&",
  lt: "<",
  gt: ">",
  quot: '"',
  apos: "'",
  nbsp: "\u00a0",
};

const HTML_ENTITY_RE = /^&(?:#([0-9]{1,7})|#[xX]([0-9A-Fa-f]{1,6})|([A-Za-z][A-Za-z0-9]{1,15}));/;

function decodeEntityAt(
  input: string,
  index: number,
): { text: string; length: number } | undefined {
  const match = HTML_ENTITY_RE.exec(input.slice(index));
  if (match === null) return undefined;
  const decimal = match[1];
  const hexadecimal = match[2];
  const named = match[3];
  if (named !== undefined) {
    const value = NAMED_HTML_ENTITIES[named];
    return value === undefined ? undefined : { text: value, length: match[0].length };
  }
  const codePoint =
    decimal !== undefined ? Number.parseInt(decimal, 10) : Number.parseInt(hexadecimal ?? "", 16);
  if (
    !Number.isFinite(codePoint) ||
    codePoint <= 0 ||
    codePoint > 0x10ffff ||
    (codePoint >= 0xd800 && codePoint <= 0xdfff)
  ) {
    return undefined;
  }
  return { text: String.fromCodePoint(codePoint), length: match[0].length };
}

function isEscaped(input: string, index: number): boolean {
  let backslashes = 0;
  let cursor = index - 1;
  while (cursor >= 0 && input[cursor] === "\\") {
    backslashes += 1;
    cursor -= 1;
  }
  return backslashes % 2 === 1;
}

const FENCE_OPEN_RE = /^ {0,3}(`{3,}|~{3,})[ \t]*([A-Za-z0-9_+-]*)[ \t]*$/;
const HEADING_RE = /^ {0,3}(#{1,6})[ \t]+(.*)$/;
const BLOCKQUOTE_RE = /^ {0,3}>[ \t]?(.*)$/;
const UNORDERED_LIST_RE = /^ {0,3}[-*+][ \t]+(.*)$/;
const ORDERED_LIST_RE = /^ {0,3}\d{1,9}[.)][ \t]+(.*)$/;

function isFenceClose(line: string, fenceChar: string, minLength: number): boolean {
  const trimmed = line.trim();
  if (trimmed.length < minLength) return false;
  for (const ch of trimmed) {
    if (ch !== fenceChar) return false;
  }
  return true;
}

function isBlockStart(line: string): boolean {
  return (
    FENCE_OPEN_RE.test(line) ||
    HEADING_RE.test(line) ||
    BLOCKQUOTE_RE.test(line) ||
    UNORDERED_LIST_RE.test(line) ||
    ORDERED_LIST_RE.test(line)
  );
}

function renderBlocks(lines: readonly string[], context: RenderContext): string {
  const blocks: string[] = [];
  let index = 0;

  while (index < lines.length) {
    const line = lines[index] ?? "";

    if (line.trim() === "") {
      index += 1;
      continue;
    }

    const fenceMatch = FENCE_OPEN_RE.exec(line);
    if (fenceMatch !== null) {
      const fence = fenceMatch[1] ?? "```";
      const fenceChar = fence[0] ?? "`";
      const language = (fenceMatch[2] ?? "").trim();
      const contentLines: string[] = [];
      index += 1;
      while (index < lines.length) {
        const current = lines[index] ?? "";
        if (isFenceClose(current, fenceChar, fence.length)) {
          index += 1;
          break;
        }
        contentLines.push(current);
        index += 1;
      }
      const languageClass = language === "" ? "" : ` class="language-${escapeAttribute(language)}"`;
      blocks.push(`<pre><code${languageClass}>${escapeHtml(contentLines.join("\n"))}</code></pre>`);
      continue;
    }

    const headingMatch = HEADING_RE.exec(line);
    if (headingMatch !== null) {
      const level = (headingMatch[1] ?? "#").length;
      let headingText = (headingMatch[2] ?? "").trim();
      headingText = headingText.replace(/[ \t]+#+[ \t]*$/, "");
      blocks.push(`<h${level}>${renderInline(headingText, context, true)}</h${level}>`);
      index += 1;
      continue;
    }

    if (BLOCKQUOTE_RE.test(line)) {
      const quoteLines: string[] = [];
      while (index < lines.length) {
        const current = lines[index] ?? "";
        const match = BLOCKQUOTE_RE.exec(current);
        if (match === null) break;
        quoteLines.push(match[1] ?? "");
        index += 1;
      }
      blocks.push(`<blockquote>${renderBlocks(quoteLines, context)}</blockquote>`);
      continue;
    }

    if (UNORDERED_LIST_RE.test(line) || ORDERED_LIST_RE.test(line)) {
      const ordered = !UNORDERED_LIST_RE.test(line);
      const itemRegex = ordered ? ORDERED_LIST_RE : UNORDERED_LIST_RE;
      const items: string[] = [];
      while (index < lines.length) {
        const current = lines[index] ?? "";
        const match = itemRegex.exec(current);
        if (match !== null) {
          let itemText = match[1] ?? "";
          index += 1;
          while (index < lines.length) {
            const continuation = lines[index] ?? "";
            if (
              continuation.trim() === "" ||
              itemRegex.test(continuation) ||
              isBlockStart(continuation)
            ) {
              break;
            }
            if (/^ {2,}/.test(continuation)) {
              itemText += `\n${continuation.trim()}`;
              index += 1;
            } else {
              break;
            }
          }
          items.push(`<li>${renderInline(itemText, context, true)}</li>`);
          continue;
        }
        if (current.trim() === "") {
          const nextLine = lines[index + 1];
          if (nextLine !== undefined && itemRegex.test(nextLine)) {
            index += 1;
            continue;
          }
        }
        break;
      }
      const tag = ordered ? "ol" : "ul";
      blocks.push(`<${tag}>${items.join("")}</${tag}>`);
      continue;
    }

    const paragraphLines: string[] = [line];
    index += 1;
    while (index < lines.length) {
      const current = lines[index] ?? "";
      if (current.trim() === "" || isBlockStart(current)) break;
      paragraphLines.push(current);
      index += 1;
    }
    blocks.push(`<p>${renderInline(paragraphLines.join("\n"), context, true)}</p>`);
  }

  return blocks.join("");
}

/**
 * Renders the supported Markdown subset into sanitized HTML and extracts the
 * deduplicated list of http(s) links found in the rendered output.
 */
export function renderAnnouncementMarkdown(markdown: string): RenderedMarkdown {
  const normalized = markdown.replace(/\r\n?/g, "\n");
  const context: RenderContext = { links: [], indexByUrl: new Map() };
  const html = renderBlocks(normalized.split("\n"), context);
  return { html, links: context.links };
}
