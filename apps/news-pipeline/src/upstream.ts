// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { createHash } from "node:crypto";
import { decodeHtmlEntities } from "./html.ts";
import { hasUrlCredentials } from "./extract.ts";
import { isRecord, type FeedArticle, type FeedPage, type FetchLike } from "./types.ts";

export const DEFAULT_NEWS_SOURCE_URL =
  "https://net-secondary.web.minecraft-services.net/api/v1.0/en-us/search?pageSize=24&sortType=Recent&category=News&newsOnly=true&geography=USA";
export const DEFAULT_NEWS_SITE_BASE = "https://www.minecraft.net/en-us/articles";
export const FEED_PAGE_SIZE = 24;
export const DEFAULT_FEED_MAX_BYTES = 1024 * 1024;
export const DEFAULT_ARTICLE_MAX_BYTES = 5 * 1024 * 1024;
export const ARTICLE_PATH_PREFIX = "/en-us/article/";
export const ARTICLE_ID_PREFIX = "minecraft-news-";
export const ARTICLE_ID_MAX_LENGTH = 150;
const SLUG_MAX_LENGTH = ARTICLE_ID_MAX_LENGTH - ARTICLE_ID_PREFIX.length;
export const USER_AGENT =
  "AxolotlCloudNewsPipeline/0.1 (+https://github.com/Axolotl-Launcher/axl-cloud-service)";

export type UpstreamErrorCode =
  | "feed_http_error"
  | "feed_network_error"
  | "feed_invalid_response"
  | "feed_page_mismatch"
  | "article_http_error"
  | "article_network_error"
  | "article_too_large"
  | "article_invalid_url";

export class UpstreamError extends Error {
  readonly code: UpstreamErrorCode;
  readonly status?: number | undefined;

  constructor(code: UpstreamErrorCode, message: string, status?: number | undefined) {
    super(message);
    this.name = "UpstreamError";
    this.code = code;
    this.status = status;
  }
}

export interface SiteOrigin {
  protocol: string;
  hostname: string;
  port: string;
  /** Official origin: requires HTTPS + the `/en-us/article/<slug>` path rule. */
  strict: boolean;
}

/**
 * Hosts accepted for article/asset URLs. Always contains the official strict
 * `https://www.minecraft.net` origin; the origins of `siteBase` and
 * `sourceUrl` (when configured to somewhere else, e.g. local development,
 * tests or mirrors) are accepted as non-strict origins.
 */
export interface SitePolicy {
  origins: SiteOrigin[];
}

export const OFFICIAL_ORIGIN: SiteOrigin = {
  protocol: "https:",
  hostname: "www.minecraft.net",
  port: "",
  strict: true,
};

export const DEFAULT_SITE_POLICY: SitePolicy = { origins: [OFFICIAL_ORIGIN] };

function addOriginFromUrl(origins: SiteOrigin[], raw: string | undefined): void {
  if (raw === undefined || raw.trim() === "") return;
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    return;
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return;
  const duplicate = origins.some(
    (origin) =>
      origin.protocol === url.protocol &&
      origin.hostname === url.hostname &&
      origin.port === url.port,
  );
  if (!duplicate) {
    origins.push({
      protocol: url.protocol,
      hostname: url.hostname,
      port: url.port,
      strict: false,
    });
  }
}

export function createSitePolicy(
  siteBase?: string | undefined,
  sourceUrl?: string | undefined,
): SitePolicy {
  const origins: SiteOrigin[] = [OFFICIAL_ORIGIN];
  addOriginFromUrl(origins, siteBase);
  addOriginFromUrl(origins, sourceUrl);
  return { origins };
}

function findPolicyOrigin(url: URL, policy: SitePolicy): SiteOrigin | undefined {
  if (hasUrlCredentials(url)) return undefined;
  return policy.origins.find(
    (origin) =>
      url.protocol === origin.protocol &&
      url.hostname === origin.hostname &&
      url.port === origin.port,
  );
}

/**
 * Canonicalizes an upstream article URL. The official origin must live under
 * `/en-us/article/<slug>` with a non-empty slug (matching Project-Sundial's
 * `article_url`); extra configured origins only need a non-root path. Query
 * string and fragment are stripped from the result. Returns `undefined` when
 * rejected.
 */
export function canonicalArticleUrl(
  raw: string,
  policy: SitePolicy = DEFAULT_SITE_POLICY,
): string | undefined {
  const trimmed = raw.trim();
  if (trimmed === "") return undefined;
  let url: URL;
  try {
    url = new URL(trimmed);
  } catch {
    return undefined;
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return undefined;
  const origin = findPolicyOrigin(url, policy);
  if (origin === undefined) return undefined;
  if (origin.strict) {
    if (!url.pathname.startsWith(ARTICLE_PATH_PREFIX)) return undefined;
    const trimmedPath = url.pathname.replace(/\/+$/, "");
    if (trimmedPath === "/en-us/article" || trimmedPath.endsWith("/article")) return undefined;
    const slugPart = trimmedPath.slice("/en-us/article/".length);
    if (slugPart === "") return undefined;
  } else {
    const trimmedPath = url.pathname.replace(/\/+$/, "");
    if (trimmedPath === "") return undefined;
  }
  url.search = "";
  url.hash = "";
  return url.href;
}

/** Validates an image URL from the feed; returns the absolute URL or undefined. */
export function canonicalAssetUrl(
  raw: string,
  policy: SitePolicy = DEFAULT_SITE_POLICY,
): string | undefined {
  const trimmed = raw.trim();
  if (trimmed === "") return undefined;
  let url: URL;
  try {
    url = new URL(trimmed);
  } catch {
    return undefined;
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return undefined;
  if (findPolicyOrigin(url, policy) === undefined) return undefined;
  return url.href;
}

function sha256Hex(value: string): string {
  return createHash("sha256").update(value, "utf8").digest("hex");
}

function safeDecodeUriComponent(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

/**
 * Deterministic article id from a canonical article URL.
 *
 * Rule: take the path after `/en-us/article/` (for non-official origins
 * without that prefix, use the last non-empty path segment), strip trailing
 * slashes, turn inner slashes into `-`, percent-decode, lowercase, replace
 * every character outside `[a-z0-9-]` with `-`, collapse repeated hyphens,
 * trim leading and trailing hyphens, and truncate to 136 characters (so the
 * full id `minecraft-news-<slug>` is at most 150 chars). If no slug
 * characters remain, use the first 16 hex chars of `sha256(canonicalUrl)`.
 */
export function articleIdFromUrl(
  canonicalUrl: string,
  policy: SitePolicy = DEFAULT_SITE_POLICY,
): string {
  let slug = "";
  const canonical = canonicalArticleUrl(canonicalUrl, policy) ?? canonicalUrl.trim();
  try {
    const url = new URL(canonical);
    const marker = url.pathname.indexOf(ARTICLE_PATH_PREFIX);
    let rawSlug = "";
    if (marker !== -1) {
      rawSlug = url.pathname.slice(marker + ARTICLE_PATH_PREFIX.length);
    } else {
      const segments = url.pathname.split("/").filter((segment) => segment !== "");
      rawSlug = segments[segments.length - 1] ?? "";
    }
    if (rawSlug !== "") {
      slug = safeDecodeUriComponent(rawSlug)
        .replace(/\/+/g, " ")
        .trim()
        .toLowerCase()
        .replace(/[^a-z0-9-]+/g, "-")
        .replace(/-+/g, "-")
        .replace(/^-+|-+$/g, "");
      if (slug.length > SLUG_MAX_LENGTH) {
        slug = slug.slice(0, SLUG_MAX_LENGTH).replace(/-+$/g, "");
      }
    }
  } catch {
    slug = "";
  }
  if (slug === "") slug = sha256Hex(canonical).slice(0, 16);
  return `${ARTICLE_ID_PREFIX}${slug}`;
}

function decodeOptionalString(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined;
  return decodeHtmlEntities(value);
}

function isNonNegativeInteger(value: unknown): value is number {
  return typeof value === "number" && Number.isInteger(value) && value >= 0;
}

function mapFeedEntry(entry: unknown, policy: SitePolicy): FeedArticle | undefined {
  if (!isRecord(entry)) return undefined;
  const rawUrl = typeof entry.url === "string" ? entry.url : undefined;
  if (rawUrl === undefined) return undefined;
  const canonicalUrl = canonicalArticleUrl(rawUrl, policy);
  if (canonicalUrl === undefined) return undefined;
  const rawTitle = decodeOptionalString(entry.title);
  if (rawTitle === undefined) return undefined;
  const title = rawTitle.trim();
  if (title === "") return undefined;
  const description = (decodeOptionalString(entry.description) ?? "").trim();
  const author = (decodeOptionalString(entry.author) ?? "").trim();
  let image: string | undefined;
  if (typeof entry.image === "string") {
    image = canonicalAssetUrl(entry.image, policy);
  }
  let time: number | undefined;
  if (isNonNegativeInteger(entry.time)) {
    const millis = entry.time * 1000;
    if (Number.isFinite(millis) && !Number.isNaN(new Date(millis).getTime())) {
      time = entry.time;
    }
  }
  const sourcePublishedAt = time !== undefined ? new Date(time * 1000).toISOString() : undefined;
  return {
    id: articleIdFromUrl(canonicalUrl, policy),
    title,
    description,
    author,
    url: canonicalUrl,
    image,
    time,
    sourcePublishedAt,
  };
}

/**
 * Parses one feed page following Project-Sundial `news.rs` semantics:
 * `result.results`, `result.page` (must equal the requested page) and
 * `result.numFound` are required; entries with an invalid URL or blank title
 * are dropped individually; articles are sorted by `time` descending with
 * missing times last.
 */
export function parseFeedPage(
  payload: unknown,
  expectedPage: number,
  policy: SitePolicy = DEFAULT_SITE_POLICY,
): FeedPage {
  if (!Number.isInteger(expectedPage) || expectedPage < 1) {
    throw new UpstreamError("feed_invalid_response", "Feed page number must be >= 1");
  }
  if (!isRecord(payload) || !isRecord(payload.result)) {
    throw new UpstreamError("feed_invalid_response", "Upstream feed response is missing result");
  }
  const result = payload.result;
  if (
    !Array.isArray(result.results) ||
    !isNonNegativeInteger(result.numFound) ||
    typeof result.page !== "number" ||
    !Number.isInteger(result.page)
  ) {
    throw new UpstreamError(
      "feed_invalid_response",
      "Upstream feed response is missing results, page or numFound",
    );
  }
  if (result.page !== expectedPage) {
    throw new UpstreamError(
      "feed_page_mismatch",
      `Upstream feed returned page ${result.page} when page ${expectedPage} was requested`,
    );
  }
  if (result.results.length > FEED_PAGE_SIZE) {
    throw new UpstreamError(
      "feed_invalid_response",
      `Upstream feed returned more than ${FEED_PAGE_SIZE} results`,
    );
  }
  const articles: FeedArticle[] = [];
  for (const entry of result.results) {
    const article = mapFeedEntry(entry, policy);
    if (article !== undefined) articles.push(article);
  }
  articles.sort((left, right) => {
    if (left.time !== undefined && right.time !== undefined) return right.time - left.time;
    if (left.time !== undefined) return -1;
    if (right.time !== undefined) return 1;
    return 0;
  });
  const numFound = result.numFound;
  const more = expectedPage * FEED_PAGE_SIZE < numFound && result.results.length > 0;
  return { page: expectedPage, numFound, more, articles };
}

async function readLimitedText(
  response: Response,
  maxBytes: number,
  tooLargeCode: UpstreamErrorCode,
): Promise<string> {
  const declaredHeader = response.headers.get("content-length");
  if (declaredHeader !== null) {
    const declared = Number(declaredHeader);
    if (Number.isFinite(declared) && declared > maxBytes) {
      try {
        await response.body?.cancel();
      } catch {
        // ignore cancellation errors
      }
      throw new UpstreamError(tooLargeCode, `Upstream response exceeds ${maxBytes} bytes`);
    }
  }
  if (response.body === null) {
    const buffer = new Uint8Array(await response.arrayBuffer());
    if (buffer.byteLength > maxBytes) {
      throw new UpstreamError(tooLargeCode, `Upstream response exceeds ${maxBytes} bytes`);
    }
    return new TextDecoder().decode(buffer);
  }
  const reader = response.body.getReader();
  const chunks: Uint8Array[] = [];
  let total = 0;
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      if (value === undefined) continue;
      total += value.byteLength;
      if (total > maxBytes) {
        try {
          await reader.cancel();
        } catch {
          // ignore cancellation errors
        }
        throw new UpstreamError(tooLargeCode, `Upstream response exceeds ${maxBytes} bytes`);
      }
      chunks.push(value);
    }
  } finally {
    try {
      reader.releaseLock();
    } catch {
      // ignore release errors
    }
  }
  const merged = new Uint8Array(total);
  let offset = 0;
  for (const chunk of chunks) {
    merged.set(chunk, offset);
    offset += chunk.byteLength;
  }
  return new TextDecoder().decode(merged);
}

export interface FetchFeedPageOptions {
  fetch: FetchLike;
  timeoutMs: number;
  maxBytes?: number | undefined;
  policy?: SitePolicy | undefined;
  userAgent?: string | undefined;
}

/** Fetches and parses one page of the upstream Minecraft news search feed. */
export async function fetchFeedPage(
  sourceUrl: string,
  page: number,
  options: FetchFeedPageOptions,
): Promise<FeedPage> {
  if (!Number.isInteger(page) || page < 1) {
    throw new UpstreamError("feed_invalid_response", "Feed page number must be >= 1");
  }
  let url: URL;
  try {
    url = new URL(sourceUrl);
  } catch {
    throw new UpstreamError("feed_invalid_response", "NEWS_SOURCE_URL is not a valid URL");
  }
  url.searchParams.set("page", String(page));
  const headers: Record<string, string> = {
    Accept: "application/json",
    "User-Agent": options.userAgent ?? USER_AGENT,
  };
  let response: Response;
  try {
    response = await options.fetch(url.href, {
      method: "GET",
      headers,
      signal: AbortSignal.timeout(options.timeoutMs),
    });
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    throw new UpstreamError("feed_network_error", `Upstream feed request failed: ${message}`);
  }
  if (!response.ok) {
    try {
      await response.body?.cancel();
    } catch {
      // ignore cancellation errors
    }
    throw new UpstreamError(
      "feed_http_error",
      `Upstream feed responded with HTTP ${response.status}`,
      response.status,
    );
  }
  let text: string;
  try {
    text = await readLimitedText(
      response,
      options.maxBytes ?? DEFAULT_FEED_MAX_BYTES,
      "feed_invalid_response",
    );
  } catch (error) {
    if (error instanceof UpstreamError) throw error;
    const message = error instanceof Error ? error.message : String(error);
    throw new UpstreamError("feed_network_error", `Failed reading feed response: ${message}`);
  }
  let payload: unknown;
  try {
    payload = JSON.parse(text);
  } catch {
    throw new UpstreamError("feed_invalid_response", "Upstream feed returned malformed JSON");
  }
  return parseFeedPage(payload, page, options.policy ?? DEFAULT_SITE_POLICY);
}

export interface FetchArticleOptions {
  fetch: FetchLike;
  timeoutMs: number;
  maxBytes?: number | undefined;
  policy?: SitePolicy | undefined;
  userAgent?: string | undefined;
}

/** Fetches the HTML of a canonical Minecraft article page with a size cap. */
export async function fetchArticlePage(url: string, options: FetchArticleOptions): Promise<string> {
  const policy = options.policy ?? DEFAULT_SITE_POLICY;
  const canonical = canonicalArticleUrl(url, policy);
  if (canonical === undefined) {
    throw new UpstreamError("article_invalid_url", "Article URL is not an allowed Minecraft URL");
  }
  // Minecraft article pages time out with the feed's custom User-Agent.
  const headers: Record<string, string> = { Accept: "text/html" };
  if (options.userAgent !== undefined) headers["User-Agent"] = options.userAgent;
  let response: Response;
  try {
    response = await options.fetch(canonical, {
      method: "GET",
      headers,
      signal: AbortSignal.timeout(options.timeoutMs),
    });
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    throw new UpstreamError("article_network_error", `Article request failed: ${message}`);
  }
  if (!response.ok) {
    try {
      await response.body?.cancel();
    } catch {
      // ignore cancellation errors
    }
    throw new UpstreamError(
      "article_http_error",
      `Article page responded with HTTP ${response.status}`,
      response.status,
    );
  }
  try {
    return await readLimitedText(
      response,
      options.maxBytes ?? DEFAULT_ARTICLE_MAX_BYTES,
      "article_too_large",
    );
  } catch (error) {
    if (error instanceof UpstreamError) throw error;
    const message = error instanceof Error ? error.message : String(error);
    throw new UpstreamError("article_network_error", `Failed reading article page: ${message}`);
  }
}

/** Fetches up to `maxPages` feed pages, stopping when upstream reports no more. */
export async function fetchFeedArticles(
  sourceUrl: string,
  maxPages: number,
  options: FetchFeedPageOptions,
): Promise<{ articles: FeedArticle[]; pagesFetched: number }> {
  const seen = new Set<string>();
  const articles: FeedArticle[] = [];
  let pagesFetched = 0;
  for (let page = 1; page <= maxPages; page += 1) {
    const result = await fetchFeedPage(sourceUrl, page, options);
    pagesFetched += 1;
    for (const article of result.articles) {
      if (seen.has(article.id)) continue;
      seen.add(article.id);
      articles.push(article);
    }
    if (!result.more) break;
  }
  return { articles, pagesFetched };
}
