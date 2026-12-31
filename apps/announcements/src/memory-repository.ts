// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { AnnouncementRecord, AuditEntry, AuditAction, Source } from "./model.ts";
import { buildNewOxynoteRecord, planOxynoteUpdate } from "./oxynote-change.ts";
import {
  applyAdminListQuery,
  cloneAnnouncementRecord,
  cloneTargeting,
  cloneTranslation,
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
import { isAnnouncementActive } from "./status.ts";

export interface MemoryRepositoryOptions {
  generateId?: () => string;
}

function cloneAuditEntry(entry: AuditEntry): AuditEntry {
  return {
    ...entry,
    announcement_id: entry.announcement_id,
    actor: entry.actor,
    before: entry.before === null ? null : cloneAnnouncementRecord(entry.before),
    after: entry.after === null ? null : cloneAnnouncementRecord(entry.after),
  };
}

/**
 * In-memory repository used for tests and local development. All records and
 * audit snapshots are cloned on the way in and out so callers cannot mutate
 * stored state accidentally.
 */
export class MemoryRepository implements AnnouncementRepository {
  private readonly records = new Map<string, AnnouncementRecord>();
  private readonly auditEntries: AuditEntry[] = [];
  private nextAuditId = 1;
  private readonly generateId: () => string;

  constructor(options: MemoryRepositoryOptions = {}) {
    this.generateId = options.generateId ?? (() => crypto.randomUUID());
  }

  private appendAudit(
    action: AuditAction,
    announcementId: string | null,
    actor: string,
    before: AnnouncementRecord | null,
    after: AnnouncementRecord | null,
    requestId: string | null,
    createdAt: string,
  ): void {
    const entry: AuditEntry = {
      id: this.nextAuditId,
      announcement_id: announcementId,
      action,
      actor,
      before: before === null ? null : cloneAnnouncementRecord(before),
      after: after === null ? null : cloneAnnouncementRecord(after),
      request_id: requestId,
      created_at: createdAt,
    };
    this.nextAuditId += 1;
    this.auditEntries.push(entry);
  }

  async create(input: CreateAnnouncementInput): Promise<AnnouncementRecord> {
    const id = this.generateId();
    if (id === "" || this.records.has(id)) {
      throw new Error("Unable to allocate a unique announcement identifier");
    }
    const source = input.source ?? "native";
    const sourceRef = input.source_ref ?? null;
    if (sourceRef !== null) {
      for (const existing of this.records.values()) {
        if (existing.source_ref === sourceRef) {
          throw new Error("source_ref must be unique");
        }
      }
    }
    const record: AnnouncementRecord = {
      id,
      status: "draft",
      revision: 1,
      notify_revision: 1,
      placements: [...input.placements],
      priority: input.priority,
      type: input.type,
      default_lang: input.default_lang,
      targeting: cloneTargeting(input.targeting),
      starts_at: input.starts_at,
      ends_at: input.ends_at,
      published_at: null,
      source,
      source_ref: sourceRef,
      created_at: input.now,
      updated_at: input.now,
      translations: input.translations.map(cloneTranslation),
    };
    this.records.set(id, record);
    this.appendAudit("create", id, input.actor, null, record, input.request_id, input.now);
    return cloneAnnouncementRecord(record);
  }

  async get(id: string): Promise<AnnouncementRecord | null> {
    const record = this.records.get(id);
    return record === undefined ? null : cloneAnnouncementRecord(record);
  }

  async listActive(now: string): Promise<AnnouncementRecord[]> {
    return [...this.records.values()]
      .filter((record) => isAnnouncementActive(record, now))
      .map(cloneAnnouncementRecord);
  }

  async list(query: AdminListQuery): Promise<AdminListResult> {
    const result = applyAdminListQuery([...this.records.values()], query);
    return {
      items: result.items.map(cloneAnnouncementRecord),
      nextCursor: result.nextCursor,
    };
  }

  async update(id: string, input: UpdateAnnouncementInput): Promise<UpdateResult> {
    const current = this.records.get(id);
    if (current === undefined) return { kind: "not_found" };
    if (current.revision !== input.expectedRevision) {
      return { kind: "conflict", currentRevision: current.revision };
    }
    const nextNotifyRevision =
      input.notifyOnEdit && current.status === "published"
        ? current.notify_revision + 1
        : current.notify_revision;
    const updated: AnnouncementRecord = {
      ...current,
      revision: current.revision + 1,
      notify_revision: nextNotifyRevision,
      placements: [...input.placements],
      priority: input.priority,
      type: input.type,
      default_lang: input.default_lang,
      targeting: cloneTargeting(input.targeting),
      starts_at: input.starts_at,
      ends_at: input.ends_at,
      updated_at: input.now,
      translations: input.translations.map(cloneTranslation),
    };
    this.records.set(id, updated);
    this.appendAudit("update", id, input.actor, current, updated, input.request_id, input.now);
    return {
      kind: "ok",
      announcement: cloneAnnouncementRecord(updated),
      before: cloneAnnouncementRecord(current),
    };
  }

  async deleteDraft(id: string, options: MutationOptions): Promise<DeleteResult> {
    const current = this.records.get(id);
    if (current === undefined) return { kind: "not_found" };
    if (options.expectedRevision !== undefined && current.revision !== options.expectedRevision) {
      return { kind: "conflict", currentRevision: current.revision };
    }
    if (current.status !== "draft") {
      return { kind: "not_draft", status: current.status };
    }
    this.records.delete(id);
    this.appendAudit("delete", id, options.actor, current, null, options.request_id, options.now);
    return { kind: "ok", before: cloneAnnouncementRecord(current) };
  }

  async publish(id: string, options: MutationOptions): Promise<PublishResult> {
    const current = this.records.get(id);
    if (current === undefined) return { kind: "not_found" };
    if (options.expectedRevision !== undefined && current.revision !== options.expectedRevision) {
      return { kind: "conflict", currentRevision: current.revision };
    }
    if (current.status !== "draft") {
      return { kind: "invalid_state", status: current.status };
    }
    const updated: AnnouncementRecord = {
      ...current,
      status: "published",
      published_at: current.published_at ?? options.now,
      revision: current.revision + 1,
      updated_at: options.now,
    };
    this.records.set(id, updated);
    this.appendAudit(
      "publish",
      id,
      options.actor,
      current,
      updated,
      options.request_id,
      options.now,
    );
    return {
      kind: "ok",
      announcement: cloneAnnouncementRecord(updated),
      before: cloneAnnouncementRecord(current),
    };
  }

  async withdraw(id: string, options: MutationOptions): Promise<WithdrawResult> {
    const current = this.records.get(id);
    if (current === undefined) return { kind: "not_found" };
    if (options.expectedRevision !== undefined && current.revision !== options.expectedRevision) {
      return { kind: "conflict", currentRevision: current.revision };
    }
    if (current.status === "withdrawn") {
      return { kind: "noop", announcement: cloneAnnouncementRecord(current) };
    }
    if (current.status === "draft") {
      return { kind: "invalid_state", status: current.status };
    }
    const updated: AnnouncementRecord = {
      ...current,
      status: "withdrawn",
      ends_at: current.ends_at ?? options.now,
      revision: current.revision + 1,
      updated_at: options.now,
    };
    this.records.set(id, updated);
    this.appendAudit(
      "withdraw",
      id,
      options.actor,
      current,
      updated,
      options.request_id,
      options.now,
    );
    return {
      kind: "ok",
      announcement: cloneAnnouncementRecord(updated),
      before: cloneAnnouncementRecord(current),
    };
  }

  async findBySourceRef(sourceRef: string): Promise<AnnouncementRecord | null> {
    for (const record of this.records.values()) {
      if (record.source_ref === sourceRef) return cloneAnnouncementRecord(record);
    }
    return null;
  }

  async listBySource(source: Source): Promise<AnnouncementRecord[]> {
    return [...this.records.values()]
      .filter((record) => record.source === source)
      .map(cloneAnnouncementRecord);
  }

  async saveOxynote(input: SaveOxynoteInput): Promise<SaveOxynoteResult> {
    let existing: AnnouncementRecord | undefined;
    for (const record of this.records.values()) {
      if (record.source_ref === input.source_ref) {
        existing = record;
        break;
      }
    }
    if (existing === undefined) {
      const id = this.generateId();
      if (id === "" || this.records.has(id)) {
        throw new Error("Unable to allocate a unique announcement identifier");
      }
      const desired = {
        placements: input.placements,
        priority: input.priority,
        type: input.type,
        default_lang: input.default_lang,
        targeting: input.targeting,
        starts_at: input.starts_at,
        ends_at: input.ends_at,
        translations: input.translations,
      };
      const created = buildNewOxynoteRecord(id, input.source_ref, desired, input.now);
      this.records.set(id, created);
      this.appendAudit("create", id, input.actor, null, created, input.request_id, input.now);
      return { kind: "created", announcement: cloneAnnouncementRecord(created) };
    }
    if (existing.source !== "oxynote") {
      throw new Error("source_ref is owned by a non-oxynote announcement");
    }
    const plan = planOxynoteUpdate(existing, input, input.now);
    if (!plan.changed || plan.next === null) {
      return { kind: "unchanged", announcement: cloneAnnouncementRecord(existing) };
    }
    this.records.set(existing.id, plan.next);
    this.appendAudit(
      "update",
      existing.id,
      input.actor,
      existing,
      plan.next,
      input.request_id,
      input.now,
    );
    return {
      kind: "updated",
      announcement: cloneAnnouncementRecord(plan.next),
      before: cloneAnnouncementRecord(existing),
    };
  }

  async listAudit(announcementId?: string): Promise<AuditEntry[]> {
    return this.auditEntries
      .filter((entry) => announcementId === undefined || entry.announcement_id === announcementId)
      .map(cloneAuditEntry);
  }

  async ping(): Promise<boolean> {
    return true;
  }

  async close(): Promise<void> {
    // Nothing to close for the in-memory store.
  }
}
