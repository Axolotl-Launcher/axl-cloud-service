// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { z } from "zod";
import { authFailure, getAdminSession } from "@/lib/auth/access";

const prometheusResponse = z.object({
  status: z.literal("success"),
  data: z.object({
    activeTargets: z.array(
      z.object({
        labels: z.object({ job: z.string() }),
        health: z.enum(["up", "down", "unknown"]),
      }),
    ),
  }),
});

const headers = { "cache-control": "no-store" };

export async function GET(request: Request) {
  try {
    await getAdminSession(request.headers);
  } catch (error) {
    return authFailure(error);
  }

  const origin = process.env.PROMETHEUS_ORIGIN?.trim();
  if (!origin) {
    return Response.json(
      { error: { code: "metrics_unconfigured", message: "Prometheus 尚未配置。" } },
      { status: 503, headers },
    );
  }

  try {
    const url = new URL("/api/v1/targets?state=active", origin);
    const response = await fetch(url, {
      cache: "no-store",
      redirect: "error",
      signal: AbortSignal.timeout(5_000),
    });
    if (!response.ok) throw new Error("Prometheus targets unavailable");
    const { data } = prometheusResponse.parse(await response.json());
    const targets = data.activeTargets.map(({ labels, health }) => ({ job: labels.job, health }));
    return Response.json({ targets }, { headers });
  } catch {
    return Response.json(
      { error: { code: "metrics_unavailable", message: "暂时无法读取 Prometheus 采集状态。" } },
      { status: 503, headers },
    );
  }
}
