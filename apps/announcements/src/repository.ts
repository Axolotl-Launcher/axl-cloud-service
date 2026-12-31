// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type {
  AnnouncementRecord,
  AnnouncementStatus,
  AnnouncementType,
  AuditEntry,
  Placement,
  Priority,
  Source,
  StoredStatus,
  Targeting,
  Translation,
} from "./model.ts";
import type { OxynoteDesiredFields } from "./oxynote-change.ts";
import { parseSemVer, satisfiesSemVerRange } from "./semver.ts";
import { computeAnnouncementStatus } from "./status.ts";

export interface CreateAnnouncementInput {
  actor: string;
  request_id: string | null;
  now: string;
  placements: Placement[];
  priority: Priority;
  type: AnnouncementType | null;
  default_lang: string;
  targeting: Targeting;
  starts_at: string | null;
  ends_at: string | null;
  translations: Translation[];
  source?: Source | undefined;
  source_ref?: string | null | undefined;
}

export interface UpdateAnnouncementInput {
  expectedRevision: number;
  notifyOnEdit: boolean;
  actor: string;
  request_id: string | null;
  now: string;
  placements: Placement[];
  priority: Priority;
  type: AnnouncementType | null;
  default_lang: string;
  targeting: Targeting;
  starts_at: string | null;
  ends_at: string | null;
  translations: Translation[];
}

export interface MutationOptions {
  expectedRevision?: number | undefined;
  actor: string;
  request_id: string | null;
  now: string;
}

export interface AdminCursor {
  created_at: string;
  id: string;
}

export interface AdminListQuery {
  status?: AnnouncementStatus | undefined;
  lang?: string | undefined;
  version?: string | undefined;
  limit: number;
  cursor?: AdminCursor | undefined;
  now: string;
}

export interface AdminListResult {
  items: AnnouncementRecord[];
  nextCursor: AdminCursor | null;
}

export type UpdateResult =
  | { kind: "ok"; announcement: AnnouncementRecord; before: AnnouncementRecord }
  | { kind: "not_found" }
  | { kind: "conflict"; currentRevision: number };

export type DeleteResult =
  | { kind: "ok"; before: AnnouncementRecord }
  | { kind: "not_found" }
  | { kind: "conflict"; currentRevision: number }
  | { kind: "not_draft"; status: StoredStatus };

export type PublishResult =
  | { kind: "ok"; announcement: AnnouncementRecord; before: AnnouncementRecord }
  | { kind: "not_found" }
  | { kind: "conflict"; currentRevision: number }
  | { kind: "invalid_state"; status: StoredStatus };

export type WithdrawResult =
  | { kind: "ok"; announcement: AnnouncementRecord; before: AnnouncementRecord }
  | { kind: "noop"; announcement: AnnouncementRecord }
  | { kind: "not_found" }
  | { kind: "conflict"; currentRevision: number }
  | { kind: "invalid_state"; status: StoredStatus };

export interface SaveOxynoteInput extends OxynoteDesiredFields {
  source_ref: string;
  actor: string;
  request_id: string | null;
  now: string;
  notifyOnEdit: boolean;
}

export type SaveOxynoteResult =
  | { kind: "created"; announcement: AnnouncementRecord }
  | { kind: "updated"; announcement: AnnouncementRecord; before: AnnouncementRecord }
  | { kind: "unchanged"; announcement: AnnouncementRecord };

export interface AnnouncementRepository {
  create(input: CreateAnnouncementInput): Promise<AnnouncementRecord>;
  get(id: string): Promise<AnnouncementRecord | null>;
  listActive(now: string): Promise<AnnouncementRecord[]>;
  list(query: AdminListQuery): Promise<AdminListResult>;
  update(id: string, input: UpdateAnnouncementInput): Promise<UpdateResult>;
  deleteDraft(id: string, options: MutationOptions): Promise<DeleteResult>;
  publish(id: string, options: MutationOptions): Promise<PublishResult>;
  withdraw(id: string, options: MutationOptions): Promise<WithdrawResult>;
  findBySourceRef(sourceRef: string): Promise<AnnouncementRecord | null>;
  listBySource(source: Source): Promise<AnnouncementRecord[]>;
  saveOxynote(input: SaveOxynoteInput): Promise<SaveOxynoteResult>;
  listAudit(announcementId?: string): Promise<AuditEntry[]>;
  ping(): Promise<boolean>;
  close(): Promise<void>;
}

export const MAX_ADMIN_CURSOR_LENGTH = 512;

export function encodeAdminCursor(cursor: AdminCursor): string {
  return Buffer.from(JSON.stringify([cursor.created_at, cursor.id]), "utf8").toString("base64url");
}

/** Decodes an opaque base64url cursor; returns undefined for malformed input. */
export function decodeAdminCursor(value: string): AdminCursor | undefined {
  if (value === "" || value.length > MAX_ADMIN_CURSOR_LENGTH) return undefined;
  try {
    const decoded = Buffer.from(value, "base64url").toString("utf8");
    const parsed: unknown = JSON.parse(decoded);
    if (!Array.isArray(parsed) || parsed.length !== 2) return undefined;
    const createdAt = parsed[0];
    const id = parsed[1];
    if (typeof createdAt !== "string" || typeof id !== "string") return undefined;
    if (id === "" || id.length > 200) return undefined;
    if (!Number.isFinite(Date.parse(createdAt))) return undefined;
    return { created_at: createdAt, id };
  } catch {
    return undefined;
  }
}

function compareCursorOrder(left: AnnouncementRecord, right: AnnouncementRecord): number {
  if (left.created_at !== right.created_at) {
    return left.created_at < right.created_at ? 1 : -1;
  }
  if (left.id === right.id) return 0;
  return left.id < right.id ? 1 : -1;
}

function isAfterCursor(record: AnnouncementRecord, cursor: AdminCursor): boolean {
  if (record.created_at !== cursor.created_at) {
    return record.created_at < cursor.created_at;
  }
  return record.id < cursor.id;
}

export function cloneTargeting(targeting: Targeting): Targeting {
  const copy: Targeting = {};
  if (targeting.all !== undefined) copy.all = targeting.all;
  if (targeting.channels !== undefined) copy.channels = [...targeting.channels];
  if (targeting.version_range !== undefined) copy.version_range = targeting.version_range;
  if (targeting.platforms !== undefined) copy.platforms = [...targeting.platforms];
  if (targeting.package_kinds !== undefined) copy.package_kinds = [...targeting.package_kinds];
  if (targeting.recommended_version_range !== undefined) {
    copy.recommended_version_range = targeting.recommended_version_range;
  }
  return copy;
}

export function cloneTranslation(translation: Translation): Translation {
  return { ...translation };
}

export function cloneAnnouncementRecord(record: AnnouncementRecord): AnnouncementRecord {
  return {
    ...record,
    placements: [...record.placements],
    targeting: cloneTargeting(record.targeting),
    translations: record.translations.map(cloneTranslation),
  };
}

/** Shared admin listing semantics used by both repositories. */
export function applyAdminListQuery(
  records: readonly AnnouncementRecord[],
  query: AdminListQuery,
): AdminListResult {
  const parsedVersion = query.version !== undefined ? parseSemVer(query.version.trim()) : undefined;
  const langFilter = query.lang?.toLowerCase();

  const filtered = records.filter((record) => {
    if (query.status !== undefined) {
      if (computeAnnouncementStatus(record, query.now) !== query.status) return false;
    }
    if (langFilter !== undefined) {
      if (
        !record.translations.some((translation) => translation.lang.toLowerCase() === langFilter)
      ) {
        return false;
      }
    }
    if (query.version !== undefined) {
      const range = record.targeting.version_range;
      if (range !== undefined) {
        if (parsedVersion === undefined) return false;
        if (!satisfiesSemVerRange(parsedVersion, range)) return false;
      }
    }
    if (query.cursor !== undefined && !isAfterCursor(record, query.cursor)) return false;
    return true;
  });

  filtered.sort(compareCursorOrder);
  const page = filtered.slice(0, query.limit);
  const hasMore = filtered.length > query.limit;
  let nextCursor: AdminCursor | null = null;
  if (hasMore && page.length > 0) {
    const last = page[page.length - 1];
    if (last !== undefined) {
      nextCursor = { created_at: last.created_at, id: last.id };
    }
  }
  return { items: page, nextCursor };
}
