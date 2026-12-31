// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { createLogger, type EnvSource, type Logger, type LogWriter } from "@axl-cloud/service-kit";
import { loadConfig, type AppConfig } from "./config.ts";
import { loadGlossary, type LoadedGlossary } from "./glossary.ts";
import { NewsPipeline } from "./pipeline.ts";
import { NewsInternalClient } from "./publisher.ts";
import { createStateStore, type StateStore } from "./state.ts";
import { createTranslator } from "./translator.ts";
import { createSitePolicy } from "./upstream.ts";
import type { FetchLike, TranslationProvider, Translator } from "./types.ts";

export interface RuntimeOverrides {
  fetch?: FetchLike | undefined;
  now?: (() => Date) | undefined;
  logger?: Logger | undefined;
  logWriter?: LogWriter | undefined;
  sleep?: ((millis: number) => Promise<void>) | undefined;
  stateStore?: StateStore | undefined;
  translator?: Translator | undefined;
}

export interface Runtime {
  config: AppConfig;
  logger: Logger;
  glossary: LoadedGlossary;
  stateStore: StateStore;
  translator: Translator;
  newsClient: NewsInternalClient;
  pipeline: NewsPipeline;
}

/**
 * Builds the pipeline runtime (config, logger, glossary, state store,
 * translator, news internal API client and pipeline) from environment
 * variables. Used by both the HTTP service entrypoint and the CLI.
 */
export function createRuntime(
  env: EnvSource = process.env,
  overrides: RuntimeOverrides = {},
): Runtime {
  const config = loadConfig(env);
  const fetchImpl: FetchLike = overrides.fetch ?? ((input, init) => fetch(input, init));
  const logger =
    overrides.logger ??
    createLogger({
      service: "axl-news-pipeline",
      level: config.logLevel,
      base: { version: config.serviceVersion },
      ...(overrides.logWriter !== undefined ? { write: overrides.logWriter } : {}),
    });
  const glossary = loadGlossary(config.glossaryPath);
  const stateStore = overrides.stateStore ?? createStateStore(config.statePath);
  const translator = overrides.translator ?? createTranslator(config, { fetch: fetchImpl });
  const provider: TranslationProvider = config.translator;
  if (provider !== "mock" && provider !== "openai-compatible") {
    throw new Error("Unsupported translation provider");
  }
  const newsClient = new NewsInternalClient({
    baseUrl: config.newsInternalUrl,
    token: config.internalServiceToken,
    timeoutMs: config.upstreamTimeoutMs,
    fetch: fetchImpl,
    sleep: overrides.sleep,
  });
  const pipeline = new NewsPipeline({
    config,
    glossary: glossary.terms,
    translator,
    stateStore,
    newsClient,
    fetch: fetchImpl,
    logger,
    now: overrides.now,
    sitePolicy: createSitePolicy(config.newsSiteBase, config.newsSourceUrl),
  });
  return { config, logger, glossary, stateStore, translator, newsClient, pipeline };
}
