// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later
// Generated from spec/updates.v1.yaml by scripts/generate.ts. Do not edit.
export interface paths {
    "/api/health": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Report process health
         * @description Lightweight liveness probe served by the updates service.
         */
        get: operations["getHealth"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/latest": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Return the legacy Tauri updater manifest
         * @description Legacy `/latest` endpoint. Request headers take precedence over query parameters and an empty header falls back to the matching query parameter. Defaults: channel `release`, no platform filter, no current version filter. `release` selects the highest published stable version; `beta` selects the highest published stable or beta prerelease. When a current version is supplied only newer versions are considered; revoked versions never participate. Only updater artifacts with a non-empty signature and valid metadata are exposed. Responds `204` when no suitable update exists and `304` when `If-None-Match` matches the current ETag.
         */
        get: operations["getLatestManifest"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/versions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List legacy version documents
         * @description Legacy compatibility endpoint returning every catalog version with its artifacts ordered by SemVer descending.
         */
        get: operations["listLegacyVersions"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/versions/{version}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        /**
         * Get a legacy version document
         * @description Legacy compatibility endpoint returning one version and its artifacts.
         */
        get: operations["getLegacyVersion"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/downloads/latest": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List downloads for the latest published version
         * @description Legacy download catalog for the highest published release or beta version that yields at least one downloadable artifact. Responds `204` when no suitable version exists. `include_revoked=true` requires an admin bearer token.
         */
        get: operations["getLegacyDownloadLatest"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/downloads/{version}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        /**
         * List downloads for a published version
         * @description Legacy download catalog for a published version. Revoked versions are only returned when `include_revoked=true` with an admin bearer token.
         */
        get: operations["getLegacyDownloadVersion"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/updates/check": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Check for an update for a client context
         * @description Returns the recommended update, rollout/rollback repair instructions and active revocation notices for the client context supplied through the `X-Axl-*` request headers. Missing or invalid context fields yield a `400` `ClientContextError` listing the offending fields.
         */
        get: operations["checkForUpdate"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/updates/recheck": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Recheck a staged update before installation
         * @description Verifies immediately before installation that the staged target version and artifact are still installable. It returns `installable: false` with a reason when the release was revoked, the recommendation changed, the artifact is no longer available, or the artifact cannot be verified.
         */
        post: operations["recheckUpdate"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/updates/notices": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List active revocation notices for a client
         * @description Returns revocation notices for the supplied version and channel so an installed launcher can warn users even when no newer version is recommended.
         */
        get: operations["listUpdateNotices"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/admin/versions/{version}/revoke": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Revoke a version through the legacy admin API
         * @description Legacy administration endpoint marking a version as revoked and recording an audit entry. Accepts the static admin bearer token or an OIDC access token carrying the `release` role.
         */
        post: operations["legacyAdminRevokeVersion"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/admin/versions/{version}/restore": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Restore a revoked version through the legacy admin API
         * @description Legacy administration endpoint restoring a revoked version to published status when its artifacts validate. Accepts the static admin bearer token or an OIDC access token carrying the `release` role.
         */
        post: operations["legacyAdminRestoreVersion"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/admin/versions/{version}/force-update": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /**
         * Set force-update on a version through the legacy admin API
         * @description Legacy administration endpoint enabling or disabling forced updates on a published or revoked version. Accepts the static admin bearer token or an OIDC access token carrying the `release` role.
         */
        patch: operations["legacyAdminForceUpdateVersion"];
        trace?: never;
    };
    "/api/admin/versions/{version}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Delete a version through the legacy admin API
         * @description Legacy administration endpoint deleting a version and recording an audit entry. Accepts the static admin bearer token or an OIDC access token carrying the `release` role.
         */
        delete: operations["legacyAdminDeleteVersion"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/admin/versions/{version}/cleanup": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Clean up a deleted version through the legacy admin API
         * @description Legacy administration endpoint idempotently acknowledging cleanup for a version that no longer exists in the catalog. Accepts the static admin bearer token or an OIDC access token carrying the `release` role.
         */
        post: operations["legacyAdminCleanupVersion"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/admin/audit-logs": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List legacy administration audit logs
         * @description Legacy administration endpoint returning audit log entries newest first. Accepts the static admin bearer token or an OIDC access token carrying the `release` role.
         */
        get: operations["legacyAdminListAuditLogs"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/admin/stats": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Legacy statistics stub
         * @description Legacy administration statistics endpoint. Statistics are not yet implemented and always respond `501 not_implemented`. Accepts the static admin bearer token or an OIDC access token carrying the `release` role.
         */
        get: operations["legacyAdminStatsStub"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/versions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List versions for administration
         * @description Lists release catalog versions in every status with cursor pagination. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `release` role.
         */
        get: operations["adminListVersions"];
        put?: never;
        /**
         * Create a draft version
         * @description Creates a new release catalog version in `draft` status with revision 1. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `release` role.
         */
        post: operations["adminCreateVersion"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/versions/{version}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string, for example `1.9.4` or `1.10.0-beta.1`. */
                version: string;
            };
            cookie?: never;
        };
        /**
         * Get a version for administration
         * @description Returns the full version detail including artifacts, rollout plans, release tasks, readiness and the current revision. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `release` role.
         */
        get: operations["adminGetVersion"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /**
         * Update a version
         * @description Updates the supplied fields of a version and increments its revision. The version string itself is immutable. Requires `If-Match` to match the current revision. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `release` role.
         */
        patch: operations["adminUpdateVersion"];
        trace?: never;
    };
    "/v1/admin/versions/{version}/tasks": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string, for example `1.9.4`. */
                version: string;
            };
            cookie?: never;
        };
        /**
         * List release tasks for a version
         * @description Returns the asynchronous release pipeline tasks for a version in position order. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `release` role.
         */
        get: operations["adminListVersionTasks"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/versions/{version}/readiness": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string, for example `1.9.4`. */
                version: string;
            };
            cookie?: never;
        };
        /**
         * Get release readiness for a version
         * @description Returns task and per-platform artifact readiness for the version. The version is ready only when every required task succeeded and every represented platform has at least one ready artifact. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `release` role.
         */
        get: operations["adminGetVersionReadiness"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/tasks/{id}/retry": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Release task identifier. */
                id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Retry a failed release task
         * @description Resets a failed release task to `pending` so the release publisher worker can run it again, and records an audited `task_retry` entry. Only failed tasks of versions in `pending` status can be retried. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `release` role.
         */
        post: operations["adminRetryReleaseTask"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/versions/{version}/plans": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string, for example `1.9.4`. */
                version: string;
            };
            cookie?: never;
        };
        /**
         * List rollout plans for a version
         * @description Lists the rollout plan of every channel/platform/package-kind tuple configured for the version. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `release` role.
         */
        get: operations["adminListVersionPlans"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/versions/{version}/plans/{channel}/{platform}/{package_kind}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string, for example `1.9.4`. */
                version: string;
                /** @description Release channel of the rollout plan. */
                channel: components["schemas"]["UpdateChannel"];
                /** @description Operating system of the rollout plan. */
                platform: components["schemas"]["UpdatePlatform"];
                /** @description Package kind of the rollout plan, for example `installer`, `portable` or `system_managed`. */
                package_kind: string;
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Create or replace a rollout plan
         * @description Creates or replaces the rollout plan for one version/channel/platform/ package-kind tuple. `priority_rate_bp` must be greater than or equal to `normal_rate_bp` (both are basis points between 0 and 10000). Rollout is monotonic: bucket assignment is stable per `install_id`, so raising a rate only adds clients and never removes clients that were already selected. Requires `If-Match` to match the current version revision. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `release` role.
         */
        put: operations["adminPutVersionPlan"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/versions/{version}/revoke": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string, for example `1.9.4`. */
                version: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Revoke a version
         * @description Marks the version as `revoked` and stops recommending it. Revocation is terminal for the version string. Requires `If-Match` to match the current revision. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `release` role.
         */
        post: operations["adminRevokeVersion"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/min-supported": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List minimum-supported version rules
         * @description Lists every minimum-supported version rule ordered by channel, target and package kind. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `release` role.
         */
        get: operations["adminListMinSupported"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/min-supported/{channel}/{target}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Release channel of the minimum-supported rule. */
                channel: components["schemas"]["UpdateChannel"];
                /** @description Platform target identifier, for example `windows-x86_64` or `darwin-aarch64`. */
                target: string;
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Set the minimum supported version for a channel and target
         * @description Creates or replaces the minimum-supported version rule. Clients below `min_version` are told that an upgrade is required. Requires `If-Match` to match the current rule revision; use `"0"` when creating a rule that does not exist yet. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `release` role.
         */
        put: operations["adminPutMinSupported"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/min-supported/{channel}/{platform}/{package_kind}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Release channel of the minimum-supported rule. */
                channel: components["schemas"]["UpdateChannel"];
                /** @description Platform of the minimum-supported rule. */
                platform: components["schemas"]["UpdatePlatform"];
                /** @description Package kind the rule applies to, for example `installer`. */
                package_kind: string;
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Set the minimum supported version for a channel, platform and package kind
         * @description Creates or replaces the minimum-supported version rule for a specific package kind. Clients below `min_version` are told that an upgrade is required. Requires `If-Match` to match the current rule revision; use `"0"` when creating a rule that does not exist yet. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `release` role.
         */
        put: operations["adminPutMinSupportedPackageKind"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/webhooks/github": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Receive a GitHub release webhook
         * @description Receives GitHub release events verified with the HMAC-SHA256 signature in `X-Hub-Signature-256` over the raw request body. Unrecognized events are acknowledged and ignored. A recognized release becomes a draft version: a non-prerelease SemVer tag creates a release draft, while a prerelease or an authorized tag rule creates a beta or canary draft.
         */
        post: operations["receiveGithubWebhook"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/webhook/release": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Receive a legacy signed release webhook
         * @description Legacy release ingestion endpoint. Verifies `X-Webhook-Timestamp` and the HMAC-SHA256 `X-Webhook-Signature` over `timestamp + "." + rawBody` using `WEBHOOK_SECRET` (or `GITHUB_WEBHOOK_SECRET`). Drafts, ignored versions and duplicates are acknowledged with `202`; a recognized release creates a pending version with release tasks. Optionally maps explicit artifact metadata from `catalog`.
         */
        post: operations["receiveLegacyReleaseWebhook"];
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
        /** @description A client context field that failed validation. */
        InvalidField: {
            /** @description Name of the offending header or body field, for example `X-Axl-Version`. */
            field: string;
            /** @description Human-readable reason the value was rejected. */
            reason: string;
        };
        /** @description Validation error for client context headers or recheck bodies. The envelope error code is `invalid_client_context`. */
        ClientContextError: components["schemas"]["ErrorEnvelope"] & {
            /** @description Required context fields that were absent or empty. */
            missing_fields?: string[];
            /** @description Context fields that were present but failed validation. */
            invalid_fields?: components["schemas"]["InvalidField"][];
        };
        /**
         * @description Release channel.
         * @enum {string}
         */
        UpdateChannel: "release" | "beta" | "canary";
        /**
         * @description Operating system identifier used by Project-Sundial clients.
         * @enum {string}
         */
        UpdatePlatform: "windows" | "linux" | "darwin";
        /**
         * @description CPU architecture identifier.
         * @enum {string}
         */
        UpdateArch: "x86_64" | "aarch64";
        /**
         * @description How the recommended version should be installed.
         * @enum {string}
         */
        UpgradeMethod: "in_app_updater" | "external_installer" | "system_managed";
        /** @description Health probe response. */
        HealthResponse: {
            /**
             * @description Always `ok` when the process is healthy.
             * @enum {string}
             */
            status: "ok";
            /**
             * @description Service identifier.
             * @enum {string}
             */
            service: "axl-updates";
        };
        /** @description Update payload for one Tauri target platform. */
        TauriPlatformTarget: {
            /** @description Non-empty Tauri updater signature for the payload. */
            signature: string;
            /**
             * Format: uri
             * @description Download URL of the updater payload.
             */
            url: string;
        };
        /** @description Legacy Tauri updater manifest returned by `/latest`. */
        TauriManifest: {
            /**
             * @description Version offered to the client.
             * @example 1.9.4
             */
            version: string;
            /** @description Release notes for the offered version. */
            notes: string;
            /**
             * Format: date-time
             * @description Publication timestamp in RFC 3339 format.
             */
            pub_date: string;
            /**
             * Format: date-time
             * @description Catalog publication timestamp in RFC 3339 format.
             */
            published_at: string;
            /** @description Whether the client must install this update. */
            force_update: boolean;
            /** @description Map from Tauri target platform identifier (`windows-x86_64`, `windows-aarch64`, `linux-x86_64`, `linux-aarch64`, `darwin-x86_64`, `darwin-aarch64`) to its signed payload. */
            platforms: {
                [key: string]: components["schemas"]["TauriPlatformTarget"];
            };
        };
        /** @description A downloadable artifact belonging to a recommended version. */
        UpdateArtifact: {
            /** @description Stable artifact identifier. */
            id: string;
            /**
             * @description Artifact kind, for example `installer`, `portable`, `updater` or `checksum`.
             * @example updater
             */
            kind: string;
            platform: components["schemas"]["UpdatePlatform"];
            arch: components["schemas"]["UpdateArch"];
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
            /** @description Optional updater signature for the artifact. */
            signature?: string;
            /**
             * Format: uri
             * @description Download URL of the artifact.
             */
            url: string;
            /**
             * Format: uri
             * @description Optional stable permalink that resolves to a signed download source.
             */
            download_resolve_url?: string;
        };
        /** @description The version and artifacts recommended for the client context. */
        UpdateRecommendation: {
            /**
             * @description Recommended version in normalized SemVer format.
             * @example 1.10.0
             */
            version: string;
            /** @description Localized release title. */
            title: string;
            /** @description Localized release notes in Markdown. */
            notes: string;
            /**
             * Format: int64
             * @description Total download size of the recommended artifacts in bytes.
             */
            size_bytes: number;
            upgrade_method: components["schemas"]["UpgradeMethod"];
            /**
             * Format: uri
             * @description Optional URL with upgrade instructions.
             */
            instructions_url?: string;
            /** @description Optional localized one-line hint shown next to the update action. */
            upgrade_hint?: string;
            /** @description Artifacts the client may download for this recommendation. */
            artifacts: components["schemas"]["UpdateArtifact"][];
            /**
             * Format: date-time
             * @description Time the recommended version was published.
             */
            published_at: string;
        };
        /** @description Rollback or repair guidance when the installed version is no longer acceptable. */
        RepairBlock: {
            /** @description Whether an automated repair path is available. */
            available: boolean;
            /** @description Localized explanation of why a repair is offered. */
            message: string;
            /**
             * Format: uri
             * @description Optional URL with repair instructions.
             */
            help_url?: string;
            /**
             * Format: uri
             * @description Optional URL for manually downloading a repair build.
             */
            manual_download_url?: string;
        };
        /** @description Notice about a revoked version that may affect the client. */
        RevocationNotice: {
            /**
             * @description Revoked version the notice applies to.
             * @example 1.9.1
             */
            version: string;
            /** @description Localized notice title. */
            title: string;
            /** @description Localized description of the impact on affected users. */
            impact: string;
            /** @description Localized guidance on what the user should do. */
            remediation: string;
            /**
             * Format: uri
             * @description Optional URL of the full security advisory or incident report.
             */
            advisory_url?: string;
        };
        RevocationNoticeList: {
            notices: components["schemas"]["RevocationNotice"][];
        };
        /** @description Result of a client update check. */
        UpdateCheckResponse: {
            /** @description Echo of the version supplied by the client. */
            current_version: string;
            channel: components["schemas"]["UpdateChannel"];
            /** @description Recommended update, or null when no update is available for the context. */
            recommended: components["schemas"]["UpdateRecommendation"] | null;
            /** @description Whether the update is mandatory. */
            force_update: boolean;
            /** @description Repair guidance when the installed version must be replaced or repaired, otherwise null. */
            repair: components["schemas"]["RepairBlock"] | null;
            /** @description Active revocation notices relevant to the client context. */
            notices: components["schemas"]["RevocationNotice"][];
            /** @description Opaque catalog revision; changes whenever the recommendation inputs change. */
            revision: string;
            /**
             * Format: date-time
             * @description Server time when the decision was computed.
             */
            checked_at: string;
        };
        /** @description Staged update to verify before installation. */
        RecheckRequest: {
            /**
             * @description Version the client is about to install.
             * @example 1.10.0
             */
            target_version: string;
            /** @description Lowercase hexadecimal SHA-256 digest of the staged artifact. */
            artifact_sha256: string;
        };
        /**
         * @description Why a staged update is no longer installable.
         * @enum {string}
         */
        RecheckReason: "revoked" | "recommendation_changed" | "artifact_unavailable" | "unverifiable";
        RecheckResponse: {
            /** @description Whether the staged update may be installed now. */
            installable: boolean;
            reason?: components["schemas"]["RecheckReason"];
            /** @description Latest recommendation when one exists; may differ from the staged update. */
            recommendation?: components["schemas"]["UpdateRecommendation"] | null;
            /** @description Active revocation notices relevant to the client context. */
            notices?: components["schemas"]["RevocationNotice"][];
            /**
             * Format: date-time
             * @description Server time when the decision was computed.
             */
            checked_at: string;
        };
        /**
         * @description Lifecycle status of a release catalog version.
         * @enum {string}
         */
        VersionStatus: "draft" | "pending" | "published" | "revoked";
        /** @description Metadata of an artifact attached to a version. */
        ArtifactSummary: {
            /** @description Stable artifact identifier. */
            id: string;
            /**
             * @description Artifact kind, for example `installer`, `portable`, `updater` or `signature`.
             * @example installer
             */
            kind: string;
            platform: components["schemas"]["UpdatePlatform"];
            arch: components["schemas"]["UpdateArch"];
            /** @description File name of the artifact. */
            filename: string;
            /**
             * Format: int64
             * @description Size of the artifact in bytes.
             */
            size_bytes: number;
            /** @description Lowercase hexadecimal SHA-256 digest of the artifact. */
            sha256: string;
            /** @description Optional updater signature for the artifact. */
            signature?: string;
        };
        /** @description Release catalog version summary. */
        VersionSummary: {
            /**
             * @description Normalized SemVer version string.
             * @example 1.9.4
             */
            version: string;
            /** @description Release title. */
            title: string;
            /** @description Release notes in Markdown. */
            notes: string;
            status: components["schemas"]["VersionStatus"];
            /** @description Release channels the version belongs to. */
            channels: components["schemas"]["UpdateChannel"][];
            /**
             * Format: date-time
             * @description Time of publication; null while the version is a draft or pending.
             */
            published_at: string | null;
            /**
             * Format: date-time
             * @description Time of revocation; null or omitted when the version has not been revoked.
             */
            revoked_at?: string | null;
            /** @description Monotonic document revision used for optimistic concurrency (`If-Match`). */
            revision: number;
            /** @description Artifacts attached to the version. */
            artifacts: components["schemas"]["ArtifactSummary"][];
        };
        /**
         * @description Lifecycle state of a release pipeline task.
         * @enum {string}
         */
        ReleaseTaskState: "pending" | "running" | "succeeded" | "failed";
        /** @description Asynchronous release pipeline task attached to a version. */
        ReleaseTask: {
            /** @description Stable release task identifier. */
            id: string;
            /**
             * @description Version the task belongs to.
             * @example 1.9.4
             */
            version: string;
            /**
             * @description Task plugin name, for example `assets.stage`, `artifact.verify` or `assets.prune`.
             * @example assets.stage
             */
            plugin: string;
            /** @description Execution order of the task within the version pipeline. */
            position: number;
            /** @description Whether the task must succeed for the version to be ready. */
            required: boolean;
            state: components["schemas"]["ReleaseTaskState"];
            /** @description Number of execution attempts started for the task. */
            attempts: number;
            /** @description Last error message recorded for the task; empty when none. */
            last_error: string;
            /** @description Captured task log output. */
            log: string;
            /**
             * Format: date-time
             * @description Time the task was created.
             */
            created_at: string;
            /**
             * Format: date-time
             * @description Time the task was last updated.
             */
            updated_at: string;
            /**
             * Format: date-time
             * @description Time the task finished; omitted while the task has not finished.
             */
            finished_at?: string;
        };
        /** @description Release tasks of a version. */
        ReleaseTaskList: {
            /** @description Release tasks ordered by position. */
            tasks: components["schemas"]["ReleaseTask"][];
        };
        /** @description Artifact readiness summary for one platform. */
        PlatformReadiness: {
            /** @description Number of artifacts represented for the platform. */
            artifacts: number;
            /** @description Number of artifacts marked ready for the platform. */
            ready_artifacts: number;
            /** @description True when at least one artifact for the platform is ready. */
            ready: boolean;
        };
        /** @description Task and per-platform artifact readiness summary for a version. */
        VersionReadiness: {
            /**
             * @description Normalized SemVer version string.
             * @example 1.9.4
             */
            version: string;
            status: components["schemas"]["VersionStatus"];
            /** @description True when every required task succeeded and every represented platform has at least one ready artifact. */
            ready: boolean;
            /** @description Number of required tasks for the version. */
            required_tasks: number;
            /** @description Number of required tasks that succeeded. */
            required_succeeded: number;
            /** @description Release tasks ordered by position. */
            tasks: components["schemas"]["ReleaseTask"][];
            /** @description Readiness summary keyed by platform identifier. */
            platforms: {
                [key: string]: components["schemas"]["PlatformReadiness"];
            };
        };
        /** @description Full release catalog version detail returned by the administration endpoint. */
        VersionDetail: {
            /**
             * @description Normalized SemVer version string.
             * @example 1.9.4
             */
            version: string;
            /** @description Release title. */
            title: string;
            /** @description Release notes in Markdown. */
            notes: string;
            status: components["schemas"]["VersionStatus"];
            /** @description Whether clients are forced to update to this version. */
            force_update: boolean;
            /** @description Optional minimum version clients may update from; null when unrestricted. */
            minimum_version: string | null;
            /** @description Release channels the version belongs to. */
            channels: components["schemas"]["UpdateChannel"][];
            /**
             * Format: date-time
             * @description Time of publication; null while the version is a draft or pending.
             */
            published_at: string | null;
            /**
             * Format: date-time
             * @description Time of revocation; null when the version has not been revoked.
             */
            revoked_at: string | null;
            /** @description Monotonic document revision used for optimistic concurrency (`If-Match`). */
            revision: number;
            /** @description Artifacts attached to the version. */
            artifacts: components["schemas"]["ArtifactSummary"][];
            /** @description Rollout plans configured for the version. */
            plans: components["schemas"]["ChannelPlan"][];
            /**
             * Format: date-time
             * @description Time the version was created.
             */
            created_at: string;
            /**
             * Format: date-time
             * @description Time the version was last updated.
             */
            updated_at: string;
            /** @description Optional operator reason recorded when the version was revoked. */
            revoke_reason?: string;
            /** @description Optional revocation notice title shown to clients. */
            revocation_title?: string;
            /** @description Optional revocation impact description shown to clients. */
            revocation_impact?: string;
            /** @description Optional revocation remediation guidance shown to clients. */
            revocation_remediation?: string;
            /**
             * Format: uri
             * @description Optional advisory URL included in revocation notices.
             */
            revocation_advisory_url?: string;
            /** @description Release pipeline tasks; omitted when the version has no tasks. */
            tasks?: components["schemas"]["ReleaseTask"][];
            readiness: components["schemas"]["VersionReadiness"];
        };
        /** @description Cursor-paginated version list for administrators. */
        VersionPage: {
            items: components["schemas"]["VersionSummary"][];
            /** @description Opaque cursor for the next page; null when there are no more results. */
            next_cursor: string | null;
        };
        /** @description Artifact metadata supplied when creating or updating a version. */
        ArtifactWrite: {
            /**
             * @description Artifact kind, for example `installer`, `portable` or `updater`.
             * @example installer
             */
            kind: string;
            platform: components["schemas"]["UpdatePlatform"];
            arch: components["schemas"]["UpdateArch"];
            /** @description File name of the artifact. */
            filename: string;
            /**
             * Format: int64
             * @description Size of the artifact in bytes.
             */
            size_bytes: number;
            /** @description Lowercase hexadecimal SHA-256 digest of the artifact. */
            sha256: string;
            /** @description Optional updater signature for the artifact. */
            signature?: string;
        };
        /** @description Document used to create a draft version. */
        VersionWrite: {
            /**
             * @description Normalized SemVer version string; immutable once created.
             * @example 1.9.4
             */
            version: string;
            /** @description Release title. */
            title: string;
            /** @description Release notes in Markdown. */
            notes: string;
            /** @description Release channels the version belongs to. */
            channels: components["schemas"]["UpdateChannel"][];
            /** @description Artifacts attached to the version. */
            artifacts?: components["schemas"]["ArtifactWrite"][];
        };
        /** @description Fields to update on a version; omitted fields are left unchanged. */
        VersionUpdate: {
            /** @description Release title. */
            title?: string;
            /** @description Release notes in Markdown. */
            notes?: string;
            /** @description Release channels the version belongs to. */
            channels?: components["schemas"]["UpdateChannel"][];
            /** @description Replacement artifact list. */
            artifacts?: components["schemas"]["ArtifactWrite"][];
        };
        /** @description Rollout plan for one version/channel/platform/package_kind tuple. `priority_rate_bp` must be greater than or equal to `normal_rate_bp`. Both rates are basis points between 0 and 10000. Rollout is monotonic: bucket assignment is stable per `install_id`, so raising a rate only adds clients and never removes previously selected clients. */
        ChannelPlanWrite: {
            /** @description Rollout rate in basis points (0–10000) for regular checks. */
            normal_rate_bp: number;
            /** @description Rollout rate in basis points (0–10000) for priority checks; must be >= `normal_rate_bp`. */
            priority_rate_bp: number;
            /** @description When true the plan is paused and selects no new clients. */
            paused: boolean;
        };
        /** @description Stored rollout plan for one version/channel/platform/package_kind tuple. */
        ChannelPlan: {
            /** @description Version the plan applies to. */
            version: string;
            channel: components["schemas"]["UpdateChannel"];
            platform: components["schemas"]["UpdatePlatform"];
            /**
             * @description Package kind the plan applies to.
             * @example installer
             */
            package_kind: string;
            /** @description Rollout rate in basis points for regular checks. */
            normal_rate_bp: number;
            /** @description Rollout rate in basis points for priority checks. */
            priority_rate_bp: number;
            /** @description Whether the plan is paused. */
            paused: boolean;
            /**
             * Format: date-time
             * @description Time of the last plan update.
             */
            updated_at: string;
        };
        VersionPlanList: {
            plans: components["schemas"]["ChannelPlan"][];
        };
        MinSupportedRuleWrite: {
            /**
             * @description Minimum supported version for the channel and target.
             * @example 1.8.0
             */
            min_version: string;
        };
        /** @description Minimum supported version rule for a channel and platform target. */
        MinSupportedRule: {
            channel: components["schemas"]["UpdateChannel"];
            /**
             * @description Platform target identifier, for example `windows-x86_64`.
             * @example windows-x86_64
             */
            target: string;
            /**
             * @description Minimum supported version in normalized SemVer format.
             * @example 1.8.0
             */
            min_version: string;
            /** @description Monotonic rule revision used for optimistic concurrency (`If-Match`). */
            revision: number;
            /**
             * Format: date-time
             * @description Time of the last rule update.
             */
            updated_at: string;
            /**
             * @description Package kind the rule applies to; omitted when the rule applies to every package kind (`*`).
             * @example installer
             */
            package_kind?: string;
        };
        /** @description All minimum-supported version rules stored by the service. */
        MinSupportedRuleList: {
            /** @description Rules ordered by channel, target and package kind. */
            rules: components["schemas"]["MinSupportedRule"][];
        };
        /** @description Legacy release webhook JSON payload. Unknown fields are ignored and the raw body is authenticated by timestamp and HMAC-SHA256 signature. */
        LegacyWebhookPayload: {
            /** @description Optional caller-supplied event identifier. */
            event_id?: string;
            /**
             * @description Normalized SemVer version; inferred from `tag` when omitted.
             * @example 1.9.4
             */
            version?: string;
            /** @description Git tag; must equal `version` or `v` + `version`. Defaults to `v` + `version`. */
            tag?: string;
            channel?: components["schemas"]["UpdateChannel"];
            /** @description Whether clients are forced to update to the ingested version. */
            force_update?: boolean;
            /** @description Release metadata embedded in the webhook payload. */
            release: {
                /**
                 * Format: int64
                 * @description Positive release identifier used for deduplication.
                 */
                id: number;
                /** @description Git tag of the release; must match `tag` when present. */
                tag_name?: string;
                /** @description Release title; defaults to `Axolotl <version>`. */
                name?: string;
                /** @description Release notes. */
                body?: string;
                /**
                 * Format: date-time
                 * @description Optional release publication timestamp.
                 */
                published_at?: string;
                /** @description Draft releases are acknowledged and ignored. */
                draft?: boolean;
                /** @description GitHub-style release assets used for automatic artifact classification. */
                assets?: ({
                    name?: string;
                    /** Format: int64 */
                    size?: number;
                    /** Format: uri */
                    browser_download_url?: string;
                    content_type?: string;
                    digest?: string;
                } & {
                    [key: string]: unknown;
                })[];
            } & {
                [key: string]: unknown;
            };
            /** @description Optional explicit artifact catalog overriding automatic asset classification. */
            catalog?: {
                /** @description Version the catalog applies to; mismatches fall back to asset classification. */
                version?: string;
                /** @description Optional catalog files with `filename`, nullable `size`, `sha256` and `downloadUrl`. */
                files?: {
                    [key: string]: unknown;
                }[];
                /** @description Optional catalog artifacts with `filename`, `kind`, `platform`, `architecture`, `targetPlatforms` / `target_platforms`, `signatureFilename` / `signature_filename`, `variant`, `display_name`, `sort_order` and `is_public`. */
                artifacts?: {
                    [key: string]: unknown;
                }[];
            } & {
                [key: string]: unknown;
            };
        } & {
            [key: string]: unknown;
        };
        /** @description Raw GitHub webhook JSON payload; validated against the HMAC-SHA256 signature. */
        GithubWebhookPayload: {
            /** @description GitHub webhook action, for example `published` or `prereleased`. */
            action?: string;
            /** @description Git reference of the release, for example `refs/tags/v1.9.4`. */
            ref?: string;
            /** @description GitHub release object embedded in the webhook payload. */
            release?: {
                [key: string]: unknown;
            };
        } & {
            [key: string]: unknown;
        };
        /** @description Acknowledgement of a release webhook delivery (GitHub or legacy). */
        GithubWebhookAccepted: {
            /**
             * @description Ingestion outcome: `accepted` created a pending version with release tasks, `duplicate` matched an existing release without creating new tasks, and `ignored` reports an event that does not create a release.
             * @enum {string}
             */
            status: "accepted" | "duplicate" | "ignored";
            /**
             * @description Version string for `accepted` and `duplicate` outcomes.
             * @example 1.9.4
             */
            version?: string;
            /**
             * Format: int64
             * @description Release identifier recorded for an `accepted` release.
             */
            release_id?: number;
            /**
             * @description Machine-readable reason for an `ignored` outcome.
             * @example draft
             * @example unrecognized_tag
             * @example no_artifacts
             */
            reason?: string;
            /** @description Optional GitHub delivery identifier retained for compatibility. */
            delivery_id?: string;
        };
        /**
         * @description Legacy launcher channel selector.
         * @enum {string}
         */
        LegacyUpdateChannel: "release" | "beta";
        /** @description Legacy artifact document embedded in version responses. */
        LegacyArtifact: {
            /** @description Legacy platform identifier, for example `windows` or `macos`. */
            platform: string;
            /** @description Legacy updater target identifiers. */
            target_platforms: string[];
            /** @description CPU architecture identifier. */
            architecture: string;
            /** @description Artifact kind. */
            kind: string;
            /** @description Artifact variant label. */
            variant: string;
            /** @description Display name of the artifact. */
            display_name: string;
            /** @description Sort order within the version. */
            sort_order: number;
            /** @description Whether the artifact is public. */
            is_public: boolean;
            /** @description File name of the artifact. */
            filename: string;
            /** @description Path relative to the distribution root. */
            relative_path: string;
            /**
             * Format: int64
             * @description Size of the artifact in bytes.
             */
            size: number;
            /** @description SHA-256 digest of the artifact. */
            sha256: string;
            /** @description Updater signature; null when not available. */
            signature: string | null;
            /** @description Companion signature file name; null when not available. */
            signature_filename: string | null;
            /** @description Content type served for the artifact. */
            content_type: string;
        };
        /** @description Legacy version document returned by `/api/versions*`. */
        LegacyVersion: {
            /** @description Normalized SemVer version string. */
            version: string;
            channel: components["schemas"]["LegacyUpdateChannel"];
            status: components["schemas"]["VersionStatus"];
            /** @description Release notes. */
            notes: string;
            /** @description Source release tag; empty when unknown. */
            release_tag: string;
            /** @description Source release identifier as a string; empty when unknown. */
            release_id: string;
            /**
             * Format: date-time
             * @description Publication time; null while not published.
             */
            published_at: string | null;
            /** @description Minimum version required to update; null when unrestricted. */
            minimum_version: string | null;
            /** @description Whether forced update is enabled. */
            force_update: boolean;
            artifacts: components["schemas"]["LegacyArtifact"][];
        };
        /** @description Legacy version list ordered by SemVer descending. */
        LegacyVersionList: {
            versions: components["schemas"]["LegacyVersion"][];
        };
        /** @description Legacy downloadable artifact entry. */
        LegacyDownload: {
            /** @description Stable artifact identifier. */
            id: string;
            /** @description Artifact kind. */
            kind: string;
            /** @description Legacy platform identifier. */
            platform: string;
            /** @description Legacy updater target identifiers. */
            target_platforms: string[];
            /** @description CPU architecture identifier. */
            architecture: string;
            /** @description Artifact variant label. */
            variant: string;
            /** @description Display label; display name when set, otherwise filename. */
            label: string;
            /** @description Display name of the artifact. */
            display_name: string;
            /** @description Sort order within the version. */
            sort_order: number;
            /** @description File name of the artifact. */
            filename: string;
            /**
             * Format: uri
             * @description Download URL for the artifact.
             */
            url: string;
            /**
             * Format: int64
             * @description Size of the artifact in bytes.
             */
            size: number;
            /** @description SHA-256 digest of the artifact. */
            sha256: string;
            /** @description Updater signature; null when not available. */
            signature: string | null;
            /** @description Companion signature file name; null when not available. */
            signature_filename: string | null;
        };
        /** @description Legacy download catalog for one version. */
        LegacyDownloadCatalog: {
            /** @description Version of the catalog. */
            version: string;
            channel: components["schemas"]["LegacyUpdateChannel"];
            status: components["schemas"]["VersionStatus"];
            /**
             * Format: date-time
             * @description Publication time; null while not published.
             */
            published_at: string | null;
            /** @description Whether forced update is enabled. */
            force_update: boolean;
            downloads: components["schemas"]["LegacyDownload"][];
        };
        /** @description Legacy admin request metadata; unknown fields are ignored. */
        LegacyAdminRequest: {
            /** @description Operator recorded in the audit log; defaults to `admin`. */
            operator?: string;
            /** @description Optional reason recorded in the audit log. */
            reason?: string;
        } & {
            [key: string]: unknown;
        };
        /** @description Legacy revoke request metadata and optional revocation notice. */
        LegacyRevokeRequest: {
            /** @description Operator recorded in the audit log; defaults to `admin`. */
            operator?: string;
            /** @description Optional reason recorded in the audit log. */
            reason?: string;
            /** @description Optional revocation notice fields; all values must be strings. */
            notice?: {
                /** @description Revocation notice title. */
                title?: string;
                /** @description Revocation impact description. */
                impact?: string;
                /** @description Remediation guidance. */
                remediation?: string;
                /**
                 * Format: uri
                 * @description Advisory URL.
                 */
                advisory_url?: string;
            };
        } & {
            [key: string]: unknown;
        };
        /** @description Legacy force-update request body. */
        LegacyForceUpdateRequest: {
            /** @description Whether forced update should be enabled. */
            force_update: boolean;
            /** @description Operator recorded in the audit log; defaults to `admin`. */
            operator?: string;
            /** @description Optional reason recorded in the audit log. */
            reason?: string;
        } & {
            [key: string]: unknown;
        };
        /** @description Result of a legacy revoke or restore operation. */
        LegacyStatusResponse: {
            /**
             * @description Resulting lifecycle status.
             * @enum {string}
             */
            status: "revoked" | "published";
            /** @description Affected version string. */
            version: string;
        };
        /** @description Result of a legacy force-update change. */
        LegacyForceUpdateResponse: {
            /** @description Affected version string. */
            version: string;
            status: components["schemas"]["VersionStatus"];
            /** @description Resulting force-update flag. */
            force_update: boolean;
            /** @description True when the requested flag already matched the current state. */
            idempotent: boolean;
        };
        /** @description Result of a legacy version deletion. */
        LegacyDeleteResponse: {
            /**
             * @description Always `deleted`.
             * @enum {string}
             */
            status: "deleted";
            /** @description Deleted version string. */
            version: string;
            /** @description Whether the delete was a no-op. */
            idempotent: boolean;
            /** @description Number of artifact rows deleted. */
            deleted_artifacts: number;
            /** @description Number of webhook event rows deleted. */
            deleted_webhook_events: number;
            /** @description Removed channel pointer map. */
            channel_pointers: {
                [key: string]: unknown;
            };
            /** @description Whether storage file cleanup remains pending. */
            files_cleanup_pending: boolean;
        };
        /** @description Result of a legacy cleanup acknowledgement. */
        LegacyCleanupResponse: {
            /**
             * @description Always `deleted`.
             * @enum {string}
             */
            status: "deleted";
            /** @description Cleaned-up version string. */
            version: string;
            /** @description Always true for cleanup. */
            idempotent: boolean;
            /** @description Whether storage file cleanup remains pending. */
            files_cleanup_pending: boolean;
        };
        /** @description One legacy administration audit log entry. */
        LegacyAuditLog: {
            /** @description Operator that performed the mutation. */
            operator: string;
            /** @description Action name, for example `revoke` or `update_version`. */
            action: string;
            /** @description Affected version string. */
            version: string;
            /** @description Legacy channel recorded for the mutation. */
            channel: string;
            /** @description Operator-supplied reason. */
            reason: string;
            /** @description Request correlation identifier. */
            request_id: string;
            /** @description Recorded client IP address. */
            ip_address: string;
            /**
             * Format: date-time
             * @description Time the audit entry was recorded.
             */
            created_at: string;
        };
        /** @description Legacy administration audit log entries ordered newest first. */
        LegacyAuditLogList: {
            logs: components["schemas"]["LegacyAuditLog"][];
        };
    };
    responses: never;
    parameters: {
        /** @description Current revision entity tag, for example `"3"`. */
        IfMatchParam: string;
        /** @description How the check was triggered. Known values are `auto`, `manual`, `website`, `mirror` and `unknown`; unrecognized values are accepted and classified as `unknown` by analytics. */
        XAxlSourceParam: string;
        /** @description Current launcher version in SemVer format, for example `1.9.4` or `1.10.0-beta.1`. */
        XAxlVersionParam: string;
        /** @description Release channel the client is following. */
        XAxlChannelParam: components["schemas"]["UpdateChannel"];
        /** @description Operating system of the client. */
        XAxlPlatformParam: components["schemas"]["UpdatePlatform"];
        /** @description CPU architecture of the client. */
        XAxlArchParam: components["schemas"]["UpdateArch"];
        /** @description Package kind of the installation. Known values are `installer`, `portable`, `system_managed` and `updater`. */
        XAxlPackageKindParam: string;
        /** @description Anonymous, resettable, client-persisted installation identifier used only for stable rollout bucketing and rate limiting. */
        XAxlInstallIdParam: string;
        /** @description Set to `true` for priority update checks (for example a user-initiated check) that are bucketed with the priority rollout rate. */
        XAxlPriorityParam: "true" | "false";
        /** @description Preferred language for localized titles, notes and instructions, for example `zh-CN`. */
        AcceptLanguageParam: string;
    };
    requestBodies: never;
    headers: {
        /** @description Correlation identifier echoed from the request or generated by the gateway. */
        RequestId: string;
        /** @description Seconds the client should wait before retrying. */
        RetryAfter: number;
        /** @description Suggested number of seconds to wait before retrying. */
        RetryAfterOptional: number;
        /** @description Entity tag carrying the current revision or manifest identity. Send it back in `If-Match` or `If-None-Match`. */
        ETag: string;
        /** @description Cache directives for the response. */
        CacheControl: string;
        /** @description Request headers that select the response representation. */
        Vary: string;
    };
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    getHealth: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The service is healthy. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["HealthResponse"];
                };
            };
            /** @description The service is not ready to serve update requests. */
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
    getLatestManifest: {
        parameters: {
            query?: {
                /** @description Legacy release channel when the header is absent or empty. */
                channel?: "release" | "beta";
                /** @description Legacy platform identifier when the header is absent or empty. */
                platform?: string;
                /** @description Current launcher version when the header is absent or empty. */
                current_version?: string;
            };
            header?: {
                /** @description Legacy release channel; takes precedence over the `channel` query parameter. */
                "X-Axolotl-Channel"?: "release" | "beta";
                /** @description Legacy platform identifier: `windows-x86_64`, `windows-aarch64`, `linux-x86_64`, `linux-aarch64`, `darwin-x86_64` or `darwin-aarch64`. Takes precedence over the `platform` query parameter. */
                "X-Axolotl-Platform"?: string;
                /** @description Current launcher version; takes precedence over `current_version`. */
                "X-Axolotl-Version"?: string;
                /** @description Previously received ETag; a matching value yields `304 Not Modified`. */
                "If-None-Match"?: string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The newest suitable Tauri updater manifest. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    Vary: components["headers"]["Vary"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TauriManifest"];
                };
            };
            /** @description No suitable update exists for the requested channel and platform. */
            204: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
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
                    Vary: components["headers"]["Vary"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The channel, platform or version parameter is invalid. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The updates service is temporarily unavailable. */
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
    listLegacyVersions: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Legacy version documents. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LegacyVersionList"];
                };
            };
            /** @description The updates service is temporarily unavailable. */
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
    getLegacyVersion: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The legacy version document. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LegacyVersion"];
                };
            };
            /** @description No version exists with this version string. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The updates service is temporarily unavailable. */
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
    getLegacyDownloadLatest: {
        parameters: {
            query?: {
                /** @description Legacy channel selector; defaults to `release`. */
                channel?: components["schemas"]["LegacyUpdateChannel"];
                /** @description Include updater artifacts in the download list. */
                include_updater?: boolean;
                /** @description Include revoked versions; requires an admin bearer token. */
                include_revoked?: boolean;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Legacy download catalog for the selected version. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LegacyDownloadCatalog"];
                };
            };
            /** @description No downloadable version exists for the requested filters. */
            204: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The channel selector is invalid. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description `include_revoked=true` was requested without a valid admin bearer token. */
            401: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The authenticated principal lacks the `release` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The updates service is temporarily unavailable. */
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
    getLegacyDownloadVersion: {
        parameters: {
            query?: {
                /** @description Include updater artifacts in the download list. */
                include_updater?: boolean;
                /** @description Include a revoked version; requires an admin bearer token. */
                include_revoked?: boolean;
            };
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Legacy download catalog for the version. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LegacyDownloadCatalog"];
                };
            };
            /** @description The version is not a normalized SemVer version. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description `include_revoked=true` was requested without a valid admin bearer token. */
            401: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The authenticated principal lacks the `release` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No published version exists with this version string. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The updates service is temporarily unavailable. */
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
    checkForUpdate: {
        parameters: {
            query?: never;
            header: {
                /** @description How the check was triggered. Known values are `auto`, `manual`, `website`, `mirror` and `unknown`; unrecognized values are accepted and classified as `unknown` by analytics. */
                "X-Axl-Source": components["parameters"]["XAxlSourceParam"];
                /** @description Current launcher version in SemVer format, for example `1.9.4` or `1.10.0-beta.1`. */
                "X-Axl-Version": components["parameters"]["XAxlVersionParam"];
                /** @description Release channel the client is following. */
                "X-Axl-Channel": components["parameters"]["XAxlChannelParam"];
                /** @description Operating system of the client. */
                "X-Axl-Platform": components["parameters"]["XAxlPlatformParam"];
                /** @description CPU architecture of the client. */
                "X-Axl-Arch": components["parameters"]["XAxlArchParam"];
                /** @description Package kind of the installation. Known values are `installer`, `portable`, `system_managed` and `updater`. */
                "X-Axl-Package-Kind": components["parameters"]["XAxlPackageKindParam"];
                /** @description Anonymous, resettable, client-persisted installation identifier used only for stable rollout bucketing and rate limiting. */
                "X-Axl-Install-Id": components["parameters"]["XAxlInstallIdParam"];
                /** @description Set to `true` for priority update checks (for example a user-initiated check) that are bucketed with the priority rollout rate. */
                "X-Axl-Priority"?: components["parameters"]["XAxlPriorityParam"];
                /** @description Preferred language for localized titles, notes and instructions, for example `zh-CN`. */
                "Accept-Language"?: components["parameters"]["AcceptLanguageParam"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The update decision for the client context. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    Vary: components["headers"]["Vary"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UpdateCheckResponse"];
                };
            };
            /** @description Required client context headers are missing or invalid. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ClientContextError"];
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
            /** @description The updates service is temporarily unavailable. */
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
    recheckUpdate: {
        parameters: {
            query?: never;
            header: {
                /** @description How the check was triggered. Known values are `auto`, `manual`, `website`, `mirror` and `unknown`; unrecognized values are accepted and classified as `unknown` by analytics. */
                "X-Axl-Source": components["parameters"]["XAxlSourceParam"];
                /** @description Current launcher version in SemVer format, for example `1.9.4` or `1.10.0-beta.1`. */
                "X-Axl-Version": components["parameters"]["XAxlVersionParam"];
                /** @description Release channel the client is following. */
                "X-Axl-Channel": components["parameters"]["XAxlChannelParam"];
                /** @description Operating system of the client. */
                "X-Axl-Platform": components["parameters"]["XAxlPlatformParam"];
                /** @description CPU architecture of the client. */
                "X-Axl-Arch": components["parameters"]["XAxlArchParam"];
                /** @description Package kind of the installation. Known values are `installer`, `portable`, `system_managed` and `updater`. */
                "X-Axl-Package-Kind": components["parameters"]["XAxlPackageKindParam"];
                /** @description Anonymous, resettable, client-persisted installation identifier used only for stable rollout bucketing and rate limiting. */
                "X-Axl-Install-Id": components["parameters"]["XAxlInstallIdParam"];
                /** @description Set to `true` for priority update checks (for example a user-initiated check) that are bucketed with the priority rollout rate. */
                "X-Axl-Priority"?: components["parameters"]["XAxlPriorityParam"];
                /** @description Preferred language for localized titles, notes and instructions, for example `zh-CN`. */
                "Accept-Language"?: components["parameters"]["AcceptLanguageParam"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RecheckRequest"];
            };
        };
        responses: {
            /** @description The installability decision for the staged update. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RecheckResponse"];
                };
            };
            /** @description Client context headers or the request body are missing or invalid. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ClientContextError"];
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
            /** @description The updates service is temporarily unavailable. */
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
    listUpdateNotices: {
        parameters: {
            query?: never;
            header: {
                /** @description Current launcher version in SemVer format, for example `1.9.4` or `1.10.0-beta.1`. */
                "X-Axl-Version": components["parameters"]["XAxlVersionParam"];
                /** @description Release channel the client is following. */
                "X-Axl-Channel": components["parameters"]["XAxlChannelParam"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Active revocation notices relevant to the client. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RevocationNoticeList"];
                };
            };
            /** @description Required client context headers are missing or invalid. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ClientContextError"];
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
            /** @description The updates service is temporarily unavailable. */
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
    legacyAdminRevokeVersion: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LegacyRevokeRequest"];
            };
        };
        responses: {
            /** @description The version was revoked. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LegacyStatusResponse"];
                };
            };
            /** @description The admin metadata or revision notice is malformed. */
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
            /** @description The authenticated principal lacks the `release` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No version exists with this version string. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The version is busy or the revocation conflicts with its current state. */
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
            /** @description The updates service is temporarily unavailable. */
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
    legacyAdminRestoreVersion: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LegacyAdminRequest"];
            };
        };
        responses: {
            /** @description The version was restored to published. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LegacyStatusResponse"];
                };
            };
            /** @description The admin metadata is malformed or artifact validation failed. */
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
            /** @description The authenticated principal lacks the `release` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No version exists with this version string. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The version is busy or cannot be restored in its current state. */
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
            /** @description The updates service is temporarily unavailable. */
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
    legacyAdminForceUpdateVersion: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LegacyForceUpdateRequest"];
            };
        };
        responses: {
            /** @description The resulting force-update state. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LegacyForceUpdateResponse"];
                };
            };
            /** @description The admin metadata or `force_update` flag is malformed. */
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
            /** @description The authenticated principal lacks the `release` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No version exists with this version string. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The version status or lock state does not allow this change. */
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
            /** @description The updates service is temporarily unavailable. */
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
    legacyAdminDeleteVersion: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LegacyAdminRequest"];
            };
        };
        responses: {
            /** @description The version was deleted. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LegacyDeleteResponse"];
                };
            };
            /** @description The admin metadata is malformed. */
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
            /** @description The authenticated principal lacks the `release` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No version exists with this version string. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The version is busy. */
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
            /** @description The updates service is temporarily unavailable. */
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
    legacyAdminCleanupVersion: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string. */
                version: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LegacyAdminRequest"];
            };
        };
        responses: {
            /** @description Cleanup acknowledged idempotently. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LegacyCleanupResponse"];
                };
            };
            /** @description The admin metadata is malformed. */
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
            /** @description The authenticated principal lacks the `release` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description A live version exists; cleanup cannot delete a live release. */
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
            /** @description The updates service is temporarily unavailable. */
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
    legacyAdminListAuditLogs: {
        parameters: {
            query?: {
                /** @description Maximum number of audit entries to return. */
                limit?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Audit log entries. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LegacyAuditLogList"];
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
            /** @description The authenticated principal lacks the `release` role. */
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
            /** @description The updates service is temporarily unavailable. */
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
    legacyAdminStatsStub: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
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
            /** @description The authenticated principal lacks the `release` role. */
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
            /** @description Statistics are not implemented in this milestone. */
            501: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The updates service is temporarily unavailable. */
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
    adminListVersions: {
        parameters: {
            query?: {
                /** @description Filter by exact version string. */
                version?: string;
                /** @description Filter by channel membership. */
                channel?: components["schemas"]["UpdateChannel"];
                /** @description Filter to versions that contain at least one artifact for this platform. */
                platform?: components["schemas"]["UpdatePlatform"];
                /** @description Filter by lifecycle status. */
                status?: components["schemas"]["VersionStatus"];
                /** @description Maximum number of versions to return. */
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
            /** @description A page of version summaries ordered by SemVer descending. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["VersionPage"];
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
            /** @description The updates service is temporarily unavailable. */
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
    adminCreateVersion: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["VersionWrite"];
            };
        };
        responses: {
            /** @description The draft version was created. */
            201: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["VersionSummary"];
                };
            };
            /** @description The version document fails validation. */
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
            /** @description A version with this version string already exists. */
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
            /** @description The updates service is temporarily unavailable. */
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
    adminGetVersion: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string, for example `1.9.4` or `1.10.0-beta.1`. */
                version: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The full version detail. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["VersionDetail"];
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
            /** @description The authenticated principal lacks the `release` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No version exists with this version string. */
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
            /** @description The updates service is temporarily unavailable. */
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
    adminUpdateVersion: {
        parameters: {
            query?: never;
            header: {
                /** @description Current revision entity tag, for example `"3"`. */
                "If-Match": components["parameters"]["IfMatchParam"];
            };
            path: {
                /** @description Normalized SemVer version string, for example `1.9.4` or `1.10.0-beta.1`. */
                version: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["VersionUpdate"];
            };
        };
        responses: {
            /** @description The updated version summary. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["VersionSummary"];
                };
            };
            /** @description The version update fails validation. */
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
            /** @description No version exists with this version string. */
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
            /** @description The updates service is temporarily unavailable. */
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
    adminListVersionTasks: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string, for example `1.9.4`. */
                version: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The release tasks of the version. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseTaskList"];
                };
            };
            /** @description The version is not a normalized SemVer version. */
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
            /** @description The authenticated principal lacks the `release` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No version exists with this version string. */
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
            /** @description The updates service is temporarily unavailable. */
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
    adminGetVersionReadiness: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string, for example `1.9.4`. */
                version: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Readiness summary for the version. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["VersionReadiness"];
                };
            };
            /** @description The version is not a normalized SemVer version. */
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
            /** @description The authenticated principal lacks the `release` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No version exists with this version string. */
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
            /** @description The updates service is temporarily unavailable. */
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
    adminRetryReleaseTask: {
        parameters: {
            query?: never;
            header?: {
                /** @description Operator recorded in the audit log; defaults to `admin`. */
                "X-Axl-Operator"?: string;
            };
            path: {
                /** @description Release task identifier. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The retried task reset to `pending`. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReleaseTask"];
                };
            };
            /** @description The task identifier or operator header is invalid. */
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
            /** @description The authenticated principal lacks the `release` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No task or version exists with this identifier. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The task is not failed or its version is not pending. */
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
            /** @description The updates service is temporarily unavailable. */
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
    adminListVersionPlans: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Normalized SemVer version string, for example `1.9.4`. */
                version: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Rollout plans configured for the version. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["VersionPlanList"];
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
            /** @description No version exists with this version string. */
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
            /** @description The updates service is temporarily unavailable. */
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
    adminPutVersionPlan: {
        parameters: {
            query?: never;
            header: {
                /** @description Current revision entity tag, for example `"3"`. */
                "If-Match": components["parameters"]["IfMatchParam"];
            };
            path: {
                /** @description Normalized SemVer version string, for example `1.9.4`. */
                version: string;
                /** @description Release channel of the rollout plan. */
                channel: components["schemas"]["UpdateChannel"];
                /** @description Operating system of the rollout plan. */
                platform: components["schemas"]["UpdatePlatform"];
                /** @description Package kind of the rollout plan, for example `installer`, `portable` or `system_managed`. */
                package_kind: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ChannelPlanWrite"];
            };
        };
        responses: {
            /** @description The stored rollout plan. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChannelPlan"];
                };
            };
            /** @description The rollout rates are out of range or violate `priority_rate_bp >= normal_rate_bp`. */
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
            /** @description No version exists with this version string. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The `If-Match` revision does not match the current version revision. */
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
            /** @description The updates service is temporarily unavailable. */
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
    adminRevokeVersion: {
        parameters: {
            query?: never;
            header: {
                /** @description Current revision entity tag, for example `"3"`. */
                "If-Match": components["parameters"]["IfMatchParam"];
            };
            path: {
                /** @description Normalized SemVer version string, for example `1.9.4`. */
                version: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The revoked version summary. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["VersionSummary"];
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
            /** @description No version exists with this version string. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The `If-Match` revision does not match the current revision, or the version is already revoked (error code `version_revoked`). */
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
            /** @description The updates service is temporarily unavailable. */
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
    adminListMinSupported: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description All stored minimum-supported rules. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MinSupportedRuleList"];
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
            /** @description The authenticated principal lacks the `release` role. */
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
            /** @description The updates service is temporarily unavailable. */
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
    adminPutMinSupported: {
        parameters: {
            query?: never;
            header: {
                /** @description Current revision entity tag, for example `"3"`. */
                "If-Match": components["parameters"]["IfMatchParam"];
            };
            path: {
                /** @description Release channel of the minimum-supported rule. */
                channel: components["schemas"]["UpdateChannel"];
                /** @description Platform target identifier, for example `windows-x86_64` or `darwin-aarch64`. */
                target: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["MinSupportedRuleWrite"];
            };
        };
        responses: {
            /** @description The stored minimum-supported rule. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MinSupportedRule"];
                };
            };
            /** @description The `min_version` value is not a normalized SemVer version. */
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
            /** @description The `If-Match` revision does not match the current rule revision. */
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
            /** @description The updates service is temporarily unavailable. */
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
    adminPutMinSupportedPackageKind: {
        parameters: {
            query?: never;
            header: {
                /** @description Current revision entity tag, for example `"3"`. */
                "If-Match": components["parameters"]["IfMatchParam"];
                /** @description Operator recorded in the audit log; defaults to `admin`. */
                "X-Axl-Operator"?: string;
            };
            path: {
                /** @description Release channel of the minimum-supported rule. */
                channel: components["schemas"]["UpdateChannel"];
                /** @description Platform of the minimum-supported rule. */
                platform: components["schemas"]["UpdatePlatform"];
                /** @description Package kind the rule applies to, for example `installer`. */
                package_kind: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["MinSupportedRuleWrite"];
            };
        };
        responses: {
            /** @description The stored minimum-supported rule. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MinSupportedRule"];
                };
            };
            /** @description The channel, target or `min_version` value fails validation. */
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
            /** @description The authenticated principal lacks the `release` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The `If-Match` revision does not match the current rule revision. */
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
            /** @description The updates service is temporarily unavailable. */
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
    receiveGithubWebhook: {
        parameters: {
            query?: never;
            header: {
                /** @description GitHub HMAC-SHA256 signature of the raw request body, formatted as `sha256=<hex>`. */
                "X-Hub-Signature-256": string;
                /** @description GitHub webhook event name; when present it must be `release`, otherwise the delivery is ignored. */
                "X-GitHub-Event"?: string;
                /** @description Optional GitHub delivery identifier; release ingestion deduplicates by release id and SemVer version. */
                "X-GitHub-Delivery"?: string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["GithubWebhookPayload"];
            };
        };
        responses: {
            /** @description The webhook was accepted for processing. */
            202: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["GithubWebhookAccepted"];
                };
            };
            /** @description The webhook headers or payload are malformed. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The webhook signature is missing or invalid. */
            401: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The delivery was already processed or conflicts with the current release state. */
            409: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The updates service is temporarily unavailable. */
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
    receiveLegacyReleaseWebhook: {
        parameters: {
            query?: never;
            header: {
                /** @description Unix timestamp in seconds; must be within the configured maximum clock skew. */
                "X-Webhook-Timestamp": string;
                /** @description HMAC-SHA256 signature of `timestamp + "." + rawBody`, formatted as `sha256=<hex>`. */
                "X-Webhook-Signature": string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LegacyWebhookPayload"];
            };
        };
        responses: {
            /** @description The release was accepted, deduplicated or ignored. */
            202: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["GithubWebhookAccepted"];
                };
            };
            /** @description The timestamp, signature headers or payload are malformed. */
            400: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The webhook signature is missing, invalid or outside the allowed timestamp window. */
            401: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The release conflicts with an existing version or release identifier. */
            409: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description Webhook verification is not configured or the updates service is unavailable. */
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
