// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  intEnv,
  optionalEnv,
  parseLogLevel,
  type EnvSource,
  type LogLevel,
} from "@axl-cloud/service-kit";
import { hasUrlCredentials } from "./extract.ts";
import { bundledGlossaryPath } from "./glossary.ts";
import { DEFAULT_NEWS_SITE_BASE, DEFAULT_NEWS_SOURCE_URL } from "./upstream.ts";
import type { TranslationProvider } from "./types.ts";

export const DEFAULT_HOST = "0.0.0.0";
export const DEFAULT_PORT = 8088;
export const DEFAULT_SERVICE_VERSION = "0.1.0";
export const DEFAULT_NEWS_INTERNAL_URL = "http://127.0.0.1:8086";
export const DEFAULT_SYNC_INTERVAL_SECONDS = 15 * 60;
export const DEFAULT_MAX_ARTICLES_PER_RUN = 10;
export const DEFAULT_MAX_TOKENS_PER_RUN = 60000;
export const DEFAULT_MAX_PAGES_PER_RUN = 1;
export const DEFAULT_FETCH_TIMEOUT_MS = 20_000;
export const DEFAULT_UPSTREAM_TIMEOUT_MS = 20_000;
export const DEFAULT_TRANSLATOR: TranslationProvider = "openai-compatible";
export const DEFAULT_PROMPT_VERSION = "zh-CN-v1";
export const DEFAULT_STATE_PATH = "./instance/news-pipeline-state.json";
export const DEFAULT_TARGET_LANG = "zh-CN";

const LANGUAGE_TAG_RE = /^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$/;
const MAX_INTERVAL_MS = 2_147_483_647;

export interface AppConfig {
  /** Listen host (always `0.0.0.0`; the ops API is internal-only). */
  host: string;
  port: number;
  logLevel: LogLevel;
  serviceVersion: string;
  newsInternalUrl: string;
  internalServiceToken?: string | undefined;
  newsSourceUrl: string;
  newsSiteBase: string;
  targetLang: string;
  /** Scheduler interval in seconds; `0` disables the scheduler. */
  syncIntervalSeconds: number;
  maxArticlesPerRun: number;
  /** Per-run token budget; `0` disables the budget guardrail. */
  maxTokensPerRun: number;
  maxPagesPerRun: number;
  fetchTimeoutMs: number;
  upstreamTimeoutMs: number;
  translator: TranslationProvider;
  translatorBaseUrl?: string | undefined;
  translatorApiKey?: string | undefined;
  translatorModel?: string | undefined;
  translatorPromptVersion: string;
  /** `undefined` uses the bundled `glossary/zh-CN.json`. */
  glossaryPath?: string | undefined;
  /** `undefined` uses an in-memory state store (explicitly empty env value). */
  statePath?: string | undefined;
}

function invalid(name: string, expectation: string): Error {
  return new Error(`Invalid value for environment variable ${name}: expected ${expectation}`);
}

function validatePort(port: number): number {
  if (!Number.isSafeInteger(port) || port < 1 || port > 65535) {
    throw invalid("PORT", "an integer between 1 and 65535");
  }
  return port;
}

function validateHttpUrl(name: string, value: string, stripTrailingSlash: boolean): string {
  let parsed: URL;
  try {
    parsed = new URL(value.trim());
  } catch {
    throw invalid(name, "an http:// or https:// URL");
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw invalid(name, "an http:// or https:// URL");
  }
  if (parsed.hostname === "") {
    throw invalid(name, "an http:// or https:// URL with a hostname");
  }
  if (hasUrlCredentials(parsed)) {
    throw invalid(name, "a URL without embedded credentials");
  }
  const normalized = parsed.href;
  return stripTrailingSlash ? normalized.replace(/\/+$/g, "") : normalized;
}

function intInRange(name: string, value: number, min: number, max: number): number {
  if (!Number.isSafeInteger(value) || value < min || value > max) {
    throw invalid(name, `an integer between ${min} and ${max}`);
  }
  return value;
}

function parseDurationMs(
  name: string,
  raw: string | undefined,
  fallbackMs: number,
  options: { allowMilliseconds: boolean; allowZero: boolean },
): number {
  if (raw === undefined || raw.trim() === "") return fallbackMs;
  const trimmed = raw.trim().toLowerCase();
  const match = /^(\d+)(ms|s|m|h)?$/.exec(trimmed);
  if (match === null) {
    throw invalid(
      name,
      options.allowMilliseconds
        ? "a non-negative integer with optional ms/s/m/h suffix"
        : "a non-negative integer with optional s/m/h suffix",
    );
  }
  const amount = Number(match[1]);
  const unit = match[2] ?? "s";
  if (unit === "ms" && !options.allowMilliseconds) {
    throw invalid(name, "a non-negative integer with optional s/m/h suffix");
  }
  if (!Number.isSafeInteger(amount)) {
    throw invalid(name, "a duration within the supported range");
  }
  const multiplier = unit === "ms" ? 1 : unit === "s" ? 1000 : unit === "m" ? 60_000 : 3_600_000;
  const millis = amount * multiplier;
  if (!Number.isSafeInteger(millis) || millis > MAX_INTERVAL_MS) {
    throw invalid(name, "a duration within the supported range");
  }
  if (!options.allowZero && millis === 0) {
    throw invalid(name, "a positive duration");
  }
  return millis;
}

function parseOptionalString(env: EnvSource, name: string): string | undefined {
  const value = optionalEnv(name, env);
  if (value === undefined) return undefined;
  const trimmed = value.trim();
  return trimmed === "" ? undefined : trimmed;
}

/**
 * Loads and validates pipeline configuration from environment variables.
 * Errors name the offending variable and never echo its value.
 */
export function loadConfig(env: EnvSource = process.env): AppConfig {
  const host = DEFAULT_HOST;
  const port = validatePort(intEnv("PORT", DEFAULT_PORT, env));
  const logLevel = parseLogLevel(optionalEnv("LOG_LEVEL", env), "info");
  const serviceVersion = parseOptionalString(env, "SERVICE_VERSION") ?? DEFAULT_SERVICE_VERSION;
  if (serviceVersion.length > 64) {
    throw invalid("SERVICE_VERSION", "a string of at most 64 characters");
  }

  const newsInternalUrl = validateHttpUrl(
    "NEWS_INTERNAL_URL",
    parseOptionalString(env, "NEWS_INTERNAL_URL") ?? DEFAULT_NEWS_INTERNAL_URL,
    true,
  );
  const internalServiceToken = parseOptionalString(env, "INTERNAL_SERVICE_TOKEN");
  const newsSourceUrl = validateHttpUrl(
    "NEWS_SOURCE_URL",
    parseOptionalString(env, "NEWS_SOURCE_URL") ?? DEFAULT_NEWS_SOURCE_URL,
    false,
  );
  const newsSiteBase = validateHttpUrl(
    "NEWS_SITE_BASE",
    parseOptionalString(env, "NEWS_SITE_BASE") ?? DEFAULT_NEWS_SITE_BASE,
    true,
  );

  const targetLang = parseOptionalString(env, "NEWS_TARGET_LANG") ?? DEFAULT_TARGET_LANG;
  if (!LANGUAGE_TAG_RE.test(targetLang) || targetLang.length > 35) {
    throw invalid("NEWS_TARGET_LANG", "a BCP 47-like language tag such as zh-CN");
  }

  const syncIntervalMs = parseDurationMs(
    "NEWS_SYNC_INTERVAL",
    env["NEWS_SYNC_INTERVAL"],
    DEFAULT_SYNC_INTERVAL_SECONDS * 1000,
    { allowMilliseconds: false, allowZero: true },
  );
  const syncIntervalSeconds = syncIntervalMs / 1000;

  const maxArticlesPerRun = intInRange(
    "NEWS_MAX_ARTICLES_PER_RUN",
    intEnv("NEWS_MAX_ARTICLES_PER_RUN", DEFAULT_MAX_ARTICLES_PER_RUN, env),
    1,
    1000,
  );
  const maxTokensPerRun = intInRange(
    "NEWS_MAX_TOKENS_PER_RUN",
    intEnv("NEWS_MAX_TOKENS_PER_RUN", DEFAULT_MAX_TOKENS_PER_RUN, env),
    0,
    100_000_000,
  );
  const maxPagesPerRun = intInRange(
    "NEWS_MAX_PAGES_PER_RUN",
    intEnv("NEWS_MAX_PAGES_PER_RUN", DEFAULT_MAX_PAGES_PER_RUN, env),
    1,
    100,
  );
  const fetchTimeoutMs = parseDurationMs(
    "NEWS_FETCH_TIMEOUT",
    env["NEWS_FETCH_TIMEOUT"],
    DEFAULT_FETCH_TIMEOUT_MS,
    { allowMilliseconds: true, allowZero: false },
  );
  const upstreamTimeoutMs = parseDurationMs(
    "NEWS_UPSTREAM_TIMEOUT",
    env["NEWS_UPSTREAM_TIMEOUT"],
    DEFAULT_UPSTREAM_TIMEOUT_MS,
    { allowMilliseconds: true, allowZero: false },
  );

  const translatorRaw = (
    parseOptionalString(env, "NEWS_TRANSLATOR") ?? DEFAULT_TRANSLATOR
  ).toLowerCase();
  if (translatorRaw !== "openai-compatible" && translatorRaw !== "mock") {
    throw invalid("NEWS_TRANSLATOR", "one of: openai-compatible, mock");
  }
  const translator: TranslationProvider = translatorRaw;

  const rawBaseUrl = parseOptionalString(env, "NEWS_TRANSLATOR_BASE_URL");
  const translatorBaseUrl =
    rawBaseUrl !== undefined
      ? validateHttpUrl("NEWS_TRANSLATOR_BASE_URL", rawBaseUrl, true)
      : undefined;
  const translatorApiKey = parseOptionalString(env, "NEWS_TRANSLATOR_API_KEY");
  const translatorModel = parseOptionalString(env, "NEWS_TRANSLATOR_MODEL");
  if (translatorModel !== undefined && translatorModel.length > 200) {
    throw invalid("NEWS_TRANSLATOR_MODEL", "a string of at most 200 characters");
  }
  if (translator === "openai-compatible") {
    if (translatorBaseUrl === undefined) {
      throw new Error(
        "Missing required environment variable: NEWS_TRANSLATOR_BASE_URL (required when NEWS_TRANSLATOR=openai-compatible)",
      );
    }
    if (translatorModel === undefined) {
      throw new Error(
        "Missing required environment variable: NEWS_TRANSLATOR_MODEL (required when NEWS_TRANSLATOR=openai-compatible)",
      );
    }
  }

  const translatorPromptVersion =
    parseOptionalString(env, "NEWS_TRANSLATOR_PROMPT_VERSION") ?? DEFAULT_PROMPT_VERSION;
  if (translatorPromptVersion.length > 100) {
    throw invalid("NEWS_TRANSLATOR_PROMPT_VERSION", "a string of at most 100 characters");
  }

  const glossaryPath = parseOptionalString(env, "NEWS_GLOSSARY_PATH") ?? bundledGlossaryPath();

  // Explicitly empty NEWS_STATE_PATH disables file persistence (in-memory).
  const rawStatePath = env["NEWS_STATE_PATH"];
  let statePath: string | undefined;
  if (rawStatePath === undefined) {
    statePath = DEFAULT_STATE_PATH;
  } else if (rawStatePath.trim() === "") {
    statePath = undefined;
  } else {
    statePath = rawStatePath.trim();
  }

  return {
    host,
    port,
    logLevel,
    serviceVersion,
    newsInternalUrl,
    internalServiceToken,
    newsSourceUrl,
    newsSiteBase,
    targetLang,
    syncIntervalSeconds,
    maxArticlesPerRun,
    maxTokensPerRun,
    maxPagesPerRun,
    fetchTimeoutMs,
    upstreamTimeoutMs,
    translator,
    translatorBaseUrl,
    translatorApiKey,
    translatorModel,
    translatorPromptVersion,
    glossaryPath,
    statePath,
  };
}

/** Non-secret configuration summary safe to expose on `/internal/status`. */
export function configSummary(config: AppConfig): Record<string, unknown> {
  return {
    host: config.host,
    port: config.port,
    service_version: config.serviceVersion,
    log_level: config.logLevel,
    news_internal_url: config.newsInternalUrl,
    internal_service_token_configured: config.internalServiceToken !== undefined,
    news_source_url: config.newsSourceUrl,
    news_site_base: config.newsSiteBase,
    target_lang: config.targetLang,
    sync_interval_seconds: config.syncIntervalSeconds,
    max_articles_per_run: config.maxArticlesPerRun,
    max_tokens_per_run: config.maxTokensPerRun,
    max_pages_per_run: config.maxPagesPerRun,
    fetch_timeout_ms: config.fetchTimeoutMs,
    upstream_timeout_ms: config.upstreamTimeoutMs,
    translator: config.translator,
    translator_base_url: config.translatorBaseUrl ?? null,
    translator_model: config.translatorModel ?? null,
    translator_api_key_configured: config.translatorApiKey !== undefined,
    translator_prompt_version: config.translatorPromptVersion,
    glossary_path: config.glossaryPath ?? "bundled:glossary/zh-CN.json",
    state_path: config.statePath ?? "memory",
  };
}
