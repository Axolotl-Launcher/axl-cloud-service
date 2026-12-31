// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { createLogger } from "@axl-cloud/service-kit";
import { runOxynoteCli } from "../src/oxynote-cli.ts";
import { OxynoteMcpError, type OxynoteMcpClient } from "../src/oxynote-client.ts";
import { startOxynoteSyncScheduler } from "../src/oxynote-schedule.ts";
import {
  OxynoteSyncInProgressError,
  type OxynoteSyncController,
  type OxynoteSyncSummary,
} from "../src/oxynote-sync.ts";

function makeSummary(ok = true): OxynoteSyncSummary {
  return {
    started_at: "2026-06-01T12:00:00.000Z",
    finished_at: "2026-06-01T12:00:01.000Z",
    ok,
    documents_scanned: 0,
    tagged_documents: 0,
    groups: [],
    counts: { created: 0, updated: 0, unchanged: 0, withdrawn: 0, rejected: 0 },
  };
}

function makeLogCapture(): {
  logger: ReturnType<typeof createLogger>;
  records: () => Array<Record<string, unknown>>;
} {
  const lines: string[] = [];
  const logger = createLogger({
    service: "test",
    level: "debug",
    write: (line: string) => lines.push(line),
  });
  return {
    logger,
    records: () => lines.map((line) => JSON.parse(line) as Record<string, unknown>),
  };
}

function flush(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

describe("Oxynote sync scheduler", () => {
  test("runs on start and logs the JSON summary at info level", async () => {
    const capture = makeLogCapture();
    let runs = 0;
    const summary = makeSummary(true);
    const controller: OxynoteSyncController = {
      async run() {
        runs += 1;
        return summary;
      },
      status: () => ({
        enabled: true,
        interval_seconds: 60,
        tag: "axl-announcement",
        last_run: null,
        running: false,
      }),
    };
    const handle = startOxynoteSyncScheduler({
      controller,
      enabled: true,
      syncOnStart: true,
      intervalSeconds: 60,
      logger: capture.logger,
    });
    await flush();
    expect(runs).toBe(1);
    const records = capture.records();
    const runLog = records.find((record) => record.msg === "oxynote_sync_run");
    expect(runLog).toBeDefined();
    expect(runLog?.level).toBe("info");
    expect(runLog?.summary).toEqual(summary);
    handle.stop();
  });

  test("logs fatal summaries and thrown errors at error level and skips disabled or in-progress runs", async () => {
    const fatalCapture = makeLogCapture();
    const fatalController: OxynoteSyncController = {
      async run() {
        return makeSummary(false);
      },
      status: () => ({
        enabled: true,
        interval_seconds: 60,
        tag: "tag",
        last_run: null,
        running: false,
      }),
    };
    const fatalHandle = startOxynoteSyncScheduler({
      controller: fatalController,
      enabled: true,
      syncOnStart: true,
      intervalSeconds: 0,
      logger: fatalCapture.logger,
    });
    await flush();
    const fatalLog = fatalCapture.records().find((record) => record.msg === "oxynote_sync_failed");
    expect(fatalLog?.level).toBe("error");
    expect((fatalLog?.summary as OxynoteSyncSummary | undefined)?.ok).toBe(false);
    fatalHandle.stop();

    const errorCapture = makeLogCapture();
    const errorController: OxynoteSyncController = {
      async run() {
        throw new Error("boom");
      },
      status: () => ({
        enabled: true,
        interval_seconds: 60,
        tag: "tag",
        last_run: null,
        running: false,
      }),
    };
    const errorHandle = startOxynoteSyncScheduler({
      controller: errorController,
      enabled: true,
      syncOnStart: true,
      intervalSeconds: 0,
      logger: errorCapture.logger,
    });
    await flush();
    const errorLog = errorCapture.records().find((record) => record.msg === "oxynote_sync_error");
    expect(errorLog?.level).toBe("error");
    expect(errorLog?.error_message).toBe("boom");
    errorHandle.stop();

    const skipCapture = makeLogCapture();
    const skipController: OxynoteSyncController = {
      async run() {
        throw new OxynoteSyncInProgressError();
      },
      status: () => ({
        enabled: true,
        interval_seconds: 60,
        tag: "tag",
        last_run: null,
        running: true,
      }),
    };
    const skipHandle = startOxynoteSyncScheduler({
      controller: skipController,
      enabled: true,
      syncOnStart: true,
      intervalSeconds: 0,
      logger: skipCapture.logger,
    });
    await flush();
    const skipLog = skipCapture.records().find((record) => record.msg === "oxynote_sync_skipped");
    expect(skipLog?.level).toBe("warn");
    skipHandle.stop();

    const disabledCapture = makeLogCapture();
    let disabledRuns = 0;
    const disabledController: OxynoteSyncController = {
      async run() {
        disabledRuns += 1;
        return makeSummary(true);
      },
      status: () => ({
        enabled: false,
        interval_seconds: 0,
        tag: "tag",
        last_run: null,
        running: false,
      }),
    };
    const disabledHandle = startOxynoteSyncScheduler({
      controller: disabledController,
      enabled: false,
      syncOnStart: true,
      intervalSeconds: 0,
      logger: disabledCapture.logger,
    });
    await flush();
    expect(disabledRuns).toBe(0);
    disabledHandle.stop();
  });
});

class StubClient implements OxynoteMcpClient {
  listError: Error | undefined;
  documents: Array<{ id: string; name: string; content: string; tags: string[] }>;

  constructor(documents: StubClient["documents"]) {
    this.documents = documents;
  }

  async listDocuments() {
    if (this.listError !== undefined) throw this.listError;
    return this.documents.map((doc) => ({
      id: doc.id,
      name: doc.name,
      branches: [{ id: `${doc.id}-main`, default: true }],
    }));
  }

  async getDocument(documentId: string, branchId: string) {
    const doc = this.documents.find((candidate) => candidate.id === documentId);
    if (doc === undefined) throw new Error("missing document");
    return {
      document_id: doc.id,
      name: doc.name,
      branches: [{ id: branchId, default: true }],
      tags: doc.tags.map((name) => ({ name })),
      content: doc.content,
    };
  }
}

function cliEnv(): Record<string, string> {
  return {
    OXYNOTE_MCP_URL: "http://127.0.0.1:8080/core/api/mcp",
    OXYNOTE_MCP_TOKEN: "token",
  };
}

function docContent(key: string, lang = "zh-CN"): string {
  return `<pre language="axl-announcement">${JSON.stringify({
    key,
    lang,
    placements: ["banner"],
    priority: "normal",
    targeting: { all: true },
  })}</pre><p>Body</p>`;
}

describe("Oxynote CLI", () => {
  test("prints a JSON disabled error and exits 1 without Oxynote configuration", async () => {
    const lines: string[] = [];
    const code = await runOxynoteCli({ env: {}, stdout: (line) => lines.push(line) });
    expect(code).toBe(1);
    const output = JSON.parse(lines.join("").trim()) as Record<string, unknown>;
    expect(output.ok).toBe(false);
    expect((output.error as Record<string, unknown>).code).toBe("oxynote_sync_disabled");
  });

  test("prints a config error and exits 1 for invalid configuration", async () => {
    const lines: string[] = [];
    const code = await runOxynoteCli({
      env: { ...cliEnv(), OXYNOTE_SYNC_INTERVAL: "bad" },
      stdout: (line) => lines.push(line),
    });
    expect(code).toBe(1);
    const output = JSON.parse(lines.join("").trim()) as Record<string, unknown>;
    expect((output.error as Record<string, unknown>).code).toBe("config_error");
  });

  test("prints the run summary and exits 0 for completed runs, including rejected groups", async () => {
    const lines: string[] = [];
    const client = new StubClient([
      { id: "doc-1", name: "Welcome", content: docContent("welcome"), tags: ["axl-announcement"] },
      {
        id: "doc-2",
        name: "Duplicate",
        content: docContent("welcome"),
        tags: ["axl-announcement"],
      },
    ]);
    const code = await runOxynoteCli({
      env: cliEnv(),
      client,
      stdout: (line) => lines.push(line),
    });
    expect(code).toBe(0);
    const output = JSON.parse(lines.join("").trim()) as OxynoteSyncSummary;
    expect(output.ok).toBe(true);
    expect(output.documents_scanned).toBe(2);
    expect(output.tagged_documents).toBe(2);
    expect(output.counts.rejected).toBe(1);
    expect(output.groups[0]?.action).toBe("rejected");
  });

  test("prints the fatal summary and exits 1 when MCP fails", async () => {
    const lines: string[] = [];
    const client = new StubClient([]);
    client.listError = new OxynoteMcpError(
      "mcp_http_error",
      "Oxynote MCP request failed with HTTP 503",
      503,
    );
    const code = await runOxynoteCli({
      env: cliEnv(),
      client,
      stdout: (line) => lines.push(line),
    });
    expect(code).toBe(1);
    const output = JSON.parse(lines.join("").trim()) as OxynoteSyncSummary;
    expect(output.ok).toBe(false);
    expect(output.error).toEqual({
      code: "mcp_http_error",
      message: "Oxynote MCP request failed with HTTP 503",
    });
  });
});
