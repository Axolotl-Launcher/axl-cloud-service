// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { LOG_LEVELS, type LogLevel } from "./log.ts";

/** Environment map accepted by every helper; defaults to `process.env`. */
export type EnvSource = Record<string, string | undefined>;

/**
 * Returns the value of a required variable. Missing or empty values throw an
 * error naming the variable (never including its value).
 */
export function requireEnv(name: string, env: EnvSource = process.env): string {
  const value = env[name];
  if (value === undefined || value === "") {
    throw new Error(`Missing required environment variable: ${name}`);
  }
  return value;
}

/**
 * Validates a list of required variables at once and returns them keyed by
 * name. Every missing/empty variable is reported by name in a single error.
 */
export function loadEnvConfig(
  names: readonly string[],
  env: EnvSource = process.env,
): Record<string, string> {
  const values: Record<string, string> = {};
  const missing: string[] = [];
  for (const name of names) {
    const value = env[name];
    if (value === undefined || value === "") missing.push(name);
    else values[name] = value;
  }
  if (missing.length > 0) {
    throw new Error(`Missing required environment variables: ${missing.join(", ")}`);
  }
  return values;
}

/** Reads an optional variable, treating an empty string as unset. */
export function optionalEnv(name: string, env?: EnvSource): string | undefined;
export function optionalEnv(
  name: string,
  env: EnvSource | undefined,
  fallback: string | undefined,
): string | undefined;
export function optionalEnv(
  name: string,
  fallback: string | undefined,
  env?: EnvSource,
): string | undefined;
export function optionalEnv(
  name: string,
  envOrFallback?: EnvSource | string,
  maybeEnv?: EnvSource | string,
): string | undefined {
  let env: EnvSource;
  let fallback: string | undefined;
  if (typeof envOrFallback === "string") {
    fallback = envOrFallback;
    env = typeof maybeEnv === "object" && maybeEnv !== null ? maybeEnv : process.env;
  } else if (envOrFallback !== undefined) {
    env = envOrFallback;
    fallback = typeof maybeEnv === "string" ? maybeEnv : undefined;
  } else {
    env = typeof maybeEnv === "object" && maybeEnv !== null ? maybeEnv : process.env;
    fallback = undefined;
  }
  const value = env[name];
  return value === undefined || value === "" ? fallback : value;
}

/** Parses an integer variable, falling back when unset or empty. Throws without echoing the value. */
export function intEnv(name: string, fallback: number, env: EnvSource = process.env): number {
  const raw = env[name];
  if (raw === undefined || raw.trim() === "") return fallback;
  const trimmed = raw.trim();
  if (!/^[+-]?\d+$/.test(trimmed)) {
    throw new Error(`Invalid integer value for environment variable ${name}`);
  }
  const parsed = Number(trimmed);
  if (!Number.isSafeInteger(parsed)) {
    throw new Error(`Integer value out of range for environment variable ${name}`);
  }
  return parsed;
}

const TRUE_VALUES = new Set(["1", "true", "yes", "on"]);
const FALSE_VALUES = new Set(["0", "false", "no", "off"]);

/** Parses a boolean variable (`1/0`, `true/false`, `yes/no`, `on/off`). Throws without echoing the value. */
export function boolEnv(name: string, fallback: boolean, env: EnvSource = process.env): boolean {
  const raw = env[name];
  if (raw === undefined || raw.trim() === "") return fallback;
  const normalized = raw.trim().toLowerCase();
  if (TRUE_VALUES.has(normalized)) return true;
  if (FALSE_VALUES.has(normalized)) return false;
  throw new Error(`Invalid boolean value for environment variable ${name}`);
}

/** Parses `LOG_LEVEL` (case-insensitive); an unset/empty value returns `fallback`. */
export function parseLogLevel(value: string | undefined, fallback: LogLevel = "info"): LogLevel {
  if (value === undefined || value.trim() === "") return fallback;
  const normalized = value.trim().toLowerCase();
  for (const level of LOG_LEVELS) {
    if (normalized === level) return level;
  }
  throw new Error(
    `Invalid value for environment variable LOG_LEVEL: expected ${LOG_LEVELS.join(", ")}`,
  );
}
