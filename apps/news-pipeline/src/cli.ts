// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { EnvSource } from "@axl-cloud/service-kit";
import { createRuntime, type RuntimeOverrides } from "./runtime.ts";
import { FEED_PAGE_SIZE } from "./upstream.ts";

export const USAGE = [
  "Usage: bun run src/cli.ts <command> [options]",
  "",
  "Commands:",
  "  sync [--dry-run]      Run one sync pass (publishes new/updated articles)",
  "  dry-run               Preview one sync pass without publishing or saving state",
  "  backfill --max <N>    Process up to N articles across feed pages",
  "  retranslate <id>      Force re-translation and re-publish of one article id",
].join("\n");

export type CliCommand =
  | { kind: "sync"; dryRun: boolean }
  | { kind: "dry-run" }
  | { kind: "backfill"; max: number }
  | { kind: "retranslate"; id: string };

export class CliUsageError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "CliUsageError";
  }
}

const ARTICLE_ID_RE = /^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$/;

function parsePositiveInt(raw: string, flag: string): number {
  if (!/^\d+$/.test(raw)) {
    throw new CliUsageError(`${flag} expects a positive integer`);
  }
  const value = Number(raw);
  if (!Number.isSafeInteger(value) || value < 1 || value > 1000) {
    throw new CliUsageError(`${flag} expects an integer between 1 and 1000`);
  }
  return value;
}

/** Parses CLI arguments into a command; throws {@link CliUsageError} on invalid input. */
export function parseCliArgs(args: readonly string[]): CliCommand {
  const first = args[0];
  if (first === undefined) throw new CliUsageError("Missing command");
  if (first === "sync") {
    let dryRun = false;
    for (const arg of args.slice(1)) {
      if (arg === "--dry-run") dryRun = true;
      else throw new CliUsageError(`Unknown option for sync: ${arg}`);
    }
    return { kind: "sync", dryRun };
  }
  if (first === "dry-run") {
    if (args.length > 1) throw new CliUsageError("dry-run takes no arguments");
    return { kind: "dry-run" };
  }
  if (first === "backfill") {
    let max: number | undefined;
    const rest = args.slice(1);
    for (let index = 0; index < rest.length; index += 1) {
      const arg = rest[index] ?? "";
      if (arg === "--max") {
        const next = rest[index + 1];
        if (next === undefined) throw new CliUsageError("backfill --max expects a value");
        if (max !== undefined) throw new CliUsageError("--max may only be specified once");
        max = parsePositiveInt(next, "--max");
        index += 1;
      } else if (arg.startsWith("--max=")) {
        if (max !== undefined) throw new CliUsageError("--max may only be specified once");
        max = parsePositiveInt(arg.slice("--max=".length), "--max");
      } else {
        throw new CliUsageError(`Unknown option for backfill: ${arg}`);
      }
    }
    if (max === undefined) throw new CliUsageError("backfill requires --max <N>");
    return { kind: "backfill", max };
  }
  if (first === "retranslate") {
    const id = args[1];
    if (id === undefined) throw new CliUsageError("retranslate requires an article id");
    if (args.length > 2) throw new CliUsageError("retranslate accepts exactly one article id");
    if (!ARTICLE_ID_RE.test(id)) throw new CliUsageError("Invalid article id");
    return { kind: "retranslate", id };
  }
  throw new CliUsageError(`Unknown command: ${first}`);
}

export interface RunCliIo {
  env?: EnvSource | undefined;
  stdout?: ((line: string) => void) | undefined;
  stderr?: ((line: string) => void) | undefined;
  overrides?: RuntimeOverrides | undefined;
}

function errorCodeOf(error: unknown): string {
  if (typeof error === "object" && error !== null) {
    const code = (error as { code?: unknown }).code;
    if (typeof code === "string" && code !== "") return code;
  }
  return "cli_error";
}

/**
 * Executes the CLI. Prints exactly one JSON summary to stdout on success
 * (exit code 0, or 1 when the summary reports failed articles) and a JSON
 * error object to stderr on failure. Logs are written to stderr so stdout
 * stays machine-readable.
 */
export async function runCli(args: readonly string[], io: RunCliIo = {}): Promise<number> {
  const stdout = io.stdout ?? ((line: string) => process.stdout.write(`${line}\n`));
  const stderr = io.stderr ?? ((line: string) => process.stderr.write(`${line}\n`));
  const env = io.env ?? process.env;
  if (args.includes("--help") || args.includes("-h")) {
    stdout(USAGE);
    return 0;
  }
  let command: CliCommand;
  try {
    command = parseCliArgs(args);
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    stderr(`${message}\n${USAGE}`);
    return 1;
  }

  let runtime;
  try {
    runtime = createRuntime(env, {
      ...io.overrides,
      logWriter: (line) => {
        for (const part of line.split(/\r?\n/)) {
          if (part !== "") stderr(part);
        }
      },
    });
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    stderr(JSON.stringify({ error: { code: "config_error", message } }));
    return 1;
  }

  try {
    let summary;
    if (command.kind === "sync") {
      summary = await runtime.pipeline.runSync({ dryRun: command.dryRun });
    } else if (command.kind === "dry-run") {
      summary = await runtime.pipeline.runSync({ dryRun: true });
    } else if (command.kind === "backfill") {
      const pages = Math.min(
        100,
        Math.max(runtime.config.maxPagesPerRun, Math.ceil(command.max / FEED_PAGE_SIZE)),
      );
      summary = await runtime.pipeline.runSync({ maxArticles: command.max, maxPages: pages });
    } else {
      summary = await runtime.pipeline.retranslate(command.id);
    }
    stdout(JSON.stringify(summary));
    return summary.failed > 0 ? 1 : 0;
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    stderr(JSON.stringify({ error: { code: errorCodeOf(error), message } }));
    return 1;
  }
}

if (import.meta.main) {
  const exitCode = await runCli(process.argv.slice(2));
  process.exitCode = exitCode;
}
