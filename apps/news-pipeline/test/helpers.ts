// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { createLogger, type Logger, type ServiceInstance } from "@axl-cloud/service-kit";
import { createApp } from "../src/app.ts";
import { loadConfig, type AppConfig } from "../src/config.ts";
import { loadGlossary } from "../src/glossary.ts";
import { NewsPipeline } from "../src/pipeline.ts";
import { NewsInternalClient, type PublishRequest } from "../src/publisher.ts";
import { MemoryStateStore, type StateStore } from "../src/state.ts";
import { MockTranslator } from "../src/translator.ts";
import { createSitePolicy } from "../src/upstream.ts";
import type { FetchLike, Translator } from "../src/types.ts";

export const NEWS_TOKEN = "pipeline-test-token";
export const NEWS_INTERNAL_URL = "http://news.internal.test";
export const FEED_URL =
  "https://feed.test/api/v1.0/en-us/search?pageSize=24&sortType=Recent&category=News&newsOnly=true&geography=USA";
export const ARTICLE_BASE = "https://www.minecraft.net/en-us/article/";
export const DEFAULT_PUBLISHED_UNIX = 1_767_225_600; // 2026-01-01T00:00:00.000Z
export const DEFAULT_PUBLISHED_ISO = "2026-01-01T00:00:00.000Z";
export const TEST_ARTICLE_SLUG = "cave-and-cliffs-update";
export const TEST_ARTICLE_ID = "minecraft-news-cave-and-cliffs-update";
export const TEST_ARTICLE_URL = `${ARTICLE_BASE}${TEST_ARTICLE_SLUG}`;

export function silentLogger(): Logger {
  return createLogger({
    service: "news-pipeline-test",
    level: "error",
    write: () => {},
  });
}

export interface TestClock {
  now(): Date;
  advance(milliseconds: number): void;
  set(iso: string): void;
  iso(): string;
}

export function createTestClock(initialIso = "2026-12-31T12:00:00.000Z"): TestClock {
  let current = Date.parse(initialIso);
  return {
    now: () => new Date(current),
    advance: (milliseconds: number) => {
      current += milliseconds;
    },
    set: (iso: string) => {
      current = Date.parse(iso);
    },
    iso: () => new Date(current).toISOString(),
  };
}

export function jsonResponse(
  body: unknown,
  status = 200,
  headers: Record<string, string> = {},
): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json", ...headers },
  });
}

export function makeRawEntry(
  slug: string,
  overrides: Record<string, unknown> = {},
): Record<string, unknown> {
  return {
    title: "Cave and Cliffs Update",
    description: "Explore new caves, mountains and mobs in the latest Minecraft update.",
    author: "Minecraft Team",
    url: `https://www.minecraft.net/en-us/article/${slug}`,
    image: "https://www.minecraft.net/content/dam/news/hero.jpg",
    time: DEFAULT_PUBLISHED_UNIX,
    ...overrides,
  };
}

export function makeFeedResponse(
  entries: unknown[],
  options: { page?: number; numFound?: number } = {},
): Record<string, unknown> {
  return {
    result: {
      results: entries,
      page: options.page ?? 1,
      numFound: options.numFound ?? entries.length,
    },
  };
}

export interface ArticleHtmlOptions {
  paragraphs?: string[];
  mediaHtml?: string;
  extraTextHtml?: string;
  beforeSectionHtml?: string;
  includeSection?: boolean;
  headHtml?: string;
}

export const DEFAULT_PARAGRAPHS: string[] = [
  "Minecraft Live returns with a look at the Overworld, the Nether and the Ender Dragon.",
  'Read the <a href="/en-us/article/community-roundup">community roundup</a> and visit <a href="https://www.minecraft.net/en-us/article/other-story" onclick="alert(1)">the official hub</a> for more news about Creepers, villagers and redstone builds.',
  "<strong>Builders</strong> can try the <em>new blocks</em> today with friends.",
];

/** Builds an article page mirroring the Minecraft news HTML structure. */
export function makeArticleHtml(options: ArticleHtmlOptions = {}): string {
  const paragraphs = options.paragraphs ?? DEFAULT_PARAGRAPHS;
  const paragraphHtml = paragraphs.map((text) => `<p>${text}</p>`).join("\n");
  const media =
    options.mediaHtml ??
    '<img src="/content/dam/news/hero.jpg" alt="Hero" onerror="evil()"><a href="https://www.minecraft.net/en-us/article/gallery">Gallery</a>';
  const extraText =
    options.extraTextHtml ??
    "<pre><code>give @s diamond 64</code></pre>\n<ul><li>New biome</li><li>New mob</li></ul>";
  const beforeSection = options.beforeSectionHtml ?? "";
  const section =
    options.includeSection === false
      ? `<div class="story-body">${paragraphHtml}\n${extraText}</div>`
      : `<div class="article-section"><div class="article-media">${media}<script>window.evil = 1;</script></div><div class="article-text">${paragraphHtml}\n${extraText}</div></div>`;
  const head =
    options.headHtml ??
    "<style>.hidden { display: none; }</style><script>window.headScript = true;</script>";
  return `<!DOCTYPE html>
<html lang="en-us">
<head><title>Minecraft News</title>${head}</head>
<body>
<header><nav><a href="/en-us">Home</a></nav></header>
<main><article>${beforeSection}${section}</article></main>
<footer><p>Copyright Mojang Studios</p></footer>
<script>window.footerScript = true;</script>
</body>
</html>`;
}

export type PublishHandler = (
  request: PublishRequest,
  callIndex: number,
) => Response | Promise<Response>;
export type WithdrawHandler = (id: string, lang: string) => Response | Promise<Response>;

export interface RecordedWithdraw {
  id: string;
  lang: string;
  auth: string | null;
  body: unknown;
}

/**
 * In-memory fake of both upstreams: the Minecraft feed/article pages and the
 * news service internal API. Inject `fake.fetch` wherever a fetch is expected.
 */
export class FakeEnvironment {
  readonly feedPages = new Map<number, unknown>();
  readonly articles = new Map<string, string>();
  readonly articleErrors = new Map<string, Response | Error>();
  readonly publishRequests: PublishRequest[] = [];
  readonly publishAuthHeaders: Array<string | null> = [];
  readonly publishAttempts = new Map<string, number>();
  readonly revisions = new Map<string, number>();
  readonly withdrawRequests: RecordedWithdraw[] = [];
  readonly calls: Array<{ url: string; method: string; headers: Record<string, string> }> = [];
  feedError: Response | Error | undefined;
  publishHandler: PublishHandler | undefined;
  withdrawHandler: WithdrawHandler | undefined;
  readonly fetch: FetchLike;

  constructor() {
    this.fetch = (input, init) => this.handle(String(input), init);
  }

  setFeedPage(page: number, payload: unknown): void {
    this.feedPages.set(page, payload);
  }

  setFeed(entries: unknown[], options: { page?: number; numFound?: number } = {}): void {
    const page = options.page ?? 1;
    const payloadOptions: { page: number; numFound?: number } = { page };
    if (options.numFound !== undefined) payloadOptions.numFound = options.numFound;
    this.feedPages.set(page, makeFeedResponse(entries, payloadOptions));
  }

  setSimpleFeed(slugs: string[], options: { numFound?: number } = {}): void {
    this.setFeed(
      slugs.map((slug) => makeRawEntry(slug)),
      options,
    );
  }

  setArticle(url: string, html: string): void {
    this.articles.set(url, html);
  }

  setArticleError(url: string, value: Response | Error): void {
    this.articleErrors.set(url, value);
  }

  feedCalls(): string[] {
    return this.calls
      .filter((call) => call.url.startsWith("https://feed.test/"))
      .map((call) => call.url);
  }

  articleCalls(): string[] {
    return this.calls.filter((call) => call.url.startsWith(ARTICLE_BASE)).map((call) => call.url);
  }

  private async handle(rawUrl: string, init?: RequestInit): Promise<Response> {
    const method = (init?.method ?? "GET").toUpperCase();
    const headers = new Headers(init?.headers);
    const headerRecord: Record<string, string> = {};
    headers.forEach((value, key) => {
      headerRecord[key] = value;
    });
    this.calls.push({ url: rawUrl, method, headers: headerRecord });
    const url = new URL(rawUrl);

    if (rawUrl.startsWith(NEWS_INTERNAL_URL)) {
      if (url.pathname === "/internal/articles/publish" && method === "POST") {
        this.publishAuthHeaders.push(headers.get("authorization"));
        const request = JSON.parse(String(init?.body ?? "{}")) as PublishRequest;
        const callIndex = (this.publishAttempts.get(request.article.id) ?? 0) + 1;
        this.publishAttempts.set(request.article.id, callIndex);
        this.publishRequests.push(request);
        if (this.publishHandler !== undefined) {
          return await this.publishHandler(request, callIndex);
        }
        const revision = (this.revisions.get(request.article.id) ?? 0) + 1;
        this.revisions.set(request.article.id, revision);
        return jsonResponse({
          id: request.article.id,
          lang: request.article.lang,
          revision,
          status: "published",
          changed: true,
        });
      }
      const withdrawMatch = /^\/internal\/articles\/([^/]+)\/withdraw$/.exec(url.pathname);
      if (withdrawMatch !== null && method === "POST") {
        const id = decodeURIComponent(withdrawMatch[1] ?? "");
        let body: unknown = undefined;
        try {
          body = JSON.parse(String(init?.body ?? "null"));
        } catch {
          body = undefined;
        }
        let lang = "";
        if (typeof body === "object" && body !== null) {
          const value = (body as Record<string, unknown>)["lang"];
          if (typeof value === "string") lang = value;
        }
        this.withdrawRequests.push({ id, lang, auth: headers.get("authorization"), body });
        if (this.withdrawHandler !== undefined) {
          return await this.withdrawHandler(id, lang);
        }
        return jsonResponse({ id, status: "withdrawn" });
      }
      return jsonResponse({ error: { code: "not_found", message: "Not found" } }, 404);
    }

    if (url.hostname === "feed.test") {
      if (this.feedError !== undefined) {
        if (this.feedError instanceof Error) throw this.feedError;
        return this.feedError.clone();
      }
      const page = Number(url.searchParams.get("page") ?? "1");
      const payload = this.feedPages.get(page) ?? {
        result: { results: [], page, numFound: 0 },
      };
      return jsonResponse(payload);
    }

    if (url.hostname === "www.minecraft.net" && url.pathname.startsWith("/en-us/article/")) {
      const canonical = `${url.origin}${url.pathname}`;
      const errorEntry = this.articleErrors.get(canonical);
      if (errorEntry !== undefined) {
        if (errorEntry instanceof Error) throw errorEntry;
        return errorEntry.clone();
      }
      const html = this.articles.get(canonical);
      if (html === undefined) return new Response("not found", { status: 404 });
      return new Response(html, {
        status: 200,
        headers: { "content-type": "text/html; charset=utf-8" },
      });
    }

    throw new Error(`FakeEnvironment: unexpected request ${method} ${rawUrl}`);
  }
}

export function testEnv(
  overrides: Record<string, string | undefined> = {},
): Record<string, string | undefined> {
  return {
    NEWS_STATE_PATH: "",
    NEWS_TRANSLATOR: "mock",
    INTERNAL_SERVICE_TOKEN: NEWS_TOKEN,
    NEWS_INTERNAL_URL,
    NEWS_SOURCE_URL: FEED_URL,
    NEWS_FETCH_TIMEOUT: "1s",
    NEWS_UPSTREAM_TIMEOUT: "1s",
    NEWS_SYNC_INTERVAL: "0",
    ...overrides,
  };
}

export interface TestPipelineOptions {
  envOverrides?: Record<string, string | undefined>;
  translator?: Translator;
  stateStore?: StateStore;
  clock?: TestClock;
  retryDelayMs?: number;
}

export function testPipeline(fake: FakeEnvironment, options: TestPipelineOptions = {}) {
  const config: AppConfig = loadConfig(testEnv(options.envOverrides));
  const clock = options.clock ?? createTestClock();
  const stateStore = options.stateStore ?? new MemoryStateStore();
  const translator = options.translator ?? new MockTranslator();
  const logger = silentLogger();
  const newsClient = new NewsInternalClient({
    baseUrl: config.newsInternalUrl,
    token: config.internalServiceToken,
    timeoutMs: config.upstreamTimeoutMs,
    fetch: fake.fetch,
    retryDelayMs: options.retryDelayMs ?? 0,
  });
  const pipeline = new NewsPipeline({
    config,
    glossary: loadGlossary().terms,
    translator,
    stateStore,
    newsClient,
    fetch: fake.fetch,
    logger,
    now: () => clock.now(),
    sitePolicy: createSitePolicy(config.newsSiteBase, config.newsSourceUrl),
  });
  return { pipeline, config, stateStore, translator, clock, newsClient, logger };
}

export function testApp(
  pipeline: NewsPipeline,
  config: AppConfig,
  clock?: TestClock,
): ServiceInstance {
  const activeClock = clock ?? createTestClock();
  return createApp({
    pipeline,
    config,
    logger: silentLogger(),
    now: () => activeClock.now(),
    openapi: { enabled: false },
  });
}

export interface JsonResult {
  response: Response;
  body: Record<string, unknown>;
  text: string;
}

export async function requestJson(
  app: ServiceInstance,
  path: string,
  init: RequestInit = {},
): Promise<JsonResult> {
  const response = await app.handle(new Request(`http://localhost${path}`, init));
  const text = await response.text();
  let body: Record<string, unknown> = {};
  if (text.trim() !== "") {
    try {
      const parsed: unknown = JSON.parse(text);
      if (typeof parsed === "object" && parsed !== null && !Array.isArray(parsed)) {
        body = parsed as Record<string, unknown>;
      } else {
        body = { value: parsed };
      }
    } catch {
      body = {};
    }
  }
  return { response, body, text };
}

export function authHeaders(
  token: string = NEWS_TOKEN,
  extra: Record<string, string> = {},
): Record<string, string> {
  return { Authorization: `Bearer ${token}`, ...extra };
}

export function createGatedTranslator(inner: Translator = new MockTranslator()): {
  translator: Translator;
  started: Promise<void>;
  release: () => void;
} {
  let releaseGate: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    releaseGate = resolve;
  });
  let markStarted: () => void = () => {};
  const started = new Promise<void>((resolve) => {
    markStarted = resolve;
  });
  const translator: Translator = {
    async translate(request) {
      markStarted();
      await gate;
      return inner.translate(request);
    },
  };
  return { translator, started, release: releaseGate };
}

export function countingTranslator(inner: Translator = new MockTranslator()): {
  translator: Translator;
  calls: () => number;
} {
  let count = 0;
  const translator: Translator = {
    async translate(request) {
      count += 1;
      return inner.translate(request);
    },
  };
  return { translator, calls: () => count };
}
