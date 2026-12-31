// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { isRecord, type FetchLike, type TranslationMetadata } from "./types.ts";

export type ChangeKind = "published" | "updated";

/** Article payload accepted by `POST /internal/articles/publish`. */
export interface PublishArticle {
  id: string;
  lang: string;
  source_url: string;
  source_title: string;
  author: string;
  image_url?: string | undefined;
  source_published_at: string;
  source_hash: string;
  title: string;
  summary: string;
  body_html: string;
  disclosure: string;
  translation: TranslationMetadata;
  published_at: string;
}

export interface PublishRequest {
  article: PublishArticle;
  change_kind: ChangeKind;
}

export interface PublishSuccess {
  ok: true;
  id: string;
  lang: string;
  revision: number;
  status: string;
  changed: boolean;
}

export interface PublishFailure {
  ok: false;
  errorCode: "publish_rejected" | "publish_failed";
  message: string;
  httpStatus?: number | undefined;
  remoteCode?: string | undefined;
}

export type PublishOutcome = PublishSuccess | PublishFailure;

export interface WithdrawSuccess {
  ok: true;
  httpStatus: number;
  body: unknown;
}

export interface WithdrawFailure {
  ok: false;
  httpStatus?: number | undefined;
  code: string;
  message: string;
  notFound: boolean;
}

export type WithdrawOutcome = WithdrawSuccess | WithdrawFailure;

export interface NewsInternalClientOptions {
  baseUrl: string;
  token?: string | undefined;
  timeoutMs: number;
  fetch: FetchLike;
  /** Number of retries for 5xx/network publish failures. Defaults to 1. */
  retries?: number | undefined;
  retryDelayMs?: number | undefined;
  sleep?: ((millis: number) => Promise<void>) | undefined;
}

function defaultSleep(millis: number): Promise<void> {
  return new Promise((resolve) => {
    setTimeout(resolve, millis);
  });
}

function parseErrorEnvelope(text: string): {
  code?: string | undefined;
  message?: string | undefined;
} {
  if (text.trim() === "") return {};
  try {
    const parsed: unknown = JSON.parse(text);
    if (isRecord(parsed) && isRecord(parsed["error"])) {
      const nested = parsed["error"];
      const code = typeof nested["code"] === "string" ? nested["code"] : undefined;
      const message = typeof nested["message"] === "string" ? nested["message"] : undefined;
      return { code, message };
    }
    if (isRecord(parsed)) {
      const code = typeof parsed["code"] === "string" ? parsed["code"] : undefined;
      const message = typeof parsed["message"] === "string" ? parsed["message"] : undefined;
      return { code, message };
    }
  } catch {
    // non-JSON error body
  }
  return {};
}

function isRetryableStatus(status: number): boolean {
  return status >= 500;
}

/**
 * Client for the news service internal API
 * (`POST /internal/articles/publish`, `POST /internal/articles/{id}/withdraw`).
 *
 * Publish semantics:
 * - 2xx -> success with `{id, lang, revision, status, changed}`;
 * - 4xx -> `publish_rejected` with the upstream error code (no retry);
 * - 5xx/network -> retried once, then `publish_failed`.
 */
export class NewsInternalClient {
  readonly baseUrl: string;
  readonly #token: string | undefined;
  readonly #timeoutMs: number;
  readonly #fetch: FetchLike;
  readonly #retries: number;
  readonly #retryDelayMs: number;
  readonly #sleep: (millis: number) => Promise<void>;

  constructor(options: NewsInternalClientOptions) {
    this.baseUrl = options.baseUrl.replace(/\/+$/g, "");
    this.#token = options.token;
    this.#timeoutMs = options.timeoutMs;
    this.#fetch = options.fetch;
    this.#retries = Math.max(0, options.retries ?? 1);
    this.#retryDelayMs = Math.max(0, options.retryDelayMs ?? 10);
    this.#sleep = options.sleep ?? defaultSleep;
  }

  #hasToken(): boolean {
    return this.#token !== undefined && this.#token.trim() !== "";
  }

  async publish(article: PublishArticle, changeKind: ChangeKind): Promise<PublishOutcome> {
    if (!this.#hasToken()) {
      return {
        ok: false,
        errorCode: "publish_failed",
        message: "INTERNAL_SERVICE_TOKEN is not configured",
      };
    }
    const payload: PublishRequest = { article, change_kind: changeKind };
    const url = `${this.baseUrl}/internal/articles/publish`;
    const body = JSON.stringify(payload);
    let attempts = 0;
    let lastFailure: PublishFailure = {
      ok: false,
      errorCode: "publish_failed",
      message: "Publish was not attempted",
    };
    while (attempts <= this.#retries) {
      attempts += 1;
      let response: Response;
      try {
        response = await this.#fetch(url, {
          method: "POST",
          headers: {
            Authorization: `Bearer ${this.#token ?? ""}`,
            "Content-Type": "application/json",
            Accept: "application/json",
          },
          body,
          signal: AbortSignal.timeout(this.#timeoutMs),
        });
      } catch (error) {
        const message = error instanceof Error ? error.message : String(error);
        lastFailure = {
          ok: false,
          errorCode: "publish_failed",
          message: `News service publish request failed: ${message}`,
        };
        if (attempts <= this.#retries) {
          await this.#sleep(this.#retryDelayMs);
          continue;
        }
        return lastFailure;
      }
      let text: string;
      try {
        text = await response.text();
      } catch (error) {
        const message = error instanceof Error ? error.message : String(error);
        lastFailure = {
          ok: false,
          errorCode: "publish_failed",
          httpStatus: response.status,
          message: `Failed reading news service publish response: ${message}`,
        };
        if (attempts <= this.#retries) {
          await this.#sleep(this.#retryDelayMs);
          continue;
        }
        return lastFailure;
      }
      if (response.status >= 200 && response.status < 300) {
        let parsed: unknown;
        try {
          parsed = JSON.parse(text);
        } catch {
          return {
            ok: false,
            errorCode: "publish_failed",
            httpStatus: response.status,
            message: "News service returned a malformed publish response",
          };
        }
        if (!isRecord(parsed)) {
          return {
            ok: false,
            errorCode: "publish_failed",
            httpStatus: response.status,
            message: "News service returned a malformed publish response",
          };
        }
        const idValue = parsed["id"];
        const langValue = parsed["lang"];
        const revisionValue = parsed["revision"];
        const statusValue = parsed["status"];
        const changedValue = parsed["changed"];
        if (
          typeof idValue !== "string" ||
          typeof langValue !== "string" ||
          typeof revisionValue !== "number" ||
          !Number.isInteger(revisionValue) ||
          typeof statusValue !== "string" ||
          typeof changedValue !== "boolean"
        ) {
          return {
            ok: false,
            errorCode: "publish_failed",
            httpStatus: response.status,
            message: "News service returned an incomplete publish response",
          };
        }
        return {
          ok: true,
          id: idValue,
          lang: langValue,
          revision: revisionValue,
          status: statusValue,
          changed: changedValue,
        };
      }
      if (response.status >= 400 && response.status < 500) {
        const envelope = parseErrorEnvelope(text);
        const remoteCode = envelope.code;
        const detail = envelope.message ?? response.statusText;
        return {
          ok: false,
          errorCode: "publish_rejected",
          httpStatus: response.status,
          remoteCode,
          message: `News service rejected publish (HTTP ${response.status}${remoteCode !== undefined ? ` ${remoteCode}` : ""}): ${detail}`,
        };
      }
      lastFailure = {
        ok: false,
        errorCode: "publish_failed",
        httpStatus: response.status,
        message: `News service publish failed with HTTP ${response.status}`,
      };
      if (isRetryableStatus(response.status) && attempts <= this.#retries) {
        await this.#sleep(this.#retryDelayMs);
        continue;
      }
      return lastFailure;
    }
    return lastFailure;
  }

  async withdraw(id: string, lang: string): Promise<WithdrawOutcome> {
    if (!this.#hasToken()) {
      return {
        ok: false,
        code: "auth_unconfigured",
        message: "INTERNAL_SERVICE_TOKEN is not configured",
        notFound: false,
      };
    }
    const url = `${this.baseUrl}/internal/articles/${encodeURIComponent(id)}/withdraw`;
    const body = JSON.stringify({ lang });
    let attempts = 0;
    let lastFailure: WithdrawFailure = {
      ok: false,
      code: "withdraw_failed",
      message: "Withdraw was not attempted",
      notFound: false,
    };
    while (attempts <= this.#retries) {
      attempts += 1;
      let response: Response;
      try {
        response = await this.#fetch(url, {
          method: "POST",
          headers: {
            Authorization: `Bearer ${this.#token ?? ""}`,
            "Content-Type": "application/json",
            Accept: "application/json",
          },
          body,
          signal: AbortSignal.timeout(this.#timeoutMs),
        });
      } catch (error) {
        const message = error instanceof Error ? error.message : String(error);
        lastFailure = {
          ok: false,
          code: "withdraw_failed",
          message: `News service withdraw request failed: ${message}`,
          notFound: false,
        };
        if (attempts <= this.#retries) {
          await this.#sleep(this.#retryDelayMs);
          continue;
        }
        return lastFailure;
      }
      let text = "";
      try {
        text = await response.text();
      } catch {
        text = "";
      }
      if (response.status >= 200 && response.status < 300) {
        let parsed: unknown = null;
        if (text.trim() !== "") {
          try {
            parsed = JSON.parse(text);
          } catch {
            parsed = text;
          }
        }
        return { ok: true, httpStatus: response.status, body: parsed };
      }
      const envelope = parseErrorEnvelope(text);
      if (response.status === 404) {
        return {
          ok: false,
          httpStatus: 404,
          code: envelope.code ?? "not_found",
          message: envelope.message ?? "Article not found in news service",
          notFound: true,
        };
      }
      if (response.status >= 400 && response.status < 500) {
        return {
          ok: false,
          httpStatus: response.status,
          code: envelope.code ?? "withdraw_rejected",
          message: envelope.message ?? response.statusText,
          notFound: false,
        };
      }
      lastFailure = {
        ok: false,
        httpStatus: response.status,
        code: envelope.code ?? "withdraw_failed",
        message: `News service withdraw failed with HTTP ${response.status}`,
        notFound: false,
      };
      if (attempts <= this.#retries) {
        await this.#sleep(this.#retryDelayMs);
        continue;
      }
      return lastFailure;
    }
    return lastFailure;
  }
}
