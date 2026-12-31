// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  PRIORITY_RANK,
  normalizeChannel,
  type AnnouncementChannel,
  type AnnouncementRecord,
  type LegacyChannel,
  type Targeting,
} from "./model.ts";
import { parseExactSemVerRange, parseSemVer, satisfiesSemVerRange, type SemVer } from "./semver.ts";
import { isAnnouncementActive } from "./status.ts";

export interface ClientTargetContext {
  version: SemVer;
  channel: AnnouncementChannel;
  platform?: string | undefined;
  packageKind?: string | undefined;
}

/** Normalizes a legacy `stable`/`beta` channel to the canonical targeting channel. */
export function legacyChannelToContext(channel: LegacyChannel): AnnouncementChannel {
  return channel === "stable" ? "release" : "beta";
}

/** Evaluates every non-recommended targeting predicate against a client context. */
export function matchesBasicTargeting(targeting: Targeting, context: ClientTargetContext): boolean {
  if (targeting.all === true) return true;

  if (targeting.channels !== undefined) {
    const channels = targeting.channels
      .map((channel) => normalizeChannel(channel))
      .filter((channel): channel is AnnouncementChannel => channel !== undefined);
    if (!channels.includes(context.channel)) return false;
  }

  if (targeting.version_range !== undefined) {
    if (!satisfiesSemVerRange(context.version, targeting.version_range)) return false;
  }

  if (targeting.platforms !== undefined) {
    const platform = context.platform?.trim().toLowerCase();
    if (platform === undefined || platform === "") return false;
    const targets = targeting.platforms.map((value) => value.trim().toLowerCase());
    if (!targets.includes(platform)) return false;
  }

  if (targeting.package_kinds !== undefined) {
    const packageKind = context.packageKind?.trim();
    if (packageKind === undefined || packageKind === "") return false;
    if (!targeting.package_kinds.includes(packageKind)) return false;
  }

  return true;
}

/** Evaluates `recommended_version_range`; missing predicate matches, unresolved excludes. */
export function matchesRecommendedVersionRange(
  targeting: Targeting,
  recommendedVersion: string | null | undefined,
): boolean {
  if (targeting.recommended_version_range === undefined) return true;
  if (recommendedVersion === null || recommendedVersion === undefined) return false;
  const parsed = parseSemVer(recommendedVersion.trim());
  if (parsed === undefined) return false;
  return satisfiesSemVerRange(parsed, targeting.recommended_version_range);
}

/** Returns the exact target version when `version_range` is an exact SemVer, else null. */
export function legacyTargetVersion(targeting: Targeting): string | null {
  if (targeting.version_range === undefined) return null;
  return parseExactSemVerRange(targeting.version_range) ?? null;
}

/** Maps a canonical channel set to the legacy `target_channel` projection. */
export function legacyTargetChannel(targeting: Targeting): LegacyChannel | null {
  if (targeting.channels === undefined) return null;
  const normalized = [
    ...new Set(
      targeting.channels
        .map((channel) => normalizeChannel(channel))
        .filter((channel): channel is AnnouncementChannel => channel !== undefined),
    ),
  ];
  if (normalized.length !== 1) return null;
  const only = normalized[0];
  if (only === "release") return "stable";
  if (only === "beta") return "beta";
  return null;
}

export interface LegacyFilterContext {
  version?: string | undefined;
  channel?: LegacyChannel | undefined;
  now: string;
}

/** Legacy compatibility filtering: active window, channel alias and version range. */
export function legacyAnnouncementMatches(
  record: AnnouncementRecord,
  context: LegacyFilterContext,
): boolean {
  if (!isAnnouncementActive(record, context.now)) return false;
  const targeting = record.targeting;
  if (targeting.all === true) return true;

  if (targeting.channels !== undefined) {
    if (context.channel === undefined) return false;
    const wanted = legacyChannelToContext(context.channel);
    const channels = targeting.channels
      .map((channel) => normalizeChannel(channel))
      .filter((channel): channel is AnnouncementChannel => channel !== undefined);
    if (!channels.includes(wanted)) return false;
  }

  if (targeting.version_range !== undefined) {
    if (context.version === undefined) return false;
    if (!satisfiesSemVerRange(context.version, targeting.version_range)) return false;
  }

  return true;
}

function compareDesc(left: string, right: string): number {
  const leftMs = Date.parse(left);
  const rightMs = Date.parse(right);
  if (Number.isFinite(leftMs) && Number.isFinite(rightMs) && leftMs !== rightMs) {
    return rightMs - leftMs;
  }
  if (left === right) return 0;
  return left < right ? 1 : -1;
}

/** Delivery ordering: priority descending, then publication/creation time descending. */
export function compareAnnouncementsForDelivery(
  left: AnnouncementRecord,
  right: AnnouncementRecord,
): number {
  const priorityDelta = PRIORITY_RANK[right.priority] - PRIORITY_RANK[left.priority];
  if (priorityDelta !== 0) return priorityDelta;
  const timeDelta = compareDesc(
    left.published_at ?? left.created_at,
    right.published_at ?? right.created_at,
  );
  if (timeDelta !== 0) return timeDelta;
  if (left.id === right.id) return 0;
  return left.id < right.id ? -1 : 1;
}
