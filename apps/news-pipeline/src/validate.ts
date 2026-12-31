// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  decodeHtmlEntities,
  parseHtml,
  textContent,
  type HtmlElement,
  type HtmlNode,
} from "./html.ts";
import type { Block } from "./types.ts";

export interface ValidationLimits {
  /** Maximum translated title length in characters. */
  titleMaxLength: number;
  /** Maximum translated summary length in characters. */
  summaryMaxLength: number;
  /** Minimum translated/source visible text length ratio. */
  minLengthRatio: number;
  /** Maximum translated/source visible text length ratio. */
  maxLengthRatio: number;
  /** Maximum tolerated ratio of Latin letters among Latin + Han characters. */
  maxLeftoverEnglishRatio: number;
}

export const DEFAULT_VALIDATION_LIMITS: ValidationLimits = {
  titleMaxLength: 300,
  summaryMaxLength: 1000,
  minLengthRatio: 0.3,
  maxLengthRatio: 2.5,
  maxLeftoverEnglishRatio: 0.35,
};

/**
 * Proper nouns and brand terms allowed to remain in Latin script in a zh-CN
 * translation. Matching is case-insensitive and bounded by ASCII letters.
 */
export const ALLOWED_PRODUCT_NAMES: readonly string[] = [
  "Minecraft",
  "Mojang",
  "Microsoft",
  "Java",
  "Bedrock",
  "Realms",
  "Minecoin",
  "Xbox",
  "PlayStation",
  "Nintendo",
  "Switch",
  "Windows",
  "macOS",
  "Linux",
  "Android",
  "iOS",
  "Dungeons",
  "Legends",
  "Marketplace",
  "Axolotl",
  "Project-Sundial",
  "Launcher",
  "Minecraft.net",
];

export interface ValidationResult {
  ok: boolean;
  errors: string[];
}

export interface ValidateTranslationInput {
  sourceBlocks: Block[];
  translatedBlocks: Block[];
  limits?: Partial<ValidationLimits> | undefined;
  allowedProductNames?: readonly string[] | undefined;
}

/** Visible decoded text of sanitized HTML with whitespace collapsed and trimmed. */
export function extractVisibleText(html: string): string {
  return textContent(parseHtml(html)).replace(/\s+/g, " ").trim();
}

/** Visible prose text with `<pre>`/`<code>` contents excluded (for language checks). */
export function extractProseText(html: string): string {
  const parts: string[] = [];
  const walk = (node: HtmlNode): void => {
    if (node.type === "text") {
      parts.push(decodeHtmlEntities(node.text));
      return;
    }
    if (node.tag === "pre" || node.tag === "code") return;
    for (const child of node.children) walk(child);
  };
  walk(parseHtml(html));
  return parts.join(" ").replace(/\s+/g, " ").trim();
}

function walkHtml(node: HtmlNode, visit: (element: HtmlElement) => void): void {
  if (node.type !== "element") return;
  visit(node);
  for (const child of node.children) walkHtml(child, visit);
}

/** Sorted multiset of anchor `href` values in the given HTML. */
export function extractLinkUrls(html: string): string[] {
  const urls: string[] = [];
  walkHtml(parseHtml(html), (element) => {
    if (element.tag !== "a") return;
    const href = element.attrs["href"];
    if (href !== undefined) urls.push(href);
  });
  return urls.sort();
}

/** Sorted multiset of image `src` values in the given HTML. */
export function extractImageUrls(html: string): string[] {
  const urls: string[] = [];
  walkHtml(parseHtml(html), (element) => {
    if (element.tag !== "img") return;
    const src = element.attrs["src"];
    if (src !== undefined) urls.push(src);
  });
  return urls.sort();
}

/** Sorted multiset of decoded `<pre>`/`<code>` text contents. */
export function extractCodeTexts(html: string): string[] {
  const contents: string[] = [];
  walkHtml(parseHtml(html), (element) => {
    if (element.tag === "pre" || element.tag === "code") {
      contents.push(textContent(element));
    }
  });
  return contents.sort();
}

function arraysEqual(left: readonly string[], right: readonly string[]): boolean {
  if (left.length !== right.length) return false;
  for (let index = 0; index < left.length; index += 1) {
    if (left[index] !== right[index]) return false;
  }
  return true;
}

function countOccurrences(values: readonly string[]): Map<string, number> {
  const counts = new Map<string, number>();
  for (const value of values) counts.set(value, (counts.get(value) ?? 0) + 1);
  return counts;
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/**
 * Removes the mock translator marker (`[zh]`) and allowed product names so
 * they do not count as leftover English.
 */
export function stripAllowedLatinTerms(
  text: string,
  allowedProductNames: readonly string[] = ALLOWED_PRODUCT_NAMES,
): string {
  let out = text.replace(/\[zh\]/gi, " ");
  for (const name of allowedProductNames) {
    if (name === "") continue;
    const pattern = new RegExp(`(?<![A-Za-z])${escapeRegExp(name)}(?![A-Za-z])`, "gi");
    out = out.replace(pattern, " ");
  }
  return out;
}

interface ScriptCounts {
  latin: number;
  han: number;
}

function countLatinAndHan(text: string): ScriptCounts {
  let latin = 0;
  let han = 0;
  for (const char of text) {
    if (/\p{Script=Latin}/u.test(char)) latin += 1;
    else if (/\p{Script=Han}/u.test(char)) han += 1;
  }
  return { latin, han };
}

function leftoverEnglishRatio(latin: number, han: number): number {
  const total = latin + han;
  if (total === 0) return 0;
  return latin / total;
}

/**
 * Validates a machine translation against the source blocks.
 *
 * Rules:
 * - translated block ids must match source ids exactly (no missing, extra or
 *   duplicate ids);
 * - title non-empty and <= 300 chars; summary <= 1000 chars (non-empty when
 *   the source summary is non-empty); body visible text non-empty;
 * - anchor `href` multiset, image `src` multiset and `<pre>`/`<code>` text
 *   multiset must equal the source body;
 * - translated/source visible body length ratio within 0.3..2.5;
 * - leftover Latin ratio (after stripping allowed product names and the
 *   `[zh]` mock marker) at most 0.35 among Latin + Han characters; a title
 *   with Latin script but no Han characters is rejected separately.
 */
export function validateTranslation(input: ValidateTranslationInput): ValidationResult {
  const limits: ValidationLimits = { ...DEFAULT_VALIDATION_LIMITS, ...input.limits };
  const allowedNames = input.allowedProductNames ?? ALLOWED_PRODUCT_NAMES;
  const errors: string[] = [];

  const sourceById = new Map<string, Block>();
  for (const block of input.sourceBlocks) sourceById.set(block.id, block);

  const translatedCounts = countOccurrences(input.translatedBlocks.map((block) => block.id));
  const translatedById = new Map<string, Block>();
  for (const block of input.translatedBlocks) {
    if (!translatedById.has(block.id)) translatedById.set(block.id, block);
  }
  for (const id of [...sourceById.keys()].sort()) {
    if (!translatedById.has(id)) errors.push(`missing_translated_ids:${id}`);
  }
  for (const id of [...translatedCounts.keys()].sort()) {
    if (!sourceById.has(id)) errors.push(`unexpected_translated_ids:${id}`);
    const count = translatedCounts.get(id) ?? 0;
    if (count > 1) errors.push(`duplicate_translated_ids:${id}`);
  }

  const sourceBodyBlocks = input.sourceBlocks.filter(
    (block) => block.id !== "title" && block.id !== "summary",
  );
  const sourceTitle = sourceById.get("title");
  const sourceSummary = sourceById.get("summary");

  const translatedTitle = translatedById.get("title")?.html.trim() ?? "";
  if (sourceTitle !== undefined) {
    if (translatedTitle === "") errors.push("title_empty");
    if (translatedTitle.length > limits.titleMaxLength) errors.push("title_too_long");
  }

  let translatedSummary = "";
  if (sourceSummary !== undefined) {
    translatedSummary = translatedById.get("summary")?.html.trim() ?? "";
    if (sourceSummary.html.trim() !== "" && translatedSummary === "") {
      errors.push("summary_empty");
    }
    if (translatedSummary.length > limits.summaryMaxLength) {
      errors.push("summary_too_long");
    }
  }

  const sourceBodyHtml = sourceBodyBlocks.map((block) => block.html).join("\n");
  const translatedBodyHtml = sourceBodyBlocks
    .map((block) => translatedById.get(block.id)?.html ?? "")
    .join("\n");

  const sourceBodyText = extractVisibleText(sourceBodyHtml);
  const translatedBodyText = extractVisibleText(translatedBodyHtml);
  if (translatedBodyText === "") errors.push("body_empty");

  if (!arraysEqual(extractLinkUrls(sourceBodyHtml), extractLinkUrls(translatedBodyHtml))) {
    errors.push("link_urls_changed");
  }
  if (!arraysEqual(extractImageUrls(sourceBodyHtml), extractImageUrls(translatedBodyHtml))) {
    errors.push("image_urls_changed");
  }
  if (!arraysEqual(extractCodeTexts(sourceBodyHtml), extractCodeTexts(translatedBodyHtml))) {
    errors.push("code_blocks_changed");
  }

  if (sourceBodyText.length > 0) {
    const ratio = translatedBodyText.length / sourceBodyText.length;
    if (ratio < limits.minLengthRatio || ratio > limits.maxLengthRatio) {
      errors.push("length_ratio_out_of_bounds");
    }
  } else if (translatedBodyText.length > 0) {
    errors.push("length_ratio_out_of_bounds");
  }

  const translatedProseText = extractProseText(translatedBodyHtml);
  const combined = stripAllowedLatinTerms(
    `${translatedTitle} ${translatedSummary} ${translatedProseText}`,
    allowedNames,
  );
  const combinedCounts = countLatinAndHan(combined);
  const ratio = leftoverEnglishRatio(combinedCounts.latin, combinedCounts.han);
  if (
    combinedCounts.latin > 0 &&
    (combinedCounts.han === 0 || ratio > limits.maxLeftoverEnglishRatio)
  ) {
    errors.push("leftover_english");
  }

  const titleCounts = countLatinAndHan(stripAllowedLatinTerms(translatedTitle, allowedNames));
  if (titleCounts.latin > 0 && titleCounts.han === 0) {
    errors.push("leftover_english_title");
  }

  return { ok: errors.length === 0, errors };
}
