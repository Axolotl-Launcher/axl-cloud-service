// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

"use client";

import { useState } from "react";
import { ChevronLeft, ChevronRight, ZoomIn, ZoomOut } from "lucide-react";
import { Brush, ComposedChart } from "recharts";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Area,
  AreaChart,
  CartesianGrid,
  ChartContainer,
  ChartTooltip,
  ChartTooltipContent,
  Line,
  XAxis,
  YAxis,
  type ChartConfig,
} from "@/components/ui/chart";
import {
  TRAFFIC_INTERVAL_MINUTES,
  TRAFFIC_POINTS_PER_HOUR,
  type AnalyticsTraffic,
} from "@/lib/updates/analytics";

const series = {
  distinct_egress_ips: { label: "独立出口 IP", color: "var(--chart-1)" },
  requests: { label: "请求数", color: "var(--chart-2)" },
} satisfies ChartConfig;

const presets = [
  { hours: 1, label: "1 小时" },
  { hours: 6, label: "6 小时" },
  { hours: 24, label: "24 小时" },
  { hours: 7 * 24, label: "7 天" },
  { hours: 14 * 24, label: "14 天" },
];

// Align labels to clock boundaries without combining any data points.
function axisTicks(points: AnalyticsTraffic["points"], start: number, count: number) {
  const step = [1, 2, 3, 6, 12, 24, 36, 72, 144].find((n) => n * 14 >= count) ?? 288;
  const first = Date.parse(points[start].start) / (TRAFFIC_INTERVAL_MINUTES * 60_000);
  const ticks = [];
  for (let offset = (step - (first % step)) % step; offset < count; offset += step) {
    ticks.push(points[start + offset].start);
  }
  return ticks;
}

function timeRange(first: string, last: string) {
  const end = new Date(Date.parse(last) + TRAFFIC_INTERVAL_MINUTES * 60_000).toISOString();
  const startLabel = first.slice(5, 16).replace("T", " ");
  const endLabel = end
    .slice(first.slice(0, 10) === end.slice(0, 10) ? 11 : 5, 16)
    .replace("T", " ");
  return startLabel + " – " + endLabel + " UTC";
}

export function TrafficChart({ points }: AnalyticsTraffic) {
  const latest = points.length - 1;
  const [range, setRange] = useState({
    startIndex: points.length - 24 * TRAFFIC_POINTS_PER_HOUR,
    endIndex: latest,
  });
  const { startIndex, endIndex } = range;
  const count = endIndex - startIndex + 1;
  const [hidden, setHidden] = useState<string | null>(null);

  function pan(direction: -1 | 1) {
    const start = Math.max(0, Math.min(points.length - count, startIndex + direction * count));
    setRange({ startIndex: start, endIndex: start + count - 1 });
  }

  function zoom(factor: number) {
    const size = Math.min(points.length, Math.max(1, Math.ceil(count * factor)));
    const centered = Math.round(startIndex + (count - size) / 2);
    const start =
      endIndex === latest
        ? points.length - size
        : Math.max(0, Math.min(points.length - size, centered));
    setRange({ startIndex: start, endIndex: start + size - 1 });
  }

  return (
    <Card className="min-w-0">
      <CardHeader className="flex flex-wrap items-center justify-between gap-3">
        <div className="grid gap-1">
          <CardTitle>访问趋势</CardTitle>
          <CardDescription>全部路由 · 每 5 分钟统计请求数并对 IP 去重</CardDescription>
        </div>
        <div
          role="group"
          aria-label="最近时间范围"
          className="flex flex-wrap items-center gap-0.5 rounded-xl bg-muted p-1"
        >
          {presets.map(({ hours, label }) => {
            const size = hours * TRAFFIC_POINTS_PER_HOUR;
            return (
              <Button
                key={hours}
                variant="ghost"
                size="sm"
                className="rounded-lg px-2 text-xs text-muted-foreground aria-pressed:bg-card aria-pressed:text-foreground aria-pressed:shadow-sm sm:px-3"
                aria-pressed={endIndex === latest && count === size}
                onClick={() => setRange({ startIndex: points.length - size, endIndex: latest })}
              >
                {label}
              </Button>
            );
          })}
        </div>
      </CardHeader>
      <CardContent>
        <div className="mb-3 flex flex-wrap items-center justify-between gap-x-2 gap-y-2 sm:gap-x-4">
          <div className="flex items-center gap-2 sm:gap-4">
            {Object.entries(series).map(([key, { label, color }]) => (
              <button
                key={key}
                type="button"
                className="inline-flex cursor-pointer items-center gap-1.5 rounded-sm py-1 text-xs aria-[pressed=false]:text-muted-foreground aria-[pressed=false]:line-through"
                aria-pressed={hidden !== key}
                onClick={() => setHidden(hidden === key ? null : key)}
              >
                <span className="h-0.5 w-4 rounded-full" style={{ backgroundColor: color }} />
                {label}
              </button>
            ))}
          </div>
          <span className="text-xs tabular-nums text-muted-foreground max-sm:order-1 max-sm:w-full sm:ml-auto">
            {timeRange(points[startIndex].start, points[endIndex].start)}
          </span>
          <div className="flex items-center gap-1">
            <Button
              variant="outline"
              size="icon-sm"
              aria-label="上一时段"
              disabled={startIndex === 0}
              onClick={() => pan(-1)}
            >
              <ChevronLeft />
            </Button>
            <Button
              variant="outline"
              size="icon-sm"
              aria-label="放大时间轴"
              disabled={count === 1}
              onClick={() => zoom(0.5)}
            >
              <ZoomIn />
            </Button>
            <Button
              variant="outline"
              size="icon-sm"
              aria-label="缩小时间轴"
              disabled={count === points.length}
              onClick={() => zoom(2)}
            >
              <ZoomOut />
            </Button>
            <Button
              variant="outline"
              size="icon-sm"
              aria-label="下一时段"
              disabled={endIndex === latest}
              onClick={() => pan(1)}
            >
              <ChevronRight />
            </Button>
          </div>
        </div>
        <ChartContainer
          config={series}
          className="aspect-auto h-72 w-full sm:h-80 [&_.recharts-brush]:touch-none [&_.recharts-brush-traveller:focus-visible]:outline-2 [&_.recharts-brush-traveller:focus-visible]:outline-ring"
        >
          <ComposedChart
            accessibilityLayer
            data={points}
            margin={{ top: 8, left: 0, right: 8, bottom: 0 }}
          >
            <CartesianGrid vertical={false} strokeDasharray="3 4" />
            <XAxis
              dataKey="start"
              tickLine={false}
              axisLine={false}
              ticks={axisTicks(points, startIndex, count)}
              interval="equidistantPreserveStart"
              minTickGap={32}
              tickMargin={9}
              height={42}
              tickFormatter={(start: string) =>
                count > 7 * 24 * TRAFFIC_POINTS_PER_HOUR
                  ? start.slice(5, 10)
                  : count > 24 * TRAFFIC_POINTS_PER_HOUR
                    ? start.slice(5, 16).replace("T", " ")
                    : start.slice(11, 16)
              }
            />
            <YAxis
              width="auto"
              tickLine={false}
              axisLine={false}
              allowDecimals={false}
              tickMargin={8}
            />
            <ChartTooltip
              isAnimationActive={false}
              content={
                <ChartTooltipContent
                  className="min-w-44 [&_.shrink-0]:bg-(--color-bg)"
                  labelFormatter={(start: string) => timeRange(start, start)}
                />
              }
            />
            {Object.entries(series).map(([key, { color }]) => (
              <Line
                key={key}
                dataKey={key}
                hide={hidden === key}
                type="linear"
                stroke={color}
                strokeWidth={1.75}
                dot={count === 1}
                activeDot={{ r: 4 }}
                isAnimationActive={false}
              />
            ))}
            <Brush
              dataKey="start"
              {...range}
              onChange={setRange}
              height={38}
              travellerWidth={10}
              stroke="var(--chart-1)"
              fill="var(--muted)"
              ariaLabel="拖动调整时间范围"
              tickFormatter={() => ""}
            >
              <AreaChart>
                <Area
                  dataKey={hidden === "requests" ? "distinct_egress_ips" : "requests"}
                  stroke="var(--muted-foreground)"
                  strokeOpacity={0.55}
                  fill="var(--muted-foreground)"
                  fillOpacity={0.15}
                  isAnimationActive={false}
                />
              </AreaChart>
            </Brush>
          </ComposedChart>
        </ChartContainer>
        <p className="mt-2 text-xs text-muted-foreground">
          拖动时间轴两端缩放，拖动选区平移。仅显示最近 14 天已结束的时段。
        </p>
      </CardContent>
    </Card>
  );
}
