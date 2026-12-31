// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { MemoryRepository } from "../src/memory-repository.ts";
import {
  OxynoteMcpError,
  type OxynoteBranch,
  type OxynoteMcpClient,
} from "../src/oxynote-client.ts";
import {
  OxynoteSyncInProgressError,
  OxynoteSyncRunner,
  type OxynoteSyncSummary,
} from "../src/oxynote-sync.ts";

const START = "2026-06-01T12:00:00.000Z";

interface FakeDocSpec {
  id: string;
  name: string;
  content: string;
  tags?: string[];
  defaultBranch?: string | null;
  branches?: OxynoteBranch[];
}

function branchesFor(spec: FakeDocSpec): OxynoteBranch[] {
  if (spec.branches !== undefined) return spec.branches;
  if (spec.defaultBranch === null) return [{ id: `${spec.id}-other`, default: false }];
  return [{ id: spec.defaultBranch ?? `${spec.id}-main`, default: true }];
}

class FakeOxynoteClient implements OxynoteMcpClient {
  specs: FakeDocSpec[];
  listError: Error | undefined;
  getError: Error | undefined;
  listGate: Promise<void> | undefined;
  listCalls = 0;
  getCalls: Array<{ document_id: string; branch_id: string }> = [];

  constructor(specs: FakeDocSpec[]) {
    this.specs = specs;
  }

  async listDocuments() {
    this.listCalls += 1;
    if (this.listGate !== undefined) await this.listGate;
    if (this.listError !== undefined) throw this.listError;
    return this.specs.map((spec) => ({
      id: spec.id,
      name: spec.name,
      branches: branchesFor(spec),
    }));
  }

  async getDocument(documentId: string, branchId: string) {
    this.getCalls.push({ document_id: documentId, branch_id: branchId });
    if (this.getError !== undefined) throw this.getError;
    const spec = this.specs.find((candidate) => candidate.id === documentId);
    if (spec === undefined) throw new Error("document not found");
    return {
      document_id: spec.id,
      name: spec.name,
      branches: branchesFor(spec),
      tags: (spec.tags ?? ["axl-announcement"]).map((name) => ({ name })),
      content: spec.content,
    };
  }
}

interface Clock {
  iso(): string;
  set(iso: string): void;
  advance(milliseconds: number): void;
}

function makeClock(): Clock {
  let current = Date.parse(START);
  return {
    iso: () => new Date(current).toISOString(),
    set: (iso: string) => {
      current = Date.parse(iso);
    },
    advance: (milliseconds: number) => {
      current += milliseconds;
    },
  };
}

function xmlEscapeJson(value: Record<string, unknown>): string {
  return JSON.stringify(value).replace(/&/g, "&amp;").replace(/</g, "&lt;");
}

function content(metadata: Record<string, unknown>, body = "<p>Body</p>"): string {
  return `<pre language="axl-announcement">${xmlEscapeJson(metadata)}</pre>${body}`;
}

function baseMetadata(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    key: "welcome",
    lang: "zh-CN",
    placements: ["banner", "list"],
    priority: "normal",
    targeting: { all: true },
    ...overrides,
  };
}

function makeDoc(
  overrides: Partial<FakeDocSpec> & { metadata?: Record<string, unknown>; body?: string } = {},
) {
  const spec: FakeDocSpec = {
    id: overrides.id ?? "doc-1",
    name: overrides.name ?? "Welcome",
    content:
      overrides.content ??
      content(overrides.metadata ?? baseMetadata(), overrides.body ?? "<p>Body</p>"),
    tags: overrides.tags ?? ["axl-announcement"],
  };
  if (overrides.defaultBranch !== undefined) spec.defaultBranch = overrides.defaultBranch;
  if (overrides.branches !== undefined) spec.branches = overrides.branches;
  return spec;
}

interface Harness {
  repo: MemoryRepository;
  client: FakeOxynoteClient;
  runner: OxynoteSyncRunner;
  clock: Clock;
}

function makeHarness(specs: FakeDocSpec[]): Harness {
  const clock = makeClock();
  const repo = new MemoryRepository();
  const client = new FakeOxynoteClient(specs);
  const runner = new OxynoteSyncRunner({
    repo,
    client,
    tag: "axl-announcement",
    now: () => new Date(clock.iso()),
    intervalSeconds: 45,
  });
  return { repo, client, runner, clock };
}

function findGroup(summary: OxynoteSyncSummary, key: string): OxynoteSyncSummary["groups"][number] {
  const group = summary.groups.find((candidate) => candidate.key === key);
  if (group === undefined) throw new Error(`missing group ${key}`);
  return group;
}

describe("Oxynote sync lifecycle", () => {
  test("creates a published oxynote announcement with audit and summary", async () => {
    const harness = makeHarness([
      makeDoc({
        id: "doc-1",
        name: "Welcome",
        metadata: baseMetadata({
          priority: "high",
          summary: "Short summary",
          action_label: "Open",
          action_url: "https://axlmc.org/open",
        }),
        body: "<h1>Hello</h1><p>Body &amp; more</p>",
      }),
    ]);
    const summary = await harness.runner.run();
    expect(summary.ok).toBe(true);
    expect(summary.started_at).toBe(START);
    expect(summary.finished_at).toBe(START);
    expect(summary.documents_scanned).toBe(1);
    expect(summary.tagged_documents).toBe(1);
    expect(summary.counts).toEqual({
      created: 1,
      updated: 0,
      unchanged: 0,
      withdrawn: 0,
      rejected: 0,
    });
    expect(summary.groups).toHaveLength(1);
    const group = summary.groups[0]!;
    expect(group.key).toBe("welcome");
    expect(group.action).toBe("created");
    expect(group.revision).toBe(1);
    expect(group.announcement_id).toBeString();
    expect(group.errors).toBeUndefined();

    const record = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(record).not.toBeNull();
    expect(record?.id).toBe(group.announcement_id);
    expect(record?.status).toBe("published");
    expect(record?.revision).toBe(1);
    expect(record?.notify_revision).toBe(1);
    expect(record?.source).toBe("oxynote");
    expect(record?.source_ref).toBe("oxynote:welcome");
    expect(record?.published_at).toBe(START);
    expect(record?.created_at).toBe(START);
    expect(record?.updated_at).toBe(START);
    expect(record?.priority).toBe("high");
    expect(record?.placements).toEqual(["banner", "list"]);
    expect(record?.targeting).toEqual({ all: true });
    expect(record?.translations).toEqual([
      {
        lang: "zh-CN",
        title: "Welcome",
        summary: "Short summary",
        content_markdown: "# Hello\n\nBody &amp; more",
        action_label: "Open",
        action_url: "https://axlmc.org/open",
      },
    ]);

    const audit = await harness.repo.listAudit(record!.id);
    expect(audit).toHaveLength(1);
    expect(audit[0]).toMatchObject({
      action: "create",
      actor: "oxynote-sync",
      request_id: `oxynote-sync:${START}`,
      before: null,
    });
    expect(audit[0]?.after?.source_ref).toBe("oxynote:welcome");

    const status = harness.runner.status();
    expect(status.enabled).toBe(true);
    expect(status.interval_seconds).toBe(45);
    expect(status.tag).toBe("axl-announcement");
    expect(status.running).toBe(false);
    expect(status.last_run).toEqual(summary);
  });

  test("ignores untagged documents and skips documents without a default branch", async () => {
    const harness = makeHarness([
      makeDoc({ id: "doc-other", tags: ["other"] }),
      makeDoc({ id: "doc-no-default", defaultBranch: null }),
    ]);
    const summary = await harness.runner.run();
    expect(summary.ok).toBe(true);
    expect(summary.documents_scanned).toBe(2);
    expect(summary.tagged_documents).toBe(0);
    expect(summary.groups).toEqual([]);
    expect(harness.client.getCalls).toHaveLength(1);
    expect(harness.client.getCalls[0]).toEqual({
      document_id: "doc-other",
      branch_id: "doc-other-main",
    });
  });

  test("reports unchanged runs without writes or audit entries", async () => {
    const harness = makeHarness([makeDoc()]);
    const first = await harness.runner.run();
    expect(first.groups[0]?.action).toBe("created");
    const record = await harness.repo.findBySourceRef("oxynote:welcome");

    harness.clock.advance(60_000);
    const second = await harness.runner.run();
    expect(second.ok).toBe(true);
    expect(second.counts).toEqual({
      created: 0,
      updated: 0,
      unchanged: 1,
      withdrawn: 0,
      rejected: 0,
    });
    const group = second.groups[0]!;
    expect(group.action).toBe("unchanged");
    expect(group.announcement_id).toBe(record!.id);
    expect(group.revision).toBe(1);

    const after = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(after?.revision).toBe(1);
    expect(after?.updated_at).toBe(START);
    expect(await harness.repo.listAudit(record!.id)).toHaveLength(1);
  });

  test("body and summary edits bump revision only unless notify_on_edit is true", async () => {
    const doc = makeDoc({ metadata: baseMetadata(), body: "<p>Body v1</p>" });
    const harness = makeHarness([doc]);
    await harness.runner.run();
    const record = await harness.repo.findBySourceRef("oxynote:welcome");

    harness.clock.set("2026-06-01T12:01:00.000Z");
    doc.content = content(baseMetadata({ summary: "New summary" }), "<p>Body v2</p>");
    const bodyEdit = await harness.runner.run();
    expect(bodyEdit.groups[0]).toMatchObject({ key: "welcome", action: "updated", revision: 2 });
    let updated = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(updated?.revision).toBe(2);
    expect(updated?.notify_revision).toBe(1);
    expect(updated?.updated_at).toBe("2026-06-01T12:01:00.000Z");
    expect(updated?.translations[0]?.content_markdown).toBe("Body v2");
    expect(updated?.translations[0]?.summary).toBe("New summary");

    harness.clock.set("2026-06-01T12:02:00.000Z");
    doc.content = content(
      baseMetadata({ summary: "New summary", notify_on_edit: true }),
      "<p>Body v3</p>",
    );
    const notifyEdit = await harness.runner.run();
    expect(notifyEdit.groups[0]).toMatchObject({ key: "welcome", action: "updated", revision: 3 });
    updated = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(updated?.revision).toBe(3);
    expect(updated?.notify_revision).toBe(2);

    const audit = await harness.repo.listAudit(record!.id);
    expect(audit.map((entry) => entry.action)).toEqual(["create", "update", "update"]);
    expect(audit[0]?.actor).toBe("oxynote-sync");
    expect(audit[1]?.before?.revision).toBe(1);
    expect(audit[1]?.after?.revision).toBe(2);
    expect(audit[1]?.request_id).toBe("oxynote-sync:2026-06-01T12:01:00.000Z");
  });

  test("material changes bump notify_revision without notify_on_edit", async () => {
    const doc = makeDoc({ metadata: baseMetadata(), body: "<p>Body</p>" });
    const harness = makeHarness([doc]);
    await harness.runner.run();

    let expectedRevision = 1;
    let expectedNotify = 1;
    const update = async (metadataOverrides: Record<string, unknown>, name = "Welcome") => {
      harness.clock.advance(1000);
      doc.name = name;
      doc.content = content(baseMetadata(metadataOverrides), "<p>Body</p>");
      const summary = await harness.runner.run();
      expectedRevision += 1;
      expectedNotify += 1;
      const record = await harness.repo.findBySourceRef("oxynote:welcome");
      expect(summary.groups[0]).toMatchObject({
        key: "welcome",
        action: "updated",
        revision: expectedRevision,
      });
      expect(record?.revision).toBe(expectedRevision);
      expect(record?.notify_revision).toBe(expectedNotify);
      return summary;
    };

    await update({ priority: "high" });
    await update({ priority: "high", placements: ["list"] });
    await update({ priority: "high", placements: ["list"], type: "modal" });
    await update({
      priority: "high",
      placements: ["list"],
      type: "modal",
      targeting: { channels: ["release"] },
    });
    await update(
      {
        priority: "high",
        placements: ["list"],
        type: "modal",
        targeting: { channels: ["release"] },
      },
      "New title",
    );
    await update({
      priority: "high",
      placements: ["list"],
      type: "modal",
      targeting: { channels: ["release"] },
      action_label: "Go",
      action_url: "https://axlmc.org/go",
    });
  });

  test("multi-language groups add/remove languages and bump notify_revision", async () => {
    const zh = makeDoc({
      id: "doc-zh",
      name: "欢迎",
      metadata: baseMetadata({ lang: "zh-CN" }),
      body: "<p>中文</p>",
    });
    const en = makeDoc({
      id: "doc-en",
      name: "Welcome",
      metadata: baseMetadata({ lang: "en" }),
      body: "<p>English</p>",
    });
    const harness = makeHarness([zh, en]);
    const first = await harness.runner.run();
    expect(first.groups[0]).toMatchObject({ key: "welcome", action: "created", revision: 1 });
    let record = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(record?.default_lang).toBe("zh-CN");
    expect(record?.translations.map((translation) => translation.lang).sort()).toEqual([
      "en",
      "zh-CN",
    ]);
    expect(record?.translations.find((translation) => translation.lang === "en")?.title).toBe(
      "Welcome",
    );

    // Adding a language is material.
    harness.clock.advance(1000);
    const fr = makeDoc({
      id: "doc-fr",
      name: "Bienvenue",
      metadata: baseMetadata({ lang: "fr" }),
      body: "<p>Français</p>",
    });
    harness.client.specs = [zh, en, fr];
    const added = await harness.runner.run();
    expect(added.groups[0]).toMatchObject({ key: "welcome", action: "updated", revision: 2 });
    record = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(record?.notify_revision).toBe(2);
    expect(record?.translations).toHaveLength(3);

    // Removing a language is material.
    harness.clock.advance(1000);
    harness.client.specs = [zh, fr];
    const removed = await harness.runner.run();
    expect(removed.groups[0]).toMatchObject({ key: "welcome", action: "updated", revision: 3 });
    record = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(record?.notify_revision).toBe(3);
    expect(record?.translations.map((translation) => translation.lang).sort()).toEqual([
      "fr",
      "zh-CN",
    ]);

    // notify_on_edit on any variant bumps notify_revision on body edits.
    harness.clock.advance(1000);
    zh.content = content(baseMetadata({ lang: "zh-CN", notify_on_edit: true }), "<p>中文 2</p>");
    const notified = await harness.runner.run();
    expect(notified.groups[0]).toMatchObject({ key: "welcome", action: "updated", revision: 4 });
    record = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(record?.notify_revision).toBe(4);
  });

  test("first document language becomes default_lang when omitted", async () => {
    const en = makeDoc({
      id: "doc-en",
      name: "Welcome",
      metadata: {
        key: "welcome",
        lang: "en",
        placements: ["list"],
        priority: "normal",
        targeting: { all: true },
      },
      body: "<p>English</p>",
    });
    const zh = makeDoc({
      id: "doc-zh",
      name: "欢迎",
      metadata: {
        key: "welcome",
        lang: "zh-CN",
        placements: ["list"],
        priority: "normal",
        targeting: { all: true },
      },
      body: "<p>中文</p>",
    });
    const harness = makeHarness([en, zh]);
    const summary = await harness.runner.run();
    expect(summary.groups[0]).toMatchObject({ key: "welcome", action: "created" });
    const record = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(record?.default_lang).toBe("en");
  });

  test("withdraws records when documents are removed, untagged or lose default branch, and republishes when restored", async () => {
    const doc = makeDoc({ id: "doc-1", metadata: baseMetadata() });
    const harness = makeHarness([doc]);
    await harness.runner.run();
    const initial = await harness.repo.findBySourceRef("oxynote:welcome");

    // Remove from list.
    harness.clock.set("2026-06-01T12:05:00.000Z");
    harness.client.specs = [];
    const removed = await harness.runner.run();
    expect(removed.ok).toBe(true);
    expect(removed.counts.withdrawn).toBe(1);
    expect(removed.groups[0]).toMatchObject({
      key: "welcome",
      action: "withdrawn",
      announcement_id: initial!.id,
      revision: 2,
    });
    let record = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(record?.status).toBe("withdrawn");
    expect(record?.revision).toBe(2);
    expect(record?.ends_at).toBe("2026-06-01T12:05:00.000Z");
    expect((await harness.repo.listAudit(initial!.id)).map((entry) => entry.action)).toEqual([
      "create",
      "withdraw",
    ]);

    // Already withdrawn records are not reported again.
    const again = await harness.runner.run();
    expect(again.groups).toEqual([]);
    expect(again.counts.withdrawn).toBe(0);

    // Restore -> republished with the same id and preserved published_at.
    harness.clock.set("2026-06-01T12:10:00.000Z");
    harness.client.specs = [doc];
    const restored = await harness.runner.run();
    expect(restored.groups[0]).toMatchObject({
      key: "welcome",
      action: "updated",
      announcement_id: initial!.id,
      revision: 3,
    });
    record = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(record?.status).toBe("published");
    expect(record?.published_at).toBe(START);
    expect(record?.revision).toBe(3);

    // Untag -> withdrawn again.
    harness.clock.set("2026-06-01T12:15:00.000Z");
    doc.tags = ["other"];
    const untagged = await harness.runner.run();
    expect(untagged.groups[0]).toMatchObject({ key: "welcome", action: "withdrawn", revision: 4 });
    record = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(record?.status).toBe("withdrawn");

    // Default branch gone -> already withdrawn, no further change.
    doc.tags = ["axl-announcement"];
    doc.defaultBranch = null;
    const branchless = await harness.runner.run();
    expect(branchless.tagged_documents).toBe(0);
    expect(branchless.groups).toEqual([]);
  });

  test("default branch removal withdraws a published record", async () => {
    const doc = makeDoc();
    const harness = makeHarness([doc]);
    await harness.runner.run();
    harness.clock.advance(1000);
    doc.defaultBranch = null;
    const summary = await harness.runner.run();
    expect(summary.groups[0]).toMatchObject({ key: "welcome", action: "withdrawn" });
  });

  test("never touches native announcement records", async () => {
    const harness = makeHarness([]);
    const nativeInSameRepo = await harness.repo.create({
      actor: "admin",
      request_id: null,
      now: START,
      placements: ["banner"],
      priority: "normal",
      type: null,
      default_lang: "zh-CN",
      targeting: { all: true },
      starts_at: null,
      ends_at: null,
      translations: [
        {
          lang: "zh-CN",
          title: "Native",
          summary: null,
          content_markdown: "Native body",
          action_label: null,
          action_url: null,
        },
      ],
    });
    await harness.repo.publish(nativeInSameRepo.id, {
      actor: "admin",
      request_id: null,
      now: START,
    });
    const summary = await harness.runner.run();
    expect(summary.ok).toBe(true);
    expect(summary.groups).toEqual([]);
    const after = await harness.repo.get(nativeInSameRepo.id);
    expect(after?.status).toBe("published");
    expect(after?.source).toBe("native");
    expect(
      (await harness.repo.listAudit(nativeInSameRepo.id)).map((entry) => entry.action),
    ).toEqual(["create", "publish"]);
  });
});

describe("Oxynote sync rejection and safety", () => {
  test("rejects metadata mismatches, duplicate languages, invalid metadata and validation errors without touching existing records", async () => {
    const valid = makeDoc({ id: "doc-zh", metadata: baseMetadata() });
    const harness = makeHarness([valid]);
    await harness.runner.run();
    const existing = await harness.repo.findBySourceRef("oxynote:welcome");

    const expectRejected = async (
      specs: FakeDocSpec[],
      expectedCode: string,
    ): Promise<OxynoteSyncSummary> => {
      harness.client.specs = specs;
      const summary = await harness.runner.run();
      expect(summary.ok).toBe(true);
      expect(summary.counts.rejected).toBeGreaterThanOrEqual(1);
      const group = findGroup(summary, "welcome");
      expect(group.action).toBe("rejected");
      expect(group.errors?.some((error) => error.code === expectedCode)).toBe(true);
      const record = await harness.repo.findBySourceRef("oxynote:welcome");
      expect(record?.revision).toBe(1);
      expect(record?.status).toBe("published");
      expect(await harness.repo.listAudit(existing!.id)).toHaveLength(1);
      return summary;
    };

    // Shared field mismatch across language variants.
    const mismatch = makeDoc({
      id: "doc-en",
      name: "Welcome",
      metadata: baseMetadata({ lang: "en", placements: ["list"] }),
    });
    await expectRejected([valid, mismatch], "metadata_mismatch");

    // Shared default_lang mismatch.
    const defaultMismatch = makeDoc({
      id: "doc-en",
      name: "Welcome",
      metadata: baseMetadata({ lang: "en", default_lang: "en" }),
    });
    await expectRejected(
      [
        makeDoc({ id: "doc-zh", metadata: baseMetadata({ default_lang: "zh-CN" }) }),
        defaultMismatch,
      ],
      "metadata_mismatch",
    );

    // Duplicate language in group.
    const duplicate = makeDoc({ id: "doc-zh-2", metadata: baseMetadata() });
    await expectRejected([valid, duplicate], "duplicate_lang");

    // Final validation failure (title too long).
    await expectRejected(
      [makeDoc({ id: "doc-long", name: "x".repeat(121), metadata: baseMetadata() })],
      "validation_failed",
    );

    // Action label/url pairing failure.
    await expectRejected(
      [
        makeDoc({
          id: "doc-action",
          metadata: baseMetadata({ action_label: "Only label" }),
        }),
      ],
      "validation_failed",
    );

    // Unsupported content block (with valid key protects existing record).
    await expectRejected(
      [
        makeDoc({
          id: "doc-grid",
          content: content(baseMetadata(), "<grid><p>unsupported</p></grid>"),
        }),
      ],
      "unsupported_block",
    );

    // Unsupported link in body.
    await expectRejected(
      [
        makeDoc({
          id: "doc-link",
          content: content(baseMetadata(), '<p><a href="javascript:alert(1)">bad</a></p>'),
        }),
      ],
      "unsupported_link",
    );

    // Unknown metadata field.
    await expectRejected(
      [makeDoc({ id: "doc-extra", metadata: baseMetadata({ extra: true }) })],
      "invalid_metadata",
    );
  });

  test("unkeyed malformed documents are rejected and do not trigger withdrawals", async () => {
    const valid = makeDoc();
    const harness = makeHarness([valid]);
    await harness.runner.run();
    const existing = await harness.repo.findBySourceRef("oxynote:welcome");

    harness.client.specs = [
      { id: "doc-broken", name: "Broken", content: "<p>unclosed", tags: ["axl-announcement"] },
    ];
    const summary = await harness.runner.run();
    expect(summary.ok).toBe(true);
    expect(summary.groups).toHaveLength(1);
    const group = summary.groups[0]!;
    expect(group.key).toBe("doc-broken");
    expect(group.action).toBe("rejected");
    expect(group.errors?.[0]).toMatchObject({
      document_id: "doc-broken",
      code: "invalid_content_xml",
    });
    const record = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(record?.status).toBe("published");
    expect(record?.revision).toBe(1);
    expect(await harness.repo.listAudit(existing!.id)).toHaveLength(1);
  });

  test("split_doc content is rejected with unsupported_block", async () => {
    const harness = makeHarness([
      {
        id: "doc-split",
        name: "Getting Started",
        tags: ["axl-announcement"],
        content:
          '<split_doc id="d"><left><h1 id="h">Getting Started</h1></left><right><p id="p">Side</p></right></split_doc>',
      },
    ]);
    const summary = await harness.runner.run();
    expect(summary.ok).toBe(true);
    const group = summary.groups[0]!;
    expect(group.action).toBe("rejected");
    expect(group.errors?.[0]).toMatchObject({ code: "unsupported_block" });
    expect(group.errors?.[0]?.message).toContain("split_doc");
    expect(await harness.repo.listBySource("oxynote")).toEqual([]);
  });

  test("fatal MCP errors return ok:false and abort before any mutations", async () => {
    const doc = makeDoc();
    const harness = makeHarness([doc]);
    await harness.runner.run();
    const existing = await harness.repo.findBySourceRef("oxynote:welcome");

    harness.clock.set("2026-06-01T12:10:00.000Z");
    harness.client.listError = new OxynoteMcpError(
      "mcp_http_error",
      "Oxynote MCP request failed with HTTP 503",
      503,
    );
    const listFailure = await harness.runner.run();
    expect(listFailure.ok).toBe(false);
    expect(listFailure.error).toEqual({
      code: "mcp_http_error",
      message: "Oxynote MCP request failed with HTTP 503",
    });
    expect(listFailure.groups).toEqual([]);
    expect(listFailure.counts).toEqual({
      created: 0,
      updated: 0,
      unchanged: 0,
      withdrawn: 0,
      rejected: 0,
    });
    let record = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(record?.status).toBe("published");
    expect(record?.revision).toBe(1);
    expect(await harness.repo.listAudit(existing!.id)).toHaveLength(1);
    expect(harness.runner.status().last_run).toEqual(listFailure);

    harness.client.listError = undefined;
    harness.client.getError = new OxynoteMcpError(
      "mcp_http_error",
      "Oxynote MCP request failed with HTTP 401",
      401,
    );
    const getFailure = await harness.runner.run();
    expect(getFailure.ok).toBe(false);
    expect(getFailure.error?.code).toBe("mcp_http_error");
    expect(getFailure.groups).toEqual([]);
    record = await harness.repo.findBySourceRef("oxynote:welcome");
    expect(record?.status).toBe("published");
    expect(record?.revision).toBe(1);
    expect(await harness.repo.listAudit(existing!.id)).toHaveLength(1);
  });

  test("documents invalid validation rules (default_lang mismatch, notify type, content limits)", async () => {
    const harness = makeHarness([
      makeDoc({
        id: "doc-missing-default",
        metadata: baseMetadata({ lang: "en", default_lang: "fr" }),
      }),
    ]);
    let summary = await harness.runner.run();
    expect(summary.groups[0]).toMatchObject({ key: "welcome", action: "rejected" });
    expect(summary.groups[0]?.errors?.some((error) => error.code === "validation_failed")).toBe(
      true,
    );

    harness.client.specs = [
      makeDoc({
        id: "doc-bad-notify",
        metadata: baseMetadata({ notify_on_edit: "yes" }),
      }),
    ];
    summary = await harness.runner.run();
    expect(summary.groups[0]?.action).toBe("rejected");
    expect(summary.groups[0]?.errors?.some((error) => error.code === "validation_failed")).toBe(
      true,
    );

    harness.client.specs = [
      makeDoc({
        id: "doc-too-large",
        metadata: baseMetadata(),
        body: `<p>${"x".repeat(20_001)}</p>`,
      }),
    ];
    summary = await harness.runner.run();
    expect(summary.groups[0]?.action).toBe("rejected");
    expect(summary.groups[0]?.errors?.some((error) => error.code === "validation_failed")).toBe(
      true,
    );

    const invalidKeyHarness = makeHarness([
      makeDoc({ id: "doc-bad-key", metadata: baseMetadata({ key: "Bad_Key" }) }),
    ]);
    const invalidKeySummary = await invalidKeyHarness.runner.run();
    expect(invalidKeySummary.groups[0]).toMatchObject({
      key: "Bad_Key",
      action: "rejected",
    });
    expect(invalidKeySummary.groups[0]?.errors?.[0]?.code).toBe("invalid_metadata");
  });
});

describe("Oxynote sync concurrency, summaries and repository integration", () => {
  test("prevents concurrent runs and reports running status", async () => {
    const harness = makeHarness([]);
    let release: (() => void) | undefined;
    harness.client.listGate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const first = harness.runner.run();
    await Promise.resolve();
    await Promise.resolve();
    expect(harness.runner.status().running).toBe(true);
    await expect(harness.runner.run()).rejects.toBeInstanceOf(OxynoteSyncInProgressError);
    release?.();
    const summary = await first;
    expect(summary.ok).toBe(true);
    expect(harness.runner.status().running).toBe(false);
    expect(harness.runner.status().last_run).toEqual(summary);
  });

  test("counts scanned, tagged, untagged and mixed group actions", async () => {
    const validA = makeDoc({
      id: "doc-a",
      metadata: baseMetadata({ key: "alpha" }),
      name: "Alpha",
    });
    const invalidB = makeDoc({
      id: "doc-b1",
      metadata: baseMetadata({ key: "beta" }),
      name: "Beta",
    });
    const duplicateB = makeDoc({
      id: "doc-b2",
      metadata: baseMetadata({ key: "beta" }),
      name: "Beta 2",
    });
    const harness = makeHarness([
      validA,
      invalidB,
      duplicateB,
      makeDoc({ id: "doc-untagged", tags: [] }),
      makeDoc({ id: "doc-branchless", defaultBranch: null }),
    ]);
    const summary = await harness.runner.run();
    expect(summary.ok).toBe(true);
    expect(summary.documents_scanned).toBe(5);
    expect(summary.tagged_documents).toBe(3);
    expect(summary.counts).toEqual({
      created: 1,
      updated: 0,
      unchanged: 0,
      withdrawn: 0,
      rejected: 1,
    });
    expect(summary.groups.map((group) => `${group.key}:${group.action}`)).toEqual([
      "alpha:created",
      "beta:rejected",
    ]);
    expect(summary.groups[1]?.errors?.[0]?.code).toBe("duplicate_lang");
  });

  test("saveOxynote supports direct repository use and lists by source/ref", async () => {
    const repo = new MemoryRepository();
    const desired = {
      placements: ["list"],
      priority: "normal",
      type: null,
      default_lang: "zh-CN",
      targeting: { all: true },
      starts_at: null,
      ends_at: null,
      translations: [
        {
          lang: "zh-CN",
          title: "Hello",
          summary: null,
          content_markdown: "Body",
          action_label: null,
          action_url: null,
        },
      ],
    } as const;
    const created = await repo.saveOxynote({
      source_ref: "oxynote:hello",
      actor: "oxynote-sync",
      request_id: "req-1",
      now: START,
      notifyOnEdit: false,
      ...desired,
      placements: [...desired.placements],
      translations: desired.translations.map((translation) => ({ ...translation })),
    });
    expect(created.kind).toBe("created");
    expect(created.announcement.status).toBe("published");
    expect(created.announcement.published_at).toBe(START);
    expect((await repo.findBySourceRef("oxynote:hello"))?.id).toBe(created.announcement.id);
    expect(await repo.findBySourceRef("oxynote:missing")).toBeNull();
    expect((await repo.listBySource("oxynote")).map((record) => record.id)).toEqual([
      created.announcement.id,
    ]);
    expect(await repo.listBySource("native")).toEqual([]);

    const unchanged = await repo.saveOxynote({
      source_ref: "oxynote:hello",
      actor: "oxynote-sync",
      request_id: "req-2",
      now: "2026-06-01T12:01:00.000Z",
      notifyOnEdit: true,
      ...desired,
      placements: [...desired.placements],
      translations: desired.translations.map((translation) => ({ ...translation })),
    });
    expect(unchanged.kind).toBe("unchanged");

    const updated = await repo.saveOxynote({
      source_ref: "oxynote:hello",
      actor: "oxynote-sync",
      request_id: "req-3",
      now: "2026-06-01T12:02:00.000Z",
      notifyOnEdit: true,
      ...desired,
      placements: [...desired.placements],
      translations: [
        {
          ...desired.translations[0]!,
          content_markdown: "Body 2",
        },
      ],
    });
    expect(updated.kind).toBe("updated");
    if (updated.kind === "updated") {
      expect(updated.announcement.revision).toBe(2);
      expect(updated.announcement.notify_revision).toBe(2);
      expect(updated.before.revision).toBe(1);
    }
  });
});
