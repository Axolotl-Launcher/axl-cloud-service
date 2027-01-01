// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later
// Generated from spec/announcements.v1.yaml by scripts/generate.ts. Do not edit.
export interface paths {
    "/api/public/announcements": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List active legacy announcements
         * @description Legacy compatibility endpoint. Returns active announcements filtered by launcher version and channel, ordered by priority (critical first) and then by `published_at` descending. At most 200 announcements are returned. The legacy `stable` channel corresponds to the v1 `release` channel. Response bodies must satisfy the launcher v1 `parseAnnouncements` constraints documented on `LegacyAnnouncement`.
         */
        get: operations["listLegacyAnnouncements"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/announcements": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List announcements for a client context
         * @description Returns active announcements targeted at the supplied client context with translations resolved for the requested language (falling back to the default language when no exact match exists). Clients send `install_id` so the server can bucket experiments and apply rate limits without identifying the user. Supports conditional requests through `If-None-Match`.
         */
        get: operations["listAnnouncements"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/announcements": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List announcements for administration
         * @description Lists announcements in every status with cursor pagination. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `announcement` role (the `admin` role grants all roles).
         */
        get: operations["adminListAnnouncements"];
        put?: never;
        /**
         * Create a draft announcement
         * @description Creates a new announcement in `draft` status with revision 1. The server allocates the announcement identifier. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `announcement` role (the `admin` role grants all roles).
         */
        post: operations["adminCreateAnnouncement"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/announcements/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Announcement identifier (at most 100 characters). */
                id: string;
            };
            cookie?: never;
        };
        /**
         * Get an announcement for administration
         * @description Returns the full announcement document including the current revision. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `announcement` role.
         */
        get: operations["adminGetAnnouncement"];
        put?: never;
        post?: never;
        /**
         * Delete an announcement
         * @description Permanently deletes an announcement. Requires `If-Match` to match the current revision. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `announcement` role.
         */
        delete: operations["adminDeleteAnnouncement"];
        options?: never;
        head?: never;
        /**
         * Replace the editable fields of an announcement
         * @description Replaces the complete editable announcement document and increments the revision. `notify_on_edit` defaults to false and, when true on an already published announcement, increments `notify_revision` so clients notify the user again. Requires the `If-Match` header to match the current revision. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `announcement` role.
         */
        patch: operations["adminUpdateAnnouncement"];
        trace?: never;
    };
    "/v1/admin/announcements/{id}/publish": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Announcement identifier (at most 100 characters). */
                id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Publish an announcement
         * @description Transitions a draft announcement to `scheduled` when `starts_at` lies in the future, otherwise to `active`. Publishing an already active announcement is a conflict. Requires `If-Match` to match the current revision. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `announcement` role.
         */
        post: operations["adminPublishAnnouncement"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/announcements/{id}/withdraw": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Announcement identifier (at most 100 characters). */
                id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Withdraw an announcement
         * @description Withdraws a scheduled or active announcement so that it is no longer delivered to clients. Requires `If-Match` to match the current revision. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `announcement` role.
         */
        post: operations["adminWithdrawAnnouncement"];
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
        /** @description Returned when an `If-Match` precondition fails. The error code is always `revision_conflict` and `details.current_revision` carries the latest revision. */
        RevisionConflictError: components["schemas"]["ErrorEnvelope"] & {
            error: components["schemas"]["ErrorDetail"] & {
                /**
                 * @description Always `revision_conflict`.
                 * @enum {string}
                 */
                code: "revision_conflict";
                details: {
                    /** @description Current revision of the resource; refetch and retry. */
                    current_revision: number;
                };
            };
        };
        /**
         * @description Legacy release channel.
         * @enum {string}
         */
        LegacyChannel: "stable" | "beta";
        /**
         * @description Release channel reported by a v1 client.
         * @enum {string}
         */
        AnnouncementChannel: "release" | "beta" | "canary" | "stable";
        /**
         * @description Presentation type requested by the announcement author.
         * @enum {string}
         */
        AnnouncementType: "modal" | "notification";
        /**
         * @description Delivery priority; `critical` announcements sort first.
         * @enum {string}
         */
        AnnouncementPriority: "low" | "normal" | "high" | "critical";
        /**
         * @description Lifecycle status of an announcement.
         * @enum {string}
         */
        AnnouncementStatus: "draft" | "scheduled" | "active" | "expired" | "withdrawn";
        /**
         * @description Surface where the launcher may display the announcement.
         * @enum {string}
         */
        Placement: "banner" | "list";
        /** @description Legacy announcement object. Compatibility constraints from launcher v1 `parseAnnouncements`: at most 200 items per response, `id` unique and at most 100 characters, `title` non-empty and at most 120 characters, `content` at most 20000 characters, `summary` at most 300 characters, `action_url` an absolute http(s) URL without embedded credentials, and all timestamps parseable ISO 8601 date-times. */
        LegacyAnnouncement: {
            /** @description Stable identifier, unique within a response. */
            id: string;
            /** @description Non-empty display title. */
            title: string;
            /** @description Optional short summary; null when absent. */
            summary: string | null;
            /** @description Announcement body. */
            content: string;
            type: components["schemas"]["AnnouncementType"];
            priority: components["schemas"]["AnnouncementPriority"];
            /**
             * Format: date-time
             * @description ISO 8601 date-time when the announcement becomes visible.
             */
            starts_at: string;
            /**
             * Format: date-time
             * @description ISO 8601 date-time when the announcement expires; null when open-ended.
             */
            ends_at: string | null;
            /** @description Launcher version selector; null when the announcement targets all versions. */
            target_version: string | null;
            /** @description Legacy channel selector; null when the announcement targets all channels. */
            target_channel: components["schemas"]["LegacyChannel"] | null;
            /** @description Optional call-to-action label; null when there is no action. */
            action_label: string | null;
            /**
             * Format: uri
             * @description Optional absolute http(s) call-to-action URL without credentials; null when absent.
             */
            action_url: string | null;
            /**
             * Format: date-time
             * @description ISO 8601 date-time when the announcement was first published.
             */
            published_at: string;
            /**
             * Format: date-time
             * @description ISO 8601 date-time of the last content update.
             */
            updated_at: string;
        };
        LegacyAnnouncementList: {
            /** @description Active legacy announcements, at most 200 items. */
            announcements: components["schemas"]["LegacyAnnouncement"][];
        };
        /** @description Localized content authored for an announcement. */
        Translation: {
            /**
             * @description BCP 47 language tag, for example `zh-CN`.
             * @example zh-CN
             */
            lang: string;
            /** @description Localized title. */
            title: string;
            /** @description Optional localized summary. */
            summary?: string;
            /** @description Localized Markdown body; rendered server-side into `resolved.content_html`. */
            content_markdown: string;
            /** @description Optional localized call-to-action label. */
            action_label?: string;
            /**
             * Format: uri
             * @description Optional absolute http(s) call-to-action URL without credentials.
             */
            action_url?: string;
        };
        /** @description A link extracted from the rendered announcement HTML. */
        ResolvedLink: {
            /**
             * Format: uri
             * @description Absolute URL of the link.
             */
            url: string;
            /** @description Visible link text when present. */
            label?: string;
            /** @description Hostname of the link target, for example `axlmc.org`. */
            domain: string;
        };
        /** @description Server-rendered announcement content for the resolved language. */
        ResolvedAnnouncement: {
            /**
             * @description BCP 47 language tag of the translation that was selected.
             * @example zh-CN
             */
            lang: string;
            /** @description Resolved title. */
            title: string;
            /** @description Resolved summary when present. */
            summary?: string;
            /** @description Sanitized HTML rendered from the Markdown translation. */
            content_html: string;
            /** @description Links found in `content_html`. */
            links: components["schemas"]["ResolvedLink"][];
        };
        /** @description Client-context selectors. Omitted selectors match every client. When `all` is true the announcement matches all clients regardless of the other selectors. */
        Targeting: {
            /**
             * @description When true, matches every client context.
             * @default false
             */
            all: boolean;
            /** @description Release channels the announcement targets. */
            channels?: components["schemas"]["AnnouncementChannel"][];
            /**
             * @description SemVer range expression evaluated against the launcher version, for example `>=1.9.0 <2.0.0`.
             * @example >=1.9.0 <2.0.0
             */
            version_range?: string;
            /** @description Platform identifiers the announcement targets, for example `windows`. */
            platforms?: string[];
            /** @description Package kinds the announcement targets, for example `installer`. */
            package_kinds?: string[];
            /**
             * @description SemVer range of recommended launcher versions. Clients outside this range may surface upgrade guidance with the announcement.
             * @example >=1.10.0
             */
            recommended_version_range?: string;
        };
        /** @description Full announcement document as returned to clients and administrators. */
        Announcement: {
            /** @description Stable announcement identifier. */
            id: string;
            /** @description Monotonic document revision used for optimistic concurrency (`If-Match`). */
            revision: number;
            /** @description Monotonic counter incremented when clients should notify the user again, for example after a published edit with `notify_on_edit`. */
            notify_revision: number;
            status: components["schemas"]["AnnouncementStatus"];
            /** @description Surfaces where the announcement may be displayed. */
            placements: components["schemas"]["Placement"][];
            priority: components["schemas"]["AnnouncementPriority"];
            /** @description Presentation type; null lets the client choose based on placement. */
            type: components["schemas"]["AnnouncementType"] | null;
            /** @description Authored translations of the announcement. */
            translations: components["schemas"]["Translation"][];
            resolved: components["schemas"]["ResolvedAnnouncement"];
            targeting: components["schemas"]["Targeting"];
            /**
             * Format: date-time
             * @description Start of the visibility window.
             */
            starts_at: string;
            /**
             * Format: date-time
             * @description End of the visibility window; omitted when open-ended.
             */
            ends_at?: string;
            /**
             * Format: date-time
             * @description Time of first publication; omitted while the announcement is a draft.
             */
            published_at?: string;
            /**
             * Format: date-time
             * @description Time of the last update.
             */
            updated_at: string;
        };
        AnnouncementList: {
            /** @description Announcements matching the client context. */
            announcements: components["schemas"]["Announcement"][];
        };
        /** @description Cursor-paginated announcement list for administrators. */
        AnnouncementPage: {
            items: components["schemas"]["Announcement"][];
            /** @description Opaque cursor for the next page; null when there are no more results. */
            next_cursor: string | null;
        };
        /** @description Editable announcement document used for creation and full replacement updates. */
        AnnouncementWrite: {
            /** @description Authored translations; at least one is required. */
            translations: components["schemas"]["Translation"][];
            /** @description Surfaces where the announcement may be displayed. */
            placements: components["schemas"]["Placement"][];
            priority: components["schemas"]["AnnouncementPriority"];
            /** @description Optional presentation type. */
            type?: components["schemas"]["AnnouncementType"] | null;
            targeting: components["schemas"]["Targeting"];
            /**
             * Format: date-time
             * @description Start of the visibility window; null means immediately on publication.
             */
            starts_at?: string | null;
            /**
             * Format: date-time
             * @description End of the visibility window; null means open-ended.
             */
            ends_at?: string | null;
            /**
             * @description When true and the announcement has been published, increment `notify_revision` so clients notify users again.
             * @default false
             */
            notify_on_edit: boolean;
            /**
             * @description Optional BCP 47 language tag selecting the default translation. On create it defaults to `zh-CN`; on update it defaults to the stored value. Must match one of the supplied translations.
             * @example zh-CN
             */
            default_lang?: string;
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
        /** @description Entity tag carrying the current revision, for example `"3"`. Send it back in `If-Match`. */
        ETag: string;
        /** @description Cache directives for the response, for example `public, max-age=60`. */
        CacheControl: string;
    };
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    listLegacyAnnouncements: {
        parameters: {
            query?: {
                /** @description Launcher version used for targeting, for example `1.9.4`. */
                version?: string;
                /** @description Legacy release channel. Launcher v1 maps its `release` channel to `stable` before calling this endpoint. */
                channel?: components["schemas"]["LegacyChannel"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Active legacy announcements matching the client context. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LegacyAnnouncementList"];
                };
            };
            /** @description The query parameters are malformed. */
            400: {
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
            /** @description The announcements service is temporarily unavailable. */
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
    listAnnouncements: {
        parameters: {
            query?: {
                /** @description Launcher version, for example `1.9.4` or `1.9.5-beta.1`. */
                version?: string;
                /** @description Release channel reported by the launcher. */
                channel?: components["schemas"]["AnnouncementChannel"];
                /** @description Operating system identifier, for example `windows`, `linux` or `darwin`. */
                platform?: string;
                /** @description Launcher package kind, for example `installer`, `portable` or `system_managed`. */
                package_kind?: string;
                /** @description Anonymous, resettable, client-persisted installation identifier used only for stable bucketing and rate limiting. */
                install_id?: string;
                /** @description Preferred BCP 47 language tag, for example `zh-CN`. */
                lang?: string;
                /** @description When true, return only announcements that are eligible for priority display at request time. */
                priority?: boolean;
            };
            header?: {
                /** @description Previously received ETag; a matching value yields `304 Not Modified`. */
                "If-None-Match"?: string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Announcements resolved for the client context. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AnnouncementList"];
                };
            };
            /** @description Not modified; the supplied `If-None-Match` value matches the current ETag. */
            304: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The client context query parameters are malformed. */
            400: {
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
            /** @description The announcements service is temporarily unavailable. */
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
    adminListAnnouncements: {
        parameters: {
            query?: {
                /** @description Filter by lifecycle status. */
                status?: components["schemas"]["AnnouncementStatus"];
                /** @description Only return announcements that have a translation for this BCP 47 language tag. */
                lang?: string;
                /** @description Only return announcements whose targeting may apply to this launcher version. */
                version?: string;
                /** @description Maximum number of announcements to return. */
                limit?: number;
                /** @description Opaque cursor returned as `next_cursor` by a previous page. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description A page of announcements. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AnnouncementPage"];
                };
            };
            /** @description The query parameters are malformed. */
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
            /** @description The authenticated principal lacks the required role. */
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
            /** @description The announcements service is temporarily unavailable. */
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
    adminCreateAnnouncement: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AnnouncementWrite"];
            };
        };
        responses: {
            /** @description The draft announcement was created. */
            201: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Announcement"];
                };
            };
            /** @description The announcement document fails validation. */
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
            /** @description The authenticated principal lacks the required role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description A conflicting announcement already exists. */
            409: {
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
            /** @description The announcements service is temporarily unavailable. */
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
    adminGetAnnouncement: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Announcement identifier (at most 100 characters). */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The announcement document. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Announcement"];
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
            /** @description The authenticated principal lacks the required role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No announcement exists with this identifier. */
            404: {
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
            /** @description The announcements service is temporarily unavailable. */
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
    adminDeleteAnnouncement: {
        parameters: {
            query?: never;
            header: {
                /** @description Current revision entity tag, for example `"3"`. */
                "If-Match": string;
            };
            path: {
                /** @description Announcement identifier (at most 100 characters). */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The announcement was deleted. */
            204: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content?: never;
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
            /** @description The authenticated principal lacks the required role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No announcement exists with this identifier. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The `If-Match` revision does not match the current revision. */
            409: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RevisionConflictError"];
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
            /** @description The announcements service is temporarily unavailable. */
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
    adminUpdateAnnouncement: {
        parameters: {
            query?: never;
            header: {
                /** @description Current revision entity tag, for example `"3"`. */
                "If-Match": string;
            };
            path: {
                /** @description Announcement identifier (at most 100 characters). */
                id: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AnnouncementWrite"];
            };
        };
        responses: {
            /** @description The updated announcement. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Announcement"];
                };
            };
            /** @description The announcement document fails validation. */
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
            /** @description The authenticated principal lacks the required role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No announcement exists with this identifier. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The `If-Match` revision does not match the current revision. */
            409: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RevisionConflictError"];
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
            /** @description The announcements service is temporarily unavailable. */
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
    adminPublishAnnouncement: {
        parameters: {
            query?: never;
            header: {
                /** @description Current revision entity tag, for example `"3"`. */
                "If-Match": string;
            };
            path: {
                /** @description Announcement identifier (at most 100 characters). */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The published announcement. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Announcement"];
                };
            };
            /** @description The announcement is not publishable, for example because its schedule or translations are invalid. */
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
            /** @description The authenticated principal lacks the required role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No announcement exists with this identifier. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The `If-Match` revision does not match the current revision. */
            409: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RevisionConflictError"];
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
            /** @description The announcements service is temporarily unavailable. */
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
    adminWithdrawAnnouncement: {
        parameters: {
            query?: never;
            header: {
                /** @description Current revision entity tag, for example `"3"`. */
                "If-Match": string;
            };
            path: {
                /** @description Announcement identifier (at most 100 characters). */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The withdrawn announcement. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Announcement"];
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
            /** @description The authenticated principal lacks the required role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No announcement exists with this identifier. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The `If-Match` revision does not match the current revision. */
            409: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RevisionConflictError"];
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
            /** @description The announcements service is temporarily unavailable. */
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
