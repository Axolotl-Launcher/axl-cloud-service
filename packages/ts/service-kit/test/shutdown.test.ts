// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { EventEmitter } from "node:events";
import {
  createLogger,
  installShutdown,
  type Logger,
  type ShutdownSignalTarget,
} from "../src/index.ts";

function captureLogger() {
  const lines: string[] = [];
  const logger: Logger = createLogger({
    service: "shutdown-test",
    level: "debug",
    write: (line) => {
      lines.push(line);
    },
  });
  return {
    logger,
    records: () => lines.map((line) => JSON.parse(line) as Record<string, unknown>),
  };
}

function fakeTarget(): { emitter: EventEmitter; target: ShutdownSignalTarget } {
  const emitter = new EventEmitter();
  return { emitter, target: emitter as unknown as ShutdownSignalTarget };
}

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

describe("graceful shutdown", () => {
  test("calls stop() once on SIGINT and removes listeners on dispose", async () => {
    const calls: Array<boolean | undefined> = [];
    const app = {
      stop(force?: boolean): Promise<void> {
        calls.push(force);
        return Promise.resolve();
      },
    };
    const { emitter, target } = fakeTarget();
    const { logger, records } = captureLogger();

    const dispose = installShutdown(app, {
      signals: ["SIGINT", "SIGTERM"],
      target,
      logger,
    });
    expect(emitter.listenerCount("SIGINT")).toBe(1);
    expect(emitter.listenerCount("SIGTERM")).toBe(1);

    emitter.emit("SIGINT");
    emitter.emit("SIGINT");
    await delay(0);
    expect(calls).toEqual([undefined]);
    expect(records().some((record) => record.msg === "shutdown_started")).toBe(true);
    expect(records().some((record) => record.msg === "shutdown_complete")).toBe(true);

    dispose();
    expect(emitter.listenerCount("SIGINT")).toBe(0);
    expect(emitter.listenerCount("SIGTERM")).toBe(0);
    dispose();
  });

  test("guards against duplicate installs for the same app", async () => {
    const calls: Array<boolean | undefined> = [];
    const app = {
      stop(force?: boolean): Promise<void> {
        calls.push(force);
        return Promise.resolve();
      },
    };
    const { emitter, target } = fakeTarget();
    const first = installShutdown(app, { signals: ["SIGINT"], target });
    const second = installShutdown(app, { signals: ["SIGINT", "SIGTERM"], target });
    expect(second).toBe(first);
    expect(emitter.listenerCount("SIGINT")).toBe(1);
    expect(emitter.listenerCount("SIGTERM")).toBe(0);

    emitter.emit("SIGINT");
    await delay(0);
    expect(calls).toEqual([undefined]);
    first();

    const { emitter: fresh, target: freshTarget } = fakeTarget();
    const third = installShutdown(app, { signals: ["SIGINT"], target: freshTarget });
    expect(third).not.toBe(first);
    expect(fresh.listenerCount("SIGINT")).toBe(1);
    third();
  });

  test("forces stop(true) after timeout when graceful stop hangs", async () => {
    const calls: Array<boolean | undefined> = [];
    const app = {
      stop(force?: boolean): Promise<void> {
        calls.push(force);
        if (force === true) return Promise.resolve();
        return new Promise<void>(() => {});
      },
    };
    const { emitter, target } = fakeTarget();
    const { logger, records } = captureLogger();

    const dispose = installShutdown(app, {
      signals: ["SIGTERM"],
      timeoutMs: 15,
      target,
      logger,
    });
    emitter.emit("SIGTERM");
    await delay(45);
    expect(calls).toEqual([undefined, true]);
    expect(records().some((record) => record.msg === "shutdown_timeout")).toBe(true);
    dispose();
  });

  test("reports stop failures through onError and logger", async () => {
    const errors: unknown[] = [];
    const app = {
      stop(): Promise<void> {
        return Promise.reject(new Error("stop failed"));
      },
    };
    const { emitter, target } = fakeTarget();
    const { logger, records } = captureLogger();
    const dispose = installShutdown(app, {
      signals: ["SIGINT"],
      target,
      logger,
      onError: (error) => {
        errors.push(error);
      },
    });
    emitter.emit("SIGINT");
    await delay(0);
    expect(errors).toHaveLength(1);
    expect(records().some((record) => record.msg === "shutdown_failed")).toBe(true);
    dispose();
  });

  test("supports an empty signal list without registering listeners", () => {
    let called = false;
    const app = {
      stop(): void {
        called = true;
      },
    };
    const { emitter, target } = fakeTarget();
    const dispose = installShutdown(app, { signals: [], target });
    expect(emitter.eventNames()).toEqual([]);
    dispose();
    expect(called).toBe(false);
  });

  test("rejects negative timeout", () => {
    const app = { stop: () => undefined };
    expect(() => installShutdown(app, { signals: [], timeoutMs: -1 })).toThrow(RangeError);
  });
});
