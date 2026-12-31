// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { Logger } from "@axl-cloud/service-kit";

export interface SchedulerOptions {
  /** Interval in seconds; `<= 0` disables the scheduler. */
  intervalSeconds: number;
  logger: Logger;
  run: () => Promise<unknown>;
  /** Injectable timer functions for tests. */
  setIntervalFn?: ((callback: () => void, millis: number) => unknown) | undefined;
  clearIntervalFn?: ((handle: unknown) => void) | undefined;
}

export interface SchedulerHandle {
  readonly intervalMs: number;
  stop(): void;
  isTicking(): boolean;
}

function defaultSetInterval(callback: () => void, millis: number): unknown {
  return setInterval(callback, millis);
}

function defaultClearInterval(handle: unknown): void {
  clearInterval(handle as ReturnType<typeof setInterval>);
}

/**
 * Starts the periodic sync timer. Returns `undefined` when the configured
 * interval is `0` (scheduler disabled). Ticks are guarded against overlap and
 * the timer is `unref()`'d so it never keeps the process alive on its own.
 */
export function startScheduler(options: SchedulerOptions): SchedulerHandle | undefined {
  if (!Number.isFinite(options.intervalSeconds) || options.intervalSeconds <= 0) {
    return undefined;
  }
  const intervalMs = Math.round(options.intervalSeconds * 1000);
  if (intervalMs <= 0) return undefined;
  const setIntervalFn = options.setIntervalFn ?? defaultSetInterval;
  const clearIntervalFn = options.clearIntervalFn ?? defaultClearInterval;
  let ticking = false;
  let stopped = false;

  const tick = (): void => {
    if (stopped) return;
    if (ticking) {
      options.logger.debug("scheduler_tick_skipped", { reason: "in_progress" });
      return;
    }
    ticking = true;
    void Promise.resolve()
      .then(() => options.run())
      .catch((error: unknown) => {
        options.logger.error("scheduled_sync_failed", {
          error_message: error instanceof Error ? error.message : String(error),
        });
      })
      .finally(() => {
        ticking = false;
      });
  };

  const handle = setIntervalFn(tick, intervalMs);
  const unrefable = handle as { unref?: () => void };
  if (typeof unrefable.unref === "function") unrefable.unref();

  return {
    intervalMs,
    stop: () => {
      if (stopped) return;
      stopped = true;
      clearIntervalFn(handle);
    },
    isTicking: () => ticking,
  };
}
