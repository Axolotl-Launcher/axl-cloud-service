// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  ANNOUNCEMENT_TYPES,
  INPUT_CHANNELS,
  PLACEMENTS,
  PLATFORMS,
  PRIORITIES,
  normalizeChannel,
  type AnnouncementType,
  type Placement,
  type Priority,
  type Targeting,
  type Translation,
} from "./model.ts";
import { parseSemVerRange } from "./semver.ts";
import { parseHttpUrl } from "./url.ts";

export const LANGUAGE_TAG_RE = /^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$/;

export const TITLE_MAX_LENGTH = 120;
export const SUMMARY_MAX_LENGTH = 300;
export const CONTENT_MAX_LENGTH = 20_000;
export const ACTION_LABEL_MAX_LENGTH = 80;
export const RANGE_MAX_LENGTH = 256;
export const PLATFORM_MAX_LENGTH = 32;
export const PACKAGE_KIND_MAX_LENGTH = 32;
export const LANGUAGE_TAG_MAX_LENGTH = 35;
export const INSTALL_ID_MAX_LENGTH = 128;
export const VERSION_MAX_LENGTH = 64;

export interface ValidatedAnnouncementWrite {
  translations: Translation[];
  placements: Placement[];
  priority: Priority;
  type: AnnouncementType | null;
  targeting: Targeting;
  starts_at: string | null;
  ends_at: string | null;
  notify_on_edit: boolean;
  default_lang: string;
}

export interface ValidateWriteOptions {
  /** Default language used when the body omits `default_lang` (existing value on update). */
  defaultLangFallback?: string | undefined;
}

export type ValidationOutcome<T> = { ok: true; value: T } | { ok: false; errors: string[] };

export function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function isValidLanguageTag(value: string): boolean {
  return (
    value.length >= 2 && value.length <= LANGUAGE_TAG_MAX_LENGTH && LANGUAGE_TAG_RE.test(value)
  );
}

const ISO_DATE_TIME_RE =
  /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d{1,9}))?(Z|[+-]\d{2}:\d{2})$/;

function daysInMonth(year: number, month: number): number {
  if (month === 2) {
    const leap = (year % 4 === 0 && year % 100 !== 0) || year % 400 === 0;
    return leap ? 29 : 28;
  }
  if (month === 4 || month === 6 || month === 9 || month === 11) return 30;
  return 31;
}

/**
 * Strictly parses an RFC 3339 date-time with an explicit offset and returns the
 * canonical UTC ISO-8601 string, or undefined when malformed.
 */
export function normalizeIsoDateTime(value: string): string | undefined {
  const match = ISO_DATE_TIME_RE.exec(value.trim());
  if (match === null) return undefined;
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  const hour = Number(match[4]);
  const minute = Number(match[5]);
  const second = Number(match[6]);
  if (month < 1 || month > 12) return undefined;
  if (day < 1 || day > daysInMonth(year, month)) return undefined;
  if (hour > 23 || minute > 59 || second > 59) return undefined;
  const fractionRaw = match[7] ?? "";
  const millisecond = fractionRaw === "" ? 0 : Number(fractionRaw.padEnd(3, "0").slice(0, 3));
  const zone = match[8];
  if (zone === undefined) return undefined;
  let offsetMinutes = 0;
  if (zone !== "Z") {
    const sign = zone.startsWith("-") ? -1 : 1;
    const offsetHour = Number(zone.slice(1, 3));
    const offsetMinute = Number(zone.slice(4, 6));
    if (offsetHour > 23 || offsetMinute > 59) return undefined;
    offsetMinutes = sign * (offsetHour * 60 + offsetMinute);
  }
  const local = new Date(0);
  local.setUTCFullYear(year, month - 1, day);
  local.setUTCHours(hour, minute, second, millisecond);
  const utcMs = local.getTime() - offsetMinutes * 60_000;
  if (!Number.isFinite(utcMs)) return undefined;
  const parsed = new Date(utcMs);
  const reconstructed = new Date(utcMs + offsetMinutes * 60_000);
  if (
    reconstructed.getUTCFullYear() !== year ||
    reconstructed.getUTCMonth() !== month - 1 ||
    reconstructed.getUTCDate() !== day ||
    reconstructed.getUTCHours() !== hour ||
    reconstructed.getUTCMinutes() !== minute ||
    reconstructed.getUTCSeconds() !== second
  ) {
    return undefined;
  }
  return parsed.toISOString();
}

function checkUnknownKeys(
  value: Record<string, unknown>,
  allowed: readonly string[],
  prefix: string,
  issues: string[],
): void {
  for (const key of Object.keys(value)) {
    if (!allowed.includes(key)) {
      issues.push(`${prefix === "" ? key : `${prefix}.${key}`}: unknown field`);
    }
  }
}

const WRITE_KEYS = [
  "translations",
  "placements",
  "priority",
  "type",
  "targeting",
  "starts_at",
  "ends_at",
  "notify_on_edit",
  "default_lang",
] as const;

const TRANSLATION_KEYS = [
  "lang",
  "title",
  "summary",
  "content_markdown",
  "action_label",
  "action_url",
] as const;

const TARGETING_KEYS = [
  "all",
  "channels",
  "version_range",
  "platforms",
  "package_kinds",
  "recommended_version_range",
] as const;

function validateTranslation(
  raw: unknown,
  index: number,
  issues: string[],
): Translation | undefined {
  const prefix = `translations[${index}]`;
  if (!isPlainObject(raw)) {
    issues.push(`${prefix}: must be an object`);
    return undefined;
  }
  checkUnknownKeys(raw, TRANSLATION_KEYS, prefix, issues);

  let lang = "";
  const rawLang = raw.lang;
  if (rawLang === undefined) {
    issues.push(`${prefix}.lang: is required`);
  } else if (typeof rawLang !== "string") {
    issues.push(`${prefix}.lang: must be a string`);
  } else {
    const trimmed = rawLang.trim();
    if (!isValidLanguageTag(trimmed)) {
      issues.push(
        `${prefix}.lang: must be a BCP 47-like language tag (2-35 characters, e.g. zh-CN)`,
      );
    } else {
      lang = trimmed;
    }
  }

  let title = "";
  const rawTitle = raw.title;
  if (rawTitle === undefined) {
    issues.push(`${prefix}.title: is required`);
  } else if (typeof rawTitle !== "string") {
    issues.push(`${prefix}.title: must be a string`);
  } else {
    const trimmed = rawTitle.trim();
    if (trimmed.length === 0 || trimmed.length > TITLE_MAX_LENGTH) {
      issues.push(`${prefix}.title: must be non-empty and at most ${TITLE_MAX_LENGTH} characters`);
    } else {
      title = trimmed;
    }
  }

  let summary: string | null = null;
  const rawSummary = raw.summary;
  if (rawSummary !== undefined && rawSummary !== null) {
    if (typeof rawSummary !== "string") {
      issues.push(`${prefix}.summary: must be a string or null`);
    } else {
      const trimmed = rawSummary.trim();
      if (trimmed.length > SUMMARY_MAX_LENGTH) {
        issues.push(`${prefix}.summary: must be at most ${SUMMARY_MAX_LENGTH} characters`);
      } else {
        summary = trimmed === "" ? null : trimmed;
      }
    }
  }

  let content_markdown = "";
  const rawContent = raw.content_markdown;
  if (rawContent === undefined) {
    issues.push(`${prefix}.content_markdown: is required`);
  } else if (typeof rawContent !== "string") {
    issues.push(`${prefix}.content_markdown: must be a string`);
  } else {
    const trimmed = rawContent.trim();
    if (trimmed.length === 0 || trimmed.length > CONTENT_MAX_LENGTH) {
      issues.push(
        `${prefix}.content_markdown: must be non-empty and at most ${CONTENT_MAX_LENGTH} characters`,
      );
    } else {
      content_markdown = trimmed;
    }
  }

  let action_label: string | null = null;
  const rawActionLabel = raw.action_label;
  if (rawActionLabel !== undefined && rawActionLabel !== null) {
    if (typeof rawActionLabel !== "string") {
      issues.push(`${prefix}.action_label: must be a string or null`);
    } else {
      const trimmed = rawActionLabel.trim();
      if (trimmed.length > ACTION_LABEL_MAX_LENGTH) {
        issues.push(
          `${prefix}.action_label: must be at most ${ACTION_LABEL_MAX_LENGTH} characters`,
        );
      } else if (trimmed !== "") {
        action_label = trimmed;
      }
    }
  }

  let action_url: string | null = null;
  const rawActionUrl = raw.action_url;
  if (rawActionUrl !== undefined && rawActionUrl !== null) {
    if (typeof rawActionUrl !== "string") {
      issues.push(`${prefix}.action_url: must be a string or null`);
    } else {
      const trimmed = rawActionUrl.trim();
      if (trimmed !== "") {
        const safe = parseHttpUrl(trimmed, { forbidFragment: true });
        if (safe === null) {
          issues.push(
            `${prefix}.action_url: must be an absolute http(s) URL without credentials or fragments (at most 2048 characters)`,
          );
        } else {
          action_url = trimmed;
        }
      }
    }
  }

  if ((action_label === null) !== (action_url === null)) {
    issues.push(`${prefix}: action_label and action_url must be provided together`);
  }

  if (lang === "" || title === "" || content_markdown === "") return undefined;
  return { lang, title, summary, content_markdown, action_label, action_url };
}

function validatePlacements(raw: unknown, issues: string[]): Placement[] {
  if (raw === undefined) {
    issues.push("placements: is required");
    return [];
  }
  if (!Array.isArray(raw) || raw.length === 0) {
    issues.push("placements: must be a non-empty array of banner/list");
    return [];
  }
  const seen = new Set<string>();
  const placements: Placement[] = [];
  for (let index = 0; index < raw.length; index += 1) {
    const item = raw[index];
    if (typeof item !== "string" || !(PLACEMENTS as readonly string[]).includes(item)) {
      issues.push(`placements[${index}]: must be one of ${PLACEMENTS.join(", ")}`);
      continue;
    }
    if (seen.has(item)) {
      issues.push(`placements[${index}]: duplicate placement ${item}`);
      continue;
    }
    seen.add(item);
    placements.push(item as Placement);
  }
  return placements;
}

function validatePriority(raw: unknown, issues: string[]): Priority {
  if (raw === undefined) {
    issues.push("priority: is required");
    return "normal";
  }
  if (typeof raw !== "string" || !(PRIORITIES as readonly string[]).includes(raw)) {
    issues.push(`priority: must be one of ${PRIORITIES.join(", ")}`);
    return "normal";
  }
  return raw as Priority;
}

function validateType(raw: unknown, issues: string[]): AnnouncementType | null {
  if (raw === undefined || raw === null) return null;
  if (typeof raw !== "string" || !(ANNOUNCEMENT_TYPES as readonly string[]).includes(raw)) {
    issues.push(`type: must be one of ${ANNOUNCEMENT_TYPES.join(", ")} or null`);
    return null;
  }
  return raw as AnnouncementType;
}

function validateRange(raw: unknown, path: string, issues: string[]): string | undefined {
  if (typeof raw !== "string") {
    issues.push(`${path}: must be a string`);
    return undefined;
  }
  const trimmed = raw.trim();
  if (trimmed === "" || trimmed.length > RANGE_MAX_LENGTH) {
    issues.push(`${path}: must be a SemVer range of at most ${RANGE_MAX_LENGTH} characters`);
    return undefined;
  }
  try {
    parseSemVerRange(trimmed);
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    issues.push(`${path}: ${message}`);
    return undefined;
  }
  return trimmed;
}

function validateStringList(
  raw: unknown,
  path: string,
  issues: string[],
  normalizer: (value: string) => string | undefined,
  describe: string,
): string[] | undefined {
  if (!Array.isArray(raw) || raw.length === 0) {
    issues.push(`${path}: must be a non-empty array`);
    return undefined;
  }
  const result: string[] = [];
  const seen = new Set<string>();
  for (let index = 0; index < raw.length; index += 1) {
    const item = raw[index];
    if (typeof item !== "string") {
      issues.push(`${path}[${index}]: must be a string`);
      continue;
    }
    const normalized = normalizer(item);
    if (normalized === undefined) {
      issues.push(`${path}[${index}]: must be ${describe}`);
      continue;
    }
    if (seen.has(normalized)) {
      issues.push(`${path}[${index}]: duplicate value ${normalized}`);
      continue;
    }
    seen.add(normalized);
    result.push(normalized);
  }
  return result;
}

function validateTargeting(raw: unknown, issues: string[]): Targeting {
  if (raw === undefined) {
    issues.push("targeting: is required");
    return {};
  }
  if (!isPlainObject(raw)) {
    issues.push("targeting: must be an object");
    return {};
  }
  checkUnknownKeys(raw, TARGETING_KEYS, "targeting", issues);

  let all = false;
  if (raw.all !== undefined) {
    if (typeof raw.all !== "boolean") {
      issues.push("targeting.all: must be a boolean");
    } else {
      all = raw.all;
    }
  }

  const hasOther =
    raw.channels !== undefined ||
    raw.version_range !== undefined ||
    raw.platforms !== undefined ||
    raw.package_kinds !== undefined ||
    raw.recommended_version_range !== undefined;

  if (all && hasOther) {
    issues.push("targeting.all: cannot be combined with other selectors");
  }

  let channels: string[] | undefined;
  if (raw.channels !== undefined) {
    channels = validateStringList(
      raw.channels,
      "targeting.channels",
      issues,
      (value) => normalizeChannel(value),
      `one of ${INPUT_CHANNELS.join(", ")}`,
    );
  }

  let version_range: string | undefined;
  if (raw.version_range !== undefined) {
    version_range = validateRange(raw.version_range, "targeting.version_range", issues);
  }

  let platforms: string[] | undefined;
  if (raw.platforms !== undefined) {
    platforms = validateStringList(
      raw.platforms,
      "targeting.platforms",
      issues,
      (value) => {
        const lower = value.trim().toLowerCase();
        return (PLATFORMS as readonly string[]).includes(lower) ? lower : undefined;
      },
      `one of ${PLATFORMS.join(", ")}`,
    );
  }

  let package_kinds: string[] | undefined;
  if (raw.package_kinds !== undefined) {
    package_kinds = validateStringList(
      raw.package_kinds,
      "targeting.package_kinds",
      issues,
      (value) => {
        const trimmed = value.trim();
        if (trimmed === "" || trimmed.length > PACKAGE_KIND_MAX_LENGTH) return undefined;
        return trimmed;
      },
      `a non-empty string of at most ${PACKAGE_KIND_MAX_LENGTH} characters`,
    );
  }

  let recommended_version_range: string | undefined;
  if (raw.recommended_version_range !== undefined) {
    recommended_version_range = validateRange(
      raw.recommended_version_range,
      "targeting.recommended_version_range",
      issues,
    );
  }

  if (all) return { all: true };
  const targeting: Targeting = {};
  if (channels !== undefined) {
    targeting.channels = channels as NonNullable<Targeting["channels"]>;
  }
  if (version_range !== undefined) targeting.version_range = version_range;
  if (platforms !== undefined) targeting.platforms = platforms;
  if (package_kinds !== undefined) targeting.package_kinds = package_kinds;
  if (recommended_version_range !== undefined) {
    targeting.recommended_version_range = recommended_version_range;
  }
  return targeting;
}

function validateDateTimeField(raw: unknown, path: string, issues: string[]): string | null {
  if (raw === undefined || raw === null) return null;
  if (typeof raw !== "string") {
    issues.push(`${path}: must be an ISO 8601 date-time string or null`);
    return null;
  }
  const normalized = normalizeIsoDateTime(raw);
  if (normalized === undefined) {
    issues.push(`${path}: must be an ISO 8601 date-time with a timezone offset`);
    return null;
  }
  return normalized;
}

/**
 * Validates and normalizes an `AnnouncementWrite` document (plus the optional
 * `default_lang` extension) according to the v1 announcement contract.
 */
export function validateAnnouncementWrite(
  input: unknown,
  options: ValidateWriteOptions = {},
): ValidationOutcome<ValidatedAnnouncementWrite> {
  if (!isPlainObject(input)) {
    return { ok: false, errors: ["request body: must be a JSON object"] };
  }
  const issues: string[] = [];
  checkUnknownKeys(input, WRITE_KEYS, "", issues);

  const translations: Translation[] = [];
  const rawTranslations = input.translations;
  if (rawTranslations === undefined) {
    issues.push("translations: is required");
  } else if (!Array.isArray(rawTranslations) || rawTranslations.length === 0) {
    issues.push("translations: must be a non-empty array");
  } else {
    const seenLangs = new Set<string>();
    for (let index = 0; index < rawTranslations.length; index += 1) {
      const translation = validateTranslation(rawTranslations[index], index, issues);
      if (translation === undefined) continue;
      const key = translation.lang.toLowerCase();
      if (seenLangs.has(key)) {
        issues.push(`translations[${index}].lang: duplicate language ${translation.lang}`);
        continue;
      }
      seenLangs.add(key);
      translations.push(translation);
    }
  }

  let defaultLang = options.defaultLangFallback ?? "zh-CN";
  if (input.default_lang !== undefined) {
    if (typeof input.default_lang !== "string") {
      issues.push("default_lang: must be a string");
    } else {
      const trimmed = input.default_lang.trim();
      if (!isValidLanguageTag(trimmed)) {
        issues.push(
          "default_lang: must be a BCP 47-like language tag (2-35 characters, e.g. zh-CN)",
        );
      } else {
        defaultLang = trimmed;
      }
    }
  }
  if (!isValidLanguageTag(defaultLang)) {
    defaultLang = "zh-CN";
  }
  if (
    translations.length > 0 &&
    !translations.some(
      (translation) => translation.lang.toLowerCase() === defaultLang.toLowerCase(),
    )
  ) {
    issues.push("default_lang: must match one of the supplied translations");
  }

  const placements = validatePlacements(input.placements, issues);
  const priority = validatePriority(input.priority, issues);
  const type = validateType(input.type, issues);
  const targeting = validateTargeting(input.targeting, issues);

  const starts_at = validateDateTimeField(input.starts_at, "starts_at", issues);
  const ends_at = validateDateTimeField(input.ends_at, "ends_at", issues);
  if (starts_at !== null && ends_at !== null) {
    if (Date.parse(ends_at) <= Date.parse(starts_at)) {
      issues.push("ends_at: must be after starts_at");
    }
  }

  let notify_on_edit = false;
  if (input.notify_on_edit !== undefined) {
    if (typeof input.notify_on_edit !== "boolean") {
      issues.push("notify_on_edit: must be a boolean");
    } else {
      notify_on_edit = input.notify_on_edit;
    }
  }

  if (issues.length > 0) return { ok: false, errors: issues };
  return {
    ok: true,
    value: {
      translations,
      placements,
      priority,
      type,
      targeting,
      starts_at,
      ends_at,
      notify_on_edit,
      default_lang: defaultLang,
    },
  };
}

export interface OperatorExtraction {
  actor: string;
  body: unknown;
}

/**
 * Extracts the audit actor from `X-Axl-Operator` or the body's `operator`
 * helper field and returns the body without `operator` for strict validation.
 * When `actorOverride` is supplied (for example an authenticated OIDC
 * identity), the header/body operator is ignored and only stripped from the
 * body.
 */
export function extractOperator(
  request: Request,
  parsedBody: unknown,
  actorOverride?: string,
): { ok: true; value: OperatorExtraction } | { ok: false; message: string } {
  if (actorOverride !== undefined) {
    let body = parsedBody;
    if (isPlainObject(parsedBody) && "operator" in parsedBody) {
      const { operator: _ignored, ...rest } = parsedBody;
      body = rest;
    }
    return { ok: true, value: { actor: actorOverride, body } };
  }
  const header = request.headers.get("x-axl-operator");
  const headerActor = header === null ? "" : header.trim();
  if (headerActor.length > 128) {
    return { ok: false, message: "X-Axl-Operator header must be at most 128 characters" };
  }
  if (headerActor !== "") {
    let body = parsedBody;
    if (isPlainObject(parsedBody) && "operator" in parsedBody) {
      const { operator: _ignored, ...rest } = parsedBody;
      body = rest;
    }
    return { ok: true, value: { actor: headerActor, body } };
  }
  if (!isPlainObject(parsedBody)) {
    return { ok: true, value: { actor: "admin", body: parsedBody } };
  }
  if (!("operator" in parsedBody)) {
    return { ok: true, value: { actor: "admin", body: parsedBody } };
  }
  const rawOperator = parsedBody.operator;
  const { operator: _ignored, ...rest } = parsedBody;
  if (rawOperator === undefined || rawOperator === null) {
    return { ok: true, value: { actor: "admin", body: rest } };
  }
  if (typeof rawOperator !== "string") {
    return { ok: false, message: "operator: must be a string" };
  }
  const trimmed = rawOperator.trim();
  if (trimmed === "" || trimmed.length > 128) {
    return { ok: false, message: "operator: must be 1-128 characters" };
  }
  return { ok: true, value: { actor: trimmed, body: rest } };
}
