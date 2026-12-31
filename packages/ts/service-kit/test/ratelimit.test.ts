// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { createRateLimiter, rateLimitResponse } from "../src/index.ts";
import { createService, readJson, send } from "./helpers.ts";

describe("token bucket rate limiter", () => {
  test("enforces burst, refills over time and reports retry delay", () => {
    let now = 1_000;
    const limiter = createRateLimiter({
      limit: { ratePerSecond: 1, burst: 2 },
      now: () => now,
      autoPrune: false,
    });
    try {
      expect(limiter.allow("client")).toEqual({
        allowed: true,
        retryAfterSeconds: 0,
        remaining: 1,
      });
      expect(limiter.allow("client")).toEqual({
        allowed: true,
        retryAfterSeconds: 0,
        remaining: 0,
      });
      expect(limiter.allow("client")).toEqual({
        allowed: false,
        retryAfterSeconds: 1,
        remaining: 0,
      });
      expect(limiter.allow("other")).toEqual({ allowed: true, retryAfterSeconds: 0, remaining: 1 });

      now += 1_000;
      expect(limiter.allow("client")).toEqual({
        allowed: true,
        retryAfterSeconds: 0,
        remaining: 0,
      });
      expect(limiter.allow("client").allowed).toBe(false);

      now += 10_000;
      expect(limiter.allow("client")).toEqual({
        allowed: true,
        retryAfterSeconds: 0,
        remaining: 1,
      });
      expect(limiter.allow("client")).toEqual({
        allowed: true,
        retryAfterSeconds: 0,
        remaining: 0,
      });
    } finally {
      limiter.close();
    }
  });

  test("retryAfterSeconds rounds up for fractional refills", () => {
    let now = 0;
    const limiter = createRateLimiter({
      limit: { ratePerSecond: 2, burst: 1 },
      now: () => now,
      autoPrune: false,
    });
    try {
      expect(limiter.allow("k").allowed).toBe(true);
      expect(limiter.allow("k")).toEqual({ allowed: false, retryAfterSeconds: 1, remaining: 0 });
      now += 500;
      expect(limiter.allow("k").allowed).toBe(true);
    } finally {
      limiter.close();
    }
  });

  test("prunes idle buckets manually and on a periodic schedule", async () => {
    let now = 0;
    const limiter = createRateLimiter({
      limit: { ratePerSecond: 1, burst: 1 },
      now: () => now,
      autoPrune: false,
      pruneIntervalMs: 100,
      idleTtlMs: 1_000,
    });
    try {
      limiter.allow("old");
      now = 500;
      limiter.allow("fresh");
      expect(limiter.size).toBe(2);
      now = 1_500;
      limiter.prune();
      expect(limiter.size).toBe(1);
      limiter.reset();
      expect(limiter.size).toBe(0);
    } finally {
      limiter.close();
    }

    let clock = 0;
    const periodic = createRateLimiter({
      limit: { ratePerSecond: 1, burst: 1 },
      now: () => clock,
      autoPrune: true,
      pruneIntervalMs: 5,
      idleTtlMs: 20,
    });
    try {
      periodic.allow("x");
      expect(periodic.size).toBe(1);
      clock = 100;
      await new Promise((resolve) => setTimeout(resolve, 25));
      expect(periodic.size).toBe(0);
    } finally {
      periodic.close();
    }
  });

  test("validates options", () => {
    expect(() => createRateLimiter({ limit: { ratePerSecond: 0, burst: 1 } })).toThrow(RangeError);
    expect(() => createRateLimiter({ limit: { ratePerSecond: 1, burst: 0 } })).toThrow(RangeError);
    expect(() =>
      createRateLimiter({ limit: { ratePerSecond: 1, burst: 1 }, pruneIntervalMs: -1 }),
    ).toThrow(RangeError);
  });

  test("rateLimitResponse produces a 429 with Retry-After and works in routes", async () => {
    const error = rateLimitResponse(4);
    expect(error.status).toBe(429);
    expect(error.code).toBe("too_many_requests");
    expect(error.headers["Retry-After"]).toBe("4");

    const app = createService({ name: "limited", version: "0.1.0", openapi: { enabled: false } });
    app.get("/limited", () => {
      throw rateLimitResponse(5);
    });
    const response = await send(app, "/limited", { headers: { "X-Request-ID": "rl-1" } });
    expect(response.status).toBe(429);
    expect(response.headers.get("retry-after")).toBe("5");
    expect(await readJson(response)).toEqual({
      error: {
        code: "too_many_requests",
        message: "Too many requests",
        request_id: "rl-1",
      },
    });
  });
});
