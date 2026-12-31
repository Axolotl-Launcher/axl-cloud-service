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
         * @description Returns request, failure and latency aggregates per route class for the requested window, plus update-check distinct egress estimates when available. Requires an admin bearer token with the `analytics.read` role.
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
         * @description Returns request counts and shares grouped by one client dimension for the requested window. Requires an admin bearer token with the `analytics.read` role.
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
         * @description Returns failure counts grouped by route class and error code for the requested window. Requires an admin bearer token with the `analytics.read` role.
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
         * @description Returns daily distinct egress estimates (deduplicated with a daily rotating HMAC salt) together with update-check, download and security request counts. Requires an admin bearer token with the `analytics.read` role.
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
             * @description Route class identifier, for example `updates.check`.
             * @example updates.check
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
             * @example updates.check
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
            query: {
                /** @description Inclusive start of the reporting window. */
                from: string;
                /** @description Exclusive end of the reporting window. */
                to: string;
                /** @description Optional route class filter, for example `updates.check`. */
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
            /** @description The authenticated principal lacks the `analytics.read` role. */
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
                /** @description Inclusive start of the reporting window. */
                from: string;
                /** @description Exclusive end of the reporting window. */
                to: string;
                /** @description Optional route class filter, for example `downloads.resolve`. */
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
            /** @description The authenticated principal lacks the `analytics.read` role. */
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
            query: {
                /** @description Inclusive start of the reporting window. */
                from: string;
                /** @description Exclusive end of the reporting window. */
                to: string;
                /** @description Optional route class filter, for example `updates.check`. */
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
            /** @description The authenticated principal lacks the `analytics.read` role. */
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
            query: {
                /** @description Inclusive start of the reporting window. */
                from: string;
                /** @description Exclusive end of the reporting window. */
                to: string;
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
            /** @description The authenticated principal lacks the `analytics.read` role. */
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
