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

export interface OidcConfig {
  issuer: string;
  audience: string;
  jwksUrl?: string | undefined;
  roleClaim: string;
  roleMap?: Record<string, string | string[]> | undefined;
  defaultRoles: string[];
}

export interface AppConfig {
  host: string;
  port: number;
  databaseUrl?: string | undefined;
  adminToken?: string | undefined;
  oidc?: OidcConfig | undefined;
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

const OIDC_ROLE_MAP_ERROR =
  "Invalid value for environment variable OIDC_ROLE_MAP: expected a JSON object mapping role names to strings or arrays of strings";

function parseOidcRoleMap(raw: string): Record<string, string | string[]> {
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw) as unknown;
  } catch {
    throw new Error(OIDC_ROLE_MAP_ERROR);
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    throw new Error(OIDC_ROLE_MAP_ERROR);
  }
  const result: Record<string, string | string[]> = {};
  for (const [key, value] of Object.entries(parsed as Record<string, unknown>)) {
    if (key.trim() === "") throw new Error(OIDC_ROLE_MAP_ERROR);
    if (typeof value === "string") {
      if (value.trim() === "") throw new Error(OIDC_ROLE_MAP_ERROR);
      result[key] = value;
    } else if (Array.isArray(value)) {
      if (!value.every((item): item is string => typeof item === "string" && item.trim() !== "")) {
        throw new Error(OIDC_ROLE_MAP_ERROR);
      }
      result[key] = value;
    } else {
      throw new Error(OIDC_ROLE_MAP_ERROR);
    }
  }
  return result;
}

function parseOidcDefaultRoles(raw: string | undefined): string[] {
  if (raw === undefined) return [];
  const roles: string[] = [];
  for (const part of raw.split(/[\s,]+/)) {
    const trimmed = part.trim();
    if (trimmed !== "" && !roles.includes(trimmed)) roles.push(trimmed);
  }
  return roles;
}

function loadOidcConfig(env: EnvSource): OidcConfig | undefined {
  const rawIssuer = optionalEnv("OIDC_ISSUER", env);
  const rawAudience = optionalEnv("OIDC_AUDIENCE", env);
  const rawJwksUrl = optionalEnv("OIDC_JWKS_URL", env);
  const rawRoleClaim = optionalEnv("OIDC_ROLE_CLAIM", env);
  const rawRoleMap = optionalEnv("OIDC_ROLE_MAP", env);
  const rawDefaultRoles = optionalEnv("OIDC_DEFAULT_ROLES", env);
  const anySet =
    rawIssuer !== undefined ||
    rawAudience !== undefined ||
    rawJwksUrl !== undefined ||
    rawRoleClaim !== undefined ||
    rawRoleMap !== undefined ||
    rawDefaultRoles !== undefined;
  if (!anySet) return undefined;

  if (rawIssuer === undefined || rawAudience === undefined) {
    const missing: string[] = [];
    if (rawIssuer === undefined) missing.push("OIDC_ISSUER");
    if (rawAudience === undefined) missing.push("OIDC_AUDIENCE");
    throw new Error(
      `Missing required OIDC configuration: ${missing.join(", ")} (OIDC_ISSUER and OIDC_AUDIENCE are required when any OIDC_* variable is set)`,
    );
  }

  const issuer = validateHttpUrl("OIDC_ISSUER", rawIssuer);
  const jwksUrl =
    rawJwksUrl === undefined ? undefined : validateHttpUrl("OIDC_JWKS_URL", rawJwksUrl);
  const roleMap = rawRoleMap === undefined ? undefined : parseOidcRoleMap(rawRoleMap);
  return {
    issuer,
    audience: rawAudience,
    jwksUrl,
    roleClaim: rawRoleClaim ?? "roles",
    roleMap,
    defaultRoles: parseOidcDefaultRoles(rawDefaultRoles),
  };
}

/** Loads and validates service configuration from environment variables. */
export function loadConfig(env: EnvSource = process.env): AppConfig {
  const port = validatePort(intEnv("PORT", DEFAULT_PORT, env));
  const rawDatabaseUrl = optionalEnv("DATABASE_URL", env);
  const databaseUrl =
    rawDatabaseUrl === undefined ? undefined : validateDatabaseUrl(rawDatabaseUrl);
  const adminToken = optionalEnv("ADMIN_TOKEN", env);
  const oidc = loadOidcConfig(env);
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
    oidc,
    updatesInternalUrl,
    updatesInternalToken,
    logLevel,
    serviceVersion,
  };
}
