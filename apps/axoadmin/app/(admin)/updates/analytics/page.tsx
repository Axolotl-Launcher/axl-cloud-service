// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

"use client";

import { useState } from "react";
import type { ZodType } from "zod";
import { Activity, ArrowDownToLine, Clock3, RefreshCw, ShieldCheck } from "lucide-react";
import { PageHeader } from "@/components/dashboard/page-header";
import { TrafficChart } from "./traffic-chart";
import { AdminEmpty, AdminError, TableSkeleton } from "@/components/dashboard/admin-state";
import { StatCard } from "@/components/dashboard/stat-card";
import { ToneBadge } from "@/components/dashboard/status-badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useUpdateApi } from "@/lib/api/use-admin-data";
import {
  ANALYTICS_DIMENSIONS,
  analyticsActiveSchema,
  analyticsBreakdownSchema,
  analyticsFailuresSchema,
  analyticsOverviewSchema,
  analyticsTrafficSchema,
  dimensionLabels,
  dimensionValueLabel,
  formatAverage,
  formatCount,
  formatDuration,
  formatPercent,
  isAnalyticsDimension,
  routeClassLabel,
  routeClassLabels,
  type AnalyticsDimension,
} from "@/lib/updates/analytics";
import { formatBytes } from "@/lib/updates/format";

type Filters = { from: string; to: string; routeClass: string };
type Endpoint = "overview" | "breakdown" | "failures" | "active";

const DAY_MS = 86_400_000;

function isoDay(date: Date) {
  return date.toISOString().slice(0, 10);
}

function defaultFilters(): Filters {
  const now = new Date();
  const today = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate()));
  return {
    from: isoDay(new Date(today.getTime() - 6 * DAY_MS)),
    to: isoDay(today),
    routeClass: "",
  };
}

function analyticsPath(endpoint: Endpoint, filters: Filters, dimension?: AnalyticsDimension) {
  const query = new URLSearchParams();
  if (filters.from !== "") query.set("from", filters.from);
  if (filters.to !== "") query.set("to", filters.to);
  if (filters.routeClass !== "" && endpoint !== "active")
    query.set("route_class", filters.routeClass);
  if (endpoint === "breakdown" && dimension) query.set("dimension", dimension);
  const suffix = query.toString();
  return `/api/admin/analytics/${endpoint}${suffix === "" ? "" : `?${suffix}`}`;
}

function useAnalyticsQuery<T>(path: string, schema: ZodType<T>) {
  const query = useUpdateApi(path, schema);
  const loading =
    query.loading ||
    (query.committedPath !== null && query.committedPath !== path && query.error === null);
  return { ...query, loading, data: query.committedPath === path ? query.data : null };
}

function formatUtcTimestamp(value: string) {
  return value.replace("T", " ").replace(/Z$/, " UTC");
}

function failureRateTone(rate: number) {
  if (rate <= 0) return "green" as const;
  if (rate >= 0.05) return "red" as const;
  return "amber" as const;
}

export default function Analytics() {
  const [filters, setFilters] = useState<Filters>(() => defaultFilters());
  const [draft, setDraft] = useState<Filters>(filters);
  const [dimension, setDimension] = useState<AnalyticsDimension>("client_version");

  const overviewPath = analyticsPath("overview", filters);
  const breakdownPath = analyticsPath("breakdown", filters, dimension);
  const failuresPath = analyticsPath("failures", filters);
  const activePath = analyticsPath("active", filters);

  const overview = useAnalyticsQuery(overviewPath, analyticsOverviewSchema);
  const breakdown = useAnalyticsQuery(breakdownPath, analyticsBreakdownSchema);
  const failures = useAnalyticsQuery(failuresPath, analyticsFailuresSchema);
  const active = useAnalyticsQuery(activePath, analyticsActiveSchema);
  const traffic = useAnalyticsQuery("/api/admin/analytics/traffic", analyticsTrafficSchema);

  const refreshing =
    overview.loading || breakdown.loading || failures.loading || active.loading || traffic.loading;
  const overviewError = overview.loading ? null : overview.error;
  const breakdownError = breakdown.loading ? null : breakdown.error;
  const failuresError = failures.loading ? null : failures.error;
  const activeError = active.loading ? null : active.error;

  const overviewData = overview.data;
  const routeClasses = overviewData?.route_classes ?? [];
  const totalRequests = routeClasses.reduce((sum, row) => sum + row.requests, 0);
  const totalFailures = routeClasses.reduce((sum, row) => sum + row.failures, 0);
  const totalBytes = routeClasses.reduce((sum, row) => sum + row.bytes, 0);
  const totalFailureRate = totalRequests > 0 ? totalFailures / totalRequests : 0;

  function reloadAll() {
    void overview.reload();
    void breakdown.reload();
    void failures.reload();
    void active.reload();
    void traffic.reload();
  }

  function applyFilters(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setFilters({
      from: draft.from.trim(),
      to: draft.to.trim(),
      routeClass: draft.routeClass.trim(),
    });
  }

  function resetFilters() {
    const next = defaultFilters();
    setDraft(next);
    setFilters(next);
  }

  return (
    <div className="grid min-w-0 gap-4">
      <PageHeader title="更新分析" description="查看更新服务的请求量、失败率、延迟与每日出口概况。">
        <Button variant="outline" size="sm" disabled={refreshing} onClick={reloadAll}>
          <RefreshCw className={refreshing ? "animate-spin" : undefined} />
          刷新
        </Button>
      </PageHeader>

      {traffic.error ? (
        <AdminError
          message={`访问趋势加载失败：${traffic.error}`}
          onRetry={() => void traffic.reload()}
        />
      ) : traffic.data ? (
        <TrafficChart points={traffic.data.points} />
      ) : (
        <Skeleton className="h-[410px] w-full rounded-2xl" />
      )}

      <Card>
        <CardHeader>
          <CardTitle>筛选条件</CardTitle>
          <CardDescription>日期按 UTC 自然日解释；默认展示最近 7 天。</CardDescription>
        </CardHeader>
        <CardContent>
          <form
            className="grid gap-3 sm:grid-cols-2 xl:grid-cols-[1fr_1fr_1fr_auto_auto] xl:items-end"
            onSubmit={applyFilters}
          >
            <div className="grid gap-2">
              <Label htmlFor="analytics-from">起始日期（UTC）</Label>
              <Input
                id="analytics-from"
                type="date"
                value={draft.from}
                onChange={(event) => setDraft({ ...draft, from: event.target.value })}
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="analytics-to">结束日期（UTC）</Label>
              <Input
                id="analytics-to"
                type="date"
                value={draft.to}
                onChange={(event) => setDraft({ ...draft, to: event.target.value })}
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="analytics-route-class">路由类别（可选）</Label>
              <Input
                id="analytics-route-class"
                list="analytics-route-classes"
                placeholder="例如 update_check"
                value={draft.routeClass}
                onChange={(event) => setDraft({ ...draft, routeClass: event.target.value })}
              />
              <datalist id="analytics-route-classes">
                {Object.keys(routeClassLabels).map((value) => (
                  <option key={value} value={value} />
                ))}
              </datalist>
            </div>
            <Button type="submit">应用筛选</Button>
            <Button type="button" variant="outline" onClick={resetFilters}>
              重置
            </Button>
          </form>
        </CardContent>
      </Card>

      <section className="grid min-w-0 gap-3">
        <div className="flex flex-wrap items-baseline justify-between gap-2">
          <h2 className="text-base font-semibold">流量总览</h2>
          {overviewData && (
            <span className="text-xs text-muted-foreground">
              统计窗口：{formatUtcTimestamp(overviewData.from)} —{" "}
              {formatUtcTimestamp(overviewData.to)}（结束时间为开区间）
            </span>
          )}
        </div>

        {overviewError ? (
          <AdminError message={overviewError} onRetry={() => void overview.reload()} />
        ) : overview.loading ? (
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            {[0, 1, 2, 3].map((item) => (
              <Card key={item}>
                <CardContent className="grid gap-2 py-5">
                  <Skeleton className="h-4 w-20" />
                  <Skeleton className="h-7 w-28" />
                  <Skeleton className="h-3 w-32" />
                </CardContent>
              </Card>
            ))}
          </div>
        ) : !overviewData ? (
          <AdminEmpty label="暂无更新分析数据。" hint="请调整时间范围或稍后重试。" />
        ) : (
          <>
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
              <StatCard
                label="总请求数"
                value={formatCount(totalRequests)}
                detail={`覆盖 ${routeClasses.length} 个路由类别`}
                icon={Activity}
                tone="blue"
              />
              <StatCard
                label="失败请求"
                value={formatCount(totalFailures)}
                detail={`整体失败率 ${formatPercent(totalFailureRate)}`}
                icon={ShieldCheck}
                tone={totalFailures > 0 ? "gold" : "green"}
              />
              <StatCard
                label="整体失败率"
                value={formatPercent(totalFailureRate)}
                detail="失败请求数 / 总请求数"
                icon={Clock3}
                tone="default"
              />
              <StatCard
                label="响应流量"
                value={formatBytes(totalBytes)}
                detail="各路由类别累计响应字节"
                icon={ArrowDownToLine}
                tone="default"
              />
            </div>

            <Card className="overflow-hidden">
              <CardHeader>
                <CardTitle>路由类别明细</CardTitle>
                <CardDescription>
                  请求数、失败率、响应字节与延迟分位数按路由类别汇总。
                </CardDescription>
              </CardHeader>
              {routeClasses.length === 0 ? (
                <AdminEmpty
                  label="当前范围内没有流量记录。"
                  hint="尝试扩大日期范围或清除路由类别筛选。"
                />
              ) : (
                <div className="overflow-x-auto">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>路由类别</TableHead>
                        <TableHead className="text-right">请求数</TableHead>
                        <TableHead className="text-right">失败数</TableHead>
                        <TableHead className="text-right">失败率</TableHead>
                        <TableHead className="text-right">响应字节</TableHead>
                        <TableHead className="text-right">P50</TableHead>
                        <TableHead className="text-right">P95</TableHead>
                        <TableHead className="text-right">不一致请求</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {routeClasses.map((row) => {
                        const inconsistent =
                          row.inconsistent_requests ??
                          (row.route_class === "update_check"
                            ? overviewData.checks?.inconsistent_requests
                            : undefined);
                        return (
                          <TableRow key={row.route_class}>
                            <TableCell>
                              <div className="font-medium">{routeClassLabel(row.route_class)}</div>
                              <div className="font-mono text-xs text-muted-foreground">
                                {row.route_class}
                              </div>
                            </TableCell>
                            <TableCell className="text-right tabular-nums">
                              {formatCount(row.requests)}
                            </TableCell>
                            <TableCell className="text-right tabular-nums">
                              {formatCount(row.failures)}
                            </TableCell>
                            <TableCell className="text-right">
                              <ToneBadge tone={failureRateTone(row.failure_rate)}>
                                {formatPercent(row.failure_rate)}
                              </ToneBadge>
                            </TableCell>
                            <TableCell className="text-right tabular-nums">
                              {formatBytes(row.bytes)}
                            </TableCell>
                            <TableCell className="text-right tabular-nums">
                              {formatDuration(row.p50_ms)}
                            </TableCell>
                            <TableCell className="text-right tabular-nums">
                              {formatDuration(row.p95_ms)}
                            </TableCell>
                            <TableCell className="text-right tabular-nums">
                              {inconsistent === undefined ? "—" : formatCount(inconsistent)}
                            </TableCell>
                          </TableRow>
                        );
                      })}
                    </TableBody>
                  </Table>
                </div>
              )}
            </Card>

            {overviewData.checks && (
              <Card>
                <CardHeader>
                  <CardTitle>更新检查概况</CardTitle>
                  <CardDescription>更新检查路由的请求、独立出口估算与一致性摘要。</CardDescription>
                </CardHeader>
                <CardContent className="grid gap-4 sm:grid-cols-3">
                  <div>
                    <p className="text-sm text-muted-foreground">更新检查请求数</p>
                    <p className="mt-1 text-2xl font-semibold tabular-nums">
                      {formatCount(overviewData.checks.total)}
                    </p>
                  </div>
                  <div>
                    <p className="text-sm text-muted-foreground">日均独立出口 IP</p>
                    <p className="mt-1 text-2xl font-semibold tabular-nums">
                      {formatAverage(overviewData.checks.distinct_egress_ips_daily_avg)}
                    </p>
                    <p className="mt-1 text-xs text-muted-foreground">
                      仅统计有出口哈希的 UTC 日，估算网络出口点而非用户数。
                    </p>
                  </div>
                  <div>
                    <p className="text-sm text-muted-foreground">不一致请求</p>
                    <p className="mt-1 text-2xl font-semibold tabular-nums">
                      {formatCount(overviewData.checks.inconsistent_requests)}
                    </p>
                  </div>
                </CardContent>
              </Card>
            )}
          </>
        )}
      </section>

      <Card className="min-w-0">
        <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="grid gap-1.5">
            <CardTitle>客户端维度分布</CardTitle>
            <CardDescription>
              按所选维度聚合请求量；最多展示前 50 项，其余合并为 other。
            </CardDescription>
          </div>
          <div className="flex items-center gap-2">
            <Label htmlFor="analytics-dimension" className="text-xs text-muted-foreground">
              维度
            </Label>
            <Select
              value={dimension}
              onValueChange={(value) => {
                if (isAnalyticsDimension(value)) setDimension(value);
              }}
            >
              <SelectTrigger id="analytics-dimension" className="w-44">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {ANALYTICS_DIMENSIONS.map((item) => (
                  <SelectItem key={item} value={item}>
                    {dimensionLabels[item]}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </CardHeader>
        <CardContent>
          {breakdownError ? (
            <AdminError message={breakdownError} onRetry={() => void breakdown.reload()} />
          ) : breakdown.loading ? (
            <div className="grid gap-5">
              {[0, 1, 2, 3, 4].map((item) => (
                <div key={item} className="grid gap-2">
                  <div className="flex items-center justify-between gap-3">
                    <Skeleton className="h-4 w-32" />
                    <Skeleton className="h-4 w-24" />
                  </div>
                  <Skeleton className="h-1.5 w-full" />
                </div>
              ))}
            </div>
          ) : !breakdown.data || breakdown.data.items.length === 0 ? (
            <AdminEmpty label="当前维度没有数据。" hint="尝试调整时间范围或路由类别筛选。" />
          ) : (
            <div className="grid gap-4">
              {breakdown.data.items.map((item) => {
                const share = Number.isFinite(item.share)
                  ? Math.min(1, Math.max(0, item.share))
                  : 0;
                return (
                  <div key={item.value === "" ? "__empty" : item.value} className="grid gap-1.5">
                    <div className="flex items-baseline justify-between gap-3 text-sm">
                      <span
                        className="min-w-0 truncate font-medium"
                        title={item.value === "" ? "未知" : item.value}
                      >
                        {dimensionValueLabel(dimension, item.value)}
                      </span>
                      <span className="shrink-0 tabular-nums text-muted-foreground">
                        {formatCount(item.requests)} · {formatPercent(item.share)}
                      </span>
                    </div>
                    <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                      <div
                        className="h-full rounded-full bg-primary"
                        style={{ width: `${(share * 100).toFixed(2)}%` }}
                      />
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </CardContent>
      </Card>

      <Card className="overflow-hidden">
        <CardHeader>
          <CardTitle>失败请求分布</CardTitle>
          <CardDescription>按路由类别与错误码汇总失败次数。</CardDescription>
        </CardHeader>
        {failuresError ? (
          <CardContent>
            <AdminError message={failuresError} onRetry={() => void failures.reload()} />
          </CardContent>
        ) : failures.loading ? (
          <div className="p-4">
            <TableSkeleton rows={4} />
          </div>
        ) : !failures.data || failures.data.items.length === 0 ? (
          <AdminEmpty label="当前范围没有失败请求。" />
        ) : (
          <div className="overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>路由类别</TableHead>
                  <TableHead>错误码</TableHead>
                  <TableHead className="text-right">次数</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {failures.data.items.map((item) => (
                  <TableRow key={`${item.route_class}:${item.code}`}>
                    <TableCell>
                      <div className="font-medium">{routeClassLabel(item.route_class)}</div>
                      <div className="font-mono text-xs text-muted-foreground">
                        {item.route_class}
                      </div>
                    </TableCell>
                    <TableCell>
                      <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">
                        {item.code || "—"}
                      </code>
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      {formatCount(item.count)}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </Card>

      <Card className="overflow-hidden">
        <CardHeader>
          <CardTitle>每日活跃概况</CardTitle>
          <CardDescription>按 UTC 日统计独立出口 IP 估算值与各类请求数量。</CardDescription>
        </CardHeader>
        {activeError ? (
          <CardContent>
            <AdminError message={activeError} onRetry={() => void active.reload()} />
          </CardContent>
        ) : active.loading ? (
          <div className="p-4">
            <TableSkeleton rows={5} />
          </div>
        ) : !active.data || active.data.days.length === 0 ? (
          <AdminEmpty label="当前范围没有每日统计数据。" />
        ) : (
          <>
            <div className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>日期（UTC）</TableHead>
                    <TableHead className="text-right">独立出口 IP</TableHead>
                    <TableHead className="text-right">更新检查请求</TableHead>
                    <TableHead className="text-right">下载请求</TableHead>
                    <TableHead className="text-right">安全请求</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {active.data.days.map((day) => (
                    <TableRow key={day.date}>
                      <TableCell className="font-mono text-xs">{day.date}</TableCell>
                      <TableCell className="text-right tabular-nums">
                        {formatCount(day.distinct_egress_ips)}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {formatCount(day.check_requests)}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {formatCount(day.download_requests)}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {formatCount(day.security_requests)}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
            <div className="border-t px-4 py-3 text-xs leading-relaxed text-muted-foreground">
              <span className="font-medium text-foreground/80">说明：</span>
              {active.data.notes ??
                "独立出口 IP 按 UTC 日基于保留的每日出口哈希（每日轮换 HMAC 盐）统计，估算网络出口点而非用户数；无事件的日期展示为零。"}
            </div>
          </>
        )}
      </Card>
    </div>
  );
}
