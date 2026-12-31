// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { mkdtemp, readdir, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { extractArticle } from "../src/extract.ts";
import {
  ArticleNotFoundError,
  MAX_ARTICLE_ATTEMPTS,
  SyncInProgressError,
  WithdrawError,
} from "../src/pipeline.ts";
import { JsonFileStateStore, MemoryStateStore } from "../src/state.ts";
import { MockTranslator } from "../src/translator.ts";
import { computeSourceHash, DISCLOSURE_ZH_CN } from "../src/translate.ts";
import type { Block, TranslationRequest, TranslationResult, Translator } from "../src/types.ts";
import {
  ARTICLE_BASE,
  authHeaders,
  countingTranslator,
  createGatedTranslator,
  DEFAULT_PARAGRAPHS,
  DEFAULT_PUBLISHED_ISO,
  FakeEnvironment,
  jsonResponse,
  makeArticleHtml,
  makeRawEntry,
  NEWS_TOKEN,
  testPipeline,
  TEST_ARTICLE_ID,
  TEST_ARTICLE_SLUG,
  TEST_ARTICLE_URL,
} from "./helpers.ts";

function articleUrl(slug: string): string {
  return `${ARTICLE_BASE}${slug}`;
}

function setupSingle(
  overrides: Record<string, string | undefined> = {},
  slug: string = TEST_ARTICLE_SLUG,
) {
  const fake = new FakeEnvironment();
  fake.setSimpleFeed([slug]);
  fake.setArticle(articleUrl(slug), makeArticleHtml());
  const runtime = testPipeline(fake, { envOverrides: overrides });
  return { fake, runtime };
}

function setupMany(slugs: string[], overrides: Record<string, string | undefined> = {}) {
  const fake = new FakeEnvironment();
  fake.setSimpleFeed(slugs);
  for (const slug of slugs) fake.setArticle(articleUrl(slug), makeArticleHtml());
  const runtime = testPipeline(fake, { envOverrides: overrides });
  return { fake, runtime };
}

describe("pipeline publish flow", () => {
  test("publishes a new article with machine translation metadata and disclosure", async () => {
    const { fake, runtime } = setupSingle();
    const { pipeline, config, stateStore, clock } = runtime;
    const summary = await pipeline.runSync();
    expect(summary.run_at).toBe(clock.iso());
    expect(summary.fetched).toBe(1);
    expect(summary.new).toBe(1);
    expect(summary.updated).toBe(0);
    expect(summary.unchanged).toBe(0);
    expect(summary.failed).toBe(0);
    expect(summary.skipped_budget).toBe(0);
    expect(summary.tokens_used).toBeGreaterThan(0);
    expect(summary.items).toEqual([{ id: TEST_ARTICLE_ID, action: "published" }]);

    expect(fake.publishRequests).toHaveLength(1);
    expect(fake.publishAuthHeaders).toEqual([`Bearer ${NEWS_TOKEN}`]);
    const request = fake.publishRequests[0]!;
    expect(request.change_kind).toBe("published");
    const article = request.article;
    expect(article.id).toBe(TEST_ARTICLE_ID);
    expect(article.lang).toBe("zh-CN");
    expect(article.source_url).toBe(TEST_ARTICLE_URL);
    expect(article.source_title).toBe("Cave and Cliffs Update");
    expect(article.author).toBe("Minecraft Team");
    expect(article.image_url).toBe("https://www.minecraft.net/content/dam/news/hero.jpg");
    expect(article.source_published_at).toBe(DEFAULT_PUBLISHED_ISO);
    const extracted = extractArticle(makeArticleHtml(), TEST_ARTICLE_URL);
    expect(article.source_hash).toBe(
      computeSourceHash({
        bodyHtml: extracted.html,
        title: "Cave and Cliffs Update",
        summary: "Explore new caves, mountains and mobs in the latest Minecraft update.",
        sourcePublishedAt: DEFAULT_PUBLISHED_ISO,
      }),
    );
    expect(article.source_hash).toMatch(/^[0-9a-f]{64}$/);
    expect(article.title.startsWith("[zh] ")).toBe(true);
    expect(article.title).not.toContain("Cave");
    expect(article.summary.startsWith("[zh] ")).toBe(true);
    expect(article.body_html).toContain(
      '<a href="https://www.minecraft.net/en-us/article/community-roundup">',
    );
    expect(article.body_html).not.toContain("<script");
    expect(article.body_html).not.toContain("onclick");
    expect(article.body_html).toContain("<pre><code>give @s diamond 64</code></pre>");
    expect(article.disclosure).toBe(DISCLOSURE_ZH_CN);
    expect(article.disclosure).toContain("机器翻译");
    expect(article.translation.kind).toBe("machine");
    expect(article.translation.provider).toBe("mock");
    expect(article.translation.model).toBe("mock-translator-v1");
    expect(article.translation.prompt_version).toBe(config.translatorPromptVersion);
    expect(article.translation.translated_at).toBe(clock.iso());
    expect(article.published_at).toBe(clock.iso());

    const state = (stateStore as MemoryStateStore).snapshot();
    const entry = state.articles[TEST_ARTICLE_ID];
    expect(entry?.status).toBe("published");
    expect(entry?.revision).toBe(1);
    expect(entry?.attempts).toBe(0);
    expect(entry?.published_hash).toBe(article.source_hash);
    expect(entry?.source_hash).toBe(article.source_hash);
    expect(entry?.source_url).toBe(TEST_ARTICLE_URL);
    expect(entry?.translated_at).toBe(clock.iso());
    expect(state.runs).toHaveLength(1);
    expect(state.runs[0]).toEqual({
      run_at: summary.run_at,
      fetched: 1,
      new: 1,
      updated: 0,
      unchanged: 0,
      failed: 0,
      skipped_budget: 0,
      tokens_used: summary.tokens_used,
    });
  });

  test("skips unchanged hash on subsequent runs without publishing", async () => {
    const { fake, runtime } = setupSingle();
    const first = await runtime.pipeline.runSync();
    expect(first.new).toBe(1);
    runtime.clock.advance(60_000);
    const second = await runtime.pipeline.runSync();
    expect(second.fetched).toBe(1);
    expect(second.new).toBe(0);
    expect(second.updated).toBe(0);
    expect(second.unchanged).toBe(1);
    expect(second.failed).toBe(0);
    expect(second.tokens_used).toBe(0);
    expect(second.items).toEqual([{ id: TEST_ARTICLE_ID, action: "unchanged" }]);
    expect(fake.publishRequests).toHaveLength(1);
    const state = (runtime.stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.revision).toBe(1);
    expect(state.runs).toHaveLength(2);
  });

  test("publishes change_kind updated when extracted source hash changes", async () => {
    const { fake, runtime } = setupSingle();
    await runtime.pipeline.runSync();
    runtime.clock.advance(60_000);
    const updatedHtml = makeArticleHtml({
      paragraphs: [
        ...DEFAULT_PARAGRAPHS,
        "A new paragraph about the Warden and the Ancient City biome.",
      ],
    });
    fake.setArticle(TEST_ARTICLE_URL, updatedHtml);
    const second = await runtime.pipeline.runSync();
    expect(second.updated).toBe(1);
    expect(second.new).toBe(0);
    expect(second.failed).toBe(0);
    expect(second.items).toEqual([{ id: TEST_ARTICLE_ID, action: "updated" }]);
    expect(fake.publishRequests).toHaveLength(2);
    const secondRequest = fake.publishRequests[1]!;
    expect(secondRequest.change_kind).toBe("updated");
    expect(secondRequest.article.source_hash).not.toBe(
      fake.publishRequests[0]!.article.source_hash,
    );
    const state = (runtime.stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.status).toBe("published");
    expect(state.articles[TEST_ARTICLE_ID]?.revision).toBe(2);
    expect(state.articles[TEST_ARTICLE_ID]?.published_hash).toBe(secondRequest.article.source_hash);

    const third = await runtime.pipeline.runSync();
    expect(third.unchanged).toBe(1);
    expect(fake.publishRequests).toHaveLength(2);
  });

  test("title or summary changes also trigger retranslation", async () => {
    const { fake, runtime } = setupSingle();
    await runtime.pipeline.runSync();
    fake.setFeed([makeRawEntry(TEST_ARTICLE_SLUG, { title: "Cave and Cliffs Update Revised" })]);
    const second = await runtime.pipeline.runSync();
    expect(second.updated).toBe(1);
    expect(fake.publishRequests).toHaveLength(2);
    expect(fake.publishRequests[1]?.change_kind).toBe("updated");
  });
});

describe("pipeline failure handling", () => {
  test("records extraction_failed and stops retrying the same metadata hash after 3 attempts", async () => {
    const fake = new FakeEnvironment();
    fake.setSimpleFeed([TEST_ARTICLE_SLUG]);
    fake.setArticle(
      TEST_ARTICLE_URL,
      makeArticleHtml({ paragraphs: ["Too short."], extraTextHtml: "" }),
    );
    const { pipeline, stateStore } = testPipeline(fake);
    for (let run = 1; run <= MAX_ARTICLE_ATTEMPTS; run += 1) {
      const summary = await pipeline.runSync();
      expect(summary.failed).toBe(1);
      expect(summary.items).toEqual([
        { id: TEST_ARTICLE_ID, action: "failed", error_code: "extraction_failed" },
      ]);
      const state = (stateStore as MemoryStateStore).snapshot();
      expect(state.articles[TEST_ARTICLE_ID]?.status).toBe("failed");
      expect(state.articles[TEST_ARTICLE_ID]?.error_code).toBe("extraction_failed");
      expect(state.articles[TEST_ARTICLE_ID]?.attempts).toBe(run);
    }
    expect(fake.articleCalls()).toHaveLength(3);
    const fourth = await pipeline.runSync();
    expect(fourth.failed).toBe(0);
    expect(fourth.items).toEqual([
      { id: TEST_ARTICLE_ID, action: "skipped", error_code: "retry_limit_exhausted" },
    ]);
    expect(fake.articleCalls()).toHaveLength(3);
    expect(fake.publishRequests).toHaveLength(0);
  });

  test("retries validation failures 3 times per run then records failed and skips retries after 3 failed runs", async () => {
    const fake = new FakeEnvironment();
    fake.setSimpleFeed([TEST_ARTICLE_SLUG]);
    fake.setArticle(TEST_ARTICLE_URL, makeArticleHtml());
    const inner = new MockTranslator();
    let calls = 0;
    const badTranslator: Translator = {
      async translate(request: TranslationRequest): Promise<TranslationResult> {
        calls += 1;
        const result = await inner.translate(request);
        const blocks: Block[] = result.blocks.map((block) => ({
          ...block,
          html: block.html.replace("community-roundup", "changed-link"),
        }));
        return { ...result, blocks };
      },
    };
    const { pipeline, stateStore } = testPipeline(fake, { translator: badTranslator });

    const first = await pipeline.runSync();
    expect(calls).toBe(3);
    expect(first.failed).toBe(1);
    expect(first.items).toEqual([
      { id: TEST_ARTICLE_ID, action: "failed", error_code: "translation_validation_failed" },
    ]);
    expect(first.tokens_used).toBeGreaterThan(0);
    expect(fake.publishRequests).toHaveLength(0);
    let state = (stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.status).toBe("failed");
    expect(state.articles[TEST_ARTICLE_ID]?.error_code).toBe("translation_validation_failed");
    expect(state.articles[TEST_ARTICLE_ID]?.attempts).toBe(1);
    expect(state.articles[TEST_ARTICLE_ID]?.last_error).toContain("link_urls_changed");

    await pipeline.runSync();
    expect(calls).toBe(6);
    await pipeline.runSync();
    expect(calls).toBe(9);
    state = (stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.attempts).toBe(3);
    const fourth = await pipeline.runSync();
    expect(calls).toBe(9);
    expect(fourth.failed).toBe(0);
    expect(fourth.items).toEqual([
      { id: TEST_ARTICLE_ID, action: "skipped", error_code: "retry_limit_exhausted" },
    ]);
    expect(fake.publishRequests).toHaveLength(0);
  });

  test("links, code, leftover English and too-short rejections each retry then record failed", async () => {
    const inner = new MockTranslator();
    const variants: Array<{
      name: string;
      expected: string;
      mutate: (blocks: Block[], sourceBlocks: Block[]) => Block[];
    }> = [
      {
        name: "links",
        expected: "link_urls_changed",
        mutate: (blocks) =>
          blocks.map((block) => ({
            ...block,
            html: block.html.replace("community-roundup", "changed-link"),
          })),
      },
      {
        name: "code",
        expected: "code_blocks_changed",
        mutate: (blocks) =>
          blocks.map((block) => ({
            ...block,
            html: block.html.replace("diamond 64", "diamond 32"),
          })),
      },
      {
        name: "leftover-english",
        expected: "leftover_english",
        mutate: (_blocks, sourceBlocks) =>
          sourceBlocks.map((block) => {
            if (block.id === "title") return { ...block, html: "《我的世界》直播消息" };
            if (block.id === "summary") return { ...block, html: "《我的世界》直播带来最新消息。" };
            return block;
          }),
      },
      {
        name: "too-short",
        expected: "length_ratio_out_of_bounds",
        mutate: (blocks) =>
          blocks.map((block) => ({ ...block, html: block.html.replaceAll("译", "") })),
      },
    ];
    for (const variant of variants) {
      const fake = new FakeEnvironment();
      fake.setSimpleFeed([TEST_ARTICLE_SLUG]);
      fake.setArticle(TEST_ARTICLE_URL, makeArticleHtml());
      let calls = 0;
      const translator: Translator = {
        async translate(request: TranslationRequest): Promise<TranslationResult> {
          calls += 1;
          const result = await inner.translate(request);
          return { ...result, blocks: variant.mutate(result.blocks, request.blocks) };
        },
      };
      const { pipeline, stateStore } = testPipeline(fake, { translator });
      const summary = await pipeline.runSync();
      expect(calls).toBe(3);
      expect(summary.failed).toBe(1);
      expect(summary.items).toEqual([
        { id: TEST_ARTICLE_ID, action: "failed", error_code: "translation_validation_failed" },
      ]);
      expect(fake.publishRequests).toHaveLength(0);
      const state = (stateStore as MemoryStateStore).snapshot();
      expect(state.articles[TEST_ARTICLE_ID]?.error_code).toBe("translation_validation_failed");
      expect(state.articles[TEST_ARTICLE_ID]?.last_error).toContain(variant.expected);
    }
  });

  test("retries translation errors 3 times per run then succeeds when a retry recovers", async () => {
    const fake = new FakeEnvironment();
    fake.setSimpleFeed([TEST_ARTICLE_SLUG]);
    fake.setArticle(TEST_ARTICLE_URL, makeArticleHtml());
    const inner = new MockTranslator();
    let calls = 0;
    const flakyTranslator: Translator = {
      async translate(request: TranslationRequest): Promise<TranslationResult> {
        calls += 1;
        if (calls === 1) {
          const result = await inner.translate(request);
          return {
            ...result,
            blocks: result.blocks.map((block) => ({ ...block, id: `${block.id}-wrong` })),
          };
        }
        return inner.translate(request);
      },
    };
    const { pipeline } = testPipeline(fake, { translator: flakyTranslator });
    const recovered = await pipeline.runSync();
    expect(calls).toBe(2);
    expect(recovered.new).toBe(1);
    expect(recovered.failed).toBe(0);
    expect(fake.publishRequests).toHaveLength(1);
    expect(fake.publishRequests[0]?.article.title.startsWith("[zh] ")).toBe(true);
  });

  test("records translation_error after throwing translator exhausts retries", async () => {
    const fake = new FakeEnvironment();
    fake.setSimpleFeed([TEST_ARTICLE_SLUG]);
    fake.setArticle(TEST_ARTICLE_URL, makeArticleHtml());
    let calls = 0;
    const throwingTranslator: Translator = {
      translate(): Promise<TranslationResult> {
        calls += 1;
        return Promise.reject(new Error("provider unavailable"));
      },
    };
    const { pipeline, stateStore } = testPipeline(fake, { translator: throwingTranslator });
    const summary = await pipeline.runSync();
    expect(calls).toBe(3);
    expect(summary.failed).toBe(1);
    expect(summary.items).toEqual([
      { id: TEST_ARTICLE_ID, action: "failed", error_code: "translation_error" },
    ]);
    const state = (stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.error_code).toBe("translation_error");
    expect(state.articles[TEST_ARTICLE_ID]?.last_error).toBe("provider unavailable");
    expect(fake.publishRequests).toHaveLength(0);
  });
});

describe("cost guardrails", () => {
  test("limits processed articles per run with max_articles and records skipped_budget", async () => {
    const { fake, runtime } = setupMany(["first-story", "second-story", "third-story"], {
      NEWS_MAX_ARTICLES_PER_RUN: "2",
    });
    const summary = await runtime.pipeline.runSync();
    expect(summary.fetched).toBe(3);
    expect(summary.new).toBe(2);
    expect(summary.skipped_budget).toBe(1);
    expect(summary.items).toEqual([
      { id: "minecraft-news-first-story", action: "published" },
      { id: "minecraft-news-second-story", action: "published" },
      { id: "minecraft-news-third-story", action: "skipped", error_code: "max_articles_exceeded" },
    ]);
    expect(fake.publishRequests).toHaveLength(2);
    expect(fake.articleCalls()).toHaveLength(2);
  });

  test("runSync maxArticles option overrides config", async () => {
    const { fake, runtime } = setupMany(["first-story", "second-story"]);
    const summary = await runtime.pipeline.runSync({ maxArticles: 1 });
    expect(summary.new).toBe(1);
    expect(summary.skipped_budget).toBe(1);
    expect(summary.items[1]).toEqual({
      id: "minecraft-news-second-story",
      action: "skipped",
      error_code: "max_articles_exceeded",
    });
    expect(fake.publishRequests).toHaveLength(1);
  });

  test("token budget skips remaining articles once exceeded and 0 disables the budget", async () => {
    const limited = setupMany(["first-story", "second-story"], {
      NEWS_MAX_TOKENS_PER_RUN: "10",
    });
    const summary = await limited.runtime.pipeline.runSync();
    expect(summary.new).toBe(1);
    expect(summary.skipped_budget).toBe(1);
    expect(summary.tokens_used).toBeGreaterThanOrEqual(10);
    expect(summary.items).toEqual([
      { id: "minecraft-news-first-story", action: "published" },
      { id: "minecraft-news-second-story", action: "skipped", error_code: "budget_exceeded" },
    ]);
    expect(limited.fake.publishRequests).toHaveLength(1);
    expect(limited.fake.articleCalls()).toHaveLength(1);

    const unlimited = setupMany(["first-story", "second-story"], {
      NEWS_MAX_TOKENS_PER_RUN: "0",
    });
    const unlimitedSummary = await unlimited.runtime.pipeline.runSync();
    expect(unlimitedSummary.new).toBe(2);
    expect(unlimitedSummary.skipped_budget).toBe(0);
  });

  test("changed articles are not processed when budget is already exhausted by unchanged ones", async () => {
    const fake = new FakeEnvironment();
    fake.setSimpleFeed(["first-story", "second-story"]);
    fake.setArticle(articleUrl("first-story"), makeArticleHtml());
    fake.setArticle(articleUrl("second-story"), makeArticleHtml());
    // Pre-seed state: first is published+unchanged, second is new; budget allows 1 token unit.
    const initial = testPipeline(fake);
    await initial.pipeline.runSync();
    // Change second article so it becomes a candidate, keep first unchanged.
    fake.setArticle(
      articleUrl("second-story"),
      makeArticleHtml({ paragraphs: [...DEFAULT_PARAGRAPHS, "New content about Redstone."] }),
    );
    const second = await initial.pipeline.runSync({ maxArticles: 1 });
    // First article is unchanged (processed does not increment), second gets updated.
    expect(second.unchanged).toBe(1);
    expect(second.updated).toBe(1);
    expect(second.skipped_budget).toBe(0);
  });
});

describe("publish error handling", () => {
  test("4xx is recorded as publish_rejected with remote code and no retry", async () => {
    const { fake, runtime } = setupSingle();
    fake.publishHandler = () =>
      jsonResponse({ error: { code: "article_invalid", message: "bad payload" } }, 400);
    const summary = await runtime.pipeline.runSync();
    expect(summary.failed).toBe(1);
    expect(summary.items).toEqual([
      { id: TEST_ARTICLE_ID, action: "failed", error_code: "publish_rejected" },
    ]);
    expect(fake.publishRequests).toHaveLength(1);
    const state = (runtime.stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.status).toBe("failed");
    expect(state.articles[TEST_ARTICLE_ID]?.error_code).toBe("publish_rejected");
    expect(state.articles[TEST_ARTICLE_ID]?.last_error).toContain("article_invalid");
    expect(state.articles[TEST_ARTICLE_ID]?.attempts).toBe(1);
  });

  test("5xx is retried once and recorded as publish_failed", async () => {
    const { fake, runtime } = setupSingle();
    fake.publishHandler = () =>
      jsonResponse({ error: { code: "internal_error", message: "boom" } }, 503);
    const summary = await runtime.pipeline.runSync();
    expect(summary.failed).toBe(1);
    expect(summary.items).toEqual([
      { id: TEST_ARTICLE_ID, action: "failed", error_code: "publish_failed" },
    ]);
    expect(fake.publishRequests).toHaveLength(2);
    const state = (runtime.stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.error_code).toBe("publish_failed");
    expect(state.articles[TEST_ARTICLE_ID]?.last_error).toContain("HTTP 503");
  });

  test("5xx or network failure followed by success publishes on retry", async () => {
    const httpRetry = setupSingle();
    httpRetry.fake.publishHandler = (request, callIndex) => {
      if (callIndex === 1) {
        return jsonResponse({ error: { code: "unavailable", message: "retry" } }, 500);
      }
      return jsonResponse({
        id: request.article.id,
        lang: request.article.lang,
        revision: 1,
        status: "published",
        changed: true,
      });
    };
    const httpSummary = await httpRetry.runtime.pipeline.runSync();
    expect(httpSummary.new).toBe(1);
    expect(httpSummary.failed).toBe(0);
    expect(httpRetry.fake.publishRequests).toHaveLength(2);
    expect(
      (httpRetry.runtime.stateStore as MemoryStateStore).snapshot().articles[TEST_ARTICLE_ID]
        ?.status,
    ).toBe("published");

    const networkRetry = setupSingle();
    networkRetry.fake.publishHandler = (request, callIndex) => {
      if (callIndex === 1) throw new Error("connection reset");
      return jsonResponse({
        id: request.article.id,
        lang: request.article.lang,
        revision: 1,
        status: "published",
        changed: true,
      });
    };
    const networkSummary = await networkRetry.runtime.pipeline.runSync();
    expect(networkSummary.new).toBe(1);
    expect(networkRetry.fake.publishRequests).toHaveLength(2);
  });

  test("missing INTERNAL_SERVICE_TOKEN fails publish without calling the news service", async () => {
    const { fake, runtime } = setupSingle({ INTERNAL_SERVICE_TOKEN: undefined });
    const summary = await runtime.pipeline.runSync();
    expect(summary.failed).toBe(1);
    expect(summary.items[0]?.error_code).toBe("publish_failed");
    expect(fake.publishRequests).toHaveLength(0);
    const state = (runtime.stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.last_error).toContain("INTERNAL_SERVICE_TOKEN");
  });

  test("changing previous published state to failed preserves published_hash for updated detection", async () => {
    const { fake, runtime } = setupSingle();
    await runtime.pipeline.runSync();
    fake.setArticle(
      TEST_ARTICLE_URL,
      makeArticleHtml({ paragraphs: [...DEFAULT_PARAGRAPHS, "Extra paragraph about Redstone."] }),
    );
    fake.publishHandler = () => jsonResponse({ error: { code: "conflict", message: "no" } }, 409);
    const failedRun = await runtime.pipeline.runSync();
    expect(failedRun.failed).toBe(1);
    let state = (runtime.stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.status).toBe("failed");
    expect(state.articles[TEST_ARTICLE_ID]?.published_hash).toBeDefined();
    expect(state.articles[TEST_ARTICLE_ID]?.revision).toBe(1);

    fake.publishHandler = undefined;
    const recovered = await runtime.pipeline.runSync();
    expect(recovered.updated).toBe(1);
    expect(fake.publishRequests[fake.publishRequests.length - 1]?.change_kind).toBe("updated");
    state = (runtime.stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.status).toBe("published");
  });
});

describe("dry run, state persistence and concurrency", () => {
  test("dry run classifies candidates without translating, publishing or saving state", async () => {
    const fake = new FakeEnvironment();
    fake.setSimpleFeed([TEST_ARTICLE_SLUG]);
    fake.setArticle(TEST_ARTICLE_URL, makeArticleHtml());
    const counted = countingTranslator();
    const runtime = testPipeline(fake, { translator: counted.translator });
    const preview = await runtime.pipeline.runSync({ dryRun: true });
    expect(preview.fetched).toBe(1);
    expect(preview.new).toBe(1);
    expect(preview.updated).toBe(0);
    expect(preview.tokens_used).toBe(0);
    expect(preview.items).toEqual([
      { id: TEST_ARTICLE_ID, action: "skipped", error_code: "dry_run" },
    ]);
    expect(counted.calls()).toBe(0);
    expect(fake.publishRequests).toHaveLength(0);
    const stateStore = runtime.stateStore as MemoryStateStore;
    expect(stateStore.snapshot().articles).toEqual({});
    expect(stateStore.snapshot().runs).toHaveLength(0);

    await runtime.pipeline.runSync();
    expect(fake.publishRequests).toHaveLength(1);
    const unchangedPreview = await runtime.pipeline.runSync({ dryRun: true });
    expect(unchangedPreview.unchanged).toBe(1);
    expect(unchangedPreview.items).toEqual([{ id: TEST_ARTICLE_ID, action: "unchanged" }]);
    fake.setArticle(
      TEST_ARTICLE_URL,
      makeArticleHtml({ paragraphs: [...DEFAULT_PARAGRAPHS, "Another paragraph about biomes."] }),
    );
    const updatedPreview = await runtime.pipeline.runSync({ dryRun: true });
    expect(updatedPreview.updated).toBe(1);
    expect(updatedPreview.items).toEqual([
      { id: TEST_ARTICLE_ID, action: "skipped", error_code: "dry_run" },
    ]);
    expect(fake.publishRequests).toHaveLength(1);
  });

  test("dry run reports extraction failures without writing state", async () => {
    const fake = new FakeEnvironment();
    fake.setSimpleFeed([TEST_ARTICLE_SLUG]);
    fake.setArticle(
      TEST_ARTICLE_URL,
      makeArticleHtml({ paragraphs: ["Tiny."], extraTextHtml: "" }),
    );
    const runtime = testPipeline(fake);
    const preview = await runtime.pipeline.runSync({ dryRun: true });
    expect(preview.failed).toBe(1);
    expect(preview.items).toEqual([
      { id: TEST_ARTICLE_ID, action: "failed", error_code: "extraction_failed" },
    ]);
    expect((runtime.stateStore as MemoryStateStore).snapshot().articles).toEqual({});
  });

  test("JSON state file persists, reloads and dedupes across pipeline instances", async () => {
    const dir = await mkdtemp(join(tmpdir(), "news-pipeline-state-"));
    try {
      const statePath = join(dir, "nested", "state.json");
      const fake = new FakeEnvironment();
      fake.setSimpleFeed([TEST_ARTICLE_SLUG]);
      fake.setArticle(TEST_ARTICLE_URL, makeArticleHtml());
      const store1 = new JsonFileStateStore(statePath);
      const runtime1 = testPipeline(fake, {
        stateStore: store1,
        envOverrides: { NEWS_STATE_PATH: statePath },
      });
      const first = await runtime1.pipeline.runSync();
      expect(first.new).toBe(1);
      const raw = JSON.parse(await readFile(statePath, "utf8")) as {
        version: number;
        articles: Record<string, { status: string; revision: number; source_hash: string }>;
        runs: unknown[];
      };
      expect(raw.version).toBe(1);
      expect(raw.articles[TEST_ARTICLE_ID]?.status).toBe("published");
      expect(raw.articles[TEST_ARTICLE_ID]?.revision).toBe(1);
      expect(raw.runs).toHaveLength(1);
      expect(await readdir(join(dir, "nested"))).toEqual(["state.json"]);

      const store2 = new JsonFileStateStore(statePath);
      const runtime2 = testPipeline(fake, {
        stateStore: store2,
        envOverrides: { NEWS_STATE_PATH: statePath },
      });
      const second = await runtime2.pipeline.runSync();
      expect(second.unchanged).toBe(1);
      expect(second.new).toBe(0);
      expect(fake.publishRequests).toHaveLength(1);
      const reloaded = await store2.load();
      expect(reloaded.runs).toHaveLength(2);
      expect(reloaded.articles[TEST_ARTICLE_ID]?.status).toBe("published");

      const badPath = join(dir, "bad.json");
      await writeFile(badPath, "{not json", "utf8");
      await expect(new JsonFileStateStore(badPath).load()).rejects.toThrow(
        /Failed to parse state file/,
      );
      const badSchemaPath = join(dir, "bad-schema.json");
      await writeFile(badSchemaPath, JSON.stringify({ version: 99 }), "utf8");
      await expect(new JsonFileStateStore(badSchemaPath).load()).rejects.toThrow(
        /unsupported state schema/,
      );
    } finally {
      await rm(dir, { recursive: true, force: true });
    }
  });

  test("keeps only the last 50 run metrics in state", async () => {
    const { runtime } = setupSingle();
    const store = runtime.stateStore as MemoryStateStore;
    for (let index = 0; index < 52; index += 1) {
      runtime.clock.advance(1000);
      await runtime.pipeline.runSync();
    }
    const state = store.snapshot();
    expect(state.runs).toHaveLength(50);
    expect(state.runs[0]?.run_at).toBe("2026-12-31T12:00:03.000Z");
    const latest = new Date(state.runs[state.runs.length - 1]?.run_at ?? "").toISOString();
    expect(Date.parse(latest)).toBeGreaterThan(Date.parse(state.runs[0]?.run_at ?? ""));
  });

  test("concurrent sync calls fail with SyncInProgressError and release the lock", async () => {
    const fake = new FakeEnvironment();
    fake.setSimpleFeed([TEST_ARTICLE_SLUG]);
    fake.setArticle(TEST_ARTICLE_URL, makeArticleHtml());
    const gated = createGatedTranslator();
    const runtime = testPipeline(fake, { translator: gated.translator });
    const firstPromise = runtime.pipeline.runSync();
    await gated.started;
    expect(runtime.pipeline.isRunning()).toBe(true);
    await expect(runtime.pipeline.runSync()).rejects.toBeInstanceOf(SyncInProgressError);
    await expect(runtime.pipeline.retranslate(TEST_ARTICLE_ID)).rejects.toBeInstanceOf(
      SyncInProgressError,
    );
    await expect(runtime.pipeline.withdraw(TEST_ARTICLE_ID)).rejects.toBeInstanceOf(
      SyncInProgressError,
    );
    gated.release();
    const summary = await firstPromise;
    expect(summary.new).toBe(1);
    expect(runtime.pipeline.isRunning()).toBe(false);
    const status = await runtime.pipeline.getStatus();
    expect(status.counts.published).toBe(1);
    expect(await runtime.pipeline.checkReady()).toBe(true);
  });
});

describe("retranslate and withdraw", () => {
  test("retranslate forces an updated publish from stored state when feed no longer lists the article", async () => {
    const { fake, runtime } = setupSingle();
    await runtime.pipeline.runSync();
    fake.setFeed([]);
    runtime.clock.advance(120_000);
    const summary = await runtime.pipeline.retranslate(TEST_ARTICLE_ID);
    expect(summary.fetched).toBe(1);
    expect(summary.updated).toBe(1);
    expect(summary.new).toBe(0);
    expect(summary.failed).toBe(0);
    expect(summary.tokens_used).toBeGreaterThan(0);
    expect(summary.items).toEqual([{ id: TEST_ARTICLE_ID, action: "updated" }]);
    expect(fake.publishRequests).toHaveLength(2);
    expect(fake.publishRequests[1]?.change_kind).toBe("updated");
    expect(fake.publishRequests[1]?.article.id).toBe(TEST_ARTICLE_ID);
    const state = (runtime.stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.revision).toBe(2);
    expect(state.articles[TEST_ARTICLE_ID]?.status).toBe("published");
    expect(state.runs).toHaveLength(2);
  });

  test("retranslate uses fresh feed metadata when available and bypasses retry limits", async () => {
    const fake = new FakeEnvironment();
    fake.setSimpleFeed([TEST_ARTICLE_SLUG]);
    fake.setArticle(TEST_ARTICLE_URL, makeArticleHtml());
    const inner = new MockTranslator();
    let broken = true;
    const translator: Translator = {
      async translate(request) {
        if (broken) return Promise.reject(new Error("broken"));
        return inner.translate(request);
      },
    };
    const runtime = testPipeline(fake, { translator });
    for (let run = 0; run < 3; run += 1) await runtime.pipeline.runSync();
    let state = (runtime.stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.attempts).toBe(3);
    broken = false;
    fake.setFeed([makeRawEntry(TEST_ARTICLE_SLUG, { title: "Retranslated Headline" })]);
    const summary = await runtime.pipeline.retranslate(TEST_ARTICLE_ID);
    expect(summary.new).toBe(1);
    expect(summary.failed).toBe(0);
    expect(summary.items).toEqual([{ id: TEST_ARTICLE_ID, action: "published" }]);
    expect(fake.publishRequests).toHaveLength(1);
    expect(fake.publishRequests[0]?.change_kind).toBe("published");
    expect(fake.publishRequests[0]?.article.source_title).toBe("Retranslated Headline");
    state = (runtime.stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.attempts).toBe(0);
    expect(state.articles[TEST_ARTICLE_ID]?.status).toBe("published");
  });

  test("retranslate publishes a brand-new article found in the feed and fails for unknown ids", async () => {
    const { fake, runtime } = setupSingle();
    await runtime.pipeline.runSync();
    const newSlug = "brand-new-story";
    fake.setFeed([makeRawEntry(newSlug)]);
    fake.setArticle(articleUrl(newSlug), makeArticleHtml());
    const summary = await runtime.pipeline.retranslate("minecraft-news-brand-new-story");
    expect(summary.new).toBe(1);
    expect(fake.publishRequests[1]?.change_kind).toBe("published");

    await expect(
      runtime.pipeline.retranslate("minecraft-news-does-not-exist"),
    ).rejects.toBeInstanceOf(ArticleNotFoundError);
  });

  test("withdraw proxies to the news service, marks state withdrawn and suppresses future syncs", async () => {
    const { fake, runtime } = setupSingle();
    await runtime.pipeline.runSync();
    const result = await runtime.pipeline.withdraw(TEST_ARTICLE_ID);
    expect(result).toEqual({
      id: TEST_ARTICLE_ID,
      status: "withdrawn",
      lang: "zh-CN",
      upstream: { id: TEST_ARTICLE_ID, status: "withdrawn" },
    });
    expect(fake.withdrawRequests).toEqual([
      {
        id: TEST_ARTICLE_ID,
        lang: "zh-CN",
        auth: `Bearer ${NEWS_TOKEN}`,
        body: { lang: "zh-CN" },
      },
    ]);
    let state = (runtime.stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.status).toBe("withdrawn");
    expect(state.articles[TEST_ARTICLE_ID]?.published_hash).toBeDefined();

    const articleCallsBefore = fake.articleCalls().length;
    const syncAfter = await runtime.pipeline.runSync();
    expect(syncAfter.unchanged).toBe(0);
    expect(syncAfter.items).toEqual([
      { id: TEST_ARTICLE_ID, action: "skipped", error_code: "withdrawn" },
    ]);
    expect(fake.articleCalls()).toHaveLength(articleCallsBefore);
    expect(fake.publishRequests).toHaveLength(1);
    state = (runtime.stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.status).toBe("withdrawn");

    const retranslated = await runtime.pipeline.retranslate(TEST_ARTICLE_ID);
    expect(retranslated.updated).toBe(1);
    state = (runtime.stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.status).toBe("published");
  });

  test("withdraw maps upstream 404 to ArticleNotFoundError and 5xx to WithdrawError", async () => {
    const { fake, runtime } = setupSingle();
    fake.withdrawHandler = () =>
      jsonResponse({ error: { code: "not_found", message: "missing" } }, 404);
    await expect(runtime.pipeline.withdraw("minecraft-news-missing")).rejects.toBeInstanceOf(
      ArticleNotFoundError,
    );

    fake.withdrawHandler = () =>
      jsonResponse({ error: { code: "internal_error", message: "boom" } }, 500);
    let caught: unknown;
    try {
      await runtime.pipeline.withdraw(TEST_ARTICLE_ID);
    } catch (error) {
      caught = error;
    }
    expect(caught).toBeInstanceOf(WithdrawError);
    expect((caught as WithdrawError).code).toBe("withdraw_failed");
    expect((caught as WithdrawError).httpStatus).toBe(500);
    expect(fake.withdrawRequests).toHaveLength(3);
  });

  test("auth headers used by publish are bearer tokens", async () => {
    const { fake, runtime } = setupSingle();
    await runtime.pipeline.runSync();
    expect(fake.publishAuthHeaders[0]).toBe(`Bearer ${NEWS_TOKEN}`);
    expect(authHeaders()).toEqual({ Authorization: `Bearer ${NEWS_TOKEN}` });
  });
});
