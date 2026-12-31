// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { createHash } from "node:crypto";
import { sanitizeHtmlFragment } from "./extract.ts";
import { htmlToPlainText } from "./html.ts";
import { validateTranslation, type ValidationLimits } from "./validate.ts";
import type {
  Block,
  ExtractedArticle,
  ExtractedBlock,
  GlossaryTerm,
  TranslationMetadata,
  TranslationProvider,
  TranslationResult,
  Translator,
  TranslationUsage,
} from "./types.ts";

/** Machine-translation attribution appended to every published article. */
export const DISCLOSURE_ZH_CN =
  "本文由机器翻译自动生成，仅供参考；原文版权归原作者及 Mojang Studios / Microsoft 所有，请以原文为准。";

/** Total translation attempts per processing run (1 initial + 2 retries). */
export const MAX_TRANSLATION_ATTEMPTS = 3;

export interface SourceHashInput {
  bodyHtml: string;
  title: string;
  summary: string;
  sourcePublishedAt?: string | undefined;
}

/**
 * Source content hash: SHA-256 hex over the JSON array
 * `[body_html, title, summary, source_published_at ?? ""]` where title and
 * summary are trimmed and body_html is the normalized extracted HTML.
 */
export function computeSourceHash(input: SourceHashInput): string {
  const canonical = JSON.stringify([
    input.bodyHtml,
    input.title.trim(),
    input.summary.trim(),
    input.sourcePublishedAt ?? "",
  ]);
  return createHash("sha256").update(canonical, "utf8").digest("hex");
}

export function buildTranslationBlocks(
  title: string,
  summary: string,
  bodyBlocks: readonly ExtractedBlock[],
): Block[] {
  const blocks: Block[] = [{ id: "title", kind: "title", html: title }];
  if (summary.trim() !== "") {
    blocks.push({ id: "summary", kind: "summary", html: summary });
  }
  bodyBlocks.forEach((block, index) => {
    blocks.push({ id: `b${index}`, kind: block.kind, html: block.html });
  });
  return blocks;
}

export function usageTokens(usage: TranslationUsage | undefined): number {
  if (usage === undefined) return 0;
  const input =
    typeof usage.inputTokens === "number" && usage.inputTokens > 0 ? usage.inputTokens : 0;
  const output =
    typeof usage.outputTokens === "number" && usage.outputTokens > 0 ? usage.outputTokens : 0;
  return Math.round(input + output);
}

export interface TranslateArticleInput {
  title: string;
  summary: string;
  url: string;
  extracted: ExtractedArticle;
}

export interface TranslateArticleContext {
  translator: Translator;
  glossary: readonly GlossaryTerm[];
  promptVersion: string;
  provider: TranslationProvider;
  modelFallback: string;
  /** Remaining per-run token budget passed through to the provider request. */
  maxTokens?: number | undefined;
  maxAttempts?: number | undefined;
  now: () => Date;
  limits?: Partial<ValidationLimits> | undefined;
}

export type TranslateArticleOutcome =
  | {
      ok: true;
      title: string;
      summary: string;
      bodyHtml: string;
      translation: TranslationMetadata;
      tokensUsed: number;
    }
  | {
      ok: false;
      errorCode: "translation_error" | "translation_validation_failed";
      errorMessage: string;
      tokensUsed: number;
    };

function normalizeTranslatedBlocks(
  sourceBlocks: readonly Block[],
  result: TranslationResult,
  baseUrl: string,
): Block[] | string {
  if (!Array.isArray(result.blocks)) return "Translator result is missing blocks array";
  const kindById = new Map<string, Block["kind"]>();
  for (const block of sourceBlocks) kindById.set(block.id, block.kind);
  const normalized: Block[] = [];
  for (const raw of result.blocks) {
    if (
      typeof raw !== "object" ||
      raw === null ||
      typeof raw.id !== "string" ||
      typeof raw.html !== "string"
    ) {
      return "Translator returned a malformed block";
    }
    const id = raw.id;
    const kind = kindById.get(id) ?? raw.kind ?? "other";
    let html: string;
    if (id === "title" || id === "summary" || kind === "title" || kind === "summary") {
      html = htmlToPlainText(raw.html);
    } else {
      html = sanitizeHtmlFragment(raw.html, baseUrl);
    }
    normalized.push({ id, kind, html });
  }
  return normalized;
}

/**
 * Translates one extracted article with up to `maxAttempts` (default 3)
 * attempts, validating every response. Returns the normalized title, summary,
 * body HTML and machine-translation metadata, or a failure code
 * (`translation_error` / `translation_validation_failed`).
 */
export async function translateArticle(
  article: TranslateArticleInput,
  context: TranslateArticleContext,
): Promise<TranslateArticleOutcome> {
  const sourceBlocks = buildTranslationBlocks(
    article.title,
    article.summary,
    article.extracted.blocks,
  );
  const sourceBodyBlocks = sourceBlocks.filter(
    (block) => block.id !== "title" && block.id !== "summary",
  );
  const maxAttempts = Math.max(1, context.maxAttempts ?? MAX_TRANSLATION_ATTEMPTS);
  let tokensUsed = 0;
  let lastErrorCode: "translation_error" | "translation_validation_failed" = "translation_error";
  let lastErrorMessage = "Translation failed";

  for (let attempt = 1; attempt <= maxAttempts; attempt += 1) {
    let result: TranslationResult;
    try {
      result = await context.translator.translate({
        blocks: sourceBlocks,
        glossary: [...context.glossary],
        promptVersion: context.promptVersion,
        maxTokens: context.maxTokens,
      });
    } catch (error) {
      lastErrorCode = "translation_error";
      lastErrorMessage = error instanceof Error ? error.message : String(error);
      continue;
    }
    tokensUsed += usageTokens(result?.usage);
    if (typeof result !== "object" || result === null) {
      lastErrorCode = "translation_error";
      lastErrorMessage = "Translator returned an invalid result";
      continue;
    }
    const normalized = normalizeTranslatedBlocks(sourceBlocks, result, article.url);
    if (typeof normalized === "string") {
      lastErrorCode = "translation_error";
      lastErrorMessage = normalized;
      continue;
    }
    const validation = validateTranslation({
      sourceBlocks,
      translatedBlocks: normalized,
      limits: context.limits,
    });
    if (!validation.ok) {
      lastErrorCode = "translation_validation_failed";
      lastErrorMessage = `Translation validation failed: ${validation.errors.join(", ")}`;
      continue;
    }
    const byId = new Map<string, Block>();
    for (const block of normalized) {
      if (!byId.has(block.id)) byId.set(block.id, block);
    }
    const title = (byId.get("title")?.html ?? "").trim();
    const summary = (byId.get("summary")?.html ?? "").trim();
    const bodyHtml = sourceBodyBlocks
      .map((block) => byId.get(block.id)?.html ?? "")
      .join("\n")
      .trim();
    if (title === "" || htmlToPlainText(bodyHtml) === "") {
      lastErrorCode = "translation_validation_failed";
      lastErrorMessage = "Translation validation failed: empty translated content";
      continue;
    }
    const model =
      typeof result.model === "string" && result.model.trim() !== ""
        ? result.model.trim()
        : context.modelFallback;
    const translation: TranslationMetadata = {
      kind: "machine",
      provider: context.provider,
      model,
      prompt_version: context.promptVersion,
      translated_at: context.now().toISOString(),
    };
    return { ok: true, title, summary, bodyHtml, translation, tokensUsed };
  }

  return { ok: false, errorCode: lastErrorCode, errorMessage: lastErrorMessage, tokensUsed };
}
