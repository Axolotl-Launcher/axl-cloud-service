// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  articleIdFromUrl,
  canonicalArticleUrl,
  canonicalAssetUrl,
  createSitePolicy,
  fetchArticlePage,
  fetchFeedArticles,
  fetchFeedPage,
  parseFeedPage,
  UpstreamError,
  type UpstreamErrorCode,
} from "../src/upstream.ts";
import {
  DEFAULT_PUBLISHED_ISO,
  DEFAULT_PUBLISHED_UNIX,
  FakeEnvironment,
  FEED_URL,
  jsonResponse,
  makeFeedResponse,
  makeRawEntry,
} from "./helpers.ts";

async function expectUpstreamError(
  promise: Promise<unknown>,
  code: UpstreamErrorCode,
): Promise<UpstreamError> {
  let caught: unknown;
  try {
    await promise;
  } catch (error) {
    caught = error;
  }
  expect(caught).toBeInstanceOf(UpstreamError);
  const upstream = caught as UpstreamError;
  expect(upstream.code).toBe(code);
  return upstream;
}

describe("parseFeedPage", () => {
  test("maps valid entries, decodes entities and sorts newest first with missing time last", () => {
    const entries = [
      makeRawEntry("older-story", {
        title: "It&#39;s A &amp; B &#x21;",
        description: "Line&nbsp;one &rsquo;quoted&rsquo;",
        author: "Alex &lt;3&gt;",
        time: 100,
      }),
      makeRawEntry("newer-story", { time: 200 }),
      makeRawEntry("no-time", { time: undefined }),
      makeRawEntry("bad-url", { url: "https://example.com/en-us/article/bad" }),
      makeRawEntry("http-url", { url: "http://www.minecraft.net/en-us/article/http-url" }),
      makeRawEntry("missing-url", { url: undefined }),
      makeRawEntry("missing-title", { title: undefined }),
      makeRawEntry("blank-title", { title: "  " }),
      makeRawEntry("object-image", { image: { url: "https://www.minecraft.net/x.jpg" } }),
      makeRawEntry("bad-image", { image: "https://evil.example/x.jpg", time: 50 }),
      makeRawEntry("string-time", { time: "200" }),
      makeRawEntry("query-story", {
        url: "https://www.minecraft.net/en-us/article/query-story?ref=feed#chapter",
        time: 150,
      }),
    ];
    const page = parseFeedPage(makeFeedResponse(entries, { numFound: 31 }), 1);
    expect(page.page).toBe(1);
    expect(page.numFound).toBe(31);
    expect(page.more).toBe(true);
    expect(page.articles.map((article) => article.id)).toEqual([
      "minecraft-news-object-image",
      "minecraft-news-newer-story",
      "minecraft-news-query-story",
      "minecraft-news-older-story",
      "minecraft-news-bad-image",
      "minecraft-news-no-time",
      "minecraft-news-string-time",
    ]);
    const older = page.articles[3];
    expect(older?.title).toBe("It's A & B !");
    expect(older?.description).toBe("Line one ’quoted’");
    expect(older?.author).toBe("Alex <3>");
    expect(older?.url).toBe("https://www.minecraft.net/en-us/article/older-story");
    expect(older?.image).toBe("https://www.minecraft.net/content/dam/news/hero.jpg");
    expect(older?.time).toBe(100);
    expect(older?.sourcePublishedAt).toBe(new Date(100_000).toISOString());
    const newer = page.articles[1];
    expect(newer?.sourcePublishedAt).toBe(new Date(200_000).toISOString());
    expect(newer?.time).toBe(200);
    expect(page.articles[0]?.sourcePublishedAt).toBe(DEFAULT_PUBLISHED_ISO);
    expect(page.articles[0]?.time).toBe(DEFAULT_PUBLISHED_UNIX);
    const query = page.articles[2];
    expect(query?.url).toBe("https://www.minecraft.net/en-us/article/query-story");
    expect(page.articles[0]?.image).toBeUndefined();
    expect(page.articles[4]?.image).toBeUndefined();
    expect(page.articles[5]?.time).toBeUndefined();
    expect(page.articles[5]?.sourcePublishedAt).toBeUndefined();
    expect(page.articles[6]?.time).toBeUndefined();
  });

  test("defaults missing description/author to empty strings and computes more", () => {
    const page = parseFeedPage(
      {
        result: {
          page: 1,
          numFound: 24,
          results: [
            {
              title: "Only title",
              url: "https://www.minecraft.net/en-us/article/only-title",
            },
          ],
        },
      },
      1,
    );
    expect(page.articles).toHaveLength(1);
    expect(page.articles[0]?.description).toBe("");
    expect(page.articles[0]?.author).toBe("");
    expect(page.articles[0]?.time).toBeUndefined();
    expect(page.more).toBe(false);
  });

  test("rejects page mismatch", () => {
    const payload = makeFeedResponse([makeRawEntry("story")], { page: 1 });
    let caught: unknown;
    try {
      parseFeedPage(payload, 2);
    } catch (error) {
      caught = error;
    }
    expect(caught).toBeInstanceOf(UpstreamError);
    expect((caught as UpstreamError).code).toBe("feed_page_mismatch");
  });

  test("rejects malformed payloads", () => {
    const invalidPayloads: unknown[] = [
      null,
      {},
      { result: null },
      { result: { page: 1, numFound: 0 } },
      { result: { results: [], page: 1 } },
      { result: { results: [], numFound: 0 } },
      { result: { results: [], page: 1.5, numFound: 0 } },
      { result: { results: "nope", page: 1, numFound: 0 } },
      {
        result: {
          results: Array.from({ length: 25 }, () => makeRawEntry("x")),
          page: 1,
          numFound: 25,
        },
      },
    ];
    for (const payload of invalidPayloads) {
      let caught: unknown;
      try {
        parseFeedPage(payload, 1);
      } catch (error) {
        caught = error;
      }
      expect(caught).toBeInstanceOf(UpstreamError);
      expect((caught as UpstreamError).code).toBe("feed_invalid_response");
    }
  });
});

describe("article URLs and ids", () => {
  test("canonicalArticleUrl enforces the official host and path rules", () => {
    expect(
      canonicalArticleUrl("https://www.minecraft.net/en-us/article/story?ref=feed#chapter"),
    ).toBe("https://www.minecraft.net/en-us/article/story");
    expect(canonicalArticleUrl("  https://www.minecraft.net/en-us/article/story/  ")).toBe(
      "https://www.minecraft.net/en-us/article/story/",
    );
    const rejected = [
      "http://www.minecraft.net/en-us/article/story",
      "https://example.com/en-us/article/story",
      "https://www.minecraft.net:8443/en-us/article/story",
      "https://www.minecraft.net/en-us/article/",
      "https://www.minecraft.net/en-us/article",
      "https://www.minecraft.net/en-us/article/../store",
      "https://www.minecraft.net/en-us/articles/story",
      "https://www.minecraft.net/en-us/article/a/../b",
      `https://user:${"pass"}@www.minecraft.net/en-us/article/story`,
      "javascript:alert(1)",
      "",
    ];
    for (const raw of rejected) {
      if (raw === "https://www.minecraft.net/en-us/article/a/../b") {
        // URL normalization resolves the dot segment to /en-us/article/b, which is valid.
        expect(canonicalArticleUrl(raw)).toBe("https://www.minecraft.net/en-us/article/b");
        continue;
      }
      expect(canonicalArticleUrl(raw)).toBeUndefined();
    }
  });

  test("createSitePolicy adds custom site/feed origins for local deployments", () => {
    const policy = createSitePolicy("http://127.0.0.1:8787/en-us/articles");
    expect(canonicalArticleUrl("http://127.0.0.1:8787/en-us/article/local-story", policy)).toBe(
      "http://127.0.0.1:8787/en-us/article/local-story",
    );
    expect(canonicalArticleUrl("https://www.minecraft.net/en-us/article/story", policy)).toBe(
      "https://www.minecraft.net/en-us/article/story",
    );
    expect(
      canonicalArticleUrl("http://www.minecraft.net/en-us/article/story", policy),
    ).toBeUndefined();

    const feedPolicy = createSitePolicy(undefined, "http://127.0.0.1:9000/api/search");
    expect(
      canonicalArticleUrl("http://127.0.0.1:9000/article/local-post?x=1#top", feedPolicy),
    ).toBe("http://127.0.0.1:9000/article/local-post");
    expect(articleIdFromUrl("http://127.0.0.1:9000/article/local-post", feedPolicy)).toBe(
      "minecraft-news-local-post",
    );
    expect(canonicalArticleUrl("http://127.0.0.1:9000/", feedPolicy)).toBeUndefined();
    expect(canonicalAssetUrl("http://127.0.0.1:9000/img/a.jpg", feedPolicy)).toBe(
      "http://127.0.0.1:9000/img/a.jpg",
    );
  });

  test("canonicalAssetUrl keeps official image URLs and rejects others", () => {
    expect(canonicalAssetUrl("https://www.minecraft.net/content/dam/hero.jpg?imwidth=1280")).toBe(
      "https://www.minecraft.net/content/dam/hero.jpg?imwidth=1280",
    );
    expect(canonicalAssetUrl("https://cdn.example.com/hero.jpg")).toBeUndefined();
    expect(canonicalAssetUrl("http://www.minecraft.net/hero.jpg")).toBeUndefined();
    expect(canonicalAssetUrl("not a url")).toBeUndefined();
  });

  test("articleIdFromUrl is deterministic and normalized", () => {
    expect(articleIdFromUrl("https://www.minecraft.net/en-us/article/My_First_Story!")).toBe(
      "minecraft-news-my-first-story",
    );
    expect(articleIdFromUrl("https://www.minecraft.net/en-us/article/story/")).toBe(
      "minecraft-news-story",
    );
    expect(articleIdFromUrl("https://www.minecraft.net/en-us/article/story?ref=feed#chapter")).toBe(
      "minecraft-news-story",
    );
    expect(articleIdFromUrl("https://www.minecraft.net/en-us/article/a/b")).toBe(
      "minecraft-news-a-b",
    );
    const longSlug = "a".repeat(200) + "-" + "b".repeat(40);
    const longId = articleIdFromUrl(`https://www.minecraft.net/en-us/article/${longSlug}`);
    expect(longId.length).toBeLessThanOrEqual(150);
    expect(longId.startsWith("minecraft-news-")).toBe(true);
    expect(longId).toBe(articleIdFromUrl(`https://www.minecraft.net/en-us/article/${longSlug}`));
    expect(longId.endsWith("-")).toBe(false);
    expect(articleIdFromUrl("https://www.minecraft.net/en-us/article/!!!")).toMatch(
      /^minecraft-news-[0-9a-f]{16}$/,
    );
    expect(articleIdFromUrl("https://www.minecraft.net/en-us/article/!!!")).toBe(
      articleIdFromUrl("https://www.minecraft.net/en-us/article/!!!"),
    );
    for (const raw of [
      "https://www.minecraft.net/en-us/article/HELLO-World-123",
      "https://www.minecraft.net/en-us/article/!!!",
    ]) {
      expect(articleIdFromUrl(raw)).toMatch(/^minecraft-news-[a-z0-9-]+$/);
      expect(articleIdFromUrl(raw).length).toBeLessThanOrEqual(150);
    }
  });
});

describe("upstream fetchers", () => {
  test("fetchFeedPage requests page param and sends Accept/User-Agent headers", async () => {
    const fake = new FakeEnvironment();
    fake.setFeed([makeRawEntry("story")], { numFound: 1 });
    const page = await fetchFeedPage(FEED_URL, 1, { fetch: fake.fetch, timeoutMs: 1000 });
    expect(page.articles).toHaveLength(1);
    expect(page.more).toBe(false);
    const call = fake.calls[0];
    expect(call?.url).toContain("page=1");
    expect(call?.headers["accept"]).toBe("application/json");
    expect(call?.headers["user-agent"]).toContain("AxolotlCloudNewsPipeline/");
  });

  test("fetchFeedPage maps HTTP, network and malformed JSON failures", async () => {
    const fakeHttp = new FakeEnvironment();
    fakeHttp.feedError = jsonResponse({ error: { code: "boom" } }, 503);
    const httpError = await expectUpstreamError(
      fetchFeedPage(FEED_URL, 1, { fetch: fakeHttp.fetch, timeoutMs: 1000 }),
      "feed_http_error",
    );
    expect(httpError.status).toBe(503);

    const fakeNetwork = new FakeEnvironment();
    fakeNetwork.feedError = new Error("socket hang up");
    await expectUpstreamError(
      fetchFeedPage(FEED_URL, 1, { fetch: fakeNetwork.fetch, timeoutMs: 1000 }),
      "feed_network_error",
    );

    const malformedFetch = (async () =>
      new Response("{not json", { status: 200 })) as unknown as typeof fetch;
    await expectUpstreamError(
      fetchFeedPage(FEED_URL, 1, { fetch: malformedFetch, timeoutMs: 1000 }),
      "feed_invalid_response",
    );

    const fakePage = new FakeEnvironment();
    fakePage.setFeedPage(2, makeFeedResponse([], { page: 1 }));
    await expectUpstreamError(
      fetchFeedPage(FEED_URL, 2, { fetch: fakePage.fetch, timeoutMs: 1000 }),
      "feed_page_mismatch",
    );
  });

  test("fetchFeedArticles paginates, dedupes and stops when upstream reports no more", async () => {
    const fake = new FakeEnvironment();
    fake.setFeedPage(
      1,
      makeFeedResponse([makeRawEntry("one"), makeRawEntry("two")], { numFound: 30 }),
    );
    fake.setFeedPage(
      2,
      makeFeedResponse([makeRawEntry("two"), makeRawEntry("three")], { page: 2, numFound: 30 }),
    );
    const result = await fetchFeedArticles(FEED_URL, 5, { fetch: fake.fetch, timeoutMs: 1000 });
    expect(result.pagesFetched).toBe(2);
    expect(result.articles.map((article) => article.id)).toEqual([
      "minecraft-news-one",
      "minecraft-news-two",
      "minecraft-news-three",
    ]);
    expect(fake.feedCalls().map((call) => new URL(call).searchParams.get("page"))).toEqual([
      "1",
      "2",
    ]);

    const singlePage = new FakeEnvironment();
    singlePage.setFeed([makeRawEntry("only")], { numFound: 1 });
    const single = await fetchFeedArticles(FEED_URL, 5, {
      fetch: singlePage.fetch,
      timeoutMs: 1000,
    });
    expect(single.pagesFetched).toBe(1);
  });

  test("fetchArticlePage fetches HTML with a size cap and maps errors", async () => {
    const fake = new FakeEnvironment();
    const url = "https://www.minecraft.net/en-us/article/story";
    fake.setArticle(url, "<html><body>ok</body></html>");
    const html = await fetchArticlePage(url, { fetch: fake.fetch, timeoutMs: 1000 });
    expect(html).toContain("ok");
    const call = fake.calls[0];
    expect(call?.url).toBe(url);
    expect(call?.headers["accept"]).toBe("text/html");
    expect(call?.headers["user-agent"]).toBeUndefined();

    await expectUpstreamError(
      fetchArticlePage("https://example.com/en-us/article/story", {
        fetch: fake.fetch,
        timeoutMs: 1000,
      }),
      "article_invalid_url",
    );
    const missing = "https://www.minecraft.net/en-us/article/missing";
    await expectUpstreamError(
      fetchArticlePage(missing, { fetch: fake.fetch, timeoutMs: 1000 }),
      "article_http_error",
    );
    const network = "https://www.minecraft.net/en-us/article/network";
    fake.setArticleError(network, new Error("dns failure"));
    await expectUpstreamError(
      fetchArticlePage(network, { fetch: fake.fetch, timeoutMs: 1000 }),
      "article_network_error",
    );
    const large = "https://www.minecraft.net/en-us/article/large";
    fake.setArticle(large, "x".repeat(200));
    await expectUpstreamError(
      fetchArticlePage(large, { fetch: fake.fetch, timeoutMs: 1000, maxBytes: 100 }),
      "article_too_large",
    );

    const bigHeaderFetch = (async () =>
      new Response("hello", {
        status: 200,
        headers: { "content-length": "999999" },
      })) as unknown as typeof fetch;
    await expectUpstreamError(
      fetchArticlePage(url, { fetch: bigHeaderFetch, timeoutMs: 1000, maxBytes: 10 }),
      "article_too_large",
    );
  });
});
