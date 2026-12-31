// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { tooManyRequests, type ApiError } from "./errors.ts";

/** Token bucket parameters. */
export interface RateLimit {
  /** Tokens replenished per second. */
  ratePerSecond: number;
  /** Maximum tokens (burst size). */
  burst: number;
}

/** Options for {@link createRateLimiter}. */
export interface RateLimiterOptions {
  limit: RateLimit;
  /** Injectable clock in milliseconds, primarily for tests. Defaults to `Date.now`. */
  now?: () => number;
  /** Interval between pruning passes in milliseconds. Defaults to 60 000. */
  pruneIntervalMs?: number;
  /** Buckets idle for longer than this are pruned. Defaults to 600 000. */
  idleTtlMs?: number;
  /** When false, no background interval is scheduled (lazy pruning still runs). Defaults to true. */
  autoPrune?: boolean;
}

/** Result of a single token bucket check. */
export interface RateLimitResult {
  allowed: boolean;
  /** Whole seconds to wait before retrying (0 when allowed). */
  retryAfterSeconds: number;
  /** Whole tokens left after this check. */
  remaining: number;
}

/** In-memory token bucket limiter keyed by arbitrary strings. */
export interface TokenBucketRateLimiter {
  allow(key: string): RateLimitResult;
  /** Removes buckets idle longer than `idleTtlMs`. */
  prune(): void;
  /** Clears one bucket or all buckets. */
  reset(key?: string): void;
  /** Stops the background pruning timer. Safe to call multiple times. */
  close(): void;
  readonly size: number;
}

interface Bucket {
  tokens: number;
  lastRefillMs: number;
  lastAccessMs: number;
}

function unrefTimer(handle: unknown): void {
  const timer = handle as { unref?: () => void };
  if (typeof timer.unref === "function") timer.unref();
}

/**
 * Creates a token bucket rate limiter. `allow(key)` refills the bucket based
 * on elapsed time, consumes one token when available, and returns the retry
 * delay when empty. Idle buckets are pruned lazily on access, periodically by
 * a timer (unless disabled) and on demand via `prune()`.
 */
export function createRateLimiter(options: RateLimiterOptions): TokenBucketRateLimiter {
  const ratePerSecond = options.limit.ratePerSecond;
  const burst = options.limit.burst;
  if (!Number.isFinite(ratePerSecond) || ratePerSecond <= 0) {
    throw new RangeError("ratePerSecond must be a positive finite number");
  }
  if (!Number.isFinite(burst) || burst < 1) {
    throw new RangeError("burst must be a finite number >= 1");
  }
  const pruneIntervalMs = options.pruneIntervalMs ?? 60_000;
  const idleTtlMs = options.idleTtlMs ?? 600_000;
  if (!Number.isFinite(pruneIntervalMs) || pruneIntervalMs < 0) {
    throw new RangeError("pruneIntervalMs must be a non-negative finite number");
  }
  if (!Number.isFinite(idleTtlMs) || idleTtlMs < 0) {
    throw new RangeError("idleTtlMs must be a non-negative finite number");
  }

  const now = options.now ?? (() => Date.now());
  const buckets = new Map<string, Bucket>();
  let lastPruneMs = now();
  let closed = false;

  const pruneAt = (current: number): void => {
    for (const [key, bucket] of buckets) {
      if (current - bucket.lastAccessMs > idleTtlMs) buckets.delete(key);
    }
    lastPruneMs = current;
  };

  const maybePrune = (current: number): void => {
    if (pruneIntervalMs > 0 && current - lastPruneMs >= pruneIntervalMs) pruneAt(current);
  };

  let timer: ReturnType<typeof setInterval> | undefined;
  if (options.autoPrune !== false && pruneIntervalMs > 0) {
    timer = setInterval(() => {
      pruneAt(now());
    }, pruneIntervalMs);
    unrefTimer(timer);
  }

  return {
    allow(key: string): RateLimitResult {
      const current = now();
      maybePrune(current);
      let bucket = buckets.get(key);
      if (bucket === undefined) {
        bucket = { tokens: burst, lastRefillMs: current, lastAccessMs: current };
        buckets.set(key, bucket);
      } else {
        const elapsedMs = current - bucket.lastRefillMs;
        if (elapsedMs > 0) {
          bucket.tokens = Math.min(burst, bucket.tokens + (elapsedMs / 1000) * ratePerSecond);
          bucket.lastRefillMs = current;
        }
        bucket.lastAccessMs = current;
      }
      if (bucket.tokens >= 1 - 1e-9) {
        bucket.tokens = Math.max(0, bucket.tokens - 1);
        return { allowed: true, retryAfterSeconds: 0, remaining: Math.floor(bucket.tokens + 1e-9) };
      }
      const deficit = 1 - bucket.tokens;
      return {
        allowed: false,
        retryAfterSeconds: Math.max(1, Math.ceil(deficit / ratePerSecond)),
        remaining: 0,
      };
    },

    prune(): void {
      pruneAt(now());
    },

    reset(key?: string): void {
      if (key === undefined) buckets.clear();
      else buckets.delete(key);
    },

    close(): void {
      if (closed) return;
      closed = true;
      if (timer !== undefined) {
        clearInterval(timer);
        timer = undefined;
      }
    },

    get size(): number {
      return buckets.size;
    },
  };
}

/** Builds the 429 `ApiError` carrying `Retry-After` for a rate-limited request. */
export function rateLimitResponse(retryAfterSeconds: number, message?: string): ApiError {
  return message === undefined
    ? tooManyRequests(retryAfterSeconds)
    : tooManyRequests(retryAfterSeconds, message);
}
