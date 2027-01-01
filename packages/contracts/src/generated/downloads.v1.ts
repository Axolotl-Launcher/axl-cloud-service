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
    "/v1/mirror-agent/artifacts": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Report per-artifact availability
         * @description Additive extension endpoint recording per-artifact availability independently of the heartbeat document. Reports that fail validation are rejected as a whole; accepted reports update mirror artifact state and are returned with the acknowledged report count.
         */
        post: operations["mirrorAgentArtifacts"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/mirrors": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List mirrors
         * @description Lists every registered mirror with derived health and artifact counts. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `mirrors` role.
         */
        get: operations["adminListMirrors"];
        put?: never;
        /**
         * Register a mirror
         * @description Registers a managed or static mirror and returns the mirror together with a freshly generated one-time agent token. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `mirrors` role.
         */
        post: operations["adminCreateMirror"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/mirrors/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Mirror identifier, for example `mir_0123456789abcdef01234567`. */
                id: string;
            };
            cookie?: never;
        };
        /**
         * Get a mirror
         * @description Returns one registered mirror with derived health and artifact counts. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `mirrors` role.
         */
        get: operations["adminGetMirror"];
        put?: never;
        post?: never;
        /**
         * Delete a mirror
         * @description Permanently deletes a registered mirror and records an audit entry. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `mirrors` role.
         */
        delete: operations["adminDeleteMirror"];
        options?: never;
        head?: never;
        /**
         * Update a mirror
         * @description Updates the supplied mirror fields and increments the mirror revision. Supplying `rotate_token: true` also rotates the agent token and returns the new one-time token in the response. At least one field or `rotate_token: true` is required. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `mirrors` role.
         */
        patch: operations["adminPatchMirror"];
        trace?: never;
    };
    "/v1/admin/mirrors/{id}/token/rotate": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Mirror identifier. */
                id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Rotate a mirror agent token
         * @description Generates and stores a new agent token hash and returns the new token once in the response. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `mirrors` role.
         */
        post: operations["adminRotateMirrorToken"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/mirrors/{id}/artifacts": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Mirror identifier. */
                id: string;
            };
            cookie?: never;
        };
        /**
         * List artifacts reported by a mirror
         * @description Returns per-artifact state rows reported by the mirror agent, including purge timestamps when present. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `mirrors` role.
         */
        get: operations["adminListMirrorArtifacts"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/purges": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List pending artifact purges
         * @description Lists artifact purge requests not yet acknowledged by their mirror agent. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `mirrors` role.
         */
        get: operations["adminListPurges"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/revocations": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List pending artifact revocations
         * @description Alias of `GET /v1/admin/purges` returning artifact purge/revocation requests not yet acknowledged by their mirror agent. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `mirrors` role.
         */
        get: operations["adminListMirrorRevocations"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/audit": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List mirror administration audit entries
         * @description Lists administrative mirror mutation audit entries, optionally filtered by mirror identifier. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `mirrors` role.
         */
        get: operations["adminListMirrorAudit"];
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
        /** @description Periodic status report from a mirror agent. The optional `artifacts` array is an additive extension accepted alongside the contract fields. */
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
            /** @description Additive per-artifact state reports applied with the heartbeat before the response is computed. */
            artifacts?: components["schemas"]["MirrorAgentArtifactReport"][];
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
        /**
         * @description Kind of registered mirror.
         * @enum {string}
         */
        MirrorKind: "managed" | "static";
        /**
         * @description Reported availability state of an artifact on a mirror.
         * @enum {string}
         */
        MirrorArtifactState: "available" | "pending" | "failed" | "purged";
        /** @description Aggregate artifact state counts for a mirror. */
        MirrorArtifactCounts: {
            /** @description Total tracked artifacts. */
            total: number;
            /** @description Artifacts reported available. */
            available: number;
            /** @description Artifacts reported pending. */
            pending: number;
            /** @description Artifacts reported failed. */
            failed: number;
            /** @description Artifacts reported purged. */
            purged: number;
            /** @description Artifacts with an unacknowledged purge request. */
            pending_purge: number;
        };
        /** @description Registered download mirror without its agent token or token hash. */
        Mirror: {
            /** @description Stable mirror identifier. */
            id: string;
            /** @description Display name of the mirror. */
            name: string;
            /**
             * Format: uri
             * @description Public http(s) base URL used to construct artifact download URLs.
             */
            public_base_url: string;
            /** @description Configured region selectors (ISO 3166-1 alpha-2 or `*`). */
            regions: string[];
            /** @description Configured autonomous system numbers. */
            asns: number[];
            /** @description Configured ISP names. */
            isps: string[];
            /** @description Preference weight; higher values are preferred. */
            weight: number;
            /** @description Whether the mirror is eligible for selection. */
            enabled: boolean;
            kind: components["schemas"]["MirrorKind"];
            /** @description True while the mirror has contacted the service within the heartbeat TTL. */
            healthy: boolean;
            /**
             * Format: date-time
             * @description Last manifest or heartbeat contact; null when never seen.
             */
            last_seen_at: string | null;
            /** @description Last reported agent version; null when unknown. */
            agent_version: string | null;
            /**
             * Format: int64
             * @description Last reported storage capacity in bytes; null when unknown.
             */
            capacity_bytes: number | null;
            /**
             * Format: int64
             * @description Last reported storage usage in bytes; null when unknown.
             */
            used_bytes: number | null;
            /**
             * Format: date-time
             * @description Time the mirror was registered.
             */
            created_at: string;
            /**
             * Format: date-time
             * @description Time the mirror was last updated.
             */
            updated_at: string;
            /** @description Monotonic mirror revision used for optimistic concurrency. */
            revision: number;
            artifact_counts: components["schemas"]["MirrorArtifactCounts"];
        };
        /** @description Mirror document with an optional one-time agent token. */
        MirrorResponse: {
            mirror: components["schemas"]["Mirror"];
            /** @description One-time mirror agent token; present only when the mirror was created or its token was rotated. */
            token?: string;
        };
        /** @description Registered mirrors. */
        MirrorList: {
            mirrors: components["schemas"]["Mirror"][];
        };
        /** @description Document used to register a mirror. */
        MirrorCreateRequest: {
            /** @description Display name of the mirror. */
            name: string;
            /**
             * Format: uri
             * @description Absolute http(s) base URL without query, fragment or userinfo; trailing slashes are trimmed.
             */
            public_base_url: string;
            /** @description Region selectors; two-letter country codes or `*`, normalized to upper case. */
            regions?: string[];
            /** @description Autonomous system numbers. */
            asns?: number[];
            /** @description ISP names, deduplicated case-insensitively. */
            isps?: string[];
            /** @description Preference weight; higher values are preferred. Defaults to `100`. */
            weight?: number;
            /** @description Whether the mirror is eligible for selection. Defaults to `true`. */
            enabled?: boolean;
            /** @description Mirror kind; defaults to `managed`. */
            kind?: components["schemas"]["MirrorKind"] | null;
        };
        /** @description Partial mirror update. At least one field or `rotate_token: true` is required; omitted fields are unchanged. */
        MirrorPatchRequest: {
            /** @description Display name of the mirror. */
            name?: string;
            /**
             * Format: uri
             * @description Absolute http(s) base URL without query, fragment or userinfo.
             */
            public_base_url?: string;
            /** @description Region selectors; two-letter country codes or `*`. */
            regions?: string[];
            /** @description Autonomous system numbers. */
            asns?: number[];
            /** @description ISP names, deduplicated case-insensitively. */
            isps?: string[];
            /** @description Preference weight; higher values are preferred. */
            weight?: number;
            /** @description Whether the mirror is eligible for selection. */
            enabled?: boolean;
            kind?: components["schemas"]["MirrorKind"];
            /** @description When true, generates a new agent token and returns it once in the response. */
            rotate_token?: boolean;
        };
        /** @description State of one artifact reported by a mirror agent. */
        MirrorArtifact: {
            /** @description Stable artifact identifier. */
            artifact_id: string;
            /**
             * @description Version the artifact belongs to.
             * @example 1.9.4
             */
            version: string;
            /** @description File name of the artifact. */
            filename: string;
            state: components["schemas"]["MirrorArtifactState"];
            /**
             * Format: date-time
             * @description Time of the last state report.
             */
            reported_at: string;
            /**
             * Format: date-time
             * @description Time a purge was requested; null when no purge is pending.
             */
            purge_requested_at: string | null;
            /**
             * Format: date-time
             * @description Time the purge was acknowledged; null when not purged.
             */
            purged_at: string | null;
        };
        /** @description Artifact state rows for one mirror. */
        MirrorArtifactsResponse: {
            /** @description Mirror identifier. */
            mirror_id: string;
            artifacts: components["schemas"]["MirrorArtifact"][];
        };
        /** @description Artifact purge request not yet acknowledged by the mirror agent. */
        PendingPurge: {
            /** @description Mirror identifier. */
            mirror_id: string;
            /** @description Mirror display name. */
            mirror_name: string;
            /** @description Artifact identifier. */
            artifact_id: string;
            /** @description Version the artifact belongs to. */
            version: string;
            /** @description File name of the artifact. */
            filename: string;
            state: components["schemas"]["MirrorArtifactState"];
            /**
             * Format: date-time
             * @description Time the purge was requested.
             */
            purge_requested_at: string;
            /**
             * Format: date-time
             * @description Time of the last agent state report.
             */
            reported_at: string;
        };
        /** @description Pending artifact purge/revocation requests. */
        PendingPurgeList: {
            items: components["schemas"]["PendingPurge"][];
        };
        /** @description One administrative mirror mutation audit entry. */
        MirrorAuditEntry: {
            /**
             * Format: int64
             * @description Audit entry identifier.
             */
            id: number;
            /** @description Operator recorded for the mutation. */
            actor: string;
            /**
             * @description Mutation action name.
             * @example create_mirror
             * @example update_mirror
             * @example rotate_token
             * @example delete_mirror
             */
            action: string;
            /** @description Affected mirror identifier. */
            mirror_id: string;
            /** @description Mirror view snapshot before the mutation; omitted when not applicable. */
            before?: {
                [key: string]: unknown;
            };
            /** @description Mirror view snapshot after the mutation; omitted when not applicable. */
            after?: {
                [key: string]: unknown;
            };
            /**
             * Format: date-time
             * @description Time the audit entry was recorded.
             */
            created_at: string;
        };
        /** @description Mirror administration audit entries ordered newest first. */
        MirrorAuditList: {
            items: components["schemas"]["MirrorAuditEntry"][];
        };
        /** @description Per-artifact state report accepted from a mirror agent. */
        MirrorAgentArtifactReport: {
            /** @description Stable artifact identifier. */
            artifact_id: string;
            state: components["schemas"]["MirrorArtifactState"];
            /** @description Version the artifact belongs to; known catalog ids use the catalog value. */
            version?: string;
            /** @description File name of the artifact; known catalog ids use the catalog value. */
            filename?: string;
            /**
             * Format: int64
             * @description Size of the artifact in bytes; omitted or null when unknown.
             */
            size_bytes?: number;
            /** @description Lowercase hexadecimal SHA-256 digest when reported. */
            sha256?: string;
            /** @description Last synchronization error message when the report failed. */
            error?: string;
        };
        /** @description Batch of per-artifact state reports from a mirror agent. */
        MirrorAgentArtifactsRequest: {
            /** @description Artifact reports; duplicate artifact identifiers keep the last report. */
            artifacts: components["schemas"]["MirrorAgentArtifactReport"][];
        };
        /** @description Acknowledgement of an artifact report batch. */
        MirrorAgentArtifactsResponse: {
            /**
             * Format: date-time
             * @description Server time when the reports were processed.
             */
            server_time: string;
            /** @description Whether the reports were applied. */
            acknowledged: boolean;
            /** @description Number of accepted artifact reports. */
            reported: number;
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
    mirrorAgentArtifacts: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["MirrorAgentArtifactsRequest"];
            };
        };
        responses: {
            /** @description Artifact reports were applied. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MirrorAgentArtifactsResponse"];
                };
            };
            /** @description The artifact report payload fails validation. */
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
            /** @description The mirror agent token has been revoked or is not allowed to report artifacts. */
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
    adminListMirrors: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description All registered mirrors. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MirrorList"];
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
            /** @description The authenticated principal lacks the `mirrors` role. */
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
    adminCreateMirror: {
        parameters: {
            query?: never;
            header?: {
                /** @description Operator recorded in the audit log; defaults to `admin`. */
                "X-Axl-Operator"?: string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["MirrorCreateRequest"];
            };
        };
        responses: {
            /** @description The mirror was registered; `token` is shown only in this response. */
            201: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MirrorResponse"];
                };
            };
            /** @description The mirror document or operator header fails validation. */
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
            /** @description The authenticated principal lacks the `mirrors` role. */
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
    adminGetMirror: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Mirror identifier, for example `mir_0123456789abcdef01234567`. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The mirror document; no agent token is returned. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MirrorResponse"];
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
            /** @description The authenticated principal lacks the `mirrors` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No mirror exists with this identifier. */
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
    adminDeleteMirror: {
        parameters: {
            query?: never;
            header?: {
                /** @description Operator recorded in the audit log; defaults to `admin`. */
                "X-Axl-Operator"?: string;
            };
            path: {
                /** @description Mirror identifier, for example `mir_0123456789abcdef01234567`. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The mirror was deleted. */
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
            /** @description The authenticated principal lacks the `mirrors` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No mirror exists with this identifier. */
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
    adminPatchMirror: {
        parameters: {
            query?: never;
            header?: {
                /** @description Optional current revision entity tag (`"3"`, `W/"3"` or a bare revision); `*` skips the revision check. A mismatched revision returns `409 revision_conflict`. */
                "If-Match"?: string;
                /** @description Operator recorded in the audit log; defaults to `admin`. */
                "X-Axl-Operator"?: string;
            };
            path: {
                /** @description Mirror identifier, for example `mir_0123456789abcdef01234567`. */
                id: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["MirrorPatchRequest"];
            };
        };
        responses: {
            /** @description The updated mirror; includes `token` only when rotated. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MirrorResponse"];
                };
            };
            /** @description The patch, `If-Match` header or operator header fails validation. */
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
            /** @description The authenticated principal lacks the `mirrors` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No mirror exists with this identifier. */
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
    adminRotateMirrorToken: {
        parameters: {
            query?: never;
            header?: {
                /** @description Operator recorded in the audit log; defaults to `admin`. */
                "X-Axl-Operator"?: string;
            };
            path: {
                /** @description Mirror identifier. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The updated mirror with the new one-time token. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MirrorResponse"];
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
            /** @description The authenticated principal lacks the `mirrors` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No mirror exists with this identifier. */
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
    adminListMirrorArtifacts: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Mirror identifier. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Artifact state rows for the mirror. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MirrorArtifactsResponse"];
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
            /** @description The authenticated principal lacks the `mirrors` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No mirror exists with this identifier. */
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
    adminListPurges: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Pending purge requests. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PendingPurgeList"];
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
            /** @description The authenticated principal lacks the `mirrors` role. */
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
    adminListMirrorRevocations: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Pending revocation/purge requests. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PendingPurgeList"];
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
            /** @description The authenticated principal lacks the `mirrors` role. */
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
    adminListMirrorAudit: {
        parameters: {
            query?: {
                /** @description Only return audit entries for this mirror identifier. */
                mirror_id?: string;
                /** @description Maximum number of audit entries to return. */
                limit?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Audit entries ordered newest first. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MirrorAuditList"];
                };
            };
            /** @description The `limit` query parameter is out of range. */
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
            /** @description The authenticated principal lacks the `mirrors` role. */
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
