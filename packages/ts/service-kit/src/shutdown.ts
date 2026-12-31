// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { Logger } from "./log.ts";

/** Minimal surface of an Elysia app needed for graceful shutdown. */
export interface StoppableApp {
  stop(closeActiveConnections?: boolean): unknown;
}

/** Minimal signal emitter surface; `process` and Node `EventEmitter` both satisfy it. */
export interface ShutdownSignalTarget {
  on(event: string, listener: () => void): unknown;
  off?(event: string, listener: () => void): unknown;
  removeListener?(event: string, listener: () => void): unknown;
}

/** Options for {@link installShutdown}. */
export interface InstallShutdownOptions {
  /** Signals to listen for. Defaults to `['SIGINT', 'SIGTERM']`. */
  signals?: readonly string[];
  /** Maximum time to wait for graceful `stop()` before calling `stop(true)`. Defaults to 10 000 ms. */
  timeoutMs?: number;
  /** Signal emitter, injectable for tests. Defaults to `process`. */
  target?: ShutdownSignalTarget;
  logger?: Logger;
  /** Called when `stop()` rejects or the forced stop fails. */
  onError?: (error: unknown) => void;
}

const installed = new WeakMap<StoppableApp, () => void>();

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

function unrefTimer(handle: unknown): void {
  const timer = handle as { unref?: () => void };
  if (typeof timer.unref === "function") timer.unref();
}

/**
 * Installs SIGINT/SIGTERM handlers that stop the app gracefully. If `stop()`
 * does not settle within `timeoutMs`, a forced `stop(true)` is issued. Calling
 * the returned disposer removes the listeners and allows re-installation;
 * calling `installShutdown` twice for the same app returns the existing
 * disposer without registering duplicate listeners.
 */
export function installShutdown(
  app: StoppableApp,
  options: InstallShutdownOptions = {},
): () => void {
  const existing = installed.get(app);
  if (existing !== undefined) return existing;

  const signals = [...new Set(options.signals ?? ["SIGINT", "SIGTERM"])];
  const timeoutMs = options.timeoutMs ?? 10_000;
  if (!Number.isFinite(timeoutMs) || timeoutMs < 0) {
    throw new RangeError("timeoutMs must be a non-negative finite number");
  }
  const target: ShutdownSignalTarget = options.target ?? process;
  const logger = options.logger;
  const listeners: Array<{ signal: string; listener: () => void }> = [];
  let disposed = false;
  let stopping = false;

  const reportError = (error: unknown): void => {
    logger?.error("shutdown_failed", { error_message: errorMessage(error) });
    options.onError?.(error);
  };

  const handleSignal = (signal: string): void => {
    if (stopping) return;
    stopping = true;
    logger?.info("shutdown_started", { signal, timeout_ms: timeoutMs });

    let settled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    if (timeoutMs > 0) {
      timer = setTimeout(() => {
        timer = undefined;
        if (settled) return;
        logger?.warn("shutdown_timeout", { signal, timeout_ms: timeoutMs });
        try {
          Promise.resolve(app.stop(true)).catch(reportError);
        } catch (error) {
          reportError(error);
        }
      }, timeoutMs);
      unrefTimer(timer);
    }

    const finish = (): void => {
      settled = true;
      if (timer !== undefined) {
        clearTimeout(timer);
        timer = undefined;
      }
    };

    try {
      Promise.resolve(app.stop())
        .then(() => {
          finish();
          logger?.info("shutdown_complete", { signal });
        })
        .catch((error: unknown) => {
          finish();
          reportError(error);
        });
    } catch (error) {
      finish();
      reportError(error);
    }
  };

  for (const signal of signals) {
    const listener = (): void => {
      handleSignal(signal);
    };
    target.on(signal, listener);
    listeners.push({ signal, listener });
  }

  const dispose = (): void => {
    if (disposed) return;
    disposed = true;
    for (const { signal, listener } of listeners) {
      if (typeof target.off === "function") target.off(signal, listener);
      else if (typeof target.removeListener === "function") target.removeListener(signal, listener);
    }
    listeners.length = 0;
    installed.delete(app);
  };

  installed.set(app, dispose);
  return dispose;
}
