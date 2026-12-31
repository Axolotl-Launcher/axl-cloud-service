// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

/** Minimal fetch signature accepted by every HTTP caller in the pipeline. */
export type FetchLike = (input: string | URL | Request, init?: RequestInit) => Promise<Response>;

/** Article entry mapped from the upstream Minecraft news search feed. */
export interface FeedArticle {
  /** Deterministic id derived from the article URL slug (`minecraft-news-<slug>`). */
  id: string;
  /** Decoded article title. */
  title: string;
  /** Decoded feed summary/description (may be empty). */
  description: string;
  /** Decoded author name (may be empty). */
  author: string;
  /** Canonical source URL (no query string, no fragment). */
  url: string;
  /** Optional official Minecraft image URL from the feed. */
  image?: string | undefined;
  /** Optional source publication time (Unix seconds). */
  time?: number | undefined;
  /** `time` converted to RFC 3339, when present. */
  sourcePublishedAt?: string | undefined;
}

/** One page of the upstream search feed. */
export interface FeedPage {
  page: number;
  numFound: number;
  more: boolean;
  articles: FeedArticle[];
}

export type BodyBlockKind =
  | "heading"
  | "paragraph"
  | "list"
  | "quote"
  | "figure"
  | "code"
  | "table";

export type BlockKind = "title" | "summary" | "other" | BodyBlockKind;

/** Translation unit exchanged with a {@link Translator}. */
export interface Block {
  id: string;
  kind: BlockKind;
  /**
   * Body blocks contain sanitized HTML. `title` and `summary` blocks contain
   * plain text (no HTML).
   */
  html: string;
}

/** Glossary entry: English source term and required zh-CN translation. */
export interface GlossaryTerm {
  source: string;
  target: string;
  note?: string | undefined;
}

export interface TranslationUsage {
  inputTokens?: number | undefined;
  outputTokens?: number | undefined;
}

export interface TranslationRequest {
  blocks: Block[];
  glossary: GlossaryTerm[];
  promptVersion: string;
  maxTokens?: number | undefined;
}

export interface TranslationResult {
  blocks: Block[];
  usage?: TranslationUsage | undefined;
  model: string;
}

/** Provider interface implemented by machine-translation adapters. */
export interface Translator {
  translate(request: TranslationRequest): Promise<TranslationResult>;
}

/** One sanitized block of the extracted article body. */
export interface ExtractedBlock {
  kind: BodyBlockKind;
  html: string;
}

/** Result of extracting and sanitizing the main article body. */
export interface ExtractedArticle {
  /** Normalized extracted HTML (blocks joined with `\n`). */
  html: string;
  /** Structured top-level blocks in document order. */
  blocks: ExtractedBlock[];
  /** Visible decoded text length (whitespace collapsed). */
  textLength: number;
}

export type TranslationProvider = "openai-compatible" | "mock";

export interface TranslationMetadata {
  kind: "machine";
  provider: TranslationProvider;
  model: string;
  prompt_version: string;
  translated_at: string;
}

export type ArticleStateStatus = "published" | "failed" | "skipped" | "withdrawn";

export interface ArticleState {
  id: string;
  /** Hash of the last attempted source revision. */
  source_hash: string;
  /** Hash of the last successfully published source revision. */
  published_hash?: string | undefined;
  status: ArticleStateStatus;
  source_url: string;
  source_title?: string | undefined;
  source_summary?: string | undefined;
  author?: string | undefined;
  image_url?: string | undefined;
  source_published_at?: string | undefined;
  revision?: number | undefined;
  published_at?: string | undefined;
  translated_at?: string | undefined;
  last_error?: string | undefined;
  error_code?: string | undefined;
  /** Consecutive failed processing attempts for the current `source_hash`. */
  attempts: number;
  last_attempt_at: string;
}

export interface RunMetrics {
  run_at: string;
  fetched: number;
  new: number;
  updated: number;
  unchanged: number;
  failed: number;
  skipped_budget: number;
  tokens_used: number;
}

export type RunItemAction = "published" | "updated" | "unchanged" | "failed" | "skipped";

export interface RunItem {
  id: string;
  action: RunItemAction;
  error_code?: string | undefined;
}

export interface RunSummary extends RunMetrics {
  items: RunItem[];
}

export interface PipelineState {
  version: 1;
  articles: Record<string, ArticleState>;
  /** Metrics for the last 50 runs (oldest first). */
  runs: RunMetrics[];
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
