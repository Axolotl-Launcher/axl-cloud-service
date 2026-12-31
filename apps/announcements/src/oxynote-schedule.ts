// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { Logger } from "@axl-cloud/service-kit";
import {
  OxynoteSyncInProgressError,
  type OxynoteSyncController,
  type OxynoteSyncSummary,
} from "./oxynote-sync.ts";

export interface OxynoteSyncSchedulerOptions {
  controller: OxynoteSyncController;
  enabled: boolean;
  syncOnStart: boolean;
  intervalSeconds: number;
  logger: Logger;
}

export interface OxynoteSyncSchedulerHandle {
  stop(): void;
}

function logRunSummary(logger: Logger, summary: OxynoteSyncSummary): void {
  if (summary.ok) {
    logger.info("oxynote_sync_run", { summary });
  } else {
    logger.error("oxynote_sync_failed", { summary });
  }
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

/**
 * Triggers an optional run on startup and a periodic timer. The timer is
 * unref'd so it never keeps a test or short-lived process alive on its own.
 */
export function startOxynoteSyncScheduler(
  options: OxynoteSyncSchedulerOptions,
): OxynoteSyncSchedulerHandle {
  let stopped = false;
  let timer: ReturnType<typeof setInterval> | undefined;

  const runOnce = async (): Promise<void> => {
    try {
      const summary = await options.controller.run();
      logRunSummary(options.logger, summary);
    } catch (error) {
      if (error instanceof OxynoteSyncInProgressError) {
        options.logger.warn("oxynote_sync_skipped", { reason: "sync_in_progress" });
        return;
      }
      options.logger.error("oxynote_sync_error", { error_message: errorMessage(error) });
    }
  };

  if (options.enabled) {
    if (options.syncOnStart) {
      void runOnce();
    }
    if (options.intervalSeconds > 0) {
      timer = setInterval(() => {
        if (!stopped) void runOnce();
      }, options.intervalSeconds * 1000);
      const maybeUnref = timer as unknown as { unref?: () => void };
      maybeUnref.unref?.();
    }
  }

  return {
    stop: () => {
      stopped = true;
      if (timer !== undefined) {
        clearInterval(timer);
        timer = undefined;
      }
    },
  };
}
