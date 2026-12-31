// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  HttpRecommendedVersionResolver,
  UnavailableRecommendedVersionResolver,
  type FetchLike,
} from "../src/resolver.ts";

interface FetchCall {
  url: string;
  init: RequestInit | undefined;
}

function jsonResponse(payload: unknown, status = 200): Response {
  return new Response(JSON.stringify(payload), {
    status,
    headers: { "content-type": "application/json" },
  });
}

describe("HttpRecommendedVersionResolver", () => {
  test("posts the client context with bearer token and parses recommended version", async () => {
    const calls: FetchCall[] = [];
    const fetchImpl: FetchLike = async (input, init) => {
      calls.push({ url: String(input), init });
      return jsonResponse({ recommended: { version: "1.10.0" } });
    };
    let nowMs = 1_000_000;
    const resolver = new HttpRecommendedVersionResolver({
      baseUrl: "http://updates.internal/",
      token: "internal-token",
      now: () => nowMs,
      fetch: fetchImpl,
    });

    const version = await resolver.resolve({
      version: "1.9.4",
      channel: "release",
      platform: "windows",
      package_kind: "installer",
      install_id: "install-1",
      priority: false,
    });
    expect(version).toBe("1.10.0");
    expect(calls).toHaveLength(1);
    expect(calls[0]?.url).toBe("http://updates.internal/internal/resolve");
    expect(calls[0]?.init?.method).toBe("POST");
    const headers = calls[0]?.init?.headers as Record<string, string>;
    expect(headers.Authorization).toBe("Bearer internal-token");
    expect(JSON.parse(String(calls[0]?.init?.body))).toEqual({
      version: "1.9.4",
      channel: "release",
      platform: "windows",
      package_kind: "installer",
      install_id: "install-1",
      priority: false,
    });

    // Cached result is reused without another fetch within the TTL.
    nowMs += 10_000;
    expect(
      await resolver.resolve({
        version: "1.9.4",
        channel: "release",
        platform: "windows",
        package_kind: "installer",
        install_id: "install-1",
        priority: false,
      }),
    ).toBe("1.10.0");
    expect(calls).toHaveLength(1);

    // Changed context uses a different cache key.
    await resolver.resolve({
      version: "1.9.4",
      channel: "beta",
      platform: "windows",
      package_kind: "installer",
      install_id: "install-1",
      priority: false,
    });
    expect(calls).toHaveLength(2);

    // Expired cache entry refetches.
    nowMs += 31_000;
    await resolver.resolve({
      version: "1.9.4",
      channel: "release",
      platform: "windows",
      package_kind: "installer",
      install_id: "install-1",
      priority: false,
    });
    expect(calls).toHaveLength(3);
  });

  test("caches null recommended versions", async () => {
    let calls = 0;
    const resolver = new HttpRecommendedVersionResolver({
      baseUrl: "http://updates",
      fetch: async () => {
        calls += 1;
        return jsonResponse({ recommended: null });
      },
    });
    const context = { version: "1.9.4", channel: "release" as const };
    expect(await resolver.resolve(context)).toBeNull();
    expect(await resolver.resolve(context)).toBeNull();
    expect(calls).toBe(1);
  });

  test("caches failures and throws", async () => {
    let calls = 0;
    let nowMs = 0;
    const resolver = new HttpRecommendedVersionResolver({
      baseUrl: "http://updates",
      now: () => nowMs,
      fetch: async () => {
        calls += 1;
        return jsonResponse({ error: "boom" }, 503);
      },
    });
    const context = { version: "1.9.4", channel: "release" as const };
    await expect(resolver.resolve(context)).rejects.toThrow("HTTP 503");
    await expect(resolver.resolve(context)).rejects.toThrow("HTTP 503");
    expect(calls).toBe(1);

    nowMs += 31_000;
    await expect(resolver.resolve(context)).rejects.toThrow("HTTP 503");
    expect(calls).toBe(2);
  });

  test("rejects malformed payloads and invalid versions", async () => {
    const malformed = new HttpRecommendedVersionResolver({
      baseUrl: "http://updates",
      fetch: async () => jsonResponse({}),
    });
    await expect(malformed.resolve({ version: "1.0.0", channel: "release" })).rejects.toThrow(
      "unexpected payload",
    );

    const invalidVersion = new HttpRecommendedVersionResolver({
      baseUrl: "http://updates",
      fetch: async () => jsonResponse({ recommended: { version: "not-semver" } }),
    });
    await expect(invalidVersion.resolve({ version: "1.0.0", channel: "release" })).rejects.toThrow(
      "non-SemVer",
    );
  });

  test("omits Authorization when no token is configured", async () => {
    let observedHeaders: Record<string, string> = {};
    const resolver = new HttpRecommendedVersionResolver({
      baseUrl: "http://updates",
      fetch: async (_input, init) => {
        observedHeaders = (init?.headers ?? {}) as Record<string, string>;
        return jsonResponse({ recommended: null });
      },
    });
    await resolver.resolve({ version: "1.0.0", channel: "release" });
    expect(observedHeaders.Authorization).toBeUndefined();
  });

  test("UnavailableRecommendedVersionResolver throws", async () => {
    const resolver = new UnavailableRecommendedVersionResolver();
    await expect(resolver.resolve({ version: "1.0.0", channel: "release" })).rejects.toThrow(
      "not configured",
    );
  });
});
