// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type {
  AnnouncementRecord,
  AnnouncementType,
  Placement,
  Priority,
  Targeting,
  Translation,
} from "./model.ts";

/** Normalized fields owned by the Oxynote sync for a given `source_ref`. */
export interface OxynoteDesiredFields {
  placements: Placement[];
  priority: Priority;
  type: AnnouncementType | null;
  default_lang: string;
  targeting: Targeting;
  starts_at: string | null;
  ends_at: string | null;
  translations: Translation[];
}

export interface OxynoteChangeInput extends OxynoteDesiredFields {
  notifyOnEdit: boolean;
}

export interface OxynoteChangePlan {
  changed: boolean;
  material: boolean;
  next: AnnouncementRecord | null;
}

function cloneTargeting(targeting: Targeting): Targeting {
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

function cloneTranslations(translations: readonly Translation[]): Translation[] {
  return translations.map((translation) => ({ ...translation }));
}

function canonicalTargeting(targeting: Targeting): string {
  const channels = targeting.channels === undefined ? null : [...targeting.channels].sort();
  const platforms =
    targeting.platforms === undefined
      ? null
      : targeting.platforms
          .map((platform) => platform.toLowerCase())
          .slice()
          .sort();
  const packageKinds =
    targeting.package_kinds === undefined ? null : [...targeting.package_kinds].sort();
  return JSON.stringify({
    all: targeting.all === true ? true : null,
    channels,
    version_range: targeting.version_range ?? null,
    platforms,
    package_kinds: packageKinds,
    recommended_version_range: targeting.recommended_version_range ?? null,
  });
}

function canonicalPlacements(placements: readonly Placement[]): string {
  return [...placements].sort().join(",");
}

function translationMap(translations: readonly Translation[]): Map<string, Translation> {
  const map = new Map<string, Translation>();
  for (const translation of translations) {
    map.set(translation.lang.toLowerCase(), translation);
  }
  return map;
}

function translationsEqual(
  existing: readonly Translation[],
  desired: readonly Translation[],
): boolean {
  if (existing.length !== desired.length) return false;
  const existingMap = translationMap(existing);
  const desiredMap = translationMap(desired);
  if (existingMap.size !== desiredMap.size) return false;
  for (const [lang, desiredTranslation] of desiredMap) {
    const existingTranslation = existingMap.get(lang);
    if (existingTranslation === undefined) return false;
    if (
      existingTranslation.lang !== desiredTranslation.lang ||
      existingTranslation.title !== desiredTranslation.title ||
      existingTranslation.summary !== desiredTranslation.summary ||
      existingTranslation.content_markdown !== desiredTranslation.content_markdown ||
      existingTranslation.action_label !== desiredTranslation.action_label ||
      existingTranslation.action_url !== desiredTranslation.action_url
    ) {
      return false;
    }
  }
  return true;
}

function sharedFieldsEqual(existing: AnnouncementRecord, desired: OxynoteDesiredFields): boolean {
  return (
    existing.priority === desired.priority &&
    existing.type === desired.type &&
    existing.default_lang === desired.default_lang &&
    existing.starts_at === desired.starts_at &&
    existing.ends_at === desired.ends_at &&
    canonicalPlacements(existing.placements) === canonicalPlacements(desired.placements) &&
    canonicalTargeting(existing.targeting) === canonicalTargeting(desired.targeting)
  );
}

function desiredFieldsEqual(existing: AnnouncementRecord, desired: OxynoteDesiredFields): boolean {
  return (
    sharedFieldsEqual(existing, desired) &&
    translationsEqual(existing.translations, desired.translations)
  );
}

/**
 * Material changes bump `notify_revision` even without `notify_on_edit`:
 * priority, type, placements, targeting, schedule windows, or translation
 * titles/action fields/added or removed languages. Body, summary and
 * `default_lang` edits only bump `revision`.
 */
export function isOxynoteMaterialChange(
  existing: AnnouncementRecord,
  desired: OxynoteDesiredFields,
): boolean {
  if (
    existing.priority !== desired.priority ||
    existing.type !== desired.type ||
    existing.starts_at !== desired.starts_at ||
    existing.ends_at !== desired.ends_at ||
    canonicalPlacements(existing.placements) !== canonicalPlacements(desired.placements) ||
    canonicalTargeting(existing.targeting) !== canonicalTargeting(desired.targeting)
  ) {
    return true;
  }
  const existingMap = translationMap(existing.translations);
  const desiredMap = translationMap(desired.translations);
  if (existingMap.size !== desiredMap.size) return true;
  for (const [lang, desiredTranslation] of desiredMap) {
    const existingTranslation = existingMap.get(lang);
    if (existingTranslation === undefined) return true;
    if (
      existingTranslation.title !== desiredTranslation.title ||
      existingTranslation.action_label !== desiredTranslation.action_label ||
      existingTranslation.action_url !== desiredTranslation.action_url
    ) {
      return true;
    }
  }
  return false;
}

/** Computes the next stored record for an existing Oxynote record, or unchanged. */
export function planOxynoteUpdate(
  existing: AnnouncementRecord,
  input: OxynoteChangeInput,
  now: string,
): OxynoteChangePlan {
  if (existing.status === "published" && desiredFieldsEqual(existing, input)) {
    return { changed: false, material: false, next: null };
  }
  const material = isOxynoteMaterialChange(existing, input);
  const bumpNotify = input.notifyOnEdit || material;
  const next: AnnouncementRecord = {
    ...existing,
    status: "published",
    revision: existing.revision + 1,
    notify_revision: existing.notify_revision + (bumpNotify ? 1 : 0),
    placements: [...input.placements],
    priority: input.priority,
    type: input.type,
    default_lang: input.default_lang,
    targeting: cloneTargeting(input.targeting),
    starts_at: input.starts_at,
    ends_at: input.ends_at,
    published_at: existing.published_at ?? now,
    source: "oxynote",
    translations: cloneTranslations(input.translations),
    updated_at: now,
  };
  return { changed: true, material, next };
}

/** Builds a newly created published Oxynote record. */
export function buildNewOxynoteRecord(
  id: string,
  sourceRef: string,
  desired: OxynoteDesiredFields,
  now: string,
): AnnouncementRecord {
  return {
    id,
    status: "published",
    revision: 1,
    notify_revision: 1,
    placements: [...desired.placements],
    priority: desired.priority,
    type: desired.type,
    default_lang: desired.default_lang,
    targeting: cloneTargeting(desired.targeting),
    starts_at: desired.starts_at,
    ends_at: desired.ends_at,
    published_at: now,
    source: "oxynote",
    source_ref: sourceRef,
    created_at: now,
    updated_at: now,
    translations: cloneTranslations(desired.translations),
  };
}
