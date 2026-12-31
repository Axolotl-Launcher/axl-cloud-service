// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { AnnouncementChannel } from "./model.ts";
import type { Logger } from "@axl-cloud/service-kit";
import { parseSemVer } from "./semver.ts";

export interface RecommendedVersionResolveContext {
  version: string;
  channel: AnnouncementChannel;
  platform?: string | undefined;
  package_kind?: string | undefined;
  install_id?: string | undefined;
  priority?: boolean | undefined;
}

/**
 * Resolves the launcher version currently recommended for a client context.
 * Implementations return the recommended SemVer version, or null when no
 * update is recommended. Transport/upstream failures must throw.
 */
export interface RecommendedVersionResolver {
  resolve(context: RecommendedVersionResolveContext): Promise<string | null>;
}

/** Resolver used when `UPDATES_INTERNAL_URL` is not configured. */
export class UnavailableRecommendedVersionResolver implements RecommendedVersionResolver {
  async resolve(_context: RecommendedVersionResolveContext): Promise<string | null> {
    throw new Error("Recommended version resolver is not configured");
  }
}

export type FetchLike = (input: string | URL | Request, init?: RequestInit) => Promise<Response>;

export interface HttpRecommendedVersionResolverOptions {
  baseUrl: string;
  token?: string | undefined;
  timeoutMs?: number;
  cacheTtlMs?: number;
  cacheMaxEntries?: number;
  now?: () => number;
  fetch?: FetchLike;
  logger?: Logger;
}

type CacheEntry =
  | { ok: true; version: string | null; expiresAt: number }
  | { ok: false; message: string; expiresAt: number };

interface ResolveRequestBody {
  version: string;
  channel: AnnouncementChannel;
  platform: string | null;
  package_kind: string | null;
  install_id: string | null;
  priority: boolean;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/**
 * HTTP client for the updates service internal resolve endpoint
 * (`POST {UPDATES_INTERNAL_URL}/internal/resolve`). Successful and failed
 * results are cached for `cacheTtlMs` (30 s by default), keyed by the full
 * client context.
 */
export class HttpRecommendedVersionResolver implements RecommendedVersionResolver {
  private readonly baseUrl: string;
  private readonly token: string | undefined;
  private readonly timeoutMs: number;
  private readonly cacheTtlMs: number;
  private readonly cacheMaxEntries: number;
  private readonly now: () => number;
  private readonly fetchImpl: FetchLike;
  private readonly logger: Logger | undefined;
  private readonly cache = new Map<string, CacheEntry>();

  constructor(options: HttpRecommendedVersionResolverOptions) {
    this.baseUrl = options.baseUrl.replace(/\/+$/, "");
    this.token = options.token;
    this.timeoutMs = options.timeoutMs ?? 2000;
    this.cacheTtlMs = options.cacheTtlMs ?? 30_000;
    this.cacheMaxEntries = options.cacheMaxEntries ?? 1000;
    this.now = options.now ?? (() => Date.now());
    this.fetchImpl = options.fetch ?? ((input, init) => globalThis.fetch(input, init));
    this.logger = options.logger;
  }

  private cacheKey(context: RecommendedVersionResolveContext): string {
    return JSON.stringify([
      context.version,
      context.channel,
      context.platform ?? null,
      context.package_kind ?? null,
      context.install_id ?? null,
      context.priority ?? false,
    ]);
  }

  private store(key: string, entry: CacheEntry): void {
    if (this.cache.size >= this.cacheMaxEntries && !this.cache.has(key)) {
      const oldest = this.cache.keys().next();
      if (oldest.done !== true) this.cache.delete(oldest.value);
    }
    this.cache.set(key, entry);
  }

  private async fetchRecommendedVersion(
    context: RecommendedVersionResolveContext,
  ): Promise<string | null> {
    const body: ResolveRequestBody = {
      version: context.version,
      channel: context.channel,
      platform: context.platform ?? null,
      package_kind: context.package_kind ?? null,
      install_id: context.install_id ?? null,
      priority: context.priority ?? false,
    };
    const headers: Record<string, string> = {
      "Content-Type": "application/json",
      Accept: "application/json",
    };
    if (this.token !== undefined && this.token !== "") {
      headers.Authorization = `Bearer ${this.token}`;
    }
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), this.timeoutMs);
    try {
      const response = await this.fetchImpl(`${this.baseUrl}/internal/resolve`, {
        method: "POST",
        headers,
        body: JSON.stringify(body),
        signal: controller.signal,
      });
      if (!response.ok) {
        throw new Error(`updates resolve endpoint returned HTTP ${response.status}`);
      }
      let payload: unknown;
      try {
        payload = await response.json();
      } catch {
        throw new Error("updates resolve endpoint returned invalid JSON");
      }
      if (!isRecord(payload) || !("recommended" in payload)) {
        throw new Error("updates resolve endpoint returned an unexpected payload");
      }
      const recommended = payload.recommended;
      if (recommended === null) return null;
      if (!isRecord(recommended) || typeof recommended.version !== "string") {
        throw new Error("updates resolve endpoint returned an invalid recommended version");
      }
      const version = recommended.version.trim();
      if (parseSemVer(version) === undefined) {
        throw new Error("updates resolve endpoint returned a non-SemVer recommended version");
      }
      return version;
    } finally {
      clearTimeout(timer);
    }
  }

  async resolve(context: RecommendedVersionResolveContext): Promise<string | null> {
    const key = this.cacheKey(context);
    const nowMs = this.now();
    const cached = this.cache.get(key);
    if (cached !== undefined) {
      if (cached.expiresAt > nowMs) {
        if (cached.ok) return cached.version;
        throw new Error(cached.message);
      }
      this.cache.delete(key);
    }

    try {
      const version = await this.fetchRecommendedVersion(context);
      this.store(key, { ok: true, version, expiresAt: nowMs + this.cacheTtlMs });
      return version;
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      this.store(key, { ok: false, message, expiresAt: nowMs + this.cacheTtlMs });
      this.logger?.warn("recommended_version_resolve_failed", {
        error_message: message,
        cache_ttl_ms: this.cacheTtlMs,
      });
      throw error instanceof Error ? error : new Error(message);
    }
  }
}
