// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later
// Generated from spec/downloads.v1.yaml by scripts/generate.ts. Do not edit.
export interface paths {
    "/dist/{version}/{filename}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Published version string, for example `1.9.4`. */
                version: string;
                /** @description File name of a published artifact. */
                filename: string;
            };
            cookie?: never;
        };
        /**
         * Download a published artifact
         * @description Serves a published artifact from the origin, or responds `302` with a `Location` header pointing at an approved alternate source when the file is not stored locally. Supports single byte ranges (`Range`) and conditional requests (`If-None-Match`).
         */
        get: operations["downloadDistFile"];
        put?: never;
        post?: never;
        delete?: never;
        /**
         * Discover allowed methods for a published artifact
         * @description CORS preflight response advertising the methods supported by the artifact route.
         */
        options: operations["optionsDistFile"];
        /**
         * Inspect a published artifact
         * @description Returns the same status and metadata headers as `GET` without a response body.
         */
        head: operations["headDistFile"];
        patch?: never;
        trace?: never;
    };
    "/dl/{artifact_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Stable artifact identifier. */
                artifact_id: string;
            };
            cookie?: never;
        };
        /**
         * Download an artifact through its public permalink
         * @description Resolves the artifact to a download source. Depending on the selected source the service responds with a `302` redirect or streams the file directly with range support. When no source is available the service returns `503` with error code `download_sources_unavailable` and a `Retry-After` header.
         */
        get: operations["downloadPermalink"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/downloads/resolve": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Resolve an artifact to ordered download candidates
         * @description Returns the artifact metadata and an ordered list of download source candidates. Lower `priority` values are preferred. The candidate list expires at `expires_at`.
         */
        get: operations["resolveDownload"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/mirror-agent/heartbeat": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Report mirror agent health and capacity
         * @description Authenticated mirror agents periodically report liveness, capacity and synced artifact count.
         */
        post: operations["mirrorAgentHeartbeat"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/mirror-agent/manifest": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Fetch the signed mirror manifest
         * @description Returns the signed desired artifact list and the artifact identifiers the mirror agent must purge. `signature` is an Ed25519 signature over the canonical JSON serialization of this document with `signature` removed, verifiable with the key identified by `key_id`.
         */
        get: operations["mirrorAgentManifest"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/mirror-agent/purge-ack": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Acknowledge completion of a purge
         * @description Confirms that the mirror agent removed the requested artifacts from its storage.
         */
        post: operations["mirrorAgentPurgeAck"];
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
         * @description Client operating system hint.
         * @enum {string}
         */
        DownloadPlatform: "windows" | "linux" | "darwin";
        /**
         * @description Client CPU architecture hint.
         * @enum {string}
         */
        DownloadArch: "x86_64" | "aarch64";
        /**
         * @description Kind of download source.
         * @enum {string}
         */
        DownloadSource: "origin" | "github" | "mirror" | "cdn";
        /** @description Public metadata of the resolved artifact. */
        DownloadArtifactRef: {
            /** @description Stable artifact identifier. */
            id: string;
            /**
             * @description File name of the artifact.
             * @example Axolotl_1.9.4_x64-setup.exe
             */
            filename: string;
            /**
             * Format: int64
             * @description Size of the artifact in bytes.
             */
            size_bytes: number;
            /** @description Lowercase hexadecimal SHA-256 digest of the artifact. */
            sha256: string;
        };
        /** @description A concrete download source for an artifact. */
        DownloadCandidate: {
            /**
             * Format: uri
             * @description URL the client should request to download the artifact.
             */
            url: string;
            source: components["schemas"]["DownloadSource"];
            /**
             * @description Optional geographic region label of the source, for example `cn-east`.
             * @example cn-east
             */
            region?: string;
            /** @description Preference order; lower values are tried first. */
            priority: number;
            /** @description Identifier of the managed mirror when `source` is `mirror`. */
            mirror_id?: string;
        };
        /** @description Artifact metadata together with ordered download candidates. */
        DownloadResolveResponse: {
            artifact: components["schemas"]["DownloadArtifactRef"];
            /** @description Download candidates sorted by ascending `priority`. */
            candidates: components["schemas"]["DownloadCandidate"][];
            /**
             * Format: date-time
             * @description Time after which the candidate list should be resolved again.
             */
            expires_at: string;
        };
        /** @description Periodic status report from a mirror agent. */
        MirrorHeartbeatRequest: {
            /**
             * @description Version of the mirror agent software.
             * @example 0.1.0
             */
            agent_version: string;
            /**
             * Format: int64
             * @description Total storage capacity of the mirror in bytes.
             */
            capacity_bytes?: number;
            /**
             * Format: int64
             * @description Storage currently used by mirrored artifacts in bytes.
             */
            used_bytes?: number;
            /** @description Number of artifacts currently available on the mirror. */
            artifacts_synced?: number;
        };
        /** @description Acknowledgement of a mirror heartbeat. */
        MirrorHeartbeatResponse: {
            /**
             * Format: date-time
             * @description Server time when the heartbeat was processed.
             */
            server_time: string;
            /** @description Whether the heartbeat was recorded. */
            acknowledged: boolean;
            /** @description Suggested delay in seconds until the next heartbeat. */
            heartbeat_interval_seconds?: number;
            /** @description Revision of the manifest the server currently considers desired for this mirror. */
            desired_revision?: string;
        };
        /** @description An artifact the mirror agent should keep available. */
        MirrorDesiredArtifact: {
            /** @description Stable artifact identifier. */
            artifact_id: string;
            /**
             * @description Version the artifact belongs to.
             * @example 1.9.4
             */
            version: string;
            /** @description File name of the artifact. */
            filename: string;
            /**
             * Format: int64
             * @description Size of the artifact in bytes.
             */
            size_bytes: number;
            /** @description Lowercase hexadecimal SHA-256 digest of the artifact. */
            sha256: string;
            /**
             * Format: uri
             * @description Origin URL from which the mirror agent can fetch the artifact.
             */
            url: string;
        };
        /** @description Signed desired state for a mirror agent. `signature` is an Ed25519 signature over the canonical JSON serialization of this document with `signature` removed. */
        MirrorManifest: {
            /** @description Opaque manifest revision; changes whenever the desired state changes. */
            revision: string;
            /**
             * Format: date-time
             * @description Time the manifest was issued.
             */
            issued_at: string;
            /** @description Identifier of the signing key. */
            key_id: string;
            /** @description Base64-encoded Ed25519 signature over the canonical manifest without `signature`. */
            signature: string;
            /** @description Artifacts the mirror agent should hold. */
            desired_artifacts: components["schemas"]["MirrorDesiredArtifact"][];
            /** @description Artifact identifiers the mirror agent must delete and acknowledge. */
            purge_artifact_ids: string[];
        };
        /** @description Acknowledgement that a purge request has been completed. */
        MirrorPurgeAckRequest: {
            /** @description Artifact identifiers that were purged. */
            artifact_ids: string[];
            /**
             * Format: date-time
             * @description Time the purge completed on the mirror.
             */
            completed_at: string;
        };
        /** @description Acknowledgement of a recorded purge. */
        MirrorPurgeAckResponse: {
            /** @description Whether the purge acknowledgement was recorded. */
            acknowledged: boolean;
            /**
             * Format: date-time
             * @description Server time when the acknowledgement was processed.
             */
            server_time: string;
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
        /** @description Entity tag identifying the current representation of the artifact. */
        ETag: string;
        /** @description Advertises supported range units, for example `bytes`. */
        AcceptRanges: string;
        /** @description Cache directives for the response. */
        CacheControl: string;
        /** @description Size in bytes of the response body or selected byte range. */
        ContentLength: number;
        /** @description Byte range included in a `206` response (`bytes start-end/total`) or `bytes *\/total` on `416`. */
        ContentRange: string;
        /** @description Absolute URL of the chosen download source. */
        Location: string;
        /** @description Comma-separated list of methods allowed on this resource. */
        Allow: string;
        /** @description Methods advertised for CORS preflight. */
        AccessControlAllowMethods: string;
        /** @description Request headers advertised for CORS preflight. */
        AccessControlAllowHeaders: string;
        /** @description Seconds a browser may cache the CORS preflight result. */
        AccessControlMaxAge: number;
    };
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    downloadDistFile: {
        parameters: {
            query?: never;
            header?: {
                /** @description Single byte range, for example `bytes=0-1048575`. */
                Range?: string;
                /** @description Previously received ETag; a matching value yields `304 Not Modified`. */
                "If-None-Match"?: string;
            };
            path: {
                /** @description Published version string, for example `1.9.4`. */
                version: string;
                /** @description File name of a published artifact. */
                filename: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The complete artifact body. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    "Accept-Ranges": components["headers"]["AcceptRanges"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    "Content-Length": components["headers"]["ContentLength"];
                    [name: string]: unknown;
                };
                content: {
                    "application/octet-stream": string;
                };
            };
            /** @description The requested byte range of the artifact. */
            206: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    "Accept-Ranges": components["headers"]["AcceptRanges"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    "Content-Length": components["headers"]["ContentLength"];
                    "Content-Range": components["headers"]["ContentRange"];
                    [name: string]: unknown;
                };
                content: {
                    "application/octet-stream": string;
                };
            };
            /** @description Redirect to an alternate approved download source. */
            302: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    Location: components["headers"]["Location"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content?: never;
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
            /** @description Direct origin access is not allowed for this client. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No published artifact matches the version and filename. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The requested byte range is not satisfiable for this artifact. */
            416: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Content-Range": components["headers"]["ContentRange"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The distribution backend is temporarily unavailable. */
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
    optionsDistFile: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Published version string, for example `1.9.4`. */
                version: string;
                /** @description File name of a published artifact. */
                filename: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Allowed methods and CORS preflight headers. */
            204: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    Allow: components["headers"]["Allow"];
                    "Access-Control-Allow-Methods": components["headers"]["AccessControlAllowMethods"];
                    "Access-Control-Allow-Headers": components["headers"]["AccessControlAllowHeaders"];
                    "Access-Control-Max-Age": components["headers"]["AccessControlMaxAge"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description Preflight is not allowed for this origin. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No published artifact matches the version and filename. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
        };
    };
    headDistFile: {
        parameters: {
            query?: never;
            header?: {
                /** @description Previously received ETag; a matching value yields `304 Not Modified`. */
                "If-None-Match"?: string;
            };
            path: {
                /** @description Published version string, for example `1.9.4`. */
                version: string;
                /** @description File name of a published artifact. */
                filename: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The artifact metadata headers. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    "Accept-Ranges": components["headers"]["AcceptRanges"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    "Content-Length": components["headers"]["ContentLength"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The artifact would redirect to an alternate approved download source. */
            302: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    Location: components["headers"]["Location"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content?: never;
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
            /** @description Direct origin access is not allowed for this client. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description No published artifact matches the version and filename. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The requested byte range is not satisfiable for this artifact. */
            416: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Content-Range": components["headers"]["ContentRange"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The distribution backend is temporarily unavailable. */
            503: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfterOptional"];
                    [name: string]: unknown;
                };
                content?: never;
            };
        };
    };
    downloadPermalink: {
        parameters: {
            query?: never;
            header?: {
                /** @description Single byte range, for example `bytes=0-1048575`. */
                Range?: string;
                /** @description Previously received ETag; a matching value yields `304 Not Modified`. */
                "If-None-Match"?: string;
            };
            path: {
                /** @description Stable artifact identifier. */
                artifact_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The artifact streamed through the service. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    "Accept-Ranges": components["headers"]["AcceptRanges"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    "Content-Length": components["headers"]["ContentLength"];
                    [name: string]: unknown;
                };
                content: {
                    "application/octet-stream": string;
                };
            };
            /** @description The requested byte range streamed through the service. */
            206: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    "Accept-Ranges": components["headers"]["AcceptRanges"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    "Content-Length": components["headers"]["ContentLength"];
                    "Content-Range": components["headers"]["ContentRange"];
                    [name: string]: unknown;
                };
                content: {
                    "application/octet-stream": string;
                };
            };
            /** @description Redirect to the chosen download source. */
            302: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    Location: components["headers"]["Location"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content?: never;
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
            /** @description No public artifact exists with this identifier. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No download source is currently available (error code `download_sources_unavailable`). */
            503: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfter"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
        };
    };
    resolveDownload: {
        parameters: {
            query: {
                /** @description Stable artifact identifier. */
                artifact_id: string;
                /** @description Optional client platform hint used to pick platform-specific sources. */
                platform?: components["schemas"]["DownloadPlatform"];
                /** @description Optional client architecture hint used to pick architecture-specific sources. */
                arch?: components["schemas"]["DownloadArch"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The artifact metadata and ordered download candidates. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["DownloadResolveResponse"];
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
            /** @description No public artifact exists with this identifier. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No download source is currently available (error code `download_sources_unavailable`). */
            503: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Retry-After": components["headers"]["RetryAfter"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
        };
    };
    mirrorAgentHeartbeat: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["MirrorHeartbeatRequest"];
            };
        };
        responses: {
            /** @description Heartbeat accepted. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MirrorHeartbeatResponse"];
                };
            };
            /** @description The heartbeat document fails validation. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Missing or invalid mirror agent token. */
            401: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The mirror agent token has been revoked or is not allowed to report. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The mirrors service is temporarily unavailable. */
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
    mirrorAgentManifest: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The signed mirror manifest. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MirrorManifest"];
                };
            };
            /** @description Missing or invalid mirror agent token. */
            401: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The mirror agent token has been revoked or is not allowed to fetch manifests. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The mirrors service is temporarily unavailable. */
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
    mirrorAgentPurgeAck: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["MirrorPurgeAckRequest"];
            };
        };
        responses: {
            /** @description Purge acknowledgement recorded. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MirrorPurgeAckResponse"];
                };
            };
            /** @description The purge acknowledgement fails validation. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Missing or invalid mirror agent token. */
            401: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The mirror agent token has been revoked or is not allowed to acknowledge purges. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The mirrors service is temporarily unavailable. */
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
