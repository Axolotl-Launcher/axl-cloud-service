// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  intEnv,
  optionalEnv,
  parseLogLevel,
  type EnvSource,
  type LogLevel,
} from "@axl-cloud/service-kit";

export const DEFAULT_PORT = 8081;
export const DEFAULT_HOST = "0.0.0.0";
export const DEFAULT_SERVICE_VERSION = "0.1.0";

export interface AppConfig {
  host: string;
  port: number;
  databaseUrl?: string | undefined;
  adminToken?: string | undefined;
  updatesInternalUrl?: string | undefined;
  updatesInternalToken?: string | undefined;
  logLevel: LogLevel;
  serviceVersion: string;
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

  return {
    host: DEFAULT_HOST,
    port,
    databaseUrl,
    adminToken,
    updatesInternalUrl,
    updatesInternalToken,
    logLevel,
    serviceVersion,
  };
}
