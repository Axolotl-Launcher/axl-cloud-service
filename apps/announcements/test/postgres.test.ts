// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import postgres from "postgres";
import { runMigrations } from "../src/migrate.ts";
import { PostgresRepository } from "../src/postgres-repository.ts";
import type { CreateAnnouncementInput } from "../src/repository.ts";

const databaseUrl = process.env.TEST_DATABASE_URL;
const postgresTest = test.skipIf(databaseUrl === undefined);

const NOW = "2026-06-01T12:00:00.000Z";

function makeCreateInput(
  overrides: Partial<CreateAnnouncementInput> = {},
): CreateAnnouncementInput {
  return {
    actor: "pg-tester",
    request_id: "pg-req-1",
    now: NOW,
    placements: ["banner", "list"],
    priority: "normal",
    type: "notification",
    default_lang: "zh-CN",
    targeting: { all: true },
    starts_at: null,
    ends_at: null,
    translations: [
      {
        lang: "zh-CN",
        title: "Postgres 公告",
        summary: "摘要",
        content_markdown: "**正文**",
        action_label: "查看",
        action_url: "https://axlmc.org/docs",
      },
      {
        lang: "en",
        title: "Postgres announcement",
        summary: null,
        content_markdown: "Body",
        action_label: null,
        action_url: null,
      },
    ],
    ...overrides,
  };
}

describe("Postgres migrations and repository", () => {
  postgresTest("migrations are idempotent under the advisory lock", async () => {
    if (databaseUrl === undefined) return;
    const first = await runMigrations(databaseUrl);
    expect(Array.isArray(first.applied)).toBe(true);
    const second = await runMigrations(databaseUrl);
    expect(second.applied).toEqual([]);
    expect(second.skipped).toContain("0001_init.sql");

    const sql = postgres(databaseUrl, { max: 1, onnotice: () => {} });
    try {
      const rows = await sql<{ version: string }[]>`
        SELECT version FROM announcements.schema_migrations ORDER BY version
      `;
      expect(rows.map((row) => row.version)).toContain("0001_init.sql");
    } finally {
      await sql.end({ timeout: 5 });
    }
  });

  postgresTest("supports create/get/list/update/publish/withdraw/delete and audit", async () => {
    if (databaseUrl === undefined) return;
    await runMigrations(databaseUrl);
    const sql = postgres(databaseUrl, { max: 1, onnotice: () => {} });
    const repo = new PostgresRepository(databaseUrl, { max: 2 });
    const cleanupIds: string[] = [];
    try {
      expect(await repo.ping()).toBe(true);

      const created = await repo.create(makeCreateInput());
      cleanupIds.push(created.id);
      expect(created.status).toBe("draft");
      expect(created.revision).toBe(1);
      expect(created.notify_revision).toBe(1);
      expect(created.placements).toEqual(["banner", "list"]);
      expect(created.targeting).toEqual({ all: true });
      expect(created.translations.map((item) => item.lang)).toEqual(["en", "zh-CN"]);
      expect(created.created_at).toBe(NOW);

      const loaded = await repo.get(created.id);
      expect(loaded?.id).toBe(created.id);
      expect(await repo.get("not-a-uuid")).toBeNull();

      const activeBeforePublish = await repo.listActive(NOW);
      expect(activeBeforePublish.map((item) => item.id)).not.toContain(created.id);

      const conflictingUpdate = await repo.update(created.id, {
        expectedRevision: 99,
        notifyOnEdit: false,
        actor: "pg-editor",
        request_id: "pg-req-2",
        now: "2026-06-01T12:01:00.000Z",
        placements: ["list"],
        priority: "high",
        type: null,
        default_lang: "zh-CN",
        targeting: { channels: ["release"] },
        starts_at: null,
        ends_at: null,
        translations: created.translations,
      });
      expect(conflictingUpdate).toEqual({ kind: "conflict", currentRevision: 1 });

      const updated = await repo.update(created.id, {
        expectedRevision: 1,
        notifyOnEdit: true,
        actor: "pg-editor",
        request_id: "pg-req-2",
        now: "2026-06-01T12:01:00.000Z",
        placements: ["list"],
        priority: "high",
        type: null,
        default_lang: "zh-CN",
        targeting: { channels: ["release"], version_range: ">=1.0.0 <2.0.0" },
        starts_at: "2026-06-01T13:00:00.000Z",
        ends_at: "2026-06-02T13:00:00.000Z",
        translations: created.translations,
      });
      expect(updated.kind).toBe("ok");
      if (updated.kind === "ok") {
        expect(updated.announcement.revision).toBe(2);
        expect(updated.announcement.notify_revision).toBe(1);
        expect(updated.announcement.priority).toBe("high");
        expect(updated.announcement.targeting).toEqual({
          channels: ["release"],
          version_range: ">=1.0.0 <2.0.0",
        });
        expect(updated.announcement.starts_at).toBe("2026-06-01T13:00:00.000Z");
      }

      const published = await repo.publish(created.id, {
        actor: "pg-publisher",
        request_id: "pg-req-3",
        now: "2026-06-01T12:02:00.000Z",
        expectedRevision: 2,
      });
      expect(published.kind).toBe("ok");
      if (published.kind === "ok") {
        expect(published.announcement.status).toBe("published");
        expect(published.announcement.revision).toBe(3);
        expect(published.announcement.published_at).toBe("2026-06-01T12:02:00.000Z");
      }

      const activeAfterPublish = await repo.listActive("2026-06-01T13:30:00.000Z");
      expect(activeAfterPublish.map((item) => item.id)).toContain(created.id);
      const activeBeforeStart = await repo.listActive("2026-06-01T12:30:00.000Z");
      expect(activeBeforeStart.map((item) => item.id)).not.toContain(created.id);

      const publishedEdit = await repo.update(created.id, {
        expectedRevision: 3,
        notifyOnEdit: true,
        actor: "pg-editor",
        request_id: "pg-req-4",
        now: "2026-06-01T12:03:00.000Z",
        placements: ["list"],
        priority: "high",
        type: null,
        default_lang: "zh-CN",
        targeting: { channels: ["release"], version_range: ">=1.0.0 <2.0.0" },
        starts_at: "2026-06-01T13:00:00.000Z",
        ends_at: "2026-06-02T13:00:00.000Z",
        translations: created.translations,
      });
      expect(publishedEdit.kind).toBe("ok");
      if (publishedEdit.kind === "ok") {
        expect(publishedEdit.announcement.revision).toBe(4);
        expect(publishedEdit.announcement.notify_revision).toBe(2);
      }

      const blockedDelete = await repo.deleteDraft(created.id, {
        actor: "pg-remover",
        request_id: null,
        now: "2026-06-01T12:04:00.000Z",
      });
      expect(blockedDelete).toEqual({ kind: "not_draft", status: "published" });

      const listed = await repo.list({
        limit: 10,
        lang: "zh-CN",
        version: "1.5.0",
        status: "scheduled",
        now: "2026-06-01T12:30:00.000Z",
      });
      expect(listed.items.map((item) => item.id)).toContain(created.id);

      const withdrawn = await repo.withdraw(created.id, {
        actor: "pg-reviewer",
        request_id: "pg-req-5",
        now: "2026-06-01T12:05:00.000Z",
        expectedRevision: 4,
      });
      expect(withdrawn.kind).toBe("ok");
      if (withdrawn.kind === "ok") {
        expect(withdrawn.announcement.status).toBe("withdrawn");
        expect(withdrawn.announcement.revision).toBe(5);
      }
      const withdrawnAgain = await repo.withdraw(created.id, {
        actor: "pg-reviewer",
        request_id: null,
        now: "2026-06-01T12:06:00.000Z",
      });
      expect(withdrawnAgain.kind).toBe("noop");

      const audit = await repo.listAudit(created.id);
      expect(audit.map((entry) => entry.action)).toEqual([
        "create",
        "update",
        "publish",
        "update",
        "withdraw",
      ]);
      expect(audit[0]?.actor).toBe("pg-tester");
      expect(audit[0]?.request_id).toBe("pg-req-1");
      expect(audit[0]?.before).toBeNull();
      expect(audit[0]?.after?.id).toBe(created.id);
      expect(audit[1]?.before?.priority).toBe("normal");
      expect(audit[1]?.after?.priority).toBe("high");

      const draft = await repo.create(makeCreateInput());
      cleanupIds.push(draft.id);
      const deleted = await repo.deleteDraft(draft.id, {
        actor: "pg-remover",
        request_id: "pg-req-6",
        now: "2026-06-01T12:07:00.000Z",
        expectedRevision: 1,
      });
      expect(deleted.kind).toBe("ok");
      expect(await repo.get(draft.id)).toBeNull();
      expect((await repo.listAudit(draft.id)).map((entry) => entry.action)).toEqual([
        "create",
        "delete",
      ]);

      const sourceRef = `oxynote:pg-test-${crypto.randomUUID()}`;
      const oxynoteInput = {
        source_ref: sourceRef,
        actor: "oxynote-sync",
        request_id: "pg-sync-1",
        now: "2026-06-01T12:08:00.000Z",
        notifyOnEdit: false,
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
            title: "Oxynote Postgres",
            summary: null,
            content_markdown: "Body",
            action_label: null,
            action_url: null,
          },
        ],
      };
      const oxynoteCreated = await repo.saveOxynote({
        ...oxynoteInput,
        placements: ["banner"],
        translations: oxynoteInput.translations.map((translation) => ({ ...translation })),
      });
      expect(oxynoteCreated.kind).toBe("created");
      cleanupIds.push(oxynoteCreated.announcement.id);
      expect(oxynoteCreated.announcement.source).toBe("oxynote");
      expect(oxynoteCreated.announcement.status).toBe("published");
      expect(oxynoteCreated.announcement.published_at).toBe("2026-06-01T12:08:00.000Z");
      expect((await repo.findBySourceRef(sourceRef))?.id).toBe(oxynoteCreated.announcement.id);
      expect(
        (await repo.listBySource("oxynote")).some(
          (record) => record.id === oxynoteCreated.announcement.id,
        ),
      ).toBe(true);

      const oxynoteUnchanged = await repo.saveOxynote({
        ...oxynoteInput,
        request_id: "pg-sync-2",
        now: "2026-06-01T12:09:00.000Z",
        notifyOnEdit: true,
        placements: ["banner"],
        translations: oxynoteInput.translations.map((translation) => ({ ...translation })),
      });
      expect(oxynoteUnchanged.kind).toBe("unchanged");

      const oxynoteBodyEdit = await repo.saveOxynote({
        ...oxynoteInput,
        request_id: "pg-sync-3",
        now: "2026-06-01T12:10:00.000Z",
        placements: ["banner"],
        translations: oxynoteInput.translations.map((translation) => ({
          ...translation,
          content_markdown: "Body 2",
        })),
      });
      expect(oxynoteBodyEdit.kind).toBe("updated");
      if (oxynoteBodyEdit.kind === "updated") {
        expect(oxynoteBodyEdit.announcement.revision).toBe(2);
        expect(oxynoteBodyEdit.announcement.notify_revision).toBe(1);
      }

      const oxynoteMaterialEdit = await repo.saveOxynote({
        ...oxynoteInput,
        request_id: "pg-sync-4",
        now: "2026-06-01T12:11:00.000Z",
        placements: ["banner"],
        priority: "high",
        translations: oxynoteInput.translations.map((translation) => ({
          ...translation,
          content_markdown: "Body 2",
        })),
      });
      expect(oxynoteMaterialEdit.kind).toBe("updated");
      if (oxynoteMaterialEdit.kind === "updated") {
        expect(oxynoteMaterialEdit.announcement.revision).toBe(3);
        expect(oxynoteMaterialEdit.announcement.notify_revision).toBe(2);
      }

      const oxynoteAudit = await repo.listAudit(oxynoteCreated.announcement.id);
      expect(oxynoteAudit.map((entry) => entry.action)).toEqual(["create", "update", "update"]);
      expect(oxynoteAudit[0]?.actor).toBe("oxynote-sync");
      expect(oxynoteAudit[1]?.before?.revision).toBe(1);
      expect(oxynoteAudit[1]?.after?.revision).toBe(2);
    } finally {
      for (const id of cleanupIds) {
        await sql`DELETE FROM announcements.announcement_audit WHERE announcement_id = ${id}::uuid`;
        await sql`DELETE FROM announcements.announcements WHERE id = ${id}::uuid`;
      }
      await repo.close();
      await sql.end({ timeout: 5 });
    }
  });
});
