// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import postgres from "postgres";
import type {
  AnnouncementRecord,
  AuditAction,
  AuditEntry,
  Placement,
  Priority,
  Source,
  StoredStatus,
  Targeting,
  Translation,
} from "./model.ts";
import { planOxynoteUpdate } from "./oxynote-change.ts";
import {
  applyAdminListQuery,
  type AdminListQuery,
  type AdminListResult,
  type AnnouncementRepository,
  type CreateAnnouncementInput,
  type DeleteResult,
  type MutationOptions,
  type PublishResult,
  type SaveOxynoteInput,
  type SaveOxynoteResult,
  type UpdateAnnouncementInput,
  type UpdateResult,
  type WithdrawResult,
} from "./repository.ts";

type PgSql = ReturnType<typeof postgres>;
type PgTx = Parameters<Parameters<PgSql["begin"]>[1]>[0];
type PgExecutor = PgSql | PgTx;
type PgJsonValue = Parameters<PgSql["json"]>[0];

function toPgJson(value: unknown): PgJsonValue {
  return value as PgJsonValue;
}

export interface PostgresRepositoryOptions {
  /** Connection pool size when constructed from a URL. Defaults to 10. */
  max?: number;
}

interface AnnouncementRow {
  id: string;
  status: string;
  revision: number;
  notify_revision: number;
  placements: unknown;
  priority: string;
  type: string | null;
  default_lang: string;
  targeting: unknown;
  starts_at: Date | string | null;
  ends_at: Date | string | null;
  published_at: Date | string | null;
  source: string;
  source_ref: string | null;
  created_at: Date | string;
  updated_at: Date | string;
  translations: unknown;
}

interface TranslationRow {
  lang: string;
  title: string;
  summary: string | null;
  content_markdown: string;
  action_label: string | null;
  action_url: string | null;
}

interface AuditRow {
  id: string | number;
  announcement_id: string | null;
  action: string;
  actor: string;
  before: unknown;
  after: unknown;
  request_id: string | null;
  created_at: Date | string;
}

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const ANNOUNCEMENT_COLUMNS = `
  a.id, a.status, a.revision, a.notify_revision, a.placements, a.priority, a.type,
  a.default_lang, a.targeting, a.starts_at, a.ends_at, a.published_at, a.source,
  a.source_ref, a.created_at, a.updated_at
`;

function translationsSubquery(alias: string): string {
  return `COALESCE((
    SELECT jsonb_agg(
      jsonb_build_object(
        'lang', t.lang,
        'title', t.title,
        'summary', t.summary,
        'content_markdown', t.content_markdown,
        'action_label', t.action_label,
        'action_url', t.action_url
      )
      ORDER BY t.lang
    )
    FROM announcements.announcement_translations t
    WHERE t.announcement_id = ${alias}.id
  ), '[]'::jsonb) AS translations`;
}

function isUuid(value: string): boolean {
  return UUID_RE.test(value);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function toIso(value: Date | string): string {
  return value instanceof Date ? value.toISOString() : new Date(value).toISOString();
}

function toNullableIso(value: Date | string | null): string | null {
  if (value === null) return null;
  return toIso(value);
}

function parseJsonColumn<T>(value: unknown, fallback: T): T {
  if (value === null || value === undefined) return fallback;
  if (typeof value === "string") {
    try {
      return JSON.parse(value) as T;
    } catch {
      return fallback;
    }
  }
  return value as T;
}

function mapTranslation(value: unknown): Translation | undefined {
  if (!isRecord(value)) return undefined;
  if (typeof value.lang !== "string" || typeof value.title !== "string") return undefined;
  if (typeof value.content_markdown !== "string") return undefined;
  return {
    lang: value.lang,
    title: value.title,
    summary: typeof value.summary === "string" ? value.summary : null,
    content_markdown: value.content_markdown,
    action_label: typeof value.action_label === "string" ? value.action_label : null,
    action_url: typeof value.action_url === "string" ? value.action_url : null,
  };
}

function mapRow(row: AnnouncementRow): AnnouncementRecord {
  const placementsRaw = parseJsonColumn<unknown>(row.placements, []);
  const placements = Array.isArray(placementsRaw)
    ? placementsRaw.filter((item): item is Placement => typeof item === "string")
    : [];
  const targetingRaw = parseJsonColumn<unknown>(row.targeting, {});
  const targeting = isRecord(targetingRaw) ? (targetingRaw as unknown as Targeting) : {};
  const translationsRaw = parseJsonColumn<unknown>(row.translations, []);
  const translations = Array.isArray(translationsRaw)
    ? translationsRaw
        .map(mapTranslation)
        .filter((translation): translation is Translation => translation !== undefined)
    : [];
  return {
    id: row.id,
    status: row.status as StoredStatus,
    revision: Number(row.revision),
    notify_revision: Number(row.notify_revision),
    placements,
    priority: row.priority as Priority,
    type: row.type === "modal" || row.type === "notification" ? row.type : null,
    default_lang: row.default_lang,
    targeting,
    starts_at: toNullableIso(row.starts_at),
    ends_at: toNullableIso(row.ends_at),
    published_at: toNullableIso(row.published_at),
    source: row.source as Source,
    source_ref: row.source_ref,
    created_at: toIso(row.created_at),
    updated_at: toIso(row.updated_at),
    translations,
  };
}

function decodeAuditSnapshot(value: unknown): AnnouncementRecord | null {
  if (value === null || value === undefined) return null;
  if (typeof value === "string") {
    try {
      const parsed: unknown = JSON.parse(value);
      return isRecord(parsed) ? (parsed as unknown as AnnouncementRecord) : null;
    } catch {
      return null;
    }
  }
  return isRecord(value) ? (value as unknown as AnnouncementRecord) : null;
}

/**
 * Postgres-backed repository using the `announcements` schema. Mutations run
 * in transactions with `SELECT ... FOR UPDATE` row locks so revision checks and
 * audit inserts are atomic.
 */
export class PostgresRepository implements AnnouncementRepository {
  private readonly sql: PgSql;
  private readonly ownsSql: boolean;

  constructor(databaseUrl: string, options?: PostgresRepositoryOptions);
  constructor(sql: PgSql, options?: PostgresRepositoryOptions);
  constructor(source: string | PgSql, options: PostgresRepositoryOptions = {}) {
    if (typeof source === "string") {
      this.sql = postgres(source, { max: options.max ?? 10, onnotice: () => {} });
      this.ownsSql = true;
    } else {
      this.sql = source;
      this.ownsSql = false;
    }
  }

  private selectAnnouncementSql(): string {
    return `SELECT ${ANNOUNCEMENT_COLUMNS}, ${translationsSubquery("a")} FROM announcements.announcements a`;
  }

  private async loadById(db: PgExecutor, id: string): Promise<AnnouncementRecord | null> {
    if (!isUuid(id)) return null;
    const query = `${this.selectAnnouncementSql()} WHERE a.id = $1::uuid`;
    const rows = await db.unsafe<AnnouncementRow[]>(query, [id]);
    const row = rows[0];
    return row === undefined ? null : mapRow(row);
  }

  private async loadByIdForUpdate(tx: PgTx, id: string): Promise<AnnouncementRecord | null> {
    if (!isUuid(id)) return null;
    const query = `SELECT ${ANNOUNCEMENT_COLUMNS} FROM announcements.announcements a WHERE a.id = $1::uuid FOR UPDATE`;
    const rows = await tx.unsafe<AnnouncementRow[]>(query, [id]);
    const row = rows[0];
    if (row === undefined) return null;
    const translations = await tx<TranslationRow[]>`
      SELECT t.lang, t.title, t.summary, t.content_markdown, t.action_label, t.action_url
      FROM announcements.announcement_translations t
      WHERE t.announcement_id = ${id}::uuid
      ORDER BY t.lang
    `;
    return mapRow({ ...row, translations });
  }

  private async insertTranslation(
    tx: PgTx,
    announcementId: string,
    translation: Translation,
  ): Promise<void> {
    await tx`
      INSERT INTO announcements.announcement_translations (
        announcement_id, lang, title, summary, content_markdown, action_label, action_url
      ) VALUES (
        ${announcementId}::uuid,
        ${translation.lang},
        ${translation.title},
        ${translation.summary},
        ${translation.content_markdown},
        ${translation.action_label},
        ${translation.action_url}
      )
    `;
  }

  private async insertAudit(
    tx: PgTx,
    entry: {
      announcement_id: string | null;
      action: AuditAction;
      actor: string;
      before: AnnouncementRecord | null;
      after: AnnouncementRecord | null;
      request_id: string | null;
      created_at: string;
    },
  ): Promise<void> {
    const beforeJson = entry.before === null ? null : tx.json(toPgJson(entry.before));
    const afterJson = entry.after === null ? null : tx.json(toPgJson(entry.after));
    await tx`
      INSERT INTO announcements.announcement_audit (
        announcement_id, action, actor, before, after, request_id, created_at
      ) VALUES (
        ${entry.announcement_id}::uuid,
        ${entry.action},
        ${entry.actor},
        ${beforeJson}::jsonb,
        ${afterJson}::jsonb,
        ${entry.request_id},
        ${new Date(entry.created_at)}
      )
    `;
  }

  async create(input: CreateAnnouncementInput): Promise<AnnouncementRecord> {
    const result = await this.sql.begin(async (tx): Promise<AnnouncementRecord> => {
      const inserted = await tx<{ id: string }[]>`
        INSERT INTO announcements.announcements (
          status, revision, notify_revision, placements, priority, type, default_lang,
          targeting, starts_at, ends_at, published_at, source, source_ref, created_at, updated_at
        ) VALUES (
          'draft',
          1,
          1,
          ${tx.json(toPgJson(input.placements))}::jsonb,
          ${input.priority},
          ${input.type},
          ${input.default_lang},
          ${tx.json(toPgJson(input.targeting))}::jsonb,
          ${input.starts_at === null ? null : new Date(input.starts_at)},
          ${input.ends_at === null ? null : new Date(input.ends_at)},
          NULL,
          ${input.source ?? "native"},
          ${input.source_ref ?? null},
          ${new Date(input.now)},
          ${new Date(input.now)}
        )
        RETURNING id
      `;
      const row = inserted[0];
      if (row === undefined) throw new Error("announcement insert returned no row");
      const id = row.id;
      for (const translation of input.translations) {
        await this.insertTranslation(tx, id, translation);
      }
      const record = await this.loadById(tx, id);
      if (record === null) throw new Error("created announcement could not be loaded");
      await this.insertAudit(tx, {
        announcement_id: id,
        action: "create",
        actor: input.actor,
        before: null,
        after: record,
        request_id: input.request_id,
        created_at: input.now,
      });
      return record;
    });
    return result as AnnouncementRecord;
  }

  async get(id: string): Promise<AnnouncementRecord | null> {
    return this.loadById(this.sql, id);
  }

  async listActive(now: string): Promise<AnnouncementRecord[]> {
    const nowDate = new Date(now);
    const query = `${this.selectAnnouncementSql()}
      WHERE a.status = 'published'
        AND (a.starts_at IS NULL OR a.starts_at <= $1)
        AND (a.ends_at IS NULL OR a.ends_at > $1)
      ORDER BY a.created_at DESC, a.id DESC`;
    const rows = await this.sql.unsafe<AnnouncementRow[]>(query, [nowDate]);
    return rows.map(mapRow);
  }

  async list(query: AdminListQuery): Promise<AdminListResult> {
    const rows = await this.sql.unsafe<AnnouncementRow[]>(
      `${this.selectAnnouncementSql()} ORDER BY a.created_at DESC, a.id DESC`,
    );
    return applyAdminListQuery(rows.map(mapRow), query);
  }

  async update(id: string, input: UpdateAnnouncementInput): Promise<UpdateResult> {
    const result = await this.sql.begin(async (tx): Promise<UpdateResult> => {
      const current = await this.loadByIdForUpdate(tx, id);
      if (current === null) return { kind: "not_found" };
      if (current.revision !== input.expectedRevision) {
        return { kind: "conflict", currentRevision: current.revision };
      }
      const nextNotifyRevision =
        input.notifyOnEdit && current.status === "published"
          ? current.notify_revision + 1
          : current.notify_revision;
      await tx`
        UPDATE announcements.announcements SET
          placements = ${tx.json(toPgJson(input.placements))}::jsonb,
          priority = ${input.priority},
          type = ${input.type},
          default_lang = ${input.default_lang},
          targeting = ${tx.json(toPgJson(input.targeting))}::jsonb,
          starts_at = ${input.starts_at === null ? null : new Date(input.starts_at)},
          ends_at = ${input.ends_at === null ? null : new Date(input.ends_at)},
          revision = ${current.revision + 1},
          notify_revision = ${nextNotifyRevision},
          updated_at = ${new Date(input.now)}
        WHERE id = ${id}::uuid AND revision = ${input.expectedRevision}
      `;
      await tx`
        DELETE FROM announcements.announcement_translations
        WHERE announcement_id = ${id}::uuid
      `;
      for (const translation of input.translations) {
        await this.insertTranslation(tx, id, translation);
      }
      const updated = await this.loadById(tx, id);
      if (updated === null) throw new Error("updated announcement could not be loaded");
      await this.insertAudit(tx, {
        announcement_id: id,
        action: "update",
        actor: input.actor,
        before: current,
        after: updated,
        request_id: input.request_id,
        created_at: input.now,
      });
      return { kind: "ok", announcement: updated, before: current };
    });
    return result as UpdateResult;
  }

  async deleteDraft(id: string, options: MutationOptions): Promise<DeleteResult> {
    const result = await this.sql.begin(async (tx): Promise<DeleteResult> => {
      const current = await this.loadByIdForUpdate(tx, id);
      if (current === null) return { kind: "not_found" };
      if (options.expectedRevision !== undefined && current.revision !== options.expectedRevision) {
        return { kind: "conflict", currentRevision: current.revision };
      }
      if (current.status !== "draft") {
        return { kind: "not_draft", status: current.status };
      }
      await this.insertAudit(tx, {
        announcement_id: id,
        action: "delete",
        actor: options.actor,
        before: current,
        after: null,
        request_id: options.request_id,
        created_at: options.now,
      });
      await tx`DELETE FROM announcements.announcements WHERE id = ${id}::uuid`;
      return { kind: "ok", before: current };
    });
    return result as DeleteResult;
  }

  async publish(id: string, options: MutationOptions): Promise<PublishResult> {
    const result = await this.sql.begin(async (tx): Promise<PublishResult> => {
      const current = await this.loadByIdForUpdate(tx, id);
      if (current === null) return { kind: "not_found" };
      if (options.expectedRevision !== undefined && current.revision !== options.expectedRevision) {
        return { kind: "conflict", currentRevision: current.revision };
      }
      if (current.status !== "draft") {
        return { kind: "invalid_state", status: current.status };
      }
      const nowDate = new Date(options.now);
      await tx`
        UPDATE announcements.announcements SET
          status = 'published',
          published_at = COALESCE(published_at, ${nowDate}),
          revision = revision + 1,
          updated_at = ${nowDate}
        WHERE id = ${id}::uuid
      `;
      const updated = await this.loadById(tx, id);
      if (updated === null) throw new Error("published announcement could not be loaded");
      await this.insertAudit(tx, {
        announcement_id: id,
        action: "publish",
        actor: options.actor,
        before: current,
        after: updated,
        request_id: options.request_id,
        created_at: options.now,
      });
      return { kind: "ok", announcement: updated, before: current };
    });
    return result as PublishResult;
  }

  async withdraw(id: string, options: MutationOptions): Promise<WithdrawResult> {
    const result = await this.sql.begin(async (tx): Promise<WithdrawResult> => {
      const current = await this.loadByIdForUpdate(tx, id);
      if (current === null) return { kind: "not_found" };
      if (options.expectedRevision !== undefined && current.revision !== options.expectedRevision) {
        return { kind: "conflict", currentRevision: current.revision };
      }
      if (current.status === "withdrawn") {
        return { kind: "noop", announcement: current };
      }
      if (current.status === "draft") {
        return { kind: "invalid_state", status: current.status };
      }
      const nowDate = new Date(options.now);
      await tx`
        UPDATE announcements.announcements SET
          status = 'withdrawn',
          ends_at = COALESCE(ends_at, ${nowDate}),
          revision = revision + 1,
          updated_at = ${nowDate}
        WHERE id = ${id}::uuid
      `;
      const updated = await this.loadById(tx, id);
      if (updated === null) throw new Error("withdrawn announcement could not be loaded");
      await this.insertAudit(tx, {
        announcement_id: id,
        action: "withdraw",
        actor: options.actor,
        before: current,
        after: updated,
        request_id: options.request_id,
        created_at: options.now,
      });
      return { kind: "ok", announcement: updated, before: current };
    });
    return result as WithdrawResult;
  }

  private async loadBySourceRefForUpdate(
    tx: PgTx,
    sourceRef: string,
  ): Promise<AnnouncementRecord | null> {
    const query = `SELECT ${ANNOUNCEMENT_COLUMNS} FROM announcements.announcements a WHERE a.source_ref = $1 FOR UPDATE`;
    const rows = await tx.unsafe<AnnouncementRow[]>(query, [sourceRef]);
    const row = rows[0];
    if (row === undefined) return null;
    const translations = await tx<TranslationRow[]>`
      SELECT t.lang, t.title, t.summary, t.content_markdown, t.action_label, t.action_url
      FROM announcements.announcement_translations t
      WHERE t.announcement_id = ${row.id}::uuid
      ORDER BY t.lang
    `;
    return mapRow({ ...row, translations });
  }

  async findBySourceRef(sourceRef: string): Promise<AnnouncementRecord | null> {
    if (sourceRef === "") return null;
    const query = `${this.selectAnnouncementSql()} WHERE a.source_ref = $1`;
    const rows = await this.sql.unsafe<AnnouncementRow[]>(query, [sourceRef]);
    const row = rows[0];
    return row === undefined ? null : mapRow(row);
  }

  async listBySource(source: Source): Promise<AnnouncementRecord[]> {
    const query = `${this.selectAnnouncementSql()} WHERE a.source = $1 ORDER BY a.created_at DESC, a.id DESC`;
    const rows = await this.sql.unsafe<AnnouncementRow[]>(query, [source]);
    return rows.map(mapRow);
  }

  async saveOxynote(input: SaveOxynoteInput): Promise<SaveOxynoteResult> {
    const result = await this.sql.begin(async (tx): Promise<SaveOxynoteResult> => {
      await tx`SELECT pg_advisory_xact_lock(hashtext(${input.source_ref})::bigint)`;
      const existing = await this.loadBySourceRefForUpdate(tx, input.source_ref);
      const nowDate = new Date(input.now);

      if (existing === null) {
        const inserted = await tx<{ id: string }[]>`
          INSERT INTO announcements.announcements (
            status, revision, notify_revision, placements, priority, type, default_lang,
            targeting, starts_at, ends_at, published_at, source, source_ref, created_at, updated_at
          ) VALUES (
            'published',
            1,
            1,
            ${tx.json(toPgJson(input.placements))}::jsonb,
            ${input.priority},
            ${input.type},
            ${input.default_lang},
            ${tx.json(toPgJson(input.targeting))}::jsonb,
            ${input.starts_at === null ? null : new Date(input.starts_at)},
            ${input.ends_at === null ? null : new Date(input.ends_at)},
            ${nowDate},
            'oxynote',
            ${input.source_ref},
            ${nowDate},
            ${nowDate}
          )
          RETURNING id
        `;
        const row = inserted[0];
        if (row === undefined) throw new Error("oxynote announcement insert returned no row");
        const id = row.id;
        for (const translation of input.translations) {
          await this.insertTranslation(tx, id, translation);
        }
        const created = await this.loadById(tx, id);
        if (created === null) throw new Error("created oxynote announcement could not be loaded");
        await this.insertAudit(tx, {
          announcement_id: id,
          action: "create",
          actor: input.actor,
          before: null,
          after: created,
          request_id: input.request_id,
          created_at: input.now,
        });
        return { kind: "created", announcement: created };
      }

      if (existing.source !== "oxynote") {
        throw new Error("source_ref is owned by a non-oxynote announcement");
      }
      const plan = planOxynoteUpdate(existing, input, input.now);
      if (!plan.changed || plan.next === null) {
        return { kind: "unchanged", announcement: existing };
      }
      const next = plan.next;
      await tx`
        UPDATE announcements.announcements SET
          status = 'published',
          revision = ${next.revision},
          notify_revision = ${next.notify_revision},
          placements = ${tx.json(toPgJson(next.placements))}::jsonb,
          priority = ${next.priority},
          type = ${next.type},
          default_lang = ${next.default_lang},
          targeting = ${tx.json(toPgJson(next.targeting))}::jsonb,
          starts_at = ${next.starts_at === null ? null : new Date(next.starts_at)},
          ends_at = ${next.ends_at === null ? null : new Date(next.ends_at)},
          published_at = ${next.published_at === null ? null : new Date(next.published_at)},
          updated_at = ${nowDate}
        WHERE id = ${existing.id}::uuid
      `;
      await tx`
        DELETE FROM announcements.announcement_translations
        WHERE announcement_id = ${existing.id}::uuid
      `;
      for (const translation of next.translations) {
        await this.insertTranslation(tx, existing.id, translation);
      }
      const updated = await this.loadById(tx, existing.id);
      if (updated === null) throw new Error("updated oxynote announcement could not be loaded");
      await this.insertAudit(tx, {
        announcement_id: existing.id,
        action: "update",
        actor: input.actor,
        before: existing,
        after: updated,
        request_id: input.request_id,
        created_at: input.now,
      });
      return { kind: "updated", announcement: updated, before: existing };
    });
    return result as SaveOxynoteResult;
  }

  async listAudit(announcementId?: string): Promise<AuditEntry[]> {
    if (announcementId !== undefined && !isUuid(announcementId)) return [];
    const rows = await this.sql<AuditRow[]>`
      SELECT id, announcement_id, action, actor, before, after, request_id, created_at
      FROM announcements.announcement_audit
      WHERE (
        ${announcementId ?? null}::uuid IS NULL
        OR announcement_id = ${announcementId ?? null}::uuid
      )
      ORDER BY id ASC
    `;
    return rows.map((row) => ({
      id: Number(row.id),
      announcement_id: row.announcement_id,
      action: row.action as AuditAction,
      actor: row.actor,
      before: decodeAuditSnapshot(row.before),
      after: decodeAuditSnapshot(row.after),
      request_id: row.request_id,
      created_at: toIso(row.created_at),
    }));
  }

  async ping(): Promise<boolean> {
    try {
      await this.sql`SELECT 1`;
      return true;
    } catch {
      return false;
    }
  }

  async close(): Promise<void> {
    if (this.ownsSql) {
      await this.sql.end({ timeout: 5 });
    }
  }
}
