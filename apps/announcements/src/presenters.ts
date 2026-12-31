// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { renderAnnouncementMarkdown } from "./markdown.ts";
import type {
  AnnouncementRecord,
  AnnouncementWire,
  LegacyAnnouncement,
  ResolvedAnnouncement,
  Targeting,
  Translation,
  TranslationWire,
} from "./model.ts";
import { computeAnnouncementStatus } from "./status.ts";
import { legacyTargetChannel, legacyTargetVersion } from "./targeting.ts";

/** Selects a translation: exact language, case-insensitive match, default language, then first. */
export function resolveTranslation(
  record: AnnouncementRecord,
  preferredLang?: string,
): Translation {
  const translations = record.translations;
  const first = translations[0];
  if (first === undefined) {
    throw new Error(`Announcement ${record.id} has no translations`);
  }
  if (preferredLang !== undefined && preferredLang !== "") {
    const exact = translations.find((translation) => translation.lang === preferredLang);
    if (exact !== undefined) return exact;
    const lowered = preferredLang.toLowerCase();
    const insensitive = translations.find(
      (translation) => translation.lang.toLowerCase() === lowered,
    );
    if (insensitive !== undefined) return insensitive;
  }
  const defaultExact = translations.find((translation) => translation.lang === record.default_lang);
  if (defaultExact !== undefined) return defaultExact;
  const defaultLowered = record.default_lang.toLowerCase();
  const defaultInsensitive = translations.find(
    (translation) => translation.lang.toLowerCase() === defaultLowered,
  );
  if (defaultInsensitive !== undefined) return defaultInsensitive;
  return first;
}

function serializeTranslation(translation: Translation): TranslationWire {
  const wire: TranslationWire = {
    lang: translation.lang,
    title: translation.title,
    content_markdown: translation.content_markdown,
  };
  if (translation.summary !== null && translation.summary !== "") {
    wire.summary = translation.summary;
  }
  if (translation.action_label !== null) wire.action_label = translation.action_label;
  if (translation.action_url !== null) wire.action_url = translation.action_url;
  return wire;
}

function normalizeTargetingForWire(targeting: Targeting): Targeting {
  if (targeting.all === true) return { all: true };
  const wire: Targeting = {};
  if (targeting.channels !== undefined) wire.channels = [...targeting.channels];
  if (targeting.version_range !== undefined) wire.version_range = targeting.version_range;
  if (targeting.platforms !== undefined) wire.platforms = [...targeting.platforms];
  if (targeting.package_kinds !== undefined) wire.package_kinds = [...targeting.package_kinds];
  if (targeting.recommended_version_range !== undefined) {
    wire.recommended_version_range = targeting.recommended_version_range;
  }
  return wire;
}

export function resolveAnnouncementContent(translation: Translation): ResolvedAnnouncement {
  const rendered = renderAnnouncementMarkdown(translation.content_markdown);
  const resolved: ResolvedAnnouncement = {
    lang: translation.lang,
    title: translation.title,
    content_html: rendered.html,
    links: rendered.links,
  };
  if (translation.summary !== null && translation.summary !== "") {
    resolved.summary = translation.summary;
  }
  return resolved;
}

/**
 * Serializes a stored record to the v1 `Announcement` wire shape. The
 * announcement's stored `published` status is projected to scheduled/active/expired.
 */
export function serializeAnnouncement(
  record: AnnouncementRecord,
  nowIso: string,
  preferredLang?: string,
): AnnouncementWire {
  const translation = resolveTranslation(record, preferredLang ?? record.default_lang);
  const wire: AnnouncementWire = {
    id: record.id,
    revision: record.revision,
    notify_revision: record.notify_revision,
    status: computeAnnouncementStatus(record, nowIso),
    placements: [...record.placements],
    priority: record.priority,
    type: record.type,
    translations: record.translations.map(serializeTranslation),
    resolved: resolveAnnouncementContent(translation),
    targeting: normalizeTargetingForWire(record.targeting),
    starts_at: record.starts_at ?? record.published_at ?? record.created_at,
    updated_at: record.updated_at,
  };
  if (record.ends_at !== null) wire.ends_at = record.ends_at;
  if (record.published_at !== null) wire.published_at = record.published_at;
  return wire;
}

/** Projects a stored record into the legacy AxoAdmin/launcher-v1 shape. */
export function serializeLegacyAnnouncement(record: AnnouncementRecord): LegacyAnnouncement {
  const translation = resolveTranslation(record);
  return {
    id: record.id,
    title: translation.title,
    summary: translation.summary,
    content: translation.content_markdown,
    type: record.type ?? "notification",
    priority: record.priority,
    starts_at: record.starts_at ?? record.published_at ?? record.created_at,
    ends_at: record.ends_at,
    target_version: legacyTargetVersion(record.targeting),
    target_channel: legacyTargetChannel(record.targeting),
    action_label: translation.action_label,
    action_url: translation.action_url,
    published_at: record.published_at ?? record.created_at,
    updated_at: record.updated_at,
  };
}
