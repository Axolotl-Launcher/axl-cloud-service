// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  configSummary,
  DEFAULT_FETCH_TIMEOUT_MS,
  DEFAULT_MAX_ARTICLES_PER_RUN,
  DEFAULT_MAX_PAGES_PER_RUN,
  DEFAULT_MAX_TOKENS_PER_RUN,
  DEFAULT_NEWS_INTERNAL_URL,
  DEFAULT_PORT,
  DEFAULT_PROMPT_VERSION,
  DEFAULT_STATE_PATH,
  DEFAULT_SYNC_INTERVAL_SECONDS,
  DEFAULT_TARGET_LANG,
  DEFAULT_UPSTREAM_TIMEOUT_MS,
  loadConfig,
} from "../src/config.ts";
import { DEFAULT_NEWS_SITE_BASE, DEFAULT_NEWS_SOURCE_URL } from "../src/upstream.ts";

function expectThrowsToMention(fn: () => unknown, needle: string): void {
  let message = "";
  try {
    fn();
  } catch (error) {
    message = error instanceof Error ? error.message : String(error);
  }
  expect(message).toContain(needle);
}

describe("loadConfig", () => {
  test("applies documented defaults with mock translator", () => {
    const config = loadConfig({ NEWS_TRANSLATOR: "mock" });
    expect(config.host).toBe("0.0.0.0");
    expect(config.port).toBe(DEFAULT_PORT);
    expect(config.logLevel).toBe("info");
    expect(config.serviceVersion).toBe("0.1.0");
    expect(config.newsInternalUrl).toBe(DEFAULT_NEWS_INTERNAL_URL);
    expect(config.internalServiceToken).toBeUndefined();
    expect(config.newsSourceUrl).toBe(DEFAULT_NEWS_SOURCE_URL);
    expect(config.newsSiteBase).toBe(DEFAULT_NEWS_SITE_BASE);
    expect(config.targetLang).toBe(DEFAULT_TARGET_LANG);
    expect(config.syncIntervalSeconds).toBe(DEFAULT_SYNC_INTERVAL_SECONDS);
    expect(config.maxArticlesPerRun).toBe(DEFAULT_MAX_ARTICLES_PER_RUN);
    expect(config.maxTokensPerRun).toBe(DEFAULT_MAX_TOKENS_PER_RUN);
    expect(config.maxPagesPerRun).toBe(DEFAULT_MAX_PAGES_PER_RUN);
    expect(config.fetchTimeoutMs).toBe(DEFAULT_FETCH_TIMEOUT_MS);
    expect(config.upstreamTimeoutMs).toBe(DEFAULT_UPSTREAM_TIMEOUT_MS);
    expect(config.translator).toBe("mock");
    expect(config.translatorPromptVersion).toBe(DEFAULT_PROMPT_VERSION);
    expect(config.glossaryPath).toContain("zh-CN.json");
    expect(config.statePath).toBe(DEFAULT_STATE_PATH);
  });

  test("empty NEWS_STATE_PATH selects in-memory state, unset uses the default file", () => {
    expect(loadConfig({ NEWS_TRANSLATOR: "mock", NEWS_STATE_PATH: "" }).statePath).toBeUndefined();
    expect(
      loadConfig({ NEWS_TRANSLATOR: "mock", NEWS_STATE_PATH: "  " }).statePath,
    ).toBeUndefined();
    expect(loadConfig({ NEWS_TRANSLATOR: "mock" }).statePath).toBe(DEFAULT_STATE_PATH);
    expect(
      loadConfig({ NEWS_TRANSLATOR: "mock", NEWS_STATE_PATH: "/tmp/state.json" }).statePath,
    ).toBe("/tmp/state.json");
  });

  test("defaults translator to openai-compatible and requires base URL and model", () => {
    expectThrowsToMention(() => loadConfig({}), "NEWS_TRANSLATOR_BASE_URL");
    expectThrowsToMention(
      () => loadConfig({ NEWS_TRANSLATOR_BASE_URL: "https://api.example.com/v1" }),
      "NEWS_TRANSLATOR_MODEL",
    );
    const config = loadConfig({
      NEWS_TRANSLATOR_BASE_URL: "https://api.example.com/v1/",
      NEWS_TRANSLATOR_MODEL: "gpt-test",
      NEWS_TRANSLATOR_API_KEY: "sk-test",
      NEWS_TRANSLATOR_PROMPT_VERSION: "zh-CN-v2",
    });
    expect(config.translator).toBe("openai-compatible");
    expect(config.translatorBaseUrl).toBe("https://api.example.com/v1");
    expect(config.translatorModel).toBe("gpt-test");
    expect(config.translatorApiKey).toBe("sk-test");
    expect(config.translatorPromptVersion).toBe("zh-CN-v2");
  });

  test("reads explicit values", () => {
    const config = loadConfig({
      PORT: "9090",
      LOG_LEVEL: "DEBUG",
      SERVICE_VERSION: "2.3.4",
      NEWS_INTERNAL_URL: "http://news:8086/",
      INTERNAL_SERVICE_TOKEN: "secret",
      NEWS_SITE_BASE: "https://www.minecraft.net/en-us/articles/",
      NEWS_TARGET_LANG: "zh-TW",
      NEWS_SYNC_INTERVAL: "30s",
      NEWS_MAX_ARTICLES_PER_RUN: "3",
      NEWS_MAX_TOKENS_PER_RUN: "0",
      NEWS_MAX_PAGES_PER_RUN: "4",
      NEWS_FETCH_TIMEOUT: "250ms",
      NEWS_UPSTREAM_TIMEOUT: "2m",
      NEWS_TRANSLATOR: "MOCK",
      NEWS_GLOSSARY_PATH: "/tmp/glossary.json",
      NEWS_STATE_PATH: "/tmp/pipeline.json",
    });
    expect(config.port).toBe(9090);
    expect(config.logLevel).toBe("debug");
    expect(config.serviceVersion).toBe("2.3.4");
    expect(config.newsInternalUrl).toBe("http://news:8086");
    expect(config.internalServiceToken).toBe("secret");
    expect(config.newsSiteBase).toBe("https://www.minecraft.net/en-us/articles");
    expect(config.targetLang).toBe("zh-TW");
    expect(config.syncIntervalSeconds).toBe(30);
    expect(config.maxArticlesPerRun).toBe(3);
    expect(config.maxTokensPerRun).toBe(0);
    expect(config.maxPagesPerRun).toBe(4);
    expect(config.fetchTimeoutMs).toBe(250);
    expect(config.upstreamTimeoutMs).toBe(120_000);
    expect(config.translator).toBe("mock");
    expect(config.glossaryPath).toBe("/tmp/glossary.json");
    expect(config.statePath).toBe("/tmp/pipeline.json");
  });

  test("parses NEWS_SYNC_INTERVAL forms and zero disables", () => {
    const cases: Array<[string, number]> = [
      ["0", 0],
      ["900", 900],
      ["900s", 900],
      ["15m", 900],
      ["1h", 3600],
    ];
    for (const [raw, expected] of cases) {
      expect(
        loadConfig({ NEWS_TRANSLATOR: "mock", NEWS_SYNC_INTERVAL: raw }).syncIntervalSeconds,
      ).toBe(expected);
    }
  });

  test("rejects invalid values naming the variable", () => {
    const invalidCases: Array<[Record<string, string>, string]> = [
      [{ NEWS_TRANSLATOR: "mock", PORT: "0" }, "PORT"],
      [{ NEWS_TRANSLATOR: "mock", PORT: "99999" }, "PORT"],
      [{ NEWS_TRANSLATOR: "mock", PORT: "abc" }, "PORT"],
      [{ NEWS_TRANSLATOR: "mock", LOG_LEVEL: "loud" }, "LOG_LEVEL"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_INTERNAL_URL: "ftp://news" }, "NEWS_INTERNAL_URL"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_INTERNAL_URL: "not a url" }, "NEWS_INTERNAL_URL"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_SOURCE_URL: "file:///etc/passwd" }, "NEWS_SOURCE_URL"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_SITE_BASE: "mailto:x@example.com" }, "NEWS_SITE_BASE"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_TARGET_LANG: "not a tag" }, "NEWS_TARGET_LANG"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_SYNC_INTERVAL: "-1" }, "NEWS_SYNC_INTERVAL"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_SYNC_INTERVAL: "1.5m" }, "NEWS_SYNC_INTERVAL"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_SYNC_INTERVAL: "500ms" }, "NEWS_SYNC_INTERVAL"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_MAX_ARTICLES_PER_RUN: "0" }, "NEWS_MAX_ARTICLES_PER_RUN"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_MAX_TOKENS_PER_RUN: "-5" }, "NEWS_MAX_TOKENS_PER_RUN"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_MAX_PAGES_PER_RUN: "0" }, "NEWS_MAX_PAGES_PER_RUN"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_FETCH_TIMEOUT: "0" }, "NEWS_FETCH_TIMEOUT"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_FETCH_TIMEOUT: "soon" }, "NEWS_FETCH_TIMEOUT"],
      [{ NEWS_TRANSLATOR: "mock", NEWS_UPSTREAM_TIMEOUT: "0s" }, "NEWS_UPSTREAM_TIMEOUT"],
      [{ NEWS_TRANSLATOR: "deepl" }, "NEWS_TRANSLATOR"],
      [
        { NEWS_TRANSLATOR: "openai-compatible", NEWS_TRANSLATOR_MODEL: "m" },
        "NEWS_TRANSLATOR_BASE_URL",
      ],
      [
        { NEWS_TRANSLATOR: "openai-compatible", NEWS_TRANSLATOR_BASE_URL: "https://api.test/v1" },
        "NEWS_TRANSLATOR_MODEL",
      ],
      [
        {
          NEWS_TRANSLATOR: "openai-compatible",
          NEWS_TRANSLATOR_BASE_URL: "https://user:" + "pass" + "@api.test/v1",
          NEWS_TRANSLATOR_MODEL: "m",
        },
        "NEWS_TRANSLATOR_BASE_URL",
      ],
    ];
    for (const [env, variable] of invalidCases) {
      expectThrowsToMention(() => loadConfig(env), variable);
    }
  });

  test("configSummary never exposes secrets", () => {
    const config = loadConfig({
      NEWS_TRANSLATOR: "openai-compatible",
      NEWS_TRANSLATOR_BASE_URL: "https://api.example.com/v1",
      NEWS_TRANSLATOR_MODEL: "model-x",
      NEWS_TRANSLATOR_API_KEY: "sk-super-secret",
      INTERNAL_SERVICE_TOKEN: "internal-super-secret",
      NEWS_STATE_PATH: "",
    });
    const summary = configSummary(config);
    const serialized = JSON.stringify(summary);
    expect(serialized).not.toContain("sk-super-secret");
    expect(serialized).not.toContain("internal-super-secret");
    expect(summary["internal_service_token_configured"]).toBe(true);
    expect(summary["translator_api_key_configured"]).toBe(true);
    expect(summary["translator"]).toBe("openai-compatible");
    expect(summary["translator_model"]).toBe("model-x");
    expect(summary["state_path"]).toBe("memory");
    expect(summary["news_source_url"]).toBe(DEFAULT_NEWS_SOURCE_URL);
  });
});
