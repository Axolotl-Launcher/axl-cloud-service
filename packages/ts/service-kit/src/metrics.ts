// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

/** Content type for Prometheus text exposition format 0.0.4. */
export const METRICS_CONTENT_TYPE = "text/plain; version=0.0.4; charset=utf-8";

/** One HTTP request observation recorded into the registry. */
export interface HttpMetricObservation {
  service: string;
  method: string;
  /** Registered route pattern (e.g. `/items/:id`), or `unmatched` for unknown paths. */
  route: string;
  status: number | string;
  durationMs: number;
}

/** In-memory Prometheus metrics registry for HTTP request counters and durations. */
export interface MetricsRegistry {
  observe(observation: HttpMetricObservation): void;
  render(): string;
  reset(): void;
  readonly size: number;
}

interface MetricEntry {
  service: string;
  method: string;
  route: string;
  status: string;
  count: number;
  durationMs: number;
}

function normalizeMethod(method: string): string {
  const upper = method.toUpperCase();
  return /^[A-Z]{1,10}$/.test(upper) ? upper : "OTHER";
}

function normalizeRoute(route: string): string {
  if (route === "" || !route.startsWith("/")) return "unmatched";
  return route.length > 200 ? route.slice(0, 200) : route;
}

function normalizeStatus(status: number | string): string {
  if (typeof status === "number") {
    return Number.isFinite(status) ? String(Math.trunc(status)) : "0";
  }
  const trimmed = status.trim();
  return /^\d{1,3}$/.test(trimmed) ? trimmed : "0";
}

function escapeLabelValue(value: string): string {
  return value.replace(/\\/g, "\\\\").replace(/\r/g, "").replace(/\n/g, "\\n").replace(/"/g, '\\"');
}

function formatDurationSeconds(durationMs: number): string {
  const seconds = durationMs / 1000;
  if (!Number.isFinite(seconds) || seconds <= 0) return "0";
  return seconds.toFixed(6).replace(/0+$/, "").replace(/\.$/, "");
}

function labelString(entry: MetricEntry, service: string): string {
  return `service="${escapeLabelValue(service)}",method="${entry.method}",route="${escapeLabelValue(entry.route)}",status="${entry.status}"`;
}

/**
 * Creates an in-memory metrics registry exposing:
 * - `axl_http_requests_total{service,method,route,status}` (counter)
 * - `axl_http_request_duration_seconds_sum{service,method,route,status}` (counter)
 * - `axl_http_request_duration_seconds_count{service,method,route,status}` (counter)
 */
export function createMetricsRegistry(): MetricsRegistry {
  const entries = new Map<string, MetricEntry>();

  return {
    observe(observation: HttpMetricObservation): void {
      const service = observation.service;
      const method = normalizeMethod(observation.method);
      const route = normalizeRoute(observation.route);
      const status = normalizeStatus(observation.status);
      const key = `${service}\u0000${method}\u0000${route}\u0000${status}`;
      const durationMs =
        Number.isFinite(observation.durationMs) && observation.durationMs > 0
          ? observation.durationMs
          : 0;
      const existing = entries.get(key);
      if (existing !== undefined) {
        existing.count += 1;
        existing.durationMs += durationMs;
        return;
      }
      entries.set(key, { service, method, route, status, count: 1, durationMs });
    },

    render(): string {
      const sorted = [...entries.entries()].sort(([left], [right]) =>
        left < right ? -1 : left > right ? 1 : 0,
      );
      const lines: string[] = [
        "# HELP axl_http_requests_total Total number of HTTP requests handled.",
        "# TYPE axl_http_requests_total counter",
      ];
      for (const [, entry] of sorted) {
        lines.push(`axl_http_requests_total{${labelString(entry, entry.service)}} ${entry.count}`);
      }
      lines.push(
        "# HELP axl_http_request_duration_seconds_sum Total duration of HTTP requests in seconds.",
        "# TYPE axl_http_request_duration_seconds_sum counter",
      );
      for (const [, entry] of sorted) {
        lines.push(
          `axl_http_request_duration_seconds_sum{${labelString(entry, entry.service)}} ${formatDurationSeconds(entry.durationMs)}`,
        );
      }
      lines.push(
        "# HELP axl_http_request_duration_seconds_count Total number of observed HTTP request durations.",
        "# TYPE axl_http_request_duration_seconds_count counter",
      );
      for (const [, entry] of sorted) {
        lines.push(
          `axl_http_request_duration_seconds_count{${labelString(entry, entry.service)}} ${entry.count}`,
        );
      }
      return `${lines.join("\n")}\n`;
    },

    reset(): void {
      entries.clear();
    },

    get size(): number {
      return entries.size;
    },
  };
}
