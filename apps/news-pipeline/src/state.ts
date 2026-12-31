// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { randomBytes } from "node:crypto";
import { mkdir, readFile, rename, unlink, writeFile } from "node:fs/promises";
import { dirname } from "node:path";
import {
  isRecord,
  type ArticleState,
  type ArticleStateStatus,
  type PipelineState,
  type RunMetrics,
} from "./types.ts";

export const STATE_VERSION = 1;
export const MAX_RUN_HISTORY = 50;

export interface StateStore {
  load(): Promise<PipelineState>;
  save(state: PipelineState): Promise<void>;
}

export function createEmptyState(): PipelineState {
  return { version: STATE_VERSION, articles: {}, runs: [] };
}

export function cloneState(state: PipelineState): PipelineState {
  return structuredClone(state);
}

/** Appends run metrics to the history, keeping only the last 50 runs. */
export function appendRun(state: PipelineState, metrics: RunMetrics): void {
  state.runs.push({ ...metrics });
  const overflow = state.runs.length - MAX_RUN_HISTORY;
  if (overflow > 0) state.runs.splice(0, overflow);
}

export interface StateCounts {
  total: number;
  published: number;
  failed: number;
  skipped: number;
  withdrawn: number;
}

export function countArticleStatuses(state: PipelineState): StateCounts {
  const counts: StateCounts = { total: 0, published: 0, failed: 0, skipped: 0, withdrawn: 0 };
  for (const article of Object.values(state.articles)) {
    counts.total += 1;
    counts[article.status] += 1;
  }
  return counts;
}

/** In-memory state store (used when NEWS_STATE_PATH is explicitly empty). */
export class MemoryStateStore implements StateStore {
  #state: PipelineState;

  constructor(initial?: PipelineState | undefined) {
    this.#state = initial !== undefined ? cloneState(initial) : createEmptyState();
  }

  async load(): Promise<PipelineState> {
    return cloneState(this.#state);
  }

  async save(state: PipelineState): Promise<void> {
    this.#state = cloneState(state);
  }

  snapshot(): PipelineState {
    return cloneState(this.#state);
  }
}

const ARTICLE_STATUSES: ReadonlySet<string> = new Set([
  "published",
  "failed",
  "skipped",
  "withdrawn",
]);

function optionalString(value: unknown): string | undefined {
  return typeof value === "string" ? value : undefined;
}

function optionalNumber(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) ? value : undefined;
}

function parseArticleState(id: string, raw: unknown, path: string): ArticleState {
  if (!isRecord(raw)) {
    throw new Error(`Invalid state file ${path}: article ${id} must be an object`);
  }
  const status = raw["status"];
  if (typeof status !== "string" || !ARTICLE_STATUSES.has(status)) {
    throw new Error(`Invalid state file ${path}: article ${id} has an invalid status`);
  }
  const sourceHash = raw["source_hash"];
  if (typeof sourceHash !== "string") {
    throw new Error(`Invalid state file ${path}: article ${id} is missing source_hash`);
  }
  const sourceUrl = raw["source_url"];
  if (typeof sourceUrl !== "string") {
    throw new Error(`Invalid state file ${path}: article ${id} is missing source_url`);
  }
  const attemptsRaw = raw["attempts"];
  const attempts =
    typeof attemptsRaw === "number" && Number.isInteger(attemptsRaw) && attemptsRaw >= 0
      ? attemptsRaw
      : 0;
  const lastAttemptAt = optionalString(raw["last_attempt_at"]) ?? "";
  const entry: ArticleState = {
    id,
    source_hash: sourceHash,
    status: status as ArticleStateStatus,
    source_url: sourceUrl,
    attempts,
    last_attempt_at: lastAttemptAt,
  };
  const publishedHash = optionalString(raw["published_hash"]);
  if (publishedHash !== undefined) entry.published_hash = publishedHash;
  const sourceTitle = optionalString(raw["source_title"]);
  if (sourceTitle !== undefined) entry.source_title = sourceTitle;
  const sourceSummary = optionalString(raw["source_summary"]);
  if (sourceSummary !== undefined) entry.source_summary = sourceSummary;
  const author = optionalString(raw["author"]);
  if (author !== undefined) entry.author = author;
  const imageUrl = optionalString(raw["image_url"]);
  if (imageUrl !== undefined) entry.image_url = imageUrl;
  const sourcePublishedAt = optionalString(raw["source_published_at"]);
  if (sourcePublishedAt !== undefined) entry.source_published_at = sourcePublishedAt;
  const revision = optionalNumber(raw["revision"]);
  if (revision !== undefined) entry.revision = revision;
  const publishedAt = optionalString(raw["published_at"]);
  if (publishedAt !== undefined) entry.published_at = publishedAt;
  const translatedAt = optionalString(raw["translated_at"]);
  if (translatedAt !== undefined) entry.translated_at = translatedAt;
  const lastError = optionalString(raw["last_error"]);
  if (lastError !== undefined) entry.last_error = lastError;
  const errorCode = optionalString(raw["error_code"]);
  if (errorCode !== undefined) entry.error_code = errorCode;
  return entry;
}

function parseRunMetrics(raw: unknown): RunMetrics | undefined {
  if (!isRecord(raw)) return undefined;
  const runAt = raw["run_at"];
  if (typeof runAt !== "string") return undefined;
  const numericKeys = [
    "fetched",
    "new",
    "updated",
    "unchanged",
    "failed",
    "skipped_budget",
    "tokens_used",
  ] as const;
  const values: Record<string, number> = {};
  for (const key of numericKeys) {
    const value = raw[key];
    if (typeof value !== "number" || !Number.isFinite(value) || value < 0) return undefined;
    values[key] = value;
  }
  return {
    run_at: runAt,
    fetched: values["fetched"] ?? 0,
    new: values["new"] ?? 0,
    updated: values["updated"] ?? 0,
    unchanged: values["unchanged"] ?? 0,
    failed: values["failed"] ?? 0,
    skipped_budget: values["skipped_budget"] ?? 0,
    tokens_used: values["tokens_used"] ?? 0,
  };
}

function parseState(raw: unknown, path: string): PipelineState {
  if (
    !isRecord(raw) ||
    raw["version"] !== STATE_VERSION ||
    !isRecord(raw["articles"]) ||
    !Array.isArray(raw["runs"])
  ) {
    throw new Error(`Invalid state file ${path}: unsupported state schema`);
  }
  const articles: Record<string, ArticleState> = {};
  for (const [id, value] of Object.entries(raw["articles"])) {
    articles[id] = parseArticleState(id, value, path);
  }
  const runs: RunMetrics[] = [];
  for (const item of raw["runs"]) {
    const metrics = parseRunMetrics(item);
    if (metrics !== undefined) runs.push(metrics);
  }
  return { version: STATE_VERSION, articles, runs: runs.slice(-MAX_RUN_HISTORY) };
}

function isErrno(error: unknown, code: string): boolean {
  return typeof error === "object" && error !== null && (error as { code?: unknown }).code === code;
}

/**
 * JSON-file state store. Writes go to a sibling temp file and are published
 * with an atomic rename (creating parent directories on demand).
 */
export class JsonFileStateStore implements StateStore {
  readonly path: string;

  constructor(path: string) {
    this.path = path;
  }

  async load(): Promise<PipelineState> {
    let text: string;
    try {
      text = await readFile(this.path, "utf8");
    } catch (error) {
      if (isErrno(error, "ENOENT")) return createEmptyState();
      const message = error instanceof Error ? error.message : String(error);
      throw new Error(`Failed to read state file ${this.path}: ${message}`);
    }
    let raw: unknown;
    try {
      raw = JSON.parse(text) as unknown;
    } catch {
      throw new Error(`Failed to parse state file ${this.path}`);
    }
    return parseState(raw, this.path);
  }

  async save(state: PipelineState): Promise<void> {
    const directory = dirname(this.path);
    await mkdir(directory, { recursive: true });
    const data = `${JSON.stringify(state, null, 2)}\n`;
    const tempPath = `${this.path}.${process.pid}.${randomBytes(6).toString("hex")}.tmp`;
    try {
      await writeFile(tempPath, data, "utf8");
      await rename(tempPath, this.path);
    } catch (error) {
      try {
        await unlink(tempPath);
      } catch {
        // ignore cleanup failures
      }
      const message = error instanceof Error ? error.message : String(error);
      throw new Error(`Failed to write state file ${this.path}: ${message}`);
    }
  }
}

/** Creates the configured state store: memory when path is undefined. */
export function createStateStore(path?: string | undefined): StateStore {
  if (path === undefined || path.trim() === "") return new MemoryStateStore();
  return new JsonFileStateStore(path);
}
