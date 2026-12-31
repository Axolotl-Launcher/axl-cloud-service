// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { CliUsageError, parseCliArgs, runCli } from "../src/cli.ts";
import { MemoryStateStore } from "../src/state.ts";
import { MockTranslator } from "../src/translator.ts";
import type { Translator } from "../src/types.ts";
import {
  ARTICLE_BASE,
  createTestClock,
  FakeEnvironment,
  makeArticleHtml,
  testEnv,
  TEST_ARTICLE_ID,
} from "./helpers.ts";

function capture() {
  const stdout: string[] = [];
  const stderr: string[] = [];
  return {
    stdout,
    stderr,
    writeStdout: (line: string) => {
      stdout.push(line);
    },
    writeStderr: (line: string) => {
      stderr.push(line);
    },
    lastJson(): Record<string, unknown> {
      const line = stdout[stdout.length - 1] ?? "{}";
      return JSON.parse(line) as Record<string, unknown>;
    },
  };
}

function setupCli(slugs: string[] = ["cave-and-cliffs-update"]) {
  const fake = new FakeEnvironment();
  fake.setSimpleFeed(slugs);
  for (const slug of slugs) fake.setArticle(`${ARTICLE_BASE}${slug}`, makeArticleHtml());
  const stateStore = new MemoryStateStore();
  const clock = createTestClock();
  return { fake, stateStore, clock };
}

describe("parseCliArgs", () => {
  test("parses supported commands", () => {
    expect(parseCliArgs(["sync"])).toEqual({ kind: "sync", dryRun: false });
    expect(parseCliArgs(["sync", "--dry-run"])).toEqual({ kind: "sync", dryRun: true });
    expect(parseCliArgs(["dry-run"])).toEqual({ kind: "dry-run" });
    expect(parseCliArgs(["backfill", "--max", "25"])).toEqual({ kind: "backfill", max: 25 });
    expect(parseCliArgs(["backfill", "--max=3"])).toEqual({ kind: "backfill", max: 3 });
    expect(parseCliArgs(["retranslate", TEST_ARTICLE_ID])).toEqual({
      kind: "retranslate",
      id: TEST_ARTICLE_ID,
    });
  });

  test("rejects invalid commands and flags", () => {
    const invalid: string[][] = [
      [],
      ["unknown"],
      ["sync", "--other"],
      ["dry-run", "extra"],
      ["backfill"],
      ["backfill", "--max"],
      ["backfill", "--max", "0"],
      ["backfill", "--max", "abc"],
      ["backfill", "--max", "1", "--max", "2"],
      ["backfill", "--other"],
      ["retranslate"],
      ["retranslate", "bad id"],
      ["retranslate", "one", "two"],
    ];
    for (const args of invalid) {
      expect(() => parseCliArgs(args)).toThrow(CliUsageError);
    }
  });
});

describe("runCli", () => {
  test("sync prints a JSON summary on stdout and returns 0, then dedupes on repeat", async () => {
    const { fake, stateStore, clock } = setupCli();
    const io = capture();
    const options = {
      env: testEnv(),
      stdout: io.writeStdout,
      stderr: io.writeStderr,
      overrides: { fetch: fake.fetch, stateStore, now: () => clock.now() },
    };
    const exitCode = await runCli(["sync"], options);
    expect(exitCode).toBe(0);
    expect(io.stdout).toHaveLength(1);
    const summary = io.lastJson();
    expect(summary["fetched"]).toBe(1);
    expect(summary["new"]).toBe(1);
    expect(summary["failed"]).toBe(0);
    expect(summary["items"]).toEqual([{ id: TEST_ARTICLE_ID, action: "published" }]);
    expect(fake.publishRequests).toHaveLength(1);
    expect(io.stderr.some((line) => line.includes("sync_completed"))).toBe(true);

    const secondIo = capture();
    const secondCode = await runCli(["sync"], {
      ...options,
      stdout: secondIo.writeStdout,
      stderr: secondIo.writeStderr,
    });
    expect(secondCode).toBe(0);
    expect(secondIo.lastJson()["unchanged"]).toBe(1);
    expect(fake.publishRequests).toHaveLength(1);
  });

  test("dry-run and sync --dry-run do not publish or save state", async () => {
    for (const args of [["dry-run"], ["sync", "--dry-run"]]) {
      const { fake, stateStore, clock } = setupCli();
      const io = capture();
      const exitCode = await runCli(args, {
        env: testEnv(),
        stdout: io.writeStdout,
        stderr: io.writeStderr,
        overrides: { fetch: fake.fetch, stateStore, now: () => clock.now() },
      });
      expect(exitCode).toBe(0);
      const summary = io.lastJson();
      expect(summary["tokens_used"]).toBe(0);
      expect(summary["items"]).toEqual([
        { id: TEST_ARTICLE_ID, action: "skipped", error_code: "dry_run" },
      ]);
      expect(fake.publishRequests).toHaveLength(0);
      expect(stateStore.snapshot().articles).toEqual({});
    }
  });

  test("backfill --max processes multiple articles", async () => {
    const { fake, stateStore, clock } = setupCli(["first-story", "second-story"]);
    const io = capture();
    const exitCode = await runCli(["backfill", "--max", "2"], {
      env: testEnv(),
      stdout: io.writeStdout,
      stderr: io.writeStderr,
      overrides: { fetch: fake.fetch, stateStore, now: () => clock.now() },
    });
    expect(exitCode).toBe(0);
    expect(io.lastJson()["new"]).toBe(2);
    expect(fake.publishRequests).toHaveLength(2);
  });

  test("retranslate <id> forces a republish and unknown ids exit 1", async () => {
    const { fake, stateStore, clock } = setupCli();
    const baseOptions = {
      env: testEnv(),
      overrides: { fetch: fake.fetch, stateStore, now: () => clock.now() },
    };
    const syncIo = capture();
    await runCli(["sync"], {
      ...baseOptions,
      stdout: syncIo.writeStdout,
      stderr: syncIo.writeStderr,
    });
    const io = capture();
    const exitCode = await runCli(["retranslate", TEST_ARTICLE_ID], {
      ...baseOptions,
      stdout: io.writeStdout,
      stderr: io.writeStderr,
    });
    expect(exitCode).toBe(0);
    expect(io.lastJson()["updated"]).toBe(1);
    expect(fake.publishRequests).toHaveLength(2);
    expect(fake.publishRequests[1]?.change_kind).toBe("updated");

    const missingIo = capture();
    const missingCode = await runCli(["retranslate", "minecraft-news-unknown"], {
      ...baseOptions,
      stdout: missingIo.writeStdout,
      stderr: missingIo.writeStderr,
    });
    expect(missingCode).toBe(1);
    expect(missingIo.stdout).toHaveLength(0);
    expect(missingIo.stderr.join("\n")).toContain("article_not_found");
  });

  test("failed articles exit 1 while still printing the summary", async () => {
    const { fake, stateStore, clock } = setupCli();
    const failingTranslator: Translator = {
      translate: () => Promise.reject(new Error("translator offline")),
    };
    const io = capture();
    const exitCode = await runCli(["sync"], {
      env: testEnv(),
      stdout: io.writeStdout,
      stderr: io.writeStderr,
      overrides: {
        fetch: fake.fetch,
        stateStore,
        now: () => clock.now(),
        translator: failingTranslator,
      },
    });
    expect(exitCode).toBe(1);
    const summary = io.lastJson();
    expect(summary["failed"]).toBe(1);
    expect(summary["items"]).toEqual([
      { id: TEST_ARTICLE_ID, action: "failed", error_code: "translation_error" },
    ]);
    expect(fake.publishRequests).toHaveLength(0);
  });

  test("config errors and usage errors exit 1 with a JSON/usage message on stderr", async () => {
    const configIo = capture();
    const badConfig = await runCli(["sync"], {
      env: { NEWS_TRANSLATOR: "openai-compatible" },
      stdout: configIo.writeStdout,
      stderr: configIo.writeStderr,
    });
    expect(badConfig).toBe(1);
    expect(configIo.stdout).toHaveLength(0);
    const errorLine = JSON.parse(configIo.stderr[0] ?? "{}") as {
      error?: { code?: string; message?: string };
    };
    expect(errorLine.error?.code).toBe("config_error");
    expect(errorLine.error?.message).toContain("NEWS_TRANSLATOR_BASE_URL");

    const usageIo = capture();
    expect(
      await runCli(["nonsense"], {
        env: testEnv(),
        stdout: usageIo.writeStdout,
        stderr: usageIo.writeStderr,
      }),
    ).toBe(1);
    expect(usageIo.stderr.join("\n")).toContain("Usage:");

    const helpIo = capture();
    expect(
      await runCli(["--help"], {
        env: testEnv(),
        stdout: helpIo.writeStdout,
        stderr: helpIo.writeStderr,
      }),
    ).toBe(0);
    expect(helpIo.stdout.join("\n")).toContain("Usage:");
  });

  test("uses mock translator from config without external keys", async () => {
    const { fake, stateStore, clock } = setupCli();
    const io = capture();
    const exitCode = await runCli(["sync"], {
      env: testEnv({ NEWS_TRANSLATOR: "mock", LOG_LEVEL: "error" }),
      stdout: io.writeStdout,
      stderr: io.writeStderr,
      overrides: {
        fetch: fake.fetch,
        stateStore,
        now: () => clock.now(),
        translator: new MockTranslator(),
      },
    });
    expect(exitCode).toBe(0);
    expect(io.lastJson()["new"]).toBe(1);
  });
});
