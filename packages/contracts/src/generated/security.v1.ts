// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later
// Generated from spec/security.v1.yaml by scripts/generate.ts. Do not edit.
export interface paths {
    "/v1/security/feed": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Fetch the signed security feed
         * @description Returns advisories and local-evaluation rules signed with Ed25519. The client context is supplied through the `X-Axl-Source` and `X-Axl-Launcher-Version` headers, or through the `source` and `launcher_version` query parameters as a fallback; at least one form for each value is required. `signature` is an Ed25519 signature over the canonical JSON serialization of this document with `signature` removed, verifiable with the key identified by `key_id`.
         */
        get: operations["getSecurityFeed"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/security/advisories": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List security advisories for administration
         * @description Lists advisories in every status with cursor pagination. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `security` role.
         */
        get: operations["adminListSecurityAdvisories"];
        put?: never;
        /**
         * Create a security advisory
         * @description Creates an advisory in `active` status. The server allocates the advisory identifier. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `security` role.
         */
        post: operations["adminCreateSecurityAdvisory"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/security/advisories/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Advisory identifier. */
                id: string;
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
         * Update a security advisory
         * @description Replaces the editable advisory document, sets status to `revised` when the advisory was active, and increments the advisory revision. Requires `If-Match` to match the current revision. Revoked advisories cannot be edited. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `security` role.
         */
        patch: operations["adminUpdateSecurityAdvisory"];
        trace?: never;
    };
    "/v1/admin/security/advisories/{id}/revoke": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Advisory identifier. */
                id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Revoke a security advisory
         * @description Marks the advisory as `revoked`, records `revoked_at` and removes its rules from the public feed. Requires `If-Match` to match the current revision. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `security` role.
         */
        post: operations["adminRevokeSecurityAdvisory"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/security/rules": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List security rules for administration
         * @description Lists security rules with cursor pagination, optionally filtered by advisory. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `security` role.
         */
        get: operations["adminListSecurityRules"];
        put?: never;
        /**
         * Create a security rule
         * @description Creates a rule attached to an advisory. The server allocates the rule identifier. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `security` role.
         */
        post: operations["adminCreateSecurityRule"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/security/rules/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Security rule identifier. */
                id: string;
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
         * Update a security rule
         * @description Replaces the editable fields of a rule and increments its revision. Requires `If-Match` to match the current revision. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `security` role.
         */
        patch: operations["adminUpdateSecurityRule"];
        trace?: never;
    };
    "/v1/admin/security/rules/{id}/revoke": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description Security rule identifier. */
                id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Revoke a security rule
         * @description Marks the rule as `revoked`, records `revoked_at`, increments its revision and removes it from the public feed. Requires `If-Match` to match the current revision. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `security` role.
         */
        post: operations["adminRevokeSecurityRule"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/admin/security/evaluate": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Evaluate security rules against an inventory
         * @description Evaluates active rules belonging to non-revoked advisories against the supplied instance inventory and returns the matching rules together with the highest-priority action. When `rule_ids` is supplied, every listed rule must exist and only those rules are evaluated. Requires an admin bearer token: either the static admin token or an OIDC access token carrying the `security` role.
         */
        post: operations["adminEvaluateSecurity"];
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
         * @description Component a rule predicate or fix applies to.
         * @enum {string}
         */
        RuleComponent: "minecraft" | "loader" | "mod";
        /** @description Single predicate evaluated against the local instance. `mod_id` is required when `component` is `mod`; `loader_type` (for example `fabric`, `forge`, `neoforge` or `quilt`) is required when `component` is `loader`. */
        RulePredicate: {
            component: components["schemas"]["RuleComponent"];
            /**
             * @description Loader type, required when `component` is `loader`.
             * @example fabric
             */
            loader_type?: string;
            /**
             * @description Mod identifier, required when `component` is `mod`.
             * @example example-mod
             */
            mod_id?: string;
            /**
             * @description SemVer range expression evaluated against the component version, for example `>=1.20.1 <1.21.0` or `^2.4.0`.
             * @example >=1.20.1 <1.21.0
             */
            version_range: string;
        };
        /** @description Recursive rule expression. Exactly one of the four variants is present in each object: `all`, `any`, `not` or `predicate`. */
        RuleExpr: {
            /** @description Every nested expression must match. */
            all: components["schemas"]["RuleExpr"][];
        } | {
            /** @description At least one nested expression must match. */
            any: components["schemas"]["RuleExpr"][];
        } | {
            not: components["schemas"]["RuleExpr"];
        } | {
            predicate: components["schemas"]["RulePredicate"];
        };
        /**
         * @description Severity of an advisory.
         * @enum {string}
         */
        AdvisorySeverity: "low" | "medium" | "high" | "critical";
        /**
         * @description Lifecycle status of an advisory.
         * @enum {string}
         */
        AdvisoryStatus: "active" | "revised" | "revoked";
        /** @description Security advisory published to launchers. */
        Advisory: {
            /** @description Stable advisory identifier. */
            id: string;
            /** @description Short advisory title. */
            title: string;
            /** @description Plain-text summary of the advisory. */
            summary: string;
            severity: components["schemas"]["AdvisorySeverity"];
            /** @description Description of the impact on affected users. */
            impact: string;
            /** @description Description of the recommended remediation. */
            remediation: string;
            /** @description Reference URLs with further information. */
            references: string[];
            /**
             * Format: date-time
             * @description Time the advisory was first published.
             */
            published_at: string;
            /**
             * Format: date-time
             * @description Time of the last revision; omitted when never revised.
             */
            revised_at?: string;
            /**
             * Format: date-time
             * @description Time of revocation; omitted while the advisory is not revoked.
             */
            revoked_at?: string;
            status: components["schemas"]["AdvisoryStatus"];
        };
        /** @description Editable advisory document used for creation and replacement updates. */
        AdvisoryWrite: {
            /** @description Short advisory title. */
            title: string;
            /** @description Plain-text summary of the advisory. */
            summary: string;
            severity: components["schemas"]["AdvisorySeverity"];
            /** @description Description of the impact on affected users. */
            impact: string;
            /** @description Description of the recommended remediation. */
            remediation: string;
            /** @description Reference URLs with further information. */
            references: string[];
        };
        /** @description Cursor-paginated advisory list for administrators. */
        AdvisoryPage: {
            items: components["schemas"]["Advisory"][];
            /** @description Opaque cursor for the next page; null when there are no more results. */
            next_cursor: string | null;
        };
        /** @description A component version that resolves the issue. */
        FixedVersion: {
            component: components["schemas"]["RuleComponent"];
            /**
             * @description Fixed version in normalized SemVer format.
             * @example 2.4.1
             */
            version: string;
        };
        /** @description Describes which local component the user can disable with consent. */
        DisableComponent: {
            component: components["schemas"]["RuleComponent"];
            /**
             * @description Mod identifier when `component` is `mod`.
             * @example example-mod
             */
            mod_id?: string;
            /**
             * @description Loader type when `component` is `loader`.
             * @example fabric
             */
            loader_type?: string;
            /** @description Localized hint explaining the effect of disabling the component. */
            hint?: string;
        };
        /** @description Remediation guidance attached to a security rule. */
        RuleRemediation: {
            /** @description Localized message shown to the user. */
            message: string;
            /** @description Versions that resolve the issue. */
            fixed_versions?: components["schemas"]["FixedVersion"][];
            disable_component?: components["schemas"]["DisableComponent"];
            /** @description Localized hint explaining how to restore a previously disabled component. */
            restore_hint?: string;
            /** @description Localized hint shown when the affected component is locked by a modpack. */
            modpack_locked_hint?: string;
        };
        /**
         * @description Action the launcher should take when the rule matches.
         * @enum {string}
         */
        SecurityRuleAction: "warn" | "block_install" | "block_launch";
        /**
         * @description Lifecycle status of a security rule.
         * @enum {string}
         */
        SecurityRuleStatus: "active" | "revoked";
        /** @description Rule evaluated locally by Project-Sundial against an instance. */
        SecurityRule: {
            /** @description Stable rule identifier. */
            id: string;
            /** @description Identifier of the advisory this rule belongs to. */
            advisory_id: string;
            action: components["schemas"]["SecurityRuleAction"];
            match: components["schemas"]["RuleExpr"];
            remediation: components["schemas"]["RuleRemediation"];
        };
        /** @description Editable rule document used for creation and replacement updates. */
        SecurityRuleWrite: {
            /** @description Identifier of the advisory this rule belongs to. */
            advisory_id: string;
            action: components["schemas"]["SecurityRuleAction"];
            match: components["schemas"]["RuleExpr"];
            remediation: components["schemas"]["RuleRemediation"];
        };
        /** @description Cursor-paginated security rule list for administrators. */
        SecurityRulePage: {
            items: components["schemas"]["SecurityRule"][];
            /** @description Opaque cursor for the next page; null when there are no more results. */
            next_cursor: string | null;
        };
        /** @description Additive representation of a revoked rule including status and revision. */
        RevokedSecurityRule: {
            /** @description Stable rule identifier. */
            id: string;
            /** @description Identifier of the advisory this rule belongs to. */
            advisory_id: string;
            action: components["schemas"]["SecurityRuleAction"];
            match: components["schemas"]["RuleExpr"];
            remediation: components["schemas"]["RuleRemediation"];
            status: components["schemas"]["SecurityRuleStatus"];
            /** @description Monotonic rule revision after revocation. */
            revision: number;
            /**
             * Format: date-time
             * @description Time the rule was revoked.
             */
            revoked_at: string;
        };
        /** @description Minecraft version of the evaluated inventory. */
        EvaluateMinecraft: {
            /**
             * @description Minecraft version string.
             * @example 1.20.1
             */
            version: string;
        };
        /** @description Mod loader installed in the evaluated inventory. */
        EvaluateLoader: {
            /**
             * @description Loader type, for example `fabric`, `forge` or `neoforge`.
             * @example fabric
             */
            type: string;
            /**
             * @description Loader version string.
             * @example 0.15.11
             */
            version: string;
        };
        /** @description Installed mod entry in the evaluated inventory. */
        EvaluateMod: {
            /**
             * @description Mod identifier.
             * @example example-mod
             */
            id: string;
            /**
             * @description Installed mod version string.
             * @example 2.4.1
             */
            version: string;
        };
        /** @description Instance inventory evaluated against active security rules. */
        EvaluateInventory: {
            minecraft: components["schemas"]["EvaluateMinecraft"];
            loader?: components["schemas"]["EvaluateLoader"];
            /** @description Installed mods. */
            mods?: components["schemas"]["EvaluateMod"][];
        };
        /** @description Inventory and optional rule filter supplied to rule evaluation. */
        EvaluateRequest: {
            inventory: components["schemas"]["EvaluateInventory"];
            /** @description Optional list of rule identifiers to evaluate; omitted or null evaluates every active rule of non-revoked advisories. Every listed identifier must exist. */
            rule_ids?: string[];
        };
        /** @description Advisory metadata included with an evaluation match. */
        EvaluateAdvisory: {
            /** @description Advisory title. */
            title: string;
            severity: components["schemas"]["AdvisorySeverity"];
            /** @description Advisory remediation text. */
            remediation: string;
        };
        /** @description One rule matched during evaluation. */
        EvaluateMatch: {
            /** @description Identifier of the matched rule. */
            rule_id: string;
            /** @description Identifier of the advisory the rule belongs to. */
            advisory_id: string;
            action: components["schemas"]["SecurityRuleAction"];
            remediation: components["schemas"]["RuleRemediation"];
            advisory: components["schemas"]["EvaluateAdvisory"];
        };
        /** @description Result of evaluating security rules against an inventory. */
        EvaluateResponse: {
            /** @description Matching rules ordered by rule identifier. */
            matches: components["schemas"]["EvaluateMatch"][];
            /** @description Highest-priority matched action; null when no rule matches. */
            action: components["schemas"]["SecurityRuleAction"] | null;
        };
        /** @description Signed security feed. `signature` is an Ed25519 signature over the canonical JSON serialization of this document with `signature` removed. */
        SignedSecurityFeed: {
            /** @description Opaque revision of the feed; changes whenever advisories or rules change. */
            rules_revision: string;
            /**
             * Format: date-time
             * @description Time the feed was signed.
             */
            issued_at: string;
            /** @description Identifier of the signing key. */
            key_id: string;
            /** @description Base64-encoded Ed25519 signature over the canonical feed without `signature`. */
            signature: string;
            advisories: components["schemas"]["Advisory"][];
            rules: components["schemas"]["SecurityRule"][];
        };
    };
    responses: never;
    parameters: {
        /** @description Current revision entity tag, for example `"3"`. */
        SecurityIfMatchParam: string;
    };
    requestBodies: never;
    headers: {
        /** @description Correlation identifier echoed from the request or generated by the gateway. */
        RequestId: string;
        /** @description Seconds the client should wait before retrying. */
        RetryAfter: number;
        /** @description Suggested number of seconds to wait before retrying. */
        RetryAfterOptional: number;
        /** @description Entity tag carrying the current revision. Send it back in `If-Match`. */
        ETag: string;
        /** @description Cache directives for the response, for example `public, max-age=60`. */
        CacheControl: string;
    };
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    getSecurityFeed: {
        parameters: {
            query?: {
                /** @description Query-parameter fallback for `X-Axl-Source`. */
                source?: string;
                /** @description Query-parameter fallback for `X-Axl-Launcher-Version`. */
                launcher_version?: string;
            };
            header?: {
                /** @description How the feed was requested (for example `auto`, `manual`, `website`, `mirror` or `unknown`). Required unless the `source` query parameter is supplied. */
                "X-Axl-Source"?: string;
                /** @description Launcher version in SemVer format. Required unless the `launcher_version` query parameter is supplied. */
                "X-Axl-Launcher-Version"?: string;
                /** @description Previously received ETag; a matching value yields `304 Not Modified`. */
                "If-None-Match"?: string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The signed security feed. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    "Cache-Control": components["headers"]["CacheControl"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SignedSecurityFeed"];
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
            /** @description Required client context (source or launcher version) is missing or malformed. */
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
            /** @description The security service is temporarily unavailable. */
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
    adminListSecurityAdvisories: {
        parameters: {
            query?: {
                /** @description Filter by advisory status. */
                status?: components["schemas"]["AdvisoryStatus"];
                /** @description Filter by advisory severity. */
                severity?: components["schemas"]["AdvisorySeverity"];
                /** @description Maximum number of advisories to return. */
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
            /** @description A page of advisories. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AdvisoryPage"];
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
            /** @description The security service is temporarily unavailable. */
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
    adminCreateSecurityAdvisory: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AdvisoryWrite"];
            };
        };
        responses: {
            /** @description The advisory was created. */
            201: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Advisory"];
                };
            };
            /** @description The advisory document fails validation. */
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
            /** @description An advisory with the same identity already exists. */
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
            /** @description The security service is temporarily unavailable. */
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
    adminUpdateSecurityAdvisory: {
        parameters: {
            query?: never;
            header: {
                /** @description Current revision entity tag, for example `"3"`. */
                "If-Match": components["parameters"]["SecurityIfMatchParam"];
            };
            path: {
                /** @description Advisory identifier. */
                id: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AdvisoryWrite"];
            };
        };
        responses: {
            /** @description The updated advisory. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Advisory"];
                };
            };
            /** @description The advisory document fails validation. */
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
            /** @description No advisory exists with this identifier. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The `If-Match` revision does not match, or the advisory is revoked. */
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
            /** @description The security service is temporarily unavailable. */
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
    adminRevokeSecurityAdvisory: {
        parameters: {
            query?: never;
            header: {
                /** @description Current revision entity tag, for example `"3"`. */
                "If-Match": components["parameters"]["SecurityIfMatchParam"];
            };
            path: {
                /** @description Advisory identifier. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The revoked advisory. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Advisory"];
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
            /** @description No advisory exists with this identifier. */
            404: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description The `If-Match` revision does not match, or the advisory is already revoked. */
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
            /** @description The security service is temporarily unavailable. */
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
    adminListSecurityRules: {
        parameters: {
            query?: {
                /** @description Only return rules belonging to this advisory. */
                advisory_id?: string;
                /** @description Maximum number of rules to return. */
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
            /** @description A page of security rules. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SecurityRulePage"];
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
            /** @description The security service is temporarily unavailable. */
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
    adminCreateSecurityRule: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SecurityRuleWrite"];
            };
        };
        responses: {
            /** @description The rule was created. */
            201: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SecurityRule"];
                };
            };
            /** @description The rule document fails validation. */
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
            /** @description The referenced advisory does not exist or is revoked. */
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
            /** @description The security service is temporarily unavailable. */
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
    adminUpdateSecurityRule: {
        parameters: {
            query?: never;
            header: {
                /** @description Current revision entity tag, for example `"3"`. */
                "If-Match": components["parameters"]["SecurityIfMatchParam"];
            };
            path: {
                /** @description Security rule identifier. */
                id: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SecurityRuleWrite"];
            };
        };
        responses: {
            /** @description The updated rule. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SecurityRule"];
                };
            };
            /** @description The rule document fails validation. */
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
            /** @description No rule exists with this identifier. */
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
            /** @description The security service is temporarily unavailable. */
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
    adminRevokeSecurityRule: {
        parameters: {
            query?: never;
            header: {
                /** @description Current revision entity tag, for example `"3"`. */
                "If-Match": components["parameters"]["SecurityIfMatchParam"];
                /** @description Operator recorded in the audit trail; defaults to `admin`. */
                "X-Axl-Operator"?: string;
            };
            path: {
                /** @description Security rule identifier. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The revoked rule with its status, revision and revocation timestamp. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RevokedSecurityRule"];
                };
            };
            /** @description The `If-Match` header or operator header is missing or malformed. */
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
            /** @description The authenticated principal lacks the `security` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description No rule exists with this identifier. */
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
            /** @description The security service is temporarily unavailable. */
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
    adminEvaluateSecurity: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["EvaluateRequest"];
            };
        };
        responses: {
            /** @description Matching rules and the highest-priority action. */
            200: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["EvaluateResponse"];
                };
            };
            /** @description The inventory or rule filter fails validation. */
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
            /** @description The authenticated principal lacks the `security` role. */
            403: {
                headers: {
                    "X-Request-ID": components["headers"]["RequestId"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ErrorEnvelope"];
                };
            };
            /** @description One of the requested `rule_ids` does not exist. */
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
            /** @description The security service is temporarily unavailable. */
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
