// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

/** Supported structured log levels, ordered from most to least verbose. */
export type LogLevel = "debug" | "info" | "warn" | "error";

/** All supported log levels in ascending severity order. */
export const LOG_LEVELS: readonly LogLevel[] = ["debug", "info", "warn", "error"];

const LEVEL_PRIORITY: Record<LogLevel, number> = {
  debug: 10,
  info: 20,
  warn: 30,
  error: 40,
};

/** Structured fields attached to a log record. Must never contain secrets or request bodies. */
export type LogFields = Record<string, unknown>;

/** Sink receiving one serialized JSON line (including the trailing newline). */
export type LogWriter = (line: string) => void;

/** Dependency-free JSON-lines logger used by the service kit. */
export interface Logger {
  readonly service: string;
  readonly level: LogLevel;
  isEnabled(level: LogLevel): boolean;
  debug(message: string, fields?: LogFields): void;
  info(message: string, fields?: LogFields): void;
  warn(message: string, fields?: LogFields): void;
  error(message: string, fields?: LogFields): void;
}

/** Options for {@link createLogger}. */
export interface CreateLoggerOptions {
  service: string;
  level?: LogLevel;
  /** Destination receiving each JSON line. Defaults to `process.stdout.write`. */
  write?: LogWriter;
  /** Clock used for the `ts` field. Defaults to `new Date()`. */
  now?: () => Date;
  /** Fields merged into every record (for example deployment metadata). */
  base?: LogFields;
}

function serializeRecord(record: Record<string, unknown>): string {
  const seen = new WeakSet<object>();
  return JSON.stringify(record, (_key, value: unknown) => {
    if (typeof value === "bigint") return value.toString();
    if (value instanceof Error) {
      return {
        name: value.name,
        message: value.message,
        stack: value.stack,
      };
    }
    if (typeof value === "object" && value !== null) {
      if (seen.has(value)) return "[Circular]";
      seen.add(value);
    }
    return value;
  });
}

/** Creates a JSON-lines logger writing one object per line to stdout by default. */
export function createLogger(options: CreateLoggerOptions): Logger {
  const level = options.level ?? "info";
  const service = options.service;
  const write: LogWriter =
    options.write ??
    ((line: string) => {
      process.stdout.write(line);
    });
  const now = options.now ?? (() => new Date());
  const base = options.base ?? {};
  const threshold = LEVEL_PRIORITY[level];

  const emit = (entryLevel: LogLevel, message: string, fields?: LogFields): void => {
    if (LEVEL_PRIORITY[entryLevel] < threshold) return;
    const record: Record<string, unknown> = {
      ...base,
      ...fields,
      ts: now().toISOString(),
      level: entryLevel,
      service,
      msg: message,
    };
    let line: string;
    try {
      line = `${serializeRecord(record)}\n`;
    } catch {
      return;
    }
    try {
      write(line);
    } catch {
      // Logging must never break request handling.
    }
  };

  return {
    service,
    level,
    isEnabled(target: LogLevel): boolean {
      return LEVEL_PRIORITY[target] >= threshold;
    },
    debug(message: string, fields?: LogFields): void {
      emit("debug", message, fields);
    },
    info(message: string, fields?: LogFields): void {
      emit("info", message, fields);
    },
    warn(message: string, fields?: LogFields): void {
      emit("warn", message, fields);
    },
    error(message: string, fields?: LogFields): void {
      emit("error", message, fields);
    },
  };
}
