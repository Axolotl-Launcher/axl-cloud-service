// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { loadConfig } from "../src/config.ts";
import { loadGlossary } from "../src/glossary.ts";
import { NewsPipeline } from "../src/pipeline.ts";
import { NewsInternalClient, type PublishRequest } from "../src/publisher.ts";
import { MemoryStateStore } from "../src/state.ts";
import { MockTranslator } from "../src/translator.ts";
import { createSitePolicy } from "../src/upstream.ts";
import type { FetchLike } from "../src/types.ts";
import {
  ARTICLE_BASE,
  authHeaders,
  createGatedTranslator,
  createTestClock,
  FEED_URL,
  FakeEnvironment,
  jsonResponse,
  makeArticleHtml,
  makeRawEntry,
  NEWS_INTERNAL_URL,
  NEWS_TOKEN,
  requestJson,
  testApp,
  testEnv,
  testPipeline,
  TEST_ARTICLE_ID,
  TEST_ARTICLE_URL,
} from "./helpers.ts";

function errorCode(body: Record<string, unknown>): string | undefined {
  const error = body["error"];
  if (typeof error === "object" && error !== null) {
    const code = (error as Record<string, unknown>)["code"];
    return typeof code === "string" ? code : undefined;
  }
  return undefined;
}

function setup() {
  const fake = new FakeEnvironment();
  fake.setSimpleFeed(["cave-and-cliffs-update"]);
  fake.setArticle(TEST_ARTICLE_URL, makeArticleHtml());
  const runtime = testPipeline(fake);
  const app = testApp(runtime.pipeline, runtime.config, runtime.clock);
  return { fake, app, ...runtime };
}

describe("ops API health and auth", () => {
  test("service-kit health, readiness and metrics endpoints are available", async () => {
    const { app } = setup();
    const health = await app.handle(new Request("http://localhost/healthz"));
    expect(health.status).toBe(200);
    const ready = await app.handle(new Request("http://localhost/readyz"));
    expect(ready.status).toBe(200);
    const metrics = await app.handle(new Request("http://localhost/metrics"));
    expect(metrics.status).toBe(200);
    const metricsText = await metrics.text();
    expect(metricsText).toContain("axl_http_requests_total");
  });

  test("protected internal routes return 401 without or with a wrong bearer token", async () => {
    const { app } = setup();
    const routes: Array<[string, string, string?]> = [
      ["GET", "/internal/status"],
      ["POST", "/internal/sync"],
      ["POST", `/internal/retranslate/${TEST_ARTICLE_ID}`],
      ["POST", `/internal/withdraw/${TEST_ARTICLE_ID}`],
    ];
    for (const [method, path, body] of routes) {
      const init: RequestInit = { method };
      if (body !== undefined) init.body = body;
      const missing = await requestJson(app, path, init);
      expect(missing.response.status).toBe(401);
      expect(errorCode(missing.body)).toBe("unauthorized");
      expect(missing.response.headers.get("authorization")).toBeNull();
      expect(missing.response.headers.get("x-request-id")).toBeTruthy();

      const wrong = await requestJson(app, path, {
        method,
        headers: { Authorization: "Bearer wrong-token" },
      });
      expect(wrong.response.status).toBe(401);
      expect(errorCode(wrong.body)).toBe("unauthorized");
    }
  });

  test("protected routes return 503 auth_unconfigured when INTERNAL_SERVICE_TOKEN is unset", async () => {
    const fake = new FakeEnvironment();
    fake.setSimpleFeed(["story"]);
    fake.setArticle(`${ARTICLE_BASE}story`, makeArticleHtml());
    const runtime = testPipeline(fake, { envOverrides: { INTERNAL_SERVICE_TOKEN: undefined } });
    const app = testApp(runtime.pipeline, runtime.config);
    const status = await requestJson(app, "/internal/status", {
      headers: { Authorization: "Bearer anything" },
    });
    expect(status.response.status).toBe(503);
    expect(errorCode(status.body)).toBe("auth_unconfigured");
    const sync = await requestJson(app, "/internal/sync", {
      method: "POST",
      headers: { Authorization: "Bearer anything" },
    });
    expect(sync.response.status).toBe(503);
    expect(errorCode(sync.body)).toBe("auth_unconfigured");
    const health = await app.handle(new Request("http://localhost/healthz"));
    expect(health.status).toBe(200);
  });
});

describe("POST /internal/sync", () => {
  test("runs a sync once and returns the run summary with a 200 JSON body", async () => {
    const { app, fake } = setup();
    const result = await requestJson(app, "/internal/sync", {
      method: "POST",
      headers: authHeaders(),
    });
    expect(result.response.status).toBe(200);
    expect(result.response.headers.get("content-type")).toContain("application/json");
    expect(result.body["fetched"]).toBe(1);
    expect(result.body["new"]).toBe(1);
    expect(result.body["unchanged"]).toBe(0);
    expect(result.body["failed"]).toBe(0);
    expect(result.body["skipped_budget"]).toBe(0);
    expect(Array.isArray(result.body["items"])).toBe(true);
    expect(result.body["items"]).toEqual([{ id: TEST_ARTICLE_ID, action: "published" }]);
    expect(typeof result.body["run_at"]).toBe("string");
    expect(fake.publishRequests).toHaveLength(1);
  });

  test("supports dry_run and max_articles options and validates request bodies", async () => {
    const fake = new FakeEnvironment();
    fake.setSimpleFeed(["first-story", "second-story"]);
    fake.setArticle(`${ARTICLE_BASE}first-story`, makeArticleHtml());
    fake.setArticle(`${ARTICLE_BASE}second-story`, makeArticleHtml());
    const runtime = testPipeline(fake);
    const app = testApp(runtime.pipeline, runtime.config);

    const dryRun = await requestJson(app, "/internal/sync", {
      method: "POST",
      headers: authHeaders(NEWS_TOKEN, { "Content-Type": "application/json" }),
      body: JSON.stringify({ dry_run: true }),
    });
    expect(dryRun.response.status).toBe(200);
    expect(dryRun.body["new"]).toBe(2);
    expect(dryRun.body["tokens_used"]).toBe(0);
    expect(dryRun.body["items"]).toEqual([
      { id: "minecraft-news-first-story", action: "skipped", error_code: "dry_run" },
      { id: "minecraft-news-second-story", action: "skipped", error_code: "dry_run" },
    ]);
    expect(fake.publishRequests).toHaveLength(0);

    const limited = await requestJson(app, "/internal/sync", {
      method: "POST",
      headers: authHeaders(NEWS_TOKEN, { "Content-Type": "application/json" }),
      body: JSON.stringify({ max_articles: 1 }),
    });
    expect(limited.response.status).toBe(200);
    expect(limited.body["new"]).toBe(1);
    expect(limited.body["skipped_budget"]).toBe(1);
    expect(fake.publishRequests).toHaveLength(1);

    const badJson = await requestJson(app, "/internal/sync", {
      method: "POST",
      headers: authHeaders(NEWS_TOKEN, { "Content-Type": "application/json" }),
      body: "{not json",
    });
    expect(badJson.response.status).toBe(400);
    expect(errorCode(badJson.body)).toBe("bad_request");

    const arrayBody = await requestJson(app, "/internal/sync", {
      method: "POST",
      headers: authHeaders(NEWS_TOKEN, { "Content-Type": "application/json" }),
      body: "[]",
    });
    expect(arrayBody.response.status).toBe(400);
    expect(errorCode(arrayBody.body)).toBe("invalid_body");

    const badDryRun = await requestJson(app, "/internal/sync", {
      method: "POST",
      headers: authHeaders(NEWS_TOKEN, { "Content-Type": "application/json" }),
      body: JSON.stringify({ dry_run: "yes" }),
    });
    expect(badDryRun.response.status).toBe(400);
    expect(errorCode(badDryRun.body)).toBe("validation_failed");

    const badMax = await requestJson(app, "/internal/sync", {
      method: "POST",
      headers: authHeaders(NEWS_TOKEN, { "Content-Type": "application/json" }),
      body: JSON.stringify({ max_articles: 0 }),
    });
    expect(badMax.response.status).toBe(400);
    expect(errorCode(badMax.body)).toBe("validation_failed");
  });

  test("maps feed failures to 502 with the upstream error code", async () => {
    const { app, fake } = setup();
    fake.feedError = new Error("network down");
    const result = await requestJson(app, "/internal/sync", {
      method: "POST",
      headers: authHeaders(),
    });
    expect(result.response.status).toBe(502);
    expect(errorCode(result.body)).toBe("feed_network_error");

    fake.feedError = jsonResponse({ error: { code: "unavailable" } }, 503);
    const httpResult = await requestJson(app, "/internal/sync", {
      method: "POST",
      headers: authHeaders(),
    });
    expect(httpResult.response.status).toBe(502);
    expect(errorCode(httpResult.body)).toBe("feed_http_error");
  });
});

describe("GET /internal/status", () => {
  test("returns counts, last runs and a non-secret config summary", async () => {
    const { app, config } = setup();
    await requestJson(app, "/internal/sync", { method: "POST", headers: authHeaders() });
    const status = await requestJson(app, "/internal/status", { headers: authHeaders() });
    expect(status.response.status).toBe(200);
    expect(status.body["service"]).toBe("axl-news-pipeline");
    expect(status.body["version"]).toBe(config.serviceVersion);
    expect(status.body["running"]).toBe(false);
    const configBody = status.body["config"] as Record<string, unknown>;
    expect(configBody["translator"]).toBe("mock");
    expect(configBody["internal_service_token_configured"]).toBe(true);
    expect(configBody["target_lang"]).toBe("zh-CN");
    expect(status.text).not.toContain(NEWS_TOKEN);
    expect(status.body["counts"]).toEqual({
      total: 1,
      published: 1,
      failed: 0,
      skipped: 0,
      withdrawn: 0,
    });
    const runs = status.body["runs"] as Array<Record<string, unknown>>;
    expect(runs).toHaveLength(1);
    expect(runs[0]?.["new"]).toBe(1);
    const articles = status.body["articles"] as Array<Record<string, unknown>>;
    expect(articles).toHaveLength(1);
    expect(articles[0]?.["id"]).toBe(TEST_ARTICLE_ID);
  });
});

describe("retranslate and withdraw endpoints", () => {
  test("POST /internal/retranslate/:id returns a run summary and handles unknown ids", async () => {
    const { app, fake } = setup();
    await requestJson(app, "/internal/sync", { method: "POST", headers: authHeaders() });
    fake.setFeed([]);
    const result = await requestJson(app, `/internal/retranslate/${TEST_ARTICLE_ID}`, {
      method: "POST",
      headers: authHeaders(),
    });
    expect(result.response.status).toBe(200);
    expect(result.body["updated"]).toBe(1);
    expect(result.body["fetched"]).toBe(1);
    expect(result.body["items"]).toEqual([{ id: TEST_ARTICLE_ID, action: "updated" }]);
    expect(fake.publishRequests).toHaveLength(2);
    expect(fake.publishRequests[1]?.change_kind).toBe("updated");

    const missing = await requestJson(app, "/internal/retranslate/minecraft-news-unknown", {
      method: "POST",
      headers: authHeaders(),
    });
    expect(missing.response.status).toBe(404);
    expect(errorCode(missing.body)).toBe("article_not_found");

    const invalid = await requestJson(app, "/internal/retranslate/bad%20id!", {
      method: "POST",
      headers: authHeaders(),
    });
    expect(invalid.response.status).toBe(400);
    expect(errorCode(invalid.body)).toBe("invalid_article_id");
  });

  test("POST /internal/withdraw/:id proxies withdrawal and updates state", async () => {
    const { app, fake, stateStore } = setup();
    await requestJson(app, "/internal/sync", { method: "POST", headers: authHeaders() });
    const result = await requestJson(app, `/internal/withdraw/${TEST_ARTICLE_ID}`, {
      method: "POST",
      headers: authHeaders(NEWS_TOKEN, { "Content-Type": "application/json" }),
      body: JSON.stringify({ lang: "zh-CN" }),
    });
    expect(result.response.status).toBe(200);
    expect(result.body["id"]).toBe(TEST_ARTICLE_ID);
    expect(result.body["status"]).toBe("withdrawn");
    expect(result.body["lang"]).toBe("zh-CN");
    expect(fake.withdrawRequests).toHaveLength(1);
    expect(fake.withdrawRequests[0]?.id).toBe(TEST_ARTICLE_ID);
    expect(fake.withdrawRequests[0]?.lang).toBe("zh-CN");
    expect(fake.withdrawRequests[0]?.auth).toBe(`Bearer ${NEWS_TOKEN}`);
    const state = (stateStore as MemoryStateStore).snapshot();
    expect(state.articles[TEST_ARTICLE_ID]?.status).toBe("withdrawn");

    const status = await requestJson(app, "/internal/status", { headers: authHeaders() });
    expect((status.body["counts"] as Record<string, unknown>)["withdrawn"]).toBe(1);

    const badLang = await requestJson(app, `/internal/withdraw/${TEST_ARTICLE_ID}`, {
      method: "POST",
      headers: authHeaders(NEWS_TOKEN, { "Content-Type": "application/json" }),
      body: JSON.stringify({ lang: "not a lang" }),
    });
    expect(badLang.response.status).toBe(400);
    expect(errorCode(badLang.body)).toBe("validation_failed");

    fake.withdrawHandler = () =>
      jsonResponse({ error: { code: "not_found", message: "missing" } }, 404);
    const notFound = await requestJson(app, "/internal/withdraw/minecraft-news-missing", {
      method: "POST",
      headers: authHeaders(),
    });
    expect(notFound.response.status).toBe(404);
    expect(errorCode(notFound.body)).toBe("article_not_found");

    fake.withdrawHandler = () =>
      jsonResponse({ error: { code: "internal_error", message: "boom" } }, 500);
    const upstreamFailure = await requestJson(app, `/internal/withdraw/${TEST_ARTICLE_ID}`, {
      method: "POST",
      headers: authHeaders(),
    });
    expect(upstreamFailure.response.status).toBe(502);
    expect(errorCode(upstreamFailure.body)).toBe("withdraw_failed");
  });

  test("sync in progress returns 409 sync_in_progress for concurrent operations", async () => {
    const fake = new FakeEnvironment();
    fake.setSimpleFeed(["gated-story"]);
    fake.setArticle(`${ARTICLE_BASE}gated-story`, makeArticleHtml());
    const gated = createGatedTranslator();
    const runtime = testPipeline(fake, { translator: gated.translator });
    const app = testApp(runtime.pipeline, runtime.config);

    const firstPromise = requestJson(app, "/internal/sync", {
      method: "POST",
      headers: authHeaders(),
    });
    await gated.started;
    const second = await requestJson(app, "/internal/sync", {
      method: "POST",
      headers: authHeaders(),
    });
    expect(second.response.status).toBe(409);
    expect(errorCode(second.body)).toBe("sync_in_progress");

    const retranslate = await requestJson(app, "/internal/retranslate/minecraft-news-gated-story", {
      method: "POST",
      headers: authHeaders(),
    });
    expect(retranslate.response.status).toBe(409);
    expect(errorCode(retranslate.body)).toBe("sync_in_progress");

    const withdraw = await requestJson(app, "/internal/withdraw/minecraft-news-gated-story", {
      method: "POST",
      headers: authHeaders(),
    });
    expect(withdraw.response.status).toBe(409);
    expect(errorCode(withdraw.body)).toBe("sync_in_progress");

    const statusDuring = await requestJson(app, "/internal/status", { headers: authHeaders() });
    expect(statusDuring.response.status).toBe(200);
    expect(statusDuring.body["running"]).toBe(true);

    gated.release();
    const first = await firstPromise;
    expect(first.response.status).toBe(200);
    expect(first.body["new"]).toBe(1);
  });
});

describe("news internal API over real HTTP", () => {
  test("publishes and withdraws through a local fake news server", async () => {
    const publishRequests: Array<{ auth: string | null; body: PublishRequest }> = [];
    const withdrawRequests: Array<{ path: string; auth: string | null; body: unknown }> = [];
    const revisions = new Map<string, number>();
    const server = Bun.serve({
      hostname: "127.0.0.1",
      port: 0,
      fetch: async (request) => {
        const url = new URL(request.url);
        const auth = request.headers.get("authorization");
        if (url.pathname === "/internal/articles/publish" && request.method === "POST") {
          const body = (await request.json()) as PublishRequest;
          publishRequests.push({ auth, body });
          const revision = (revisions.get(body.article.id) ?? 0) + 1;
          revisions.set(body.article.id, revision);
          return jsonResponse({
            id: body.article.id,
            lang: body.article.lang,
            revision,
            status: "published",
            changed: true,
          });
        }
        const match = /^\/internal\/articles\/([^/]+)\/withdraw$/.exec(url.pathname);
        if (match !== null && request.method === "POST") {
          let body: unknown = null;
          try {
            body = await request.json();
          } catch {
            body = null;
          }
          withdrawRequests.push({
            path: url.pathname,
            auth,
            body,
          });
          return jsonResponse({ id: decodeURIComponent(match[1] ?? ""), status: "withdrawn" });
        }
        return jsonResponse({ error: { code: "not_found", message: "Not found" } }, 404);
      },
    });
    try {
      const serverUrl = `http://127.0.0.1:${server.port}`;
      const fake = new FakeEnvironment();
      fake.setSimpleFeed(["local-server-story"]);
      const articleUrl = `${ARTICLE_BASE}local-server-story`;
      fake.setArticle(articleUrl, makeArticleHtml());
      const hybridFetch: FetchLike = (input, init) => {
        if (String(input).startsWith(serverUrl)) return fetch(input, init);
        return fake.fetch(input, init);
      };
      const config = loadConfig(testEnv({ NEWS_INTERNAL_URL: serverUrl }));
      const clock = createTestClock();
      const stateStore = new MemoryStateStore();
      const newsClient = new NewsInternalClient({
        baseUrl: config.newsInternalUrl,
        token: config.internalServiceToken,
        timeoutMs: config.upstreamTimeoutMs,
        fetch: hybridFetch,
        retryDelayMs: 0,
      });
      const pipeline = new NewsPipeline({
        config,
        glossary: loadGlossary().terms,
        translator: new MockTranslator(),
        stateStore,
        newsClient,
        fetch: hybridFetch,
        now: () => clock.now(),
        sitePolicy: createSitePolicy(config.newsSiteBase, config.newsSourceUrl),
      });
      const app = testApp(pipeline, config, clock);

      const syncResult = await requestJson(app, "/internal/sync", {
        method: "POST",
        headers: authHeaders(),
      });
      expect(syncResult.response.status).toBe(200);
      expect(syncResult.body["new"]).toBe(1);
      expect(publishRequests).toHaveLength(1);
      expect(publishRequests[0]?.auth).toBe(`Bearer ${NEWS_TOKEN}`);
      expect(publishRequests[0]?.body.article.id).toBe("minecraft-news-local-server-story");
      expect(publishRequests[0]?.body.change_kind).toBe("published");
      expect(publishRequests[0]?.body.article.source_url).toBe(articleUrl);

      const withdrawResult = await requestJson(
        app,
        "/internal/withdraw/minecraft-news-local-server-story",
        { method: "POST", headers: authHeaders() },
      );
      expect(withdrawResult.response.status).toBe(200);
      expect(withdrawResult.body["status"]).toBe("withdrawn");
      expect(withdrawRequests).toHaveLength(1);
      expect(withdrawRequests[0]?.path).toBe(
        "/internal/articles/minecraft-news-local-server-story/withdraw",
      );
      expect(withdrawRequests[0]?.auth).toBe(`Bearer ${NEWS_TOKEN}`);
      expect(withdrawRequests[0]?.body).toEqual({ lang: "zh-CN" });
      expect(stateStore.snapshot().articles["minecraft-news-local-server-story"]?.status).toBe(
        "withdrawn",
      );
    } finally {
      server.stop(true);
    }
  });

  test("fake feed helpers remain consistent", () => {
    expect(FEED_URL).toContain("category=News");
    expect(NEWS_INTERNAL_URL).toBe("http://news.internal.test");
    expect(makeRawEntry("x").url).toBe(`${ARTICLE_BASE}x`);
  });
});
