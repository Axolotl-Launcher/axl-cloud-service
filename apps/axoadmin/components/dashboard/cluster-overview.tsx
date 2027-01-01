// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

"use client";

import Link from "next/link";
import { Activity, AlertCircle, ArrowDownToLine } from "lucide-react";
import { z } from "zod";
import { AdminError, AdminLoading } from "@/components/dashboard/admin-state";
import { StatCard } from "@/components/dashboard/stat-card";
import { ToneBadge } from "@/components/dashboard/status-badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { useUpdateApi } from "@/lib/api/use-admin-data";
import { analyticsOverviewSchema, formatCount, formatPercent } from "@/lib/updates/analytics";
import { formatBytes } from "@/lib/updates/format";

const targetsSchema = z.object({
  targets: z.array(z.object({ job: z.string(), health: z.enum(["up", "down", "unknown"]) })),
});

const healthLabels = {
  up: { label: "采集正常", tone: "green" },
  down: { label: "采集失败", tone: "red" },
  unknown: { label: "等待采集", tone: "amber" },
} as const;

export function ClusterOverview() {
  const analytics = useUpdateApi("/api/admin/analytics/overview", analyticsOverviewSchema);
  const metrics = useUpdateApi("/api/admin/cluster/targets", targetsSchema);
  const classes = analytics.data?.route_classes ?? [];
  const requests = classes.reduce((total, row) => total + row.requests, 0);
  const failures = classes.reduce((total, row) => total + row.failures, 0);
  const bytes = classes.reduce((total, row) => total + row.bytes, 0);
  const targets = metrics.data?.targets.toSorted((a, b) => a.job.localeCompare(b.job)) ?? [];

  return (
    <div className="grid gap-4 xl:grid-cols-[2fr_1fr]">
      <Card>
        <CardHeader>
          <CardTitle>集群流量</CardTitle>
          <CardDescription>最近 7 个 UTC 自然日的网关请求</CardDescription>
          <CardAction>
            <Button asChild variant="outline" size="sm">
              <Link href="/updates/analytics">查看请求分析</Link>
            </Button>
          </CardAction>
        </CardHeader>
        <CardContent>
          {analytics.loading && <AdminLoading label="正在加载集群流量…" />}
          {analytics.error && <AdminError message={analytics.error} onRetry={analytics.reload} />}
          {!analytics.loading && !analytics.error && analytics.data && (
            <div className="grid gap-3 sm:grid-cols-3">
              <StatCard
                label="请求数"
                value={formatCount(requests)}
                detail={`${classes.length} 类路由`}
                icon={Activity}
              />
              <StatCard
                label="失败请求"
                value={formatCount(failures)}
                detail={requests > 0 ? `失败率 ${formatPercent(failures / requests)}` : "暂无请求"}
                icon={AlertCircle}
              />
              <StatCard
                label="响应流量"
                value={formatBytes(bytes)}
                detail={requests > 0 ? `平均 ${formatBytes(bytes / requests)} / 请求` : "暂无请求"}
                icon={ArrowDownToLine}
              />
            </div>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>指标采集</CardTitle>
          <CardDescription>Prometheus 采集目标的最近状态</CardDescription>
        </CardHeader>
        <CardContent>
          {metrics.loading && <AdminLoading label="正在加载采集状态…" />}
          {metrics.error && <AdminError message={metrics.error} onRetry={metrics.reload} />}
          {!metrics.loading &&
            !metrics.error &&
            metrics.data &&
            (targets.length === 0 ? (
              <p className="text-sm text-muted-foreground">暂无采集目标。</p>
            ) : (
              <ul className="grid gap-2 sm:grid-cols-2 xl:grid-cols-1">
                {targets.map(({ job, health }, index) => (
                  <li
                    key={`${job}-${index}`}
                    className="flex items-center justify-between gap-2 text-sm"
                  >
                    <span>{job}</span>
                    <ToneBadge tone={healthLabels[health].tone}>
                      {healthLabels[health].label}
                    </ToneBadge>
                  </li>
                ))}
              </ul>
            ))}
        </CardContent>
      </Card>
    </div>
  );
}
