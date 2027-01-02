// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later
// Generated from spec/analytics.v1.yaml by scripts/generate.ts. Do not edit.
export interface paths {
    "/v1/admin/analytics/overview": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Get an overview of traffic and failures
         * @description Returns request, failure and latency aggregates per route class for the requested window, plus update-check distinct egress estimates when available. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `analytics` role.
         */
        get: operations["getAnalyticsOverview"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/analytics/breakdown": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Break down requests by a client dimension
         * @description Returns request counts and shares grouped by one client dimension for the requested window. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `analytics` role.
         */
        get: operations["getAnalyticsBreakdown"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/analytics/failures": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List failure counts by route class and code
         * @description Returns failure counts grouped by route class and error code for the requested window. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `analytics` role.
         */
        get: operations["getAnalyticsFailures"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/analytics/active": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Get daily active egress and request estimates
         * @description Returns daily distinct egress estimates (deduplicated with a daily rotating HMAC salt) together with update-check, download and security request counts. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `analytics` role.
         */
        get: operations["getAnalyticsActive"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/analytics/traffic": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Get five-minute request and distinct egress IP counts
         * @description Returns the last 14 days of completed five-minute intervals across all route classes in UTC order, including zeroes for empty intervals. Requires the same analytics role or admin token as daily reports.
         */
        get: operations["getAnalyticsTraffic"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/analytics/requests": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List audited raw analytics request rows
         * @description Returns retained raw request events ordered newest first with opaque cursor pagination. Each successful query is recorded in the raw access audit log with the actor from `X-Axl-Operator`, request id and query parameters. Raw rows include client IP and user-agent fields and are limited to the configured retention window. Requires the dedicated raw analytics bearer token (`ANALYTICS_RAW_TOKEN`) or an OIDC access token carrying the `analytics.raw` role; the aggregate `ADMIN_TOKEN` is rejected.
         */
        get: operations["getAnalyticsRawRequests"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
}
export type webhooks = Record<string, never>;
export interface components {
    schemas: {
        /** @description Machine-readable error detail shared by every service. */
        ErrorDetail: {
            /** @description Stable machine-readable error code (for example `not_found`, `revision_conflict` or `invalid_client_context`). */
            code: string;
            /** @description Human-readable explanation suitable for logs. */
            message: string;
            /** @description Correlation identifier; equals the `X-Request-ID` response header. */
            request_id: string;
        };
        /** @description Shared error envelope returned by every service. */
        ErrorEnvelope: {
            error: components["schemas"]["ErrorDetail"];
        };
        /**
         * @description Client dimension used to break down requests.
         * @enum {string}
         */
        AnalyticsDimension: "client_version" | "channel" | "platform" | "arch" | "package_kind" | "source" | "user_agent_class";
        /** @description Aggregated traffic metrics for one route class. */
        AnalyticsRouteClassSummary: {
            /**
             * @description Route class identifier, for example `update_check`.
             * @example update_check
             */
            route_class: string;
            /**
             * Format: int64
             * @description Total requests in the window.
             */
            requests: number;
            /**
             * Format: int64
             * @description Requests that ended with a client or server error.
             */
            failures: number;
            /** @description Fraction of requests that failed, between 0 and 1. */
            failure_rate: number;
            /** @description Median response latency in milliseconds, when available. */
            p50_ms?: number;
            /** @description 95th percentile response latency in milliseconds, when available. */
            p95_ms?: number;
            /**
             * Format: int64
             * @description Total response bytes served.
             */
            bytes: number;
        };
        /** @description Update-check egress and consistency summary. */
        AnalyticsChecksSummary: {
            /**
             * Format: int64
             * @description Total update-check requests in the window.
             */
            total: number;
            /** @description Average number of distinct egress IPs per day, deduplicated with a daily rotating HMAC salt. */
            distinct_egress_ips_daily_avg: number;
            /**
             * Format: int64
             * @description Requests whose client context was internally inconsistent.
             */
            inconsistent_requests: number;
        };
        AnalyticsOverview: {
            /**
             * Format: date-time
             * @description Inclusive start of the reported window.
             */
            from: string;
            /**
             * Format: date-time
             * @description Exclusive end of the reported window.
             */
            to: string;
            route_classes: components["schemas"]["AnalyticsRouteClassSummary"][];
            checks?: components["schemas"]["AnalyticsChecksSummary"];
        };
        /** @description Request count and share for one dimension value. */
        AnalyticsBreakdownItem: {
            /**
             * @description Dimension value, for example `1.9.4` or `windows`.
             * @example 1.9.4
             */
            value: string;
            /**
             * Format: int64
             * @description Requests matching this dimension value.
             */
            requests: number;
            /** @description Fraction of total requests matching this dimension value, between 0 and 1. */
            share: number;
        };
        AnalyticsBreakdown: {
            dimension: components["schemas"]["AnalyticsDimension"];
            items: components["schemas"]["AnalyticsBreakdownItem"][];
        };
        /** @description Failure count for one route class and error code. */
        AnalyticsFailureItem: {
            /**
             * @description Route class identifier.
             * @example update_check
             */
            route_class: string;
            /**
             * @description Stable error code returned to the client.
             * @example invalid_client_context
             */
            code: string;
            /**
             * Format: int64
             * @description Number of failures with this code.
             */
            count: number;
        };
        AnalyticsFailures: {
            items: components["schemas"]["AnalyticsFailureItem"][];
        };
        /** @description Daily activity estimates for one UTC day. */
        AnalyticsActiveDay: {
            /**
             * Format: date
             * @description UTC day in `YYYY-MM-DD` format.
             * @example 2026-12-30
             */
            date: string;
            /**
             * Format: int64
             * @description Distinct egress IPs seen on the day, deduplicated with the daily rotating HMAC salt.
             */
            distinct_egress_ips: number;
            /**
             * Format: int64
             * @description Update-check requests on the day.
             */
            check_requests: number;
            /**
             * Format: int64
             * @description Download and resolve requests on the day.
             */
            download_requests: number;
            /**
             * Format: int64
             * @description Security feed requests on the day.
             */
            security_requests: number;
        };
        AnalyticsActive: {
            days: components["schemas"]["AnalyticsActiveDay"][];
            /** @description Methodology notes and caveats for interpreting the estimates. */
            notes: string;
        };
        AnalyticsTrafficPoint: {
            /**
             * Format: date-time
             * @description Inclusive UTC start of the five-minute interval.
             */
            start: string;
            /**
             * Format: int64
             * @description Unique non-empty daily IP hashes within this interval.
             */
            distinct_egress_ips: number;
            /**
             * Format: int64
             * @description All requests, including requests without an IP hash.
             */
            requests: number;
        };
        AnalyticsTraffic: {
            points: components["schemas"]["AnalyticsTrafficPoint"][];
        };
        /** @description Retained raw request event. Includes raw client IP and user-agent fields; access is restricted and audited. */
        AnalyticsRawEvent: {
            /**
             * Format: int64
             * @description Raw event row identifier.
             */
            id: number;
            /**
             * Format: date-time
             * @description Time the request occurred in UTC.
             */
            occurred_at: string;
            /** @description Service that served the request. */
            service: string;
            /**
             * @description Route class identifier, for example `update_check`.
             * @example update_check
             */
            route_class: string;
            /**
             * @description Request outcome, for example `ok` or `error`.
             * @example ok
             */
            outcome: string;
            /** @description HTTP status code; null when the event was not an HTTP response. */
            status: number | null;
            /** @description Observed latency in milliseconds; null when unavailable. */
            latency_ms: number | null;
            /**
             * Format: int64
             * @description Response bytes served.
             */
            bytes: number;
            /** @description Client source classification. */
            source: string;
            /** @description Launcher version reported by the client. */
            launcher_version: string;
            /** @description Release channel reported by the client. */
            channel: string;
            /** @description Operating system reported by the client. */
            platform: string;
            /** @description CPU architecture reported by the client. */
            arch: string;
            /** @description Package kind reported by the client. */
            package_kind: string;
            /** @description Whether the request was a priority update check. */
            priority: boolean;
            /** @description Raw user-agent header captured for the event. */
            user_agent: string;
            /** @description Raw client IP address captured for the event. */
            client_ip: string;
            /** @description Derived user-agent classification. */
            user_agent_class: string;
            /** @description Daily rotating HMAC hash of the client IP. */
            ip_hash_daily: string;
            /** @description Hash of the anonymous install identifier; the raw identifier is never stored. */
            install_id_hash: string;
            /** @description Whether the reported client context was internally inconsistent. */
            inconsistent: boolean;
            /** @description Reasons the client context was flagged inconsistent. */
            inconsistency_reasons: string[];
            /** @description Request correlation identifier. */
            request_id: string;
            /** @description Upstream service or handler that produced the response. */
            upstream: string;
            /** @description Stable error code when the request failed. */
            error_code: string;
            /**
             * Format: date-time
             * @description Time the event was ingested.
             */
            ingested_at: string;
        };
        /** @description Cursor-paginated page of raw request events with an audit notice. */
        AnalyticsRawRequests: {
            /** @description Raw request events ordered newest first. */
            items: components["schemas"]["AnalyticsRawEvent"][];
            /** @description Opaque cursor for the next page; null when there are no more results. */
            next_cursor: string | null;
            /** @description Notice stating that raw access is audited and limited to the retention window. */
            notes: string;
        };
    };
    responses: never;
    parameters: never;
    requestBodies: never;
    headers: {
        /** @description Correlation identifier echoed from the request or generated by the gateway. */
        RequestId: string;
        /** @description Seconds the client should wait before retrying. */
        RetryAfter: number;
        /** @description Suggested number of seconds to wait before retrying. */
        RetryAfterOptional: number;
    };
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    getAnalyticsOverview: {
        parameters: {
            query?: {
                /** @description Inclusive start day of the reporting window. Accepts an RFC3339 timestamp or a `YYYY-MM-DD` date; defaults to six days before the current UTC day. */
                from?: string;
                /** @description Inclusive end day of the reporting window. Accepts an RFC3339 timestamp or a `YYYY-MM-DD` date; defaults to the current UTC day. */
                to?: string;
                /** @description Optional route class filter, for example `update_check`. */
                route_class?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Aggregated overview for the reporting window. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AnalyticsOverview"];
                };
            };
            /** @description The reporting window or filters are malformed. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Missing or invalid admin bearer token. */
            401: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The authenticated principal lacks the `analytics` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Rate limit exceeded. */
            429: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfter"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The analytics service is temporarily unavailable. */
            503: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfterOptional"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
        };
    };
    getAnalyticsBreakdown: {
        parameters: {
            query: {
                /** @description Dimension used to group requests. */
                dimension: components["schemas"]["AnalyticsDimension"];
                /** @description Inclusive start day of the reporting window. Accepts an RFC3339 timestamp or a `YYYY-MM-DD` date; defaults to six days before the current UTC day. */
                from?: string;
                /** @description Inclusive end day of the reporting window. Accepts an RFC3339 timestamp or a `YYYY-MM-DD` date; defaults to the current UTC day. */
                to?: string;
                /** @description Optional route class filter, for example `download_resolve`. */
                route_class?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Request breakdown by the requested dimension. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AnalyticsBreakdown"];
                };
            };
            /** @description The reporting window, dimension or filters are malformed. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Missing or invalid admin bearer token. */
            401: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The authenticated principal lacks the `analytics` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Rate limit exceeded. */
            429: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfter"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The analytics service is temporarily unavailable. */
            503: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfterOptional"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
        };
    };
    getAnalyticsFailures: {
        parameters: {
            query?: {
                /** @description Inclusive start day of the reporting window. Accepts an RFC3339 timestamp or a `YYYY-MM-DD` date; defaults to six days before the current UTC day. */
                from?: string;
                /** @description Inclusive end day of the reporting window. Accepts an RFC3339 timestamp or a `YYYY-MM-DD` date; defaults to the current UTC day. */
                to?: string;
                /** @description Optional route class filter, for example `update_check`. */
                route_class?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Failure counts grouped by route class and code. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AnalyticsFailures"];
                };
            };
            /** @description The reporting window or filters are malformed. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Missing or invalid admin bearer token. */
            401: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The authenticated principal lacks the `analytics` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Rate limit exceeded. */
            429: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfter"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The analytics service is temporarily unavailable. */
            503: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfterOptional"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
        };
    };
    getAnalyticsActive: {
        parameters: {
            query?: {
                /** @description Inclusive start day of the reporting window. Accepts an RFC3339 timestamp or a `YYYY-MM-DD` date; defaults to six days before the current UTC day. */
                from?: string;
                /** @description Inclusive end day of the reporting window. Accepts an RFC3339 timestamp or a `YYYY-MM-DD` date; defaults to the current UTC day. */
                to?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Daily active estimates for the reporting window. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AnalyticsActive"];
                };
            };
            /** @description The reporting window is malformed. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Missing or invalid admin bearer token. */
            401: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The authenticated principal lacks the `analytics` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Rate limit exceeded. */
            429: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfter"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The analytics service is temporarily unavailable. */
            503: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfterOptional"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
        };
    };
    getAnalyticsTraffic: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Five-minute traffic series. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AnalyticsTraffic"];
                };
            };
            /** @description Missing or invalid admin bearer token. */
            401: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The authenticated principal lacks the `analytics` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Rate limit exceeded. */
            429: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfter"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The analytics service is temporarily unavailable. */
            503: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfterOptional"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
        };
    };
    getAnalyticsRawRequests: {
        parameters: {
            query?: {
                /** @description Inclusive start day of the reporting window. Accepts an RFC3339 timestamp or a `YYYY-MM-DD` date; defaults to six days before the current UTC day. */
                from?: string;
                /** @description Inclusive end day of the reporting window. Accepts an RFC3339 timestamp or a `YYYY-MM-DD` date; defaults to the current UTC day. */
                to?: string;
                /** @description Optional route class filter, for example `update_check`. */
                route_class?: string;
                /** @description Maximum number of raw events to return. */
                limit?: number;
                /** @description Opaque cursor returned as `next_cursor` by a previous page. */
                cursor?: string;
            };
            header?: {
                /** @description Operator recorded in the raw access audit log; defaults to `admin`. */
                "X-Axl-Operator"?: string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of raw request events and the audit notice. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AnalyticsRawRequests"];
                };
            };
            /** @description The reporting window, filters, cursor or operator header are malformed. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Missing or invalid raw analytics bearer token. */
            401: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Raw access is disabled (`raw_access_disabled`), a non-raw token such as the aggregate admin token was presented (`raw_access_denied`), or the OIDC principal lacks the `analytics.raw` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Rate limit exceeded. */
            429: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfter"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The analytics service is temporarily unavailable. */
            503: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfterOptional"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
        };
    };
}
