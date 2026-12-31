// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { AnnouncementRecord, AnnouncementStatus } from "./model.ts";

/** Computes the lifecycle status exposed on the wire from stored status and windows. */
export function computeAnnouncementStatus(
  record: AnnouncementRecord,
  nowIso: string,
): AnnouncementStatus {
  if (record.status === "draft") return "draft";
  if (record.status === "withdrawn") return "withdrawn";
  const now = Date.parse(nowIso);
  if (record.ends_at !== null && Date.parse(record.ends_at) <= now) return "expired";
  if (record.starts_at !== null && Date.parse(record.starts_at) > now) return "scheduled";
  return "active";
}

/** True when a stored published announcement is inside its visibility window. */
export function isAnnouncementActive(record: AnnouncementRecord, nowIso: string): boolean {
  if (record.status !== "published") return false;
  const now = Date.parse(nowIso);
  if (record.starts_at !== null && Date.parse(record.starts_at) > now) return false;
  if (record.ends_at !== null && Date.parse(record.ends_at) <= now) return false;
  return true;
}
