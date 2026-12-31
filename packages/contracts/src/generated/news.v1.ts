// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later
// Generated from spec/news.v1.yaml by scripts/generate.ts. Do not edit.
export interface paths {
    "/v1/news/feed": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List news items
         * @description Returns news items localized to the requested language, newest first, with cursor pagination. Items are served through the compatibility adapter in front of the upstream news source.
         */
        get: operations["getNewsFeed"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/news/articles/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description News item identifier. */
                id: string;
            };
            cookie?: never;
        };
        /**
         * Get a news article
         * @description Returns the full localized article body and source attribution for a news item.
         */
        get: operations["getNewsArticle"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/news/changes": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List news changes since a timestamp
         * @description Returns revisions published, updated or withdrawn after `since`, ordered by `changed_at` ascending. Use `next_since` as the `since` value of the next poll.
         */
        get: operations["listNewsChanges"];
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
         * @description Origin of the localized text; `machine` marks machine translation.
         * @enum {string}
         */
        TranslationKind: "machine";
        /** @description Metadata describing how the localized text was produced. */
        MachineTranslation: {
            kind: components["schemas"]["TranslationKind"];
            /**
             * @description Translation provider identifier, for example `openai`.
             * @example openai
             */
            provider?: string;
            /** @description Model identifier used for the translation. */
            model?: string;
            /** @description Version of the translation prompt used for the item. */
            prompt_version?: string;
            /**
             * Format: date-time
             * @description Time the translation was produced.
             */
            translated_at: string;
        };
        /** @description Summary representation of a localized news item. */
        NewsItem: {
            /** @description Stable news item identifier. */
            id: string;
            /**
             * @description BCP 47 language tag of this localization.
             * @example zh-CN
             */
            lang: string;
            /** @description Localized title. */
            title: string;
            /** @description Localized plain-text summary. */
            summary: string;
            /** @description Author credited by the source article. */
            author: string;
            /**
             * Format: uri
             * @description Canonical URL of the original source article.
             */
            source_url: string;
            /**
             * Format: uri
             * @description Optional hero image URL.
             */
            image_url?: string;
            /**
             * Format: date-time
             * @description Time the original article was published.
             */
            published_at: string;
            /**
             * Format: date-time
             * @description Time this localization was last updated.
             */
            updated_at: string;
            /** @description Revision of this localized item; a new revision overwrites the previous one while history is retained. */
            revision: number;
            translation: components["schemas"]["MachineTranslation"];
            /** @description Localized disclosure text shown to readers, stating that the content is machine translated. */
            disclosure: string;
        };
        /** @description Cursor-paginated news feed. */
        NewsFeed: {
            items: components["schemas"]["NewsItem"][];
            /** @description Opaque cursor for the next page; null when there are no more results. */
            next_cursor: string | null;
        };
        /** @description Attribution of the original source article. */
        NewsSource: {
            /**
             * Format: uri
             * @description Canonical URL of the original article.
             */
            url: string;
            /** @description Title of the original article as published by the source. */
            title: string;
            /**
             * Format: date-time
             * @description Time the original article was published.
             */
            published_at: string;
        };
        /** @description Full localized news article including body and source attribution. */
        NewsArticle: components["schemas"]["NewsItem"] & {
            /** @description Sanitized HTML body of the localized article. */
            body_html: string;
            source: components["schemas"]["NewsSource"];
            /** @description Localized license and attribution notice for the article content. */
            license_notice: string;
        };
        /**
         * @description Kind of change applied to a news item.
         * @enum {string}
         */
        NewsChangeKind: "published" | "updated" | "withdrawn";
        /** @description One change event for a localized news item. */
        NewsChange: {
            /** @description News item identifier. */
            id: string;
            /**
             * @description BCP 47 language tag of the changed localization.
             * @example zh-CN
             */
            lang: string;
            /** @description Revision created by this change. */
            revision: number;
            change_kind: components["schemas"]["NewsChangeKind"];
            /**
             * Format: date-time
             * @description Time the change was recorded.
             */
            changed_at: string;
        };
        /** @description Change feed page for polling clients. */
        NewsChanges: {
            changes: components["schemas"]["NewsChange"][];
            /**
             * Format: date-time
             * @description Timestamp to pass as `since` on the next poll.
             */
            next_since: string;
        };
    };
    responses: never;
    parameters: never;
    requestBodies: never;
    headers: {
        /** @description Correlation identifier echoed from the request or generated by the gateway. */
        RequestId: string;
        /** @description Suggested number of seconds to wait before retrying. */
        RetryAfterOptional: number;
        /** @description Cache directives for the response, for example `public, max-age=300`. */
        CacheControl: string;
    };
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    getNewsFeed: {
        parameters: {
            query?: {
                /** @description BCP 47 language tag of the desired localization. */
                lang?: string;
                /** @description Maximum number of news items to return. */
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
            /** @description A page of news items. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["NewsFeed"];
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
            /** @description The news service or upstream source is temporarily unavailable. */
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
    getNewsArticle: {
        parameters: {
            query?: {
                /** @description BCP 47 language tag of the desired localization. */
                lang?: string;
            };
            header?: never;
            path: {
                /** @description News item identifier. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The localized news article. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["NewsArticle"];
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
            /** @description No news item exists with this identifier in the requested localization. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The news service or upstream source is temporarily unavailable. */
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
    listNewsChanges: {
        parameters: {
            query: {
                /** @description BCP 47 language tag of the desired localization. */
                lang?: string;
                /** @description Only return changes strictly after this date-time. */
                since: string;
                /** @description Maximum number of changes to return. */
                limit?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description News changes since the requested timestamp. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["NewsChanges"];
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
            /** @description The news service is temporarily unavailable. */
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
