// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { createLogger } from "@axl-cloud/service-kit";
import { loadConfig } from "../src/config.ts";
import { startScheduler } from "../src/scheduler.ts";
import { silentLogger } from "./helpers.ts";

function flush(): Promise<void> {
  return new Promise((resolve) => {
    setTimeout(resolve, 0);
  });
}

describe("startScheduler", () => {
  test("is disabled when interval is 0 or negative", () => {
    let scheduled = 0;
    const setIntervalFn = () => {
      scheduled += 1;
      return 1;
    };
    expect(
      startScheduler({
        intervalSeconds: 0,
        logger: silentLogger(),
        run: async () => {},
        setIntervalFn,
      }),
    ).toBeUndefined();
    expect(
      startScheduler({
        intervalSeconds: -5,
        logger: silentLogger(),
        run: async () => {},
        setIntervalFn,
      }),
    ).toBeUndefined();
    expect(scheduled).toBe(0);
    expect(
      loadConfig({ NEWS_TRANSLATOR: "mock", NEWS_SYNC_INTERVAL: "0" }).syncIntervalSeconds,
    ).toBe(0);
  });

  test("schedules ticks with the configured interval, unrefs, guards overlap and stops", async () => {
    let capturedCallback: (() => void) | undefined;
    let capturedMillis = 0;
    let cleared = 0;
    let unrefCalled = false;
    const handle = {
      unref() {
        unrefCalled = true;
      },
    };
    let resolveRun: () => void = () => {};
    let calls = 0;
    const runPromise = new Promise<void>((resolve) => {
      resolveRun = resolve;
    });
    const scheduler = startScheduler({
      intervalSeconds: 900,
      logger: silentLogger(),
      run: () => {
        calls += 1;
        return runPromise;
      },
      setIntervalFn: (callback, millis) => {
        capturedCallback = callback;
        capturedMillis = millis;
        return handle;
      },
      clearIntervalFn: () => {
        cleared += 1;
      },
    });
    expect(scheduler).toBeDefined();
    expect(scheduler?.intervalMs).toBe(900_000);
    expect(capturedMillis).toBe(900_000);
    expect(unrefCalled).toBe(true);
    expect(calls).toBe(0);

    const tick = capturedCallback ?? (() => {});
    tick();
    await flush();
    expect(calls).toBe(1);
    expect(scheduler?.isTicking()).toBe(true);

    // Overlapping tick is skipped while the first run is still pending.
    tick();
    await flush();
    expect(calls).toBe(1);

    resolveRun();
    await flush();
    expect(scheduler?.isTicking()).toBe(false);

    tick();
    await flush();
    expect(calls).toBe(2);

    scheduler?.stop();
    expect(cleared).toBe(1);
    scheduler?.stop();
    expect(cleared).toBe(1);
    tick();
    await flush();
    expect(calls).toBe(2);
  });

  test("logs scheduled sync failures without throwing", async () => {
    const lines: string[] = [];
    const logger = createLogger({
      service: "scheduler-test",
      level: "error",
      write: (line) => {
        lines.push(line);
      },
    });
    let capturedCallback: (() => void) | undefined;
    const scheduler = startScheduler({
      intervalSeconds: 1,
      logger,
      run: () => Promise.reject(new Error("boom")),
      setIntervalFn: (callback) => {
        capturedCallback = callback;
        return 1;
      },
      clearIntervalFn: () => {},
    });
    expect(scheduler).toBeDefined();
    capturedCallback?.();
    await flush();
    await flush();
    expect(scheduler?.isTicking()).toBe(false);
    expect(lines.some((line) => line.includes("scheduled_sync_failed"))).toBe(true);
    expect(lines.some((line) => line.includes("boom"))).toBe(true);
    scheduler?.stop();
  });
});
