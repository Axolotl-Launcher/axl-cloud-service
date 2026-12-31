// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  ApiError,
  assertBearer,
  badRequest,
  createLogger,
  createService,
  type Logger,
  type OpenApiOptions,
  type ServiceInstance,
} from "@axl-cloud/service-kit";
import { configSummary, type AppConfig } from "./config.ts";
import {
  ArticleNotFoundError,
  NewsPipeline,
  SyncInProgressError,
  WithdrawError,
} from "./pipeline.ts";
import { UpstreamError } from "./upstream.ts";
import { isRecord, type RunSummary } from "./types.ts";

export const SERVICE_NAME = "axl-news-pipeline";

const LANGUAGE_TAG_RE = /^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$/;
const ARTICLE_ID_RE = /^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$/;

export interface CreateAppDependencies {
  pipeline: NewsPipeline;
  config?: AppConfig | undefined;
  logger?: Logger | undefined;
  now?: (() => Date) | undefined;
  openapi?: OpenApiOptions | undefined;
  version?: string | undefined;
}

function mapPipelineError(error: unknown): unknown {
  if (error instanceof SyncInProgressError) {
    return new ApiError(409, "sync_in_progress", error.message);
  }
  if (error instanceof ArticleNotFoundError) {
    return new ApiError(404, "article_not_found", error.message);
  }
  if (error instanceof WithdrawError) {
    if (error.code === "auth_unconfigured") {
      return new ApiError(503, "auth_unconfigured", error.message);
    }
    return new ApiError(502, "withdraw_failed", error.message);
  }
  if (error instanceof UpstreamError) {
    return new ApiError(502, error.code, error.message);
  }
  return error;
}

function normalizeJsonBody(rawBody: unknown): Record<string, unknown> {
  if (rawBody === undefined || rawBody === null) return {};
  if (typeof rawBody === "string") {
    if (rawBody.trim() === "") return {};
    let parsed: unknown;
    try {
      parsed = JSON.parse(rawBody) as unknown;
    } catch {
      throw badRequest("invalid_json", "Request body must be valid JSON");
    }
    if (!isRecord(parsed)) {
      throw badRequest("invalid_body", "Request body must be a JSON object");
    }
    return parsed;
  }
  if (isRecord(rawBody)) return rawBody;
  throw badRequest("invalid_body", "Request body must be a JSON object");
}

function parseArticleId(raw: string | undefined): string {
  const id = (raw ?? "").trim();
  if (id === "" || !ARTICLE_ID_RE.test(id)) {
    throw badRequest(
      "invalid_article_id",
      "Article id must be 1-200 characters of [A-Za-z0-9._-] starting with an alphanumeric",
    );
  }
  return id;
}

/**
 * Creates the internal ops HTTP API (`axl-news-pipeline`).
 *
 * `/healthz`, `/readyz` and `/metrics` are provided by `@axl-cloud/service-kit`.
 * Every `/internal/*` route requires `Authorization: Bearer
 * <INTERNAL_SERVICE_TOKEN>` (503 `auth_unconfigured` when the token is unset,
 * 401 `unauthorized` when missing/wrong). Success responses are JSON objects;
 * errors use the shared `ErrorEnvelope`.
 */
export function createApp(deps: CreateAppDependencies): ServiceInstance {
  const pipeline = deps.pipeline;
  const config = deps.config ?? pipeline.config;
  const logger =
    deps.logger ??
    createLogger({
      service: SERVICE_NAME,
      level: config.logLevel,
      base: { version: config.serviceVersion },
    });
  const version = deps.version ?? config.serviceVersion;
  const now = deps.now ?? (() => new Date());

  const serviceOptions = {
    name: SERVICE_NAME,
    version,
    logLevel: config.logLevel,
    logger,
    readinessChecks: [
      {
        name: "state_store",
        check: () => pipeline.checkReady(),
      },
    ],
    ...(deps.openapi !== undefined ? { openapi: deps.openapi } : {}),
  };
  const app = createService(serviceOptions);

  const requireInternalAuth = (request: Request): void => {
    assertBearer(request, config.internalServiceToken);
  };

  app.post("/internal/sync", async ({ request, body: rawBody }): Promise<RunSummary> => {
    requireInternalAuth(request);
    const body = normalizeJsonBody(rawBody);
    let dryRun = false;
    if (body["dry_run"] !== undefined) {
      if (typeof body["dry_run"] !== "boolean") {
        throw badRequest("validation_failed", "dry_run must be a boolean");
      }
      dryRun = body["dry_run"];
    }
    let maxArticles: number | undefined;
    if (body["max_articles"] !== undefined) {
      const value = body["max_articles"];
      if (typeof value !== "number" || !Number.isInteger(value) || value < 1 || value > 1000) {
        throw badRequest("validation_failed", "max_articles must be an integer between 1 and 1000");
      }
      maxArticles = value;
    }
    try {
      return await pipeline.runSync({ dryRun, maxArticles });
    } catch (error) {
      throw mapPipelineError(error);
    }
  });

  app.get("/internal/status", async ({ request }) => {
    requireInternalAuth(request);
    let status;
    try {
      status = await pipeline.getStatus();
    } catch (error) {
      throw mapPipelineError(error);
    }
    return {
      service: SERVICE_NAME,
      version,
      now: now().toISOString(),
      running: status.running,
      config: configSummary(config),
      counts: status.counts,
      runs: status.runs,
      articles: status.articles,
    };
  });

  app.post("/internal/retranslate/:id", async ({ request, params }): Promise<RunSummary> => {
    requireInternalAuth(request);
    const id = parseArticleId(params.id);
    try {
      return await pipeline.retranslate(id);
    } catch (error) {
      throw mapPipelineError(error);
    }
  });

  app.post("/internal/withdraw/:id", async ({ request, params, body: rawBody }) => {
    requireInternalAuth(request);
    const id = parseArticleId(params.id);
    const body = normalizeJsonBody(rawBody);
    let lang: string | undefined;
    if (body["lang"] !== undefined) {
      if (typeof body["lang"] !== "string" || !LANGUAGE_TAG_RE.test(body["lang"])) {
        throw badRequest("validation_failed", "lang must be a valid language tag");
      }
      lang = body["lang"];
    }
    try {
      return await pipeline.withdraw(id, lang);
    } catch (error) {
      throw mapPipelineError(error);
    }
  });

  return app;
}
