<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# ADR 0005 — Five-minute traffic history in Analytics

## Context

Daily reports cannot show traffic peaks within a day. Raw event retention is
configurable and the admin dashboard only needs aggregate counts. The new
report must keep exactly 14 days of completed five-minute intervals available
even when raw retention is shorter.

## Decision

Analytics maintains a request counter for each UTC interval and daily egress
IP hash in the same transaction as ingestion. Repeated requests on different
routes from the same IP increment one counter. A separate empty-hash counter
accounts for requests without an IP. The admin report returns counts only.

This is a short-lived exception to the plan's long-term retention of aggregate
reports. The retention worker removes expired interval rows independently of
raw events and daily aggregates. The API always bounds reads to the last
4,032 completed intervals, even between cleanup runs.

## Consequences

Storage grows with the number of distinct egress IPs per interval. Rollout
backfills available events once. Intervals without retained events report
zero. Zooming only changes the visible time range. The daily unique count
continues to use the separate daily IP set.
