// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { z } from "zod";

export const ANALYTICS_DIMENSIONS = [
  "client_version",
  "channel",
  "platform",
  "arch",
  "package_kind",
  "source",
  "user_agent_class",
] as const;

export type AnalyticsDimension = (typeof ANALYTICS_DIMENSIONS)[number];

export const dimensionLabels: Record<AnalyticsDimension, string> = {
  client_version: "客户端版本",
  channel: "渠道",
  platform: "平台",
  arch: "架构",
  package_kind: "包类型",
  source: "来源",
  user_agent_class: "User-Agent 类别",
};

export const routeClassLabels: Record<string, string> = {
  update_check: "更新检查",
  download_resolve: "下载解析",
  download_fetch: "下载文件",
  security_fetch: "安全数据",
  announcement_fetch: "公告获取",
  news_fetch: "新闻获取",
  admin: "管理后台",
  webhook: "Webhook",
  other: "其他",
};

const userAgentClassLabels: Record<string, string> = {
  launcher: "启动器",
  curl: "cURL",
  wget: "Wget",
  axios: "Axios",
  okhttp: "OkHttp",
  "python-requests": "Python Requests",
  "go-http-client": "Go HTTP Client",
  java: "Java",
  browser: "浏览器",
  unknown: "未知",
};

export const analyticsRouteClassSchema = z.object({
  route_class: z.string(),
  requests: z.number(),
  failures: z.number(),
  failure_rate: z.number(),
  bytes: z.number(),
  p50_ms: z.number().nullable().optional(),
  p95_ms: z.number().nullable().optional(),
  inconsistent_requests: z.number().optional(),
});
export type AnalyticsRouteClass = z.infer<typeof analyticsRouteClassSchema>;

export const analyticsChecksSchema = z.object({
  total: z.number(),
  distinct_egress_ips_daily_avg: z.number(),
  inconsistent_requests: z.number(),
});
export type AnalyticsChecks = z.infer<typeof analyticsChecksSchema>;

export const analyticsOverviewSchema = z.object({
  from: z.string(),
  to: z.string(),
  route_classes: z.array(analyticsRouteClassSchema),
  checks: analyticsChecksSchema.optional(),
});
export type AnalyticsOverview = z.infer<typeof analyticsOverviewSchema>;

export const analyticsBreakdownItemSchema = z.object({
  value: z.string(),
  requests: z.number(),
  share: z.number(),
});
export const analyticsBreakdownSchema = z.object({
  dimension: z.string(),
  items: z.array(analyticsBreakdownItemSchema),
});
export type AnalyticsBreakdown = z.infer<typeof analyticsBreakdownSchema>;

export const analyticsFailureItemSchema = z.object({
  route_class: z.string(),
  code: z.string(),
  count: z.number(),
});
export const analyticsFailuresSchema = z.object({
  items: z.array(analyticsFailureItemSchema),
});
export type AnalyticsFailures = z.infer<typeof analyticsFailuresSchema>;

export const analyticsActiveDaySchema = z.object({
  date: z.string(),
  distinct_egress_ips: z.number(),
  check_requests: z.number(),
  download_requests: z.number(),
  security_requests: z.number(),
});
export const analyticsActiveSchema = z.object({
  days: z.array(analyticsActiveDaySchema),
  notes: z.string().optional(),
});
export type AnalyticsActive = z.infer<typeof analyticsActiveSchema>;

export const TRAFFIC_INTERVAL_MINUTES = 5;
export const TRAFFIC_POINTS_PER_HOUR = 60 / TRAFFIC_INTERVAL_MINUTES;
export const TRAFFIC_POINT_COUNT = 14 * 24 * TRAFFIC_POINTS_PER_HOUR;

export const analyticsTrafficSchema = z.object({
  points: z
    .array(
      z.object({
        start: z.string().datetime(),
        distinct_egress_ips: z.number().int().nonnegative(),
        requests: z.number().int().nonnegative(),
      }),
    )
    .length(TRAFFIC_POINT_COUNT),
});
export type AnalyticsTraffic = z.infer<typeof analyticsTrafficSchema>;

export function isAnalyticsDimension(value: string): value is AnalyticsDimension {
  return (ANALYTICS_DIMENSIONS as readonly string[]).includes(value);
}

export function routeClassLabel(value: string) {
  return routeClassLabels[value] ?? value;
}

export function dimensionValueLabel(dimension: AnalyticsDimension, value: string) {
  if (value === "") return "未知";
  if (dimension === "channel") {
    if (value === "release") return "release（正式版）";
    if (value === "beta") return "beta（测试版）";
  }
  if (dimension === "user_agent_class") return userAgentClassLabels[value] ?? value;
  return value;
}

export function formatCount(value: number) {
  if (!Number.isFinite(value)) return "—";
  return new Intl.NumberFormat("zh-CN").format(value);
}

export function formatPercent(fraction: number, digits = 1) {
  if (!Number.isFinite(fraction)) return "—";
  return `${(fraction * 100).toFixed(digits)}%`;
}

export function formatDuration(ms: number | null | undefined) {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return "—";
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)} s`;
  return `${ms >= 100 ? Math.round(ms) : ms.toFixed(1)} ms`;
}

export function formatAverage(value: number, digits = 1) {
  if (!Number.isFinite(value)) return "—";
  return new Intl.NumberFormat("zh-CN", { maximumFractionDigits: digits }).format(value);
}
