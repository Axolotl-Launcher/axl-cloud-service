// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  createRemoteJWKSet,
  customFetch,
  jwtVerify,
  type FetchImplementation,
  type JWTPayload,
  type JWTVerifyGetKey,
} from "jose";
import { timingSafeEqualStrings } from "./auth.ts";
import { ApiError, forbidden } from "./errors.ts";

/** Algorithms accepted for OIDC access/ID tokens. HMAC and `none` are rejected. */
export const OIDC_ALLOWED_ALGORITHMS = [
  "RS256",
  "RS384",
  "RS512",
  "ES256",
  "ES384",
  "EdDSA",
] as const;

/** Minimal fetch signature used for discovery and remote JWKS retrieval. */
export type OidcFetch = (url: string, init?: RequestInit) => Promise<Response>;

/** Options accepted by {@link createOidcVerifier}. */
export interface OidcVerifierOptions {
  /** Exact expected `iss` claim. */
  issuer: string;
  /** Expected `aud` claim. */
  audience: string;
  /**
   * Explicit JWKS URL. When omitted the verifier discovers
   * `${issuer}/.well-known/openid-configuration` and caches `jwks_uri`.
   * Cloudflare Access users can set `https://<team>.cloudflareaccess.com/cdn-cgi/access/certs`.
   */
  jwksUrl?: string | undefined;
  /** Claim carrying role names. Defaults to `roles`. */
  roleClaim?: string | undefined;
  /** Maps IdP role names to one or more local roles; unmapped roles pass through. */
  roleMap?: Record<string, string | string[]> | undefined;
  /** Roles granted to every authenticated identity. */
  defaultRoles?: string[] | undefined;
  /** Clock skew tolerance in seconds for `exp`/`nbf`. Defaults to 30. */
  clockToleranceSeconds?: number | undefined;
  /** Optional fetch implementation (tests/proxies). Defaults to global fetch. */
  fetch?: OidcFetch | undefined;
  /** Timeout in milliseconds for discovery and JWKS HTTP requests. Defaults to 5000. */
  timeoutMs?: number | undefined;
}

/** Authenticated OIDC identity returned by an {@link OidcVerifier}. */
export interface OidcIdentity {
  subject: string;
  email?: string | undefined;
  name?: string | undefined;
  roles: string[];
}

/** Verifies an OIDC bearer token and resolves its local roles. */
export interface OidcVerifier {
  verify(token: string): Promise<OidcIdentity>;
}

/** Typed verification failure that never includes the raw token. */
export type OidcErrorCode = "invalid_token" | "discovery_failed" | "jwks_failed";

export class OidcVerificationError extends Error {
  readonly code: OidcErrorCode;

  constructor(code: OidcErrorCode, message: string) {
    super(message);
    this.name = "OidcVerificationError";
    this.code = code;
  }
}

function invalidTokenError(): OidcVerificationError {
  return new OidcVerificationError("invalid_token", "Invalid OIDC token");
}

function discoveryFailedError(): OidcVerificationError {
  return new OidcVerificationError("discovery_failed", "OIDC discovery failed");
}

function nonEmptyString(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined;
  const trimmed = value.trim();
  return trimmed === "" ? undefined : trimmed;
}

function normalizeRoles(roles: readonly string[]): string[] {
  const normalized: string[] = [];
  for (const role of roles) {
    const trimmed = role.trim();
    if (trimmed !== "" && !normalized.includes(trimmed)) normalized.push(trimmed);
  }
  return normalized;
}

function extractClaimRoles(value: unknown): string[] {
  if (typeof value === "string") {
    return value
      .split(/[\s,]+/)
      .map((role) => role.trim())
      .filter((role) => role !== "");
  }
  if (!Array.isArray(value)) return [];
  const roles: string[] = [];
  for (const item of value) {
    if (typeof item === "string") {
      const trimmed = item.trim();
      if (trimmed !== "") roles.push(trimmed);
    }
  }
  return roles;
}

function resolveRoles(
  claimValue: unknown,
  roleMap: ReadonlyMap<string, readonly string[]>,
  defaultRoles: readonly string[],
): string[] {
  const roles = new Set<string>();
  for (const rawRole of extractClaimRoles(claimValue)) {
    const mapped = roleMap.get(rawRole);
    if (mapped !== undefined) {
      for (const role of mapped) roles.add(role);
    } else {
      roles.add(rawRole);
    }
  }
  for (const role of defaultRoles) roles.add(role);
  return [...roles];
}

function discoveryUrlFor(issuer: string): string {
  const base = issuer.endsWith("/") ? issuer.slice(0, -1) : issuer;
  return `${base}/.well-known/openid-configuration`;
}

function validateHttpUrl(name: string, value: string): URL {
  let parsed: URL;
  try {
    parsed = new URL(value);
  } catch {
    throw new Error(`Invalid OIDC ${name}: expected an http(s) URL`);
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw new Error(`Invalid OIDC ${name}: expected an http(s) URL`);
  }
  return parsed;
}

/**
 * Creates an OIDC/JWT verifier backed by a remote JWKS (explicit or discovered).
 * Verification is lazy: no network request happens until the first token is
 * verified. Discovery results and remote JWKS keys are cached.
 */
export function createOidcVerifier(options: OidcVerifierOptions): OidcVerifier {
  if (typeof options.issuer !== "string" || options.issuer.trim() === "") {
    throw new Error("OIDC issuer is required");
  }
  if (typeof options.audience !== "string" || options.audience.trim() === "") {
    throw new Error("OIDC audience is required");
  }
  const issuer = options.issuer;
  const audience = options.audience;
  const roleClaim = options.roleClaim ?? "roles";
  const clockToleranceSeconds = options.clockToleranceSeconds ?? 30;
  if (
    !Number.isFinite(clockToleranceSeconds) ||
    clockToleranceSeconds < 0 ||
    !Number.isInteger(clockToleranceSeconds)
  ) {
    throw new Error("OIDC clockToleranceSeconds must be a non-negative integer");
  }
  const timeoutMs = options.timeoutMs ?? 5000;
  if (!Number.isFinite(timeoutMs) || timeoutMs <= 0 || !Number.isInteger(timeoutMs)) {
    throw new Error("OIDC timeoutMs must be a positive integer");
  }
  const fetchImpl: OidcFetch = options.fetch ?? ((url, init) => fetch(url, init));
  const explicitJwksUrl =
    options.jwksUrl !== undefined && options.jwksUrl.trim() !== ""
      ? validateHttpUrl("jwksUrl", options.jwksUrl).toString()
      : undefined;

  const roleMap = new Map<string, string[]>();
  for (const [key, value] of Object.entries(options.roleMap ?? {})) {
    const roles = typeof value === "string" ? [value] : value;
    roleMap.set(key, normalizeRoles(roles));
  }
  const defaultRoles = normalizeRoles(options.defaultRoles ?? []);

  const remoteOptions = {
    timeoutDuration: timeoutMs,
    [customFetch]: ((url: string, init: Parameters<FetchImplementation>[1]) =>
      fetchImpl(url, init)) as FetchImplementation,
  };

  let cachedKeySet: JWTVerifyGetKey | undefined;
  let pendingKeySet: Promise<JWTVerifyGetKey> | undefined;

  async function discoverJwksUrl(): Promise<string> {
    let response: Response;
    try {
      response = await fetchImpl(discoveryUrlFor(issuer), {
        method: "GET",
        headers: { accept: "application/json" },
        signal: AbortSignal.timeout(timeoutMs),
      });
    } catch {
      throw discoveryFailedError();
    }
    if (!response.ok) {
      throw discoveryFailedError();
    }
    let payload: unknown;
    try {
      payload = (await response.json()) as unknown;
    } catch {
      throw discoveryFailedError();
    }
    if (typeof payload !== "object" || payload === null || Array.isArray(payload)) {
      throw discoveryFailedError();
    }
    const rawJwksUri = (payload as Record<string, unknown>).jwks_uri;
    if (typeof rawJwksUri !== "string" || rawJwksUri.trim() === "") {
      throw discoveryFailedError();
    }
    try {
      return validateHttpUrl("jwks_uri", rawJwksUri).toString();
    } catch {
      throw discoveryFailedError();
    }
  }

  async function resolveKeySet(): Promise<JWTVerifyGetKey> {
    if (cachedKeySet !== undefined) return cachedKeySet;
    if (explicitJwksUrl !== undefined) {
      cachedKeySet = createRemoteJWKSet(new URL(explicitJwksUrl), remoteOptions);
      return cachedKeySet;
    }
    if (pendingKeySet === undefined) {
      pendingKeySet = discoverJwksUrl()
        .then((jwksUrl) => {
          const keySet = createRemoteJWKSet(new URL(jwksUrl), remoteOptions);
          cachedKeySet = keySet;
          return keySet;
        })
        .catch((error: unknown) => {
          pendingKeySet = undefined;
          throw error;
        });
    }
    return await pendingKeySet;
  }

  function identityFromPayload(payload: JWTPayload): OidcIdentity {
    const sub = nonEmptyString(payload.sub);
    const email = nonEmptyString(payload.email);
    const name = nonEmptyString(payload.name);
    const subject = sub ?? email;
    if (subject === undefined) {
      throw invalidTokenError();
    }
    const identity: OidcIdentity = {
      subject,
      roles: resolveRoles(payload[roleClaim], roleMap, defaultRoles),
    };
    if (email !== undefined) identity.email = email;
    if (name !== undefined) identity.name = name;
    return identity;
  }

  return {
    async verify(token: string): Promise<OidcIdentity> {
      if (typeof token !== "string" || token.trim() === "") {
        throw invalidTokenError();
      }
      const keySet = await resolveKeySet();
      let payload: JWTPayload;
      try {
        const result = await jwtVerify(token, keySet, {
          issuer,
          audience,
          algorithms: [...OIDC_ALLOWED_ALGORITHMS],
          clockTolerance: clockToleranceSeconds,
        });
        payload = result.payload;
      } catch {
        throw invalidTokenError();
      }
      return identityFromPayload(payload);
    },
  };
}

/** Options for {@link authorizeAdmin}. */
export interface AuthorizeAdminOptions {
  /** Static bearer token fallback (for example `ADMIN_TOKEN`). */
  adminToken?: string | undefined;
  /** OIDC verifier; when omitted only the static token is accepted. */
  oidc?: OidcVerifier | undefined;
  /** Header carrying the static-token operator name. Defaults to `x-axl-operator`. */
  operatorHeader?: string | undefined;
}

/** Successful admin authorization result. */
export interface AdminAuthorizationSuccess {
  ok: true;
  actor: string;
  method: "token" | "oidc";
  roles: string[];
}

/** Failed admin authorization result carrying the error to throw/return. */
export interface AdminAuthorizationFailure {
  ok: false;
  error: ApiError;
}

export type AdminAuthorizationResult = AdminAuthorizationSuccess | AdminAuthorizationFailure;

function authUnconfiguredError(): ApiError {
  return new ApiError(503, "auth_unconfigured", "Authentication is not configured");
}

function unauthorizedBearerError(): ApiError {
  return new ApiError(401, "unauthorized", "Missing or invalid bearer token", {
    headers: { "WWW-Authenticate": "Bearer" },
  });
}

function extractBearerToken(headerValue: string | null): string | undefined {
  if (headerValue === null) return undefined;
  const value = headerValue.trim();
  if (value === "") return undefined;
  const match = /^Bearer[ \t]+(\S+)$/i.exec(value);
  return match === null ? undefined : match[1];
}

function actorFromIdentity(identity: OidcIdentity): string {
  for (const candidate of [identity.email, identity.subject, identity.name]) {
    if (typeof candidate === "string" && candidate.trim() !== "") return candidate.trim();
  }
  return "admin";
}

/**
 * Authorizes an admin request using either a static bearer token or an OIDC
 * token. Static tokens have full access (`roles: ["admin"]`). OIDC tokens must
 * carry every role in `requiredRoles` (or the wildcard `admin` role).
 *
 * Errors:
 * - Neither static token nor OIDC configured -> 503 `auth_unconfigured`.
 * - Missing/malformed/invalid bearer token -> 401 `unauthorized`.
 * - Valid OIDC token without a required role -> 403 `forbidden`.
 */
export async function authorizeAdmin(
  request: Request,
  options: AuthorizeAdminOptions,
  requiredRoles: string[],
): Promise<AdminAuthorizationResult> {
  const adminToken =
    typeof options.adminToken === "string" && options.adminToken !== ""
      ? options.adminToken
      : undefined;
  const oidc = options.oidc;
  if (adminToken === undefined && oidc === undefined) {
    return { ok: false, error: authUnconfiguredError() };
  }

  const token = extractBearerToken(request.headers.get("authorization"));
  if (token === undefined) {
    return { ok: false, error: unauthorizedBearerError() };
  }

  if (adminToken !== undefined && timingSafeEqualStrings(token, adminToken)) {
    const operatorHeader = options.operatorHeader ?? "x-axl-operator";
    const rawOperator = request.headers.get(operatorHeader);
    const trimmed = rawOperator === null ? "" : rawOperator.trim();
    const actor = trimmed === "" ? "admin" : trimmed.slice(0, 128);
    return { ok: true, actor, method: "token", roles: ["admin"] };
  }

  if (oidc !== undefined) {
    let identity: OidcIdentity;
    try {
      identity = await oidc.verify(token);
    } catch {
      return { ok: false, error: unauthorizedBearerError() };
    }
    const roles = identity.roles;
    const hasAccess =
      roles.includes("admin") || requiredRoles.every((role) => roles.includes(role));
    if (!hasAccess) {
      return { ok: false, error: forbidden() };
    }
    return {
      ok: true,
      actor: actorFromIdentity(identity),
      method: "oidc",
      roles,
    };
  }

  return { ok: false, error: unauthorizedBearerError() };
}
