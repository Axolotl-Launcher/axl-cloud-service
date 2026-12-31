// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  boolEnv,
  intEnv,
  optionalEnv,
  parseLogLevel,
  type EnvSource,
  type LogLevel,
} from "@axl-cloud/service-kit";

export const DEFAULT_PORT = 8081;
export const DEFAULT_HOST = "0.0.0.0";
export const DEFAULT_SERVICE_VERSION = "0.1.0";
export const DEFAULT_OXYNOTE_ANNOUNCEMENT_TAG = "axl-announcement";
export const DEFAULT_OXYNOTE_SYNC_INTERVAL_SECONDS = 60;
export const DEFAULT_OXYNOTE_SYNC_TIMEOUT_MS = 20_000;

export interface AppConfig {
  host: string;
  port: number;
  databaseUrl?: string | undefined;
  adminToken?: string | undefined;
  updatesInternalUrl?: string | undefined;
  updatesInternalToken?: string | undefined;
  logLevel: LogLevel;
  serviceVersion: string;
  oxynoteMcpUrl?: string | undefined;
  oxynoteMcpToken?: string | undefined;
  oxynoteAnnouncementTag: string;
  oxynoteSyncIntervalSeconds: number;
  oxynoteSyncOnStart: boolean;
  oxynoteSyncTimeoutMs: number;
}

function validatePort(port: number): number {
  if (!Number.isSafeInteger(port) || port < 1 || port > 65535) {
    throw new Error(
      "Invalid value for environment variable PORT: expected an integer between 1 and 65535",
    );
  }
  return port;
}

function validateDatabaseUrl(value: string): string {
  if (!/^postgres(?:ql)?:\/\/\S+$/.test(value)) {
    throw new Error(
      "Invalid value for environment variable DATABASE_URL: expected a postgres:// or postgresql:// URL",
    );
  }
  return value;
}

function validateHttpUrl(name: string, value: string): string {
  let parsed: URL;
  try {
    parsed = new URL(value);
  } catch {
    throw new Error(`Invalid value for environment variable ${name}: expected an http(s) URL`);
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw new Error(`Invalid value for environment variable ${name}: expected an http(s) URL`);
  }
  if (parsed.username !== "" || parsed.password !== "") {
    throw new Error(
      `Invalid value for environment variable ${name}: credentials are not allowed in the URL`,
    );
  }
  return value;
}

function parseSecondsDuration(name: string, raw: string | undefined, fallback: number): number {
  if (raw === undefined || raw.trim() === "") return fallback;
  const match = /^([0-9]+)([smh]?)$/i.exec(raw.trim());
  if (match === null) {
    throw new Error(
      `Invalid value for environment variable ${name}: expected integer seconds or Ns/Nm/Nh`,
    );
  }
  const amount = Number(match[1]);
  const unit = (match[2] ?? "").toLowerCase();
  const multiplier = unit === "h" ? 3600 : unit === "m" ? 60 : 1;
  const seconds = amount * multiplier;
  if (!Number.isSafeInteger(seconds)) {
    throw new Error(`Invalid value for environment variable ${name}: duration is out of range`);
  }
  return seconds;
}

function parseMillisecondsDuration(
  name: string,
  raw: string | undefined,
  fallback: number,
): number {
  if (raw === undefined || raw.trim() === "") return fallback;
  const match = /^([0-9]+)(ms|s|m|h)?$/i.exec(raw.trim());
  if (match === null) {
    throw new Error(
      `Invalid value for environment variable ${name}: expected integer seconds or Nms/Ns/Nm/Nh`,
    );
  }
  const amount = Number(match[1]);
  const unit = (match[2] ?? "").toLowerCase();
  const multiplier = unit === "ms" ? 1 : unit === "m" ? 60_000 : unit === "h" ? 3_600_000 : 1000;
  const milliseconds = amount * multiplier;
  if (!Number.isSafeInteger(milliseconds) || milliseconds <= 0) {
    throw new Error(
      `Invalid value for environment variable ${name}: timeout must be a positive duration`,
    );
  }
  return milliseconds;
}

function validateOxynoteTag(raw: string | undefined): string {
  if (raw === undefined) return DEFAULT_OXYNOTE_ANNOUNCEMENT_TAG;
  const trimmed = raw.trim();
  if (trimmed === "" || trimmed.length > 128) {
    throw new Error(
      "Invalid value for environment variable OXYNOTE_ANNOUNCEMENT_TAG: expected 1-128 characters",
    );
  }
  return trimmed;
}

/** Loads and validates service configuration from environment variables. */
export function loadConfig(env: EnvSource = process.env): AppConfig {
  const port = validatePort(intEnv("PORT", DEFAULT_PORT, env));
  const rawDatabaseUrl = optionalEnv("DATABASE_URL", env);
  const databaseUrl =
    rawDatabaseUrl === undefined ? undefined : validateDatabaseUrl(rawDatabaseUrl);
  const adminToken = optionalEnv("ADMIN_TOKEN", env);
  const rawUpdatesUrl = optionalEnv("UPDATES_INTERNAL_URL", env);
  const updatesInternalUrl =
    rawUpdatesUrl === undefined
      ? undefined
      : validateHttpUrl("UPDATES_INTERNAL_URL", rawUpdatesUrl);
  const updatesInternalToken = optionalEnv("UPDATES_INTERNAL_TOKEN", env);
  const logLevel = parseLogLevel(optionalEnv("LOG_LEVEL", env), "info");
  const serviceVersion = optionalEnv("SERVICE_VERSION", env) ?? DEFAULT_SERVICE_VERSION;

  const rawOxynoteUrl = optionalEnv("OXYNOTE_MCP_URL", env);
  const oxynoteMcpUrl =
    rawOxynoteUrl === undefined ? undefined : validateHttpUrl("OXYNOTE_MCP_URL", rawOxynoteUrl);
  const oxynoteMcpToken = optionalEnv("OXYNOTE_MCP_TOKEN", env);
  if (oxynoteMcpUrl !== undefined && oxynoteMcpToken === undefined) {
    throw new Error(
      "Missing required environment variable: OXYNOTE_MCP_TOKEN (required when OXYNOTE_MCP_URL is set)",
    );
  }
  const oxynoteAnnouncementTag = validateOxynoteTag(optionalEnv("OXYNOTE_ANNOUNCEMENT_TAG", env));
  const oxynoteSyncIntervalSeconds = parseSecondsDuration(
    "OXYNOTE_SYNC_INTERVAL",
    optionalEnv("OXYNOTE_SYNC_INTERVAL", env),
    DEFAULT_OXYNOTE_SYNC_INTERVAL_SECONDS,
  );
  const oxynoteSyncTimeoutMs = parseMillisecondsDuration(
    "OXYNOTE_SYNC_TIMEOUT",
    optionalEnv("OXYNOTE_SYNC_TIMEOUT", env),
    DEFAULT_OXYNOTE_SYNC_TIMEOUT_MS,
  );
  const oxynoteSyncOnStart = boolEnv("OXYNOTE_SYNC_ON_START", true, env);

  return {
    host: DEFAULT_HOST,
    port,
    databaseUrl,
    adminToken,
    updatesInternalUrl,
    updatesInternalToken,
    logLevel,
    serviceVersion,
    oxynoteMcpUrl,
    oxynoteMcpToken,
    oxynoteAnnouncementTag,
    oxynoteSyncIntervalSeconds,
    oxynoteSyncOnStart,
    oxynoteSyncTimeoutMs,
  };
}
