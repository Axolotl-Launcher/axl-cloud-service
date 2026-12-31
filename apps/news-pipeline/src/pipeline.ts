// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { Logger } from "@axl-cloud/service-kit";
import type { AppConfig } from "./config.ts";
import { extractArticle } from "./extract.ts";
import { NewsInternalClient, type ChangeKind, type PublishArticle } from "./publisher.ts";
import { appendRun, countArticleStatuses, type StateCounts, type StateStore } from "./state.ts";
import { computeSourceHash, DISCLOSURE_ZH_CN, translateArticle } from "./translate.ts";
import {
  fetchArticlePage,
  fetchFeedArticles,
  createSitePolicy,
  type SitePolicy,
} from "./upstream.ts";
import type {
  ArticleState,
  FeedArticle,
  FetchLike,
  GlossaryTerm,
  PipelineState,
  RunItem,
  RunMetrics,
  RunSummary,
  Translator,
} from "./types.ts";

/** Maximum failed processing attempts per source hash before skipping retries. */
export const MAX_ARTICLE_ATTEMPTS = 3;

export class SyncInProgressError extends Error {
  readonly code = "sync_in_progress";

  constructor() {
    super("A pipeline operation is already in progress");
    this.name = "SyncInProgressError";
  }
}

export class ArticleNotFoundError extends Error {
  readonly code = "article_not_found";

  constructor(id: string) {
    super(`Article not found: ${id}`);
    this.name = "ArticleNotFoundError";
  }
}

export class WithdrawError extends Error {
  readonly code: string;
  readonly httpStatus?: number | undefined;

  constructor(code: string, message: string, httpStatus?: number | undefined) {
    super(message);
    this.name = "WithdrawError";
    this.code = code;
    this.httpStatus = httpStatus;
  }
}

export interface NewsPipelineOptions {
  config: AppConfig;
  glossary: readonly GlossaryTerm[];
  translator: Translator;
  stateStore: StateStore;
  newsClient: NewsInternalClient;
  fetch: FetchLike;
  logger?: Logger | undefined;
  now?: (() => Date) | undefined;
  sitePolicy?: SitePolicy | undefined;
}

export interface RunSyncOptions {
  dryRun?: boolean | undefined;
  maxArticles?: number | undefined;
  maxPages?: number | undefined;
}

export interface PipelineStatus {
  running: boolean;
  counts: StateCounts;
  runs: PipelineState["runs"];
  articles: ArticleState[];
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

function feedArticleFromState(state: ArticleState, id: string): FeedArticle {
  const article: FeedArticle = {
    id,
    title: state.source_title ?? id,
    description: state.source_summary ?? "",
    author: state.author ?? "",
    url: state.source_url,
    image: state.image_url,
    sourcePublishedAt: state.source_published_at,
  };
  if (state.source_published_at !== undefined) {
    const parsed = Date.parse(state.source_published_at);
    if (Number.isFinite(parsed)) article.time = Math.floor(parsed / 1000);
  }
  return article;
}

function recordFailure(
  state: PipelineState,
  article: FeedArticle,
  sourceHash: string,
  errorCode: string,
  message: string,
  nowIso: string,
  existing: ArticleState | undefined,
): ArticleState {
  const sameFailedHash =
    existing !== undefined && existing.status === "failed" && existing.source_hash === sourceHash;
  const attempts = sameFailedHash ? existing.attempts + 1 : 1;
  const entry: ArticleState = {
    id: article.id,
    source_hash: sourceHash,
    status: "failed",
    source_url: article.url,
    source_title: article.title,
    source_summary: article.description,
    author: article.author,
    image_url: article.image,
    source_published_at: article.sourcePublishedAt,
    error_code: errorCode,
    last_error: message,
    attempts,
    last_attempt_at: nowIso,
  };
  if (existing?.published_hash !== undefined) entry.published_hash = existing.published_hash;
  if (existing?.revision !== undefined) entry.revision = existing.revision;
  if (existing?.published_at !== undefined) entry.published_at = existing.published_at;
  if (existing?.translated_at !== undefined) entry.translated_at = existing.translated_at;
  state.articles[article.id] = entry;
  return entry;
}

function publishedSuccessState(
  article: FeedArticle,
  sourceHash: string,
  revision: number,
  publishedAt: string,
  translatedAt: string,
  nowIso: string,
): ArticleState {
  return {
    id: article.id,
    source_hash: sourceHash,
    published_hash: sourceHash,
    status: "published",
    source_url: article.url,
    source_title: article.title,
    source_summary: article.description,
    author: article.author,
    image_url: article.image,
    source_published_at: article.sourcePublishedAt,
    revision,
    published_at: publishedAt,
    translated_at: translatedAt,
    attempts: 0,
    last_attempt_at: nowIso,
  };
}

function emptyCounters(): RunMetrics {
  return {
    run_at: "",
    fetched: 0,
    new: 0,
    updated: 0,
    unchanged: 0,
    failed: 0,
    skipped_budget: 0,
    tokens_used: 0,
  };
}

/**
 * Orchestrates sync, retranslation and withdrawal. All state-mutating
 * operations are serialized: a concurrent call fails with
 * {@link SyncInProgressError} (HTTP 409 `sync_in_progress`).
 */
export class NewsPipeline {
  readonly config: AppConfig;
  readonly glossary: readonly GlossaryTerm[];
  readonly translator: Translator;
  readonly stateStore: StateStore;
  readonly newsClient: NewsInternalClient;
  readonly fetch: FetchLike;
  readonly sitePolicy: SitePolicy;
  readonly #logger: Logger | undefined;
  readonly #now: () => Date;
  #busy = false;

  constructor(options: NewsPipelineOptions) {
    this.config = options.config;
    this.glossary = options.glossary;
    this.translator = options.translator;
    this.stateStore = options.stateStore;
    this.newsClient = options.newsClient;
    this.fetch = options.fetch;
    this.#logger = options.logger;
    this.#now = options.now ?? (() => new Date());
    this.sitePolicy =
      options.sitePolicy ??
      createSitePolicy(options.config.newsSiteBase, options.config.newsSourceUrl);
  }

  isRunning(): boolean {
    return this.#busy;
  }

  async #withLock<T>(operation: () => Promise<T>): Promise<T> {
    if (this.#busy) throw new SyncInProgressError();
    this.#busy = true;
    try {
      return await operation();
    } finally {
      this.#busy = false;
    }
  }

  async checkReady(): Promise<boolean> {
    try {
      await this.stateStore.load();
      return true;
    } catch {
      return false;
    }
  }

  async getStatus(): Promise<PipelineStatus> {
    const state = await this.stateStore.load();
    return {
      running: this.#busy,
      counts: countArticleStatuses(state),
      runs: state.runs,
      articles: Object.values(state.articles),
    };
  }

  async runSync(options: RunSyncOptions = {}): Promise<RunSummary> {
    return this.#withLock(() => this.#runSyncLocked(options));
  }

  async #runSyncLocked(options: RunSyncOptions): Promise<RunSummary> {
    const config = this.config;
    const dryRun = options.dryRun === true;
    const maxArticles = Math.max(1, Math.floor(options.maxArticles ?? config.maxArticlesPerRun));
    const maxPages = Math.max(1, Math.floor(options.maxPages ?? config.maxPagesPerRun));
    const state = await this.stateStore.load();
    const runAt = this.#now().toISOString();
    const counters = emptyCounters();
    counters.run_at = runAt;
    const items: RunItem[] = [];

    const feed = await fetchFeedArticles(config.newsSourceUrl, maxPages, {
      fetch: this.fetch,
      timeoutMs: config.fetchTimeoutMs,
      policy: this.sitePolicy,
    });
    counters.fetched = feed.articles.length;
    let processed = 0;

    for (const article of feed.articles) {
      const existing = state.articles[article.id];
      if (existing?.status === "withdrawn") {
        items.push({ id: article.id, action: "skipped", error_code: "withdrawn" });
        continue;
      }
      if (processed >= maxArticles) {
        counters.skipped_budget += 1;
        items.push({ id: article.id, action: "skipped", error_code: "max_articles_exceeded" });
        continue;
      }
      if (config.maxTokensPerRun > 0 && counters.tokens_used >= config.maxTokensPerRun) {
        counters.skipped_budget += 1;
        items.push({ id: article.id, action: "skipped", error_code: "budget_exceeded" });
        continue;
      }

      const nowIso = this.#now().toISOString();
      const metaHash = computeSourceHash({
        bodyHtml: "",
        title: article.title,
        summary: article.description,
        sourcePublishedAt: article.sourcePublishedAt,
      });
      if (
        existing !== undefined &&
        existing.status === "failed" &&
        existing.error_code === "extraction_failed" &&
        existing.source_hash === metaHash &&
        existing.attempts >= MAX_ARTICLE_ATTEMPTS
      ) {
        items.push({ id: article.id, action: "skipped", error_code: "retry_limit_exhausted" });
        continue;
      }
      let extracted;
      try {
        const html = await fetchArticlePage(article.url, {
          fetch: this.fetch,
          timeoutMs: config.fetchTimeoutMs,
          policy: this.sitePolicy,
        });
        extracted = extractArticle(html, article.url);
      } catch (error) {
        const code = "extraction_failed";
        const message = errorMessage(error);
        if (dryRun) {
          counters.failed += 1;
          items.push({ id: article.id, action: "failed", error_code: code });
          this.#logger?.warn("article_extraction_failed", {
            id: article.id,
            error_code: code,
            error_message: message,
            dry_run: true,
          });
          continue;
        }
        recordFailure(state, article, metaHash, code, message, nowIso, existing);
        await this.stateStore.save(state);
        counters.failed += 1;
        items.push({ id: article.id, action: "failed", error_code: code });
        this.#logger?.warn("article_failed", {
          id: article.id,
          error_code: code,
          error_message: message,
        });
        continue;
      }

      const sourceHash = computeSourceHash({
        bodyHtml: extracted.html,
        title: article.title,
        summary: article.description,
        sourcePublishedAt: article.sourcePublishedAt,
      });
      const publishedHash =
        existing?.published_hash ??
        (existing?.status === "published" ? existing.source_hash : undefined);
      if (existing !== undefined && publishedHash === sourceHash) {
        counters.unchanged += 1;
        items.push({ id: article.id, action: "unchanged" });
        continue;
      }
      if (
        existing !== undefined &&
        existing.status === "failed" &&
        existing.source_hash === sourceHash &&
        existing.attempts >= MAX_ARTICLE_ATTEMPTS
      ) {
        items.push({ id: article.id, action: "skipped", error_code: "retry_limit_exhausted" });
        continue;
      }

      processed += 1;
      if (dryRun) {
        const wouldUpdate = existing?.published_hash !== undefined;
        if (wouldUpdate) counters.updated += 1;
        else counters.new += 1;
        items.push({ id: article.id, action: "skipped", error_code: "dry_run" });
        continue;
      }

      const remainingBudget =
        config.maxTokensPerRun > 0
          ? Math.max(0, config.maxTokensPerRun - counters.tokens_used)
          : undefined;
      const translated = await translateArticle(
        {
          title: article.title,
          summary: article.description,
          url: article.url,
          extracted,
        },
        {
          translator: this.translator,
          glossary: this.glossary,
          promptVersion: config.translatorPromptVersion,
          provider: config.translator,
          modelFallback: config.translatorModel ?? "mock-translator-v1",
          maxTokens: remainingBudget,
          now: this.#now,
        },
      );
      counters.tokens_used += translated.tokensUsed;
      if (!translated.ok) {
        recordFailure(
          state,
          article,
          sourceHash,
          translated.errorCode,
          translated.errorMessage,
          nowIso,
          existing,
        );
        await this.stateStore.save(state);
        counters.failed += 1;
        items.push({ id: article.id, action: "failed", error_code: translated.errorCode });
        this.#logger?.warn("article_failed", {
          id: article.id,
          error_code: translated.errorCode,
          error_message: translated.errorMessage,
        });
        continue;
      }

      const hadPublishedHash =
        existing?.published_hash !== undefined ||
        (existing?.status === "published" && existing.source_hash !== sourceHash);
      const changeKind: ChangeKind = hadPublishedHash ? "updated" : "published";
      const publishedAt = this.#now().toISOString();
      const payload: PublishArticle = {
        id: article.id,
        lang: config.targetLang,
        source_url: article.url,
        source_title: article.title,
        author: article.author,
        source_published_at: article.sourcePublishedAt ?? publishedAt,
        source_hash: sourceHash,
        title: translated.title,
        summary: translated.summary,
        body_html: translated.bodyHtml,
        disclosure: DISCLOSURE_ZH_CN,
        translation: translated.translation,
        published_at: publishedAt,
      };
      if (article.image !== undefined) payload.image_url = article.image;
      const outcome = await this.newsClient.publish(payload, changeKind);
      if (!outcome.ok) {
        recordFailure(
          state,
          article,
          sourceHash,
          outcome.errorCode,
          outcome.message,
          nowIso,
          existing,
        );
        await this.stateStore.save(state);
        counters.failed += 1;
        items.push({ id: article.id, action: "failed", error_code: outcome.errorCode });
        this.#logger?.warn("article_failed", {
          id: article.id,
          error_code: outcome.errorCode,
          error_message: outcome.message,
        });
        continue;
      }
      state.articles[article.id] = publishedSuccessState(
        article,
        sourceHash,
        outcome.revision,
        publishedAt,
        translated.translation.translated_at,
        this.#now().toISOString(),
      );
      await this.stateStore.save(state);
      if (changeKind === "updated") counters.updated += 1;
      else counters.new += 1;
      items.push({ id: article.id, action: changeKind });
    }

    if (dryRun) {
      const summary: RunSummary = { ...counters, items };
      this.#logger?.info("sync_dry_run", {
        run_at: runAt,
        fetched: counters.fetched,
        new: counters.new,
        updated: counters.updated,
        unchanged: counters.unchanged,
        failed: counters.failed,
        skipped_budget: counters.skipped_budget,
      });
      return summary;
    }

    appendRun(state, counters);
    await this.stateStore.save(state);
    const summary: RunSummary = { ...counters, items };
    this.#logger?.info("sync_completed", {
      run_at: runAt,
      fetched: counters.fetched,
      new: counters.new,
      updated: counters.updated,
      unchanged: counters.unchanged,
      failed: counters.failed,
      skipped_budget: counters.skipped_budget,
      tokens_used: counters.tokens_used,
    });
    return summary;
  }

  async retranslate(id: string): Promise<RunSummary> {
    return this.#withLock(() => this.#retranslateLocked(id));
  }

  async #resolveArticleForRetranslate(
    id: string,
    existing: ArticleState | undefined,
  ): Promise<FeedArticle | undefined> {
    try {
      const feed = await fetchFeedArticles(
        this.config.newsSourceUrl,
        Math.max(1, this.config.maxPagesPerRun),
        {
          fetch: this.fetch,
          timeoutMs: this.config.fetchTimeoutMs,
          policy: this.sitePolicy,
        },
      );
      const found = feed.articles.find((article) => article.id === id);
      if (found !== undefined) return found;
    } catch (error) {
      if (existing?.source_url === undefined || existing.source_url === "") throw error;
    }
    if (existing !== undefined && existing.source_url !== "") {
      return feedArticleFromState(existing, id);
    }
    return undefined;
  }

  async #retranslateLocked(id: string): Promise<RunSummary> {
    const config = this.config;
    const state = await this.stateStore.load();
    const existing = state.articles[id];
    const article = await this.#resolveArticleForRetranslate(id, existing);
    if (article === undefined) throw new ArticleNotFoundError(id);
    const runAt = this.#now().toISOString();
    const counters = emptyCounters();
    counters.run_at = runAt;
    counters.fetched = 1;
    const items: RunItem[] = [];
    const nowIso = this.#now().toISOString();

    const finish = async (): Promise<RunSummary> => {
      appendRun(state, counters);
      await this.stateStore.save(state);
      const summary: RunSummary = { ...counters, items };
      this.#logger?.info("retranslate_completed", {
        id,
        run_at: runAt,
        failed: counters.failed,
        tokens_used: counters.tokens_used,
      });
      return summary;
    };

    let extracted;
    try {
      const html = await fetchArticlePage(article.url, {
        fetch: this.fetch,
        timeoutMs: config.fetchTimeoutMs,
        policy: this.sitePolicy,
      });
      extracted = extractArticle(html, article.url);
    } catch (error) {
      const message = errorMessage(error);
      const metaHash = computeSourceHash({
        bodyHtml: "",
        title: article.title,
        summary: article.description,
        sourcePublishedAt: article.sourcePublishedAt,
      });
      recordFailure(state, article, metaHash, "extraction_failed", message, nowIso, existing);
      counters.failed += 1;
      items.push({ id, action: "failed", error_code: "extraction_failed" });
      return finish();
    }

    const sourceHash = computeSourceHash({
      bodyHtml: extracted.html,
      title: article.title,
      summary: article.description,
      sourcePublishedAt: article.sourcePublishedAt,
    });
    const translated = await translateArticle(
      { title: article.title, summary: article.description, url: article.url, extracted },
      {
        translator: this.translator,
        glossary: this.glossary,
        promptVersion: config.translatorPromptVersion,
        provider: config.translator,
        modelFallback: config.translatorModel ?? "mock-translator-v1",
        maxTokens: config.maxTokensPerRun > 0 ? config.maxTokensPerRun : undefined,
        now: this.#now,
      },
    );
    counters.tokens_used += translated.tokensUsed;
    if (!translated.ok) {
      recordFailure(
        state,
        article,
        sourceHash,
        translated.errorCode,
        translated.errorMessage,
        nowIso,
        existing,
      );
      counters.failed += 1;
      items.push({ id, action: "failed", error_code: translated.errorCode });
      return finish();
    }

    const changeKind: ChangeKind = existing?.published_hash !== undefined ? "updated" : "published";
    const publishedAt = this.#now().toISOString();
    const payload: PublishArticle = {
      id: article.id,
      lang: config.targetLang,
      source_url: article.url,
      source_title: article.title,
      author: article.author,
      source_published_at: article.sourcePublishedAt ?? publishedAt,
      source_hash: sourceHash,
      title: translated.title,
      summary: translated.summary,
      body_html: translated.bodyHtml,
      disclosure: DISCLOSURE_ZH_CN,
      translation: translated.translation,
      published_at: publishedAt,
    };
    if (article.image !== undefined) payload.image_url = article.image;
    const outcome = await this.newsClient.publish(payload, changeKind);
    if (!outcome.ok) {
      recordFailure(
        state,
        article,
        sourceHash,
        outcome.errorCode,
        outcome.message,
        nowIso,
        existing,
      );
      counters.failed += 1;
      items.push({ id, action: "failed", error_code: outcome.errorCode });
      return finish();
    }
    state.articles[article.id] = publishedSuccessState(
      article,
      sourceHash,
      outcome.revision,
      publishedAt,
      translated.translation.translated_at,
      this.#now().toISOString(),
    );
    if (changeKind === "updated") counters.updated += 1;
    else counters.new += 1;
    items.push({ id: article.id, action: changeKind });
    return finish();
  }

  async withdraw(
    id: string,
    lang?: string | undefined,
  ): Promise<{ id: string; status: "withdrawn"; lang: string; upstream: unknown }> {
    return this.#withLock(async () => {
      const targetLang = lang ?? this.config.targetLang;
      const outcome = await this.newsClient.withdraw(id, targetLang);
      if (!outcome.ok) {
        if (outcome.notFound) throw new ArticleNotFoundError(id);
        throw new WithdrawError("withdraw_failed", outcome.message, outcome.httpStatus);
      }
      const state = await this.stateStore.load();
      const nowIso = this.#now().toISOString();
      const existing = state.articles[id];
      if (existing !== undefined) {
        existing.status = "withdrawn";
        existing.last_attempt_at = nowIso;
        existing.error_code = undefined;
        existing.last_error = undefined;
      } else {
        state.articles[id] = {
          id,
          source_hash: "",
          status: "withdrawn",
          source_url: "",
          attempts: 0,
          last_attempt_at: nowIso,
        };
      }
      await this.stateStore.save(state);
      this.#logger?.info("article_withdrawn", { id, lang: targetLang });
      return { id, status: "withdrawn", lang: targetLang, upstream: outcome.body };
    });
  }
}

export { UpstreamError } from "./upstream.ts";
