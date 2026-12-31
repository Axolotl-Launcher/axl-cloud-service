// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

/** Surfaces where an announcement may be rendered. */
export const PLACEMENTS = ["banner", "list"] as const;
export type Placement = (typeof PLACEMENTS)[number];

/** Delivery priority; `critical` sorts first. */
export const PRIORITIES = ["low", "normal", "high", "critical"] as const;
export type Priority = (typeof PRIORITIES)[number];

/** Optional legacy presentation type. */
export const ANNOUNCEMENT_TYPES = ["modal", "notification"] as const;
export type AnnouncementType = (typeof ANNOUNCEMENT_TYPES)[number];

/** Canonical channels used for targeting after `stable` normalization. */
export const ANNOUNCEMENT_CHANNELS = ["release", "beta", "canary"] as const;
export type AnnouncementChannel = (typeof ANNOUNCEMENT_CHANNELS)[number];

/** Channels accepted on the wire, including the legacy `stable` alias. */
export const INPUT_CHANNELS = ["release", "beta", "canary", "stable"] as const;
export type InputChannel = (typeof INPUT_CHANNELS)[number];

/** Legacy release channels accepted by `/api/public/announcements`. */
export const LEGACY_CHANNELS = ["stable", "beta"] as const;
export type LegacyChannel = (typeof LEGACY_CHANNELS)[number];

/** Platform selectors supported by targeting. */
export const PLATFORMS = ["windows", "linux", "darwin"] as const;
export type Platform = (typeof PLATFORMS)[number];

/** Status persisted in the database. */
export const STORED_STATUSES = ["draft", "published", "withdrawn"] as const;
export type StoredStatus = (typeof STORED_STATUSES)[number];

/** Lifecycle status exposed by the v1 API (scheduled/expired/active are computed). */
export const ANNOUNCEMENT_STATUSES = [
  "draft",
  "scheduled",
  "active",
  "expired",
  "withdrawn",
] as const;
export type AnnouncementStatus = (typeof ANNOUNCEMENT_STATUSES)[number];

/** Origin of an announcement record. */
export const SOURCES = ["native", "oxynote"] as const;
export type Source = (typeof SOURCES)[number];

/** Client-context selectors. Omitted selectors match every client. */
export interface Targeting {
  all?: boolean;
  channels?: AnnouncementChannel[];
  version_range?: string;
  platforms?: string[];
  package_kinds?: string[];
  recommended_version_range?: string;
}

/** Authored localized content. Nullable optional fields map to wire omissions. */
export interface Translation {
  lang: string;
  title: string;
  summary: string | null;
  content_markdown: string;
  action_label: string | null;
  action_url: string | null;
}

/** Domain record as stored by the repository. Timestamps are canonical ISO-8601 UTC strings. */
export interface AnnouncementRecord {
  id: string;
  status: StoredStatus;
  revision: number;
  notify_revision: number;
  placements: Placement[];
  priority: Priority;
  type: AnnouncementType | null;
  default_lang: string;
  targeting: Targeting;
  starts_at: string | null;
  ends_at: string | null;
  published_at: string | null;
  source: Source;
  source_ref: string | null;
  created_at: string;
  updated_at: string;
  translations: Translation[];
}

export const AUDIT_ACTIONS = ["create", "update", "delete", "publish", "withdraw"] as const;
export type AuditAction = (typeof AUDIT_ACTIONS)[number];

export interface AuditEntry {
  id: number;
  announcement_id: string | null;
  action: AuditAction;
  actor: string;
  before: AnnouncementRecord | null;
  after: AnnouncementRecord | null;
  request_id: string | null;
  created_at: string;
}

export const PRIORITY_RANK: Readonly<Record<Priority, number>> = {
  low: 0,
  normal: 1,
  high: 2,
  critical: 3,
};

export interface LegacyAnnouncement {
  id: string;
  title: string;
  summary: string | null;
  content: string;
  type: AnnouncementType;
  priority: Priority;
  starts_at: string;
  ends_at: string | null;
  target_version: string | null;
  target_channel: LegacyChannel | null;
  action_label: string | null;
  action_url: string | null;
  published_at: string;
  updated_at: string;
}

export interface LegacyAnnouncementList {
  announcements: LegacyAnnouncement[];
}

export interface TranslationWire {
  lang: string;
  title: string;
  summary?: string;
  content_markdown: string;
  action_label?: string;
  action_url?: string;
}

export interface ResolvedLink {
  url: string;
  label?: string;
  domain: string;
}

export interface ResolvedAnnouncement {
  lang: string;
  title: string;
  summary?: string;
  content_html: string;
  links: ResolvedLink[];
}

export interface AnnouncementWire {
  id: string;
  revision: number;
  notify_revision: number;
  status: AnnouncementStatus;
  placements: Placement[];
  priority: Priority;
  type: AnnouncementType | null;
  translations: TranslationWire[];
  resolved: ResolvedAnnouncement;
  targeting: Targeting;
  starts_at: string;
  ends_at?: string;
  published_at?: string;
  updated_at: string;
}

export interface AnnouncementList {
  announcements: AnnouncementWire[];
}

export interface AnnouncementPage {
  items: AnnouncementWire[];
  next_cursor: string | null;
}

export interface ErrorEnvelope {
  error: {
    code: string;
    message: string;
    request_id: string;
    details?: unknown;
  };
}

export function normalizeChannel(value: string): AnnouncementChannel | undefined {
  const lower = value.trim().toLowerCase();
  if (lower === "stable" || lower === "release") return "release";
  if (lower === "beta") return "beta";
  if (lower === "canary") return "canary";
  return undefined;
}
