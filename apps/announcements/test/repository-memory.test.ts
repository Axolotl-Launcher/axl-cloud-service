// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { MemoryRepository } from "../src/memory-repository.ts";
import {
  decodeAdminCursor,
  encodeAdminCursor,
  type CreateAnnouncementInput,
} from "../src/repository.ts";

const T0 = "2026-06-01T12:00:00.000Z";
const T1 = "2026-06-01T12:05:00.000Z";
const T2 = "2026-06-01T12:10:00.000Z";

function makeCreateInput(
  overrides: Partial<CreateAnnouncementInput> = {},
): CreateAnnouncementInput {
  return {
    actor: "tester",
    request_id: "req-1",
    now: T0,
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
        title: "标题",
        summary: null,
        content_markdown: "正文",
        action_label: null,
        action_url: null,
      },
    ],
    ...overrides,
  };
}

function makeRepo(): MemoryRepository {
  let counter = 0;
  return new MemoryRepository({
    generateId: () => {
      counter += 1;
      return `00000000-0000-4000-8000-${String(counter).padStart(12, "0")}`;
    },
  });
}

describe("MemoryRepository", () => {
  test("creates drafts with revision 1 and records create audit", async () => {
    const repo = makeRepo();
    const created = await repo.create(makeCreateInput());
    expect(created.status).toBe("draft");
    expect(created.revision).toBe(1);
    expect(created.notify_revision).toBe(1);
    expect(created.published_at).toBeNull();
    expect(created.source).toBe("native");
    expect(created.created_at).toBe(T0);
    expect(created.updated_at).toBe(T0);
    expect(created.translations).toHaveLength(1);

    const audit = await repo.listAudit(created.id);
    expect(audit).toHaveLength(1);
    expect(audit[0]?.action).toBe("create");
    expect(audit[0]?.actor).toBe("tester");
    expect(audit[0]?.before).toBeNull();
    expect(audit[0]?.after?.id).toBe(created.id);
    expect(audit[0]?.request_id).toBe("req-1");
    expect(audit[0]?.created_at).toBe(T0);
  });

  test("returns defensive clones", async () => {
    const repo = makeRepo();
    const created = await repo.create(makeCreateInput());
    created.placements.push("list");
    created.translations[0]!.title = "mutated";
    const loaded = await repo.get(created.id);
    expect(loaded?.placements).toEqual(["banner"]);
    expect(loaded?.translations[0]?.title).toBe("标题");
    if (loaded !== null) loaded.targeting.all = false;
    const again = await repo.get(created.id);
    expect(again?.targeting).toEqual({ all: true });
  });

  test("enforces unique non-null source_ref", async () => {
    const repo = makeRepo();
    await repo.create(makeCreateInput({ source: "oxynote", source_ref: "doc-1" }));
    await expect(
      repo.create(makeCreateInput({ source: "oxynote", source_ref: "doc-1" })),
    ).rejects.toThrow("source_ref");
    await expect(
      repo.create(makeCreateInput({ source: "oxynote", source_ref: null })),
    ).resolves.toBeDefined();
  });

  test("update bumps revision always and notify_revision only on published notify_on_edit", async () => {
    const repo = makeRepo();
    const created = await repo.create(makeCreateInput());

    const draftEdit = await repo.update(created.id, {
      expectedRevision: 1,
      notifyOnEdit: true,
      actor: "editor",
      request_id: "req-2",
      now: T1,
      placements: ["list"],
      priority: "high",
      type: "modal",
      default_lang: "zh-CN",
      targeting: { channels: ["beta"] },
      starts_at: null,
      ends_at: null,
      translations: created.translations,
    });
    expect(draftEdit.kind).toBe("ok");
    if (draftEdit.kind === "ok") {
      expect(draftEdit.announcement.revision).toBe(2);
      expect(draftEdit.announcement.notify_revision).toBe(1);
      expect(draftEdit.announcement.updated_at).toBe(T1);
      expect(draftEdit.announcement.published_at).toBeNull();
      expect(draftEdit.before.placements).toEqual(["banner"]);
    }

    const published = await repo.publish(created.id, {
      actor: "publisher",
      request_id: "req-3",
      now: T1,
      expectedRevision: 2,
    });
    expect(published.kind).toBe("ok");
    if (published.kind === "ok") {
      expect(published.announcement.status).toBe("published");
      expect(published.announcement.revision).toBe(3);
      expect(published.announcement.published_at).toBe(T1);
    }

    const noNotify = await repo.update(created.id, {
      expectedRevision: 3,
      notifyOnEdit: false,
      actor: "editor",
      request_id: "req-4",
      now: T2,
      placements: ["list"],
      priority: "high",
      type: "modal",
      default_lang: "zh-CN",
      targeting: { channels: ["beta"] },
      starts_at: null,
      ends_at: null,
      translations: created.translations,
    });
    expect(noNotify.kind).toBe("ok");
    if (noNotify.kind === "ok") {
      expect(noNotify.announcement.revision).toBe(4);
      expect(noNotify.announcement.notify_revision).toBe(1);
    }

    const notify = await repo.update(created.id, {
      expectedRevision: 4,
      notifyOnEdit: true,
      actor: "editor",
      request_id: "req-5",
      now: T2,
      placements: ["list"],
      priority: "critical",
      type: "modal",
      default_lang: "zh-CN",
      targeting: { channels: ["beta"] },
      starts_at: null,
      ends_at: null,
      translations: created.translations,
    });
    expect(notify.kind).toBe("ok");
    if (notify.kind === "ok") {
      expect(notify.announcement.revision).toBe(5);
      expect(notify.announcement.notify_revision).toBe(2);
    }

    const stale = await repo.update(created.id, {
      expectedRevision: 1,
      notifyOnEdit: false,
      actor: "editor",
      request_id: null,
      now: T2,
      placements: ["list"],
      priority: "low",
      type: null,
      default_lang: "zh-CN",
      targeting: {},
      starts_at: null,
      ends_at: null,
      translations: created.translations,
    });
    expect(stale).toEqual({ kind: "conflict", currentRevision: 5 });

    const audit = await repo.listAudit(created.id);
    expect(audit.map((entry) => entry.action)).toEqual([
      "create",
      "update",
      "publish",
      "update",
      "update",
    ]);
  });

  test("publish and withdraw transitions are validated", async () => {
    const repo = makeRepo();
    const created = await repo.create(makeCreateInput());

    const withdrawDraft = await repo.withdraw(created.id, {
      actor: "op",
      request_id: null,
      now: T1,
    });
    expect(withdrawDraft).toEqual({ kind: "invalid_state", status: "draft" });

    const published = await repo.publish(created.id, {
      actor: "op",
      request_id: null,
      now: T1,
    });
    expect(published.kind).toBe("ok");

    const publishAgain = await repo.publish(created.id, {
      actor: "op",
      request_id: null,
      now: T1,
    });
    expect(publishAgain).toEqual({ kind: "invalid_state", status: "published" });

    const withdrawn = await repo.withdraw(created.id, {
      actor: "op",
      request_id: null,
      now: T2,
      expectedRevision: 2,
    });
    expect(withdrawn.kind).toBe("ok");
    if (withdrawn.kind === "ok") {
      expect(withdrawn.announcement.status).toBe("withdrawn");
      expect(withdrawn.announcement.ends_at).toBe(T2);
      expect(withdrawn.announcement.revision).toBe(3);
    }

    const withdrawnAgain = await repo.withdraw(created.id, {
      actor: "op",
      request_id: null,
      now: T2,
    });
    expect(withdrawnAgain.kind).toBe("noop");

    const publishWithdrawn = await repo.publish(created.id, {
      actor: "op",
      request_id: null,
      now: T2,
    });
    expect(publishWithdrawn).toEqual({ kind: "invalid_state", status: "withdrawn" });

    const audit = await repo.listAudit(created.id);
    expect(audit.map((entry) => entry.action)).toEqual(["create", "publish", "withdraw"]);
  });

  test("deletes only drafts and records audit", async () => {
    const repo = makeRepo();
    const created = await repo.create(makeCreateInput());
    const deleted = await repo.deleteDraft(created.id, {
      actor: "op",
      request_id: "req-del",
      now: T1,
    });
    expect(deleted.kind).toBe("ok");
    if (deleted.kind === "ok") expect(deleted.before.id).toBe(created.id);
    expect(await repo.get(created.id)).toBeNull();
    expect((await repo.listAudit(created.id)).map((entry) => entry.action)).toEqual([
      "create",
      "delete",
    ]);

    const second = await repo.create(makeCreateInput());
    await repo.publish(second.id, { actor: "op", request_id: null, now: T1 });
    const blocked = await repo.deleteDraft(second.id, {
      actor: "op",
      request_id: null,
      now: T2,
    });
    expect(blocked).toEqual({ kind: "not_draft", status: "published" });

    const conflict = await repo.deleteDraft(second.id, {
      actor: "op",
      request_id: null,
      now: T2,
      expectedRevision: 1,
    });
    expect(conflict).toEqual({ kind: "conflict", currentRevision: 2 });

    expect(
      await repo.deleteDraft("00000000-0000-4000-8000-999999999999", {
        actor: "op",
        request_id: null,
        now: T2,
      }),
    ).toEqual({ kind: "not_found" });
  });

  test("listActive respects publication window", async () => {
    const repo = makeRepo();
    const future = await repo.create(
      makeCreateInput({ starts_at: "2026-06-02T00:00:00.000Z", now: T0 }),
    );
    const active = await repo.create(makeCreateInput({ now: T0 }));
    const expired = await repo.create(
      makeCreateInput({ ends_at: "2026-06-01T12:00:00.000Z", now: T0 }),
    );
    for (const id of [future.id, active.id, expired.id]) {
      await repo.publish(id, { actor: "op", request_id: null, now: T0 });
    }
    const nowActive = await repo.listActive(T0);
    expect(nowActive.map((record) => record.id)).toEqual([active.id]);
    const laterActive = await repo.listActive("2026-06-02T00:00:00.000Z");
    expect(laterActive.map((record) => record.id)).toEqual([future.id, active.id]);
  });

  test("admin list filters by status, language and version and paginates stably", async () => {
    const repo = makeRepo();
    const first = await repo.create(
      makeCreateInput({ now: "2026-06-01T12:00:00.000Z", priority: "low" }),
    );
    const second = await repo.create(
      makeCreateInput({
        now: "2026-06-01T12:01:00.000Z",
        translations: [
          {
            lang: "en",
            title: "Hello",
            summary: null,
            content_markdown: "Body",
            action_label: null,
            action_url: null,
          },
        ],
        default_lang: "en",
        targeting: { version_range: ">=1.0.0 <2.0.0" },
      }),
    );
    const third = await repo.create(
      makeCreateInput({ now: "2026-06-01T12:01:00.000Z", priority: "high" }),
    );
    await repo.publish(first.id, { actor: "op", request_id: null, now: T1 });
    await repo.publish(second.id, { actor: "op", request_id: null, now: T1 });
    await repo.publish(third.id, { actor: "op", request_id: null, now: T1 });

    const page1 = await repo.list({ limit: 2, now: T0 });
    expect(page1.items.map((item) => item.id)).toEqual([third.id, second.id]);
    expect(page1.nextCursor).toEqual({
      created_at: "2026-06-01T12:01:00.000Z",
      id: second.id,
    });

    const nextCursor = page1.nextCursor;
    if (nextCursor === null) throw new Error("expected a next cursor");
    const decoded = decodeAdminCursor(encodeAdminCursor(nextCursor));
    expect(decoded).toEqual(nextCursor);

    const page2 = await repo.list({ limit: 2, cursor: decoded, now: T0 });
    expect(page2.items.map((item) => item.id)).toEqual([first.id]);
    expect(page2.nextCursor).toBeNull();

    const english = await repo.list({ limit: 10, lang: "EN", now: T0 });
    expect(english.items.map((item) => item.id)).toEqual([second.id]);

    const matchingVersion = await repo.list({ limit: 10, version: "1.5.0", now: T0 });
    expect(matchingVersion.items.map((item) => item.id)).toEqual([third.id, second.id, first.id]);

    const nonMatchingVersion = await repo.list({ limit: 10, version: "2.1.0", now: T0 });
    expect(nonMatchingVersion.items.map((item) => item.id)).toEqual([third.id, first.id]);

    const scheduled = await repo.list({ limit: 10, status: "scheduled", now: T0 });
    expect(scheduled.items).toEqual([]);
    const active = await repo.list({ limit: 10, status: "active", now: T2 });
    expect(active.items.map((item) => item.id)).toEqual([third.id, second.id, first.id]);
    const draft = await repo.list({ limit: 10, status: "draft", now: T0 });
    expect(draft.items).toEqual([]);
  });

  test("findBySourceRef, listBySource and saveOxynote manage oxynote records", async () => {
    const repo = makeRepo();
    const desired = {
      placements: ["banner"] as const,
      priority: "normal" as const,
      type: null,
      default_lang: "zh-CN",
      targeting: { all: true },
      starts_at: null,
      ends_at: null,
      translations: [
        {
          lang: "zh-CN",
          title: "Oxynote",
          summary: null,
          content_markdown: "Body",
          action_label: null,
          action_url: null,
        },
      ],
    };
    const native = await repo.create(makeCreateInput({ source_ref: "native-ref" }));
    expect(await repo.findBySourceRef("native-ref")).toEqual(native);
    expect(await repo.findBySourceRef("oxynote:missing")).toBeNull();
    expect(await repo.listBySource("native")).toHaveLength(1);
    expect(await repo.listBySource("oxynote")).toEqual([]);

    const created = await repo.saveOxynote({
      source_ref: "oxynote:hello",
      actor: "oxynote-sync",
      request_id: "req-sync-1",
      now: T0,
      notifyOnEdit: false,
      ...desired,
      placements: [...desired.placements],
      translations: desired.translations.map((translation) => ({ ...translation })),
    });
    expect(created.kind).toBe("created");
    expect(created.announcement.status).toBe("published");
    expect(created.announcement.published_at).toBe(T0);
    expect(created.announcement.source).toBe("oxynote");
    expect(created.announcement.source_ref).toBe("oxynote:hello");
    expect((await repo.findBySourceRef("oxynote:hello"))?.id).toBe(created.announcement.id);
    expect((await repo.listBySource("oxynote")).map((record) => record.id)).toEqual([
      created.announcement.id,
    ]);

    await expect(
      repo.saveOxynote({
        source_ref: "native-ref",
        actor: "oxynote-sync",
        request_id: null,
        now: T1,
        notifyOnEdit: false,
        ...desired,
        placements: [...desired.placements],
        translations: desired.translations.map((translation) => ({ ...translation })),
      }),
    ).rejects.toThrow("non-oxynote");

    const unchanged = await repo.saveOxynote({
      source_ref: "oxynote:hello",
      actor: "oxynote-sync",
      request_id: "req-sync-2",
      now: T1,
      notifyOnEdit: true,
      ...desired,
      placements: [...desired.placements],
      translations: desired.translations.map((translation) => ({ ...translation })),
    });
    expect(unchanged.kind).toBe("unchanged");

    const bodyEdit = await repo.saveOxynote({
      source_ref: "oxynote:hello",
      actor: "oxynote-sync",
      request_id: "req-sync-3",
      now: T1,
      notifyOnEdit: false,
      ...desired,
      placements: [...desired.placements],
      translations: desired.translations.map((translation) => ({
        ...translation,
        content_markdown: "Body 2",
      })),
    });
    expect(bodyEdit.kind).toBe("updated");
    if (bodyEdit.kind === "updated") {
      expect(bodyEdit.announcement.revision).toBe(2);
      expect(bodyEdit.announcement.notify_revision).toBe(1);
      expect(bodyEdit.before.revision).toBe(1);
    }

    const materialEdit = await repo.saveOxynote({
      source_ref: "oxynote:hello",
      actor: "oxynote-sync",
      request_id: "req-sync-4",
      now: T2,
      notifyOnEdit: false,
      ...desired,
      placements: [...desired.placements],
      priority: "high",
      translations: desired.translations.map((translation) => ({
        ...translation,
        content_markdown: "Body 2",
      })),
    });
    expect(materialEdit.kind).toBe("updated");
    if (materialEdit.kind === "updated") {
      expect(materialEdit.announcement.revision).toBe(3);
      expect(materialEdit.announcement.notify_revision).toBe(2);
    }

    const withdrawn = await repo.withdraw(created.announcement.id, {
      actor: "oxynote-sync",
      request_id: "req-sync-5",
      now: T2,
    });
    expect(withdrawn.kind).toBe("ok");
    const republished = await repo.saveOxynote({
      source_ref: "oxynote:hello",
      actor: "oxynote-sync",
      request_id: "req-sync-6",
      now: T2,
      notifyOnEdit: false,
      ...desired,
      placements: [...desired.placements],
      priority: "high",
      translations: desired.translations.map((translation) => ({
        ...translation,
        content_markdown: "Body 2",
      })),
    });
    expect(republished.kind).toBe("updated");
    if (republished.kind === "updated") {
      expect(republished.announcement.status).toBe("published");
      expect(republished.announcement.revision).toBe(5);
      expect(republished.announcement.published_at).toBe(T0);
    }

    const auditActions = (await repo.listAudit(created.announcement.id)).map(
      (entry) => entry.action,
    );
    expect(auditActions).toEqual(["create", "update", "update", "withdraw", "update"]);
  });

  test("decodeAdminCursor rejects malformed cursors", () => {
    expect(decodeAdminCursor("")).toBeUndefined();
    expect(decodeAdminCursor("not-a-cursor")).toBeUndefined();
    expect(decodeAdminCursor(Buffer.from("{}").toString("base64url"))).toBeUndefined();
    expect(
      decodeAdminCursor(Buffer.from(JSON.stringify(["not-a-date", "id"])).toString("base64url")),
    ).toBeUndefined();
  });

  test("ping and close succeed", async () => {
    const repo = makeRepo();
    expect(await repo.ping()).toBe(true);
    await repo.close();
  });
});
