// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { afterAll, beforeAll, beforeEach, describe, expect, test } from "bun:test";
import {
  exportJWK,
  generateKeyPair,
  SignJWT,
  type JWSHeaderParameters,
  type JWTPayload,
} from "jose";
import {
  ApiError,
  authorizeAdmin,
  createOidcVerifier,
  OidcVerificationError,
  type OidcVerifier,
  type OidcVerifierOptions,
} from "../src/index.ts";

const ISSUER = "https://issuer.example.test";
const AUDIENCE = "announcements";

let signingKey: Awaited<ReturnType<typeof generateKeyPair>>;
let otherKey: Awaited<ReturnType<typeof generateKeyPair>>;
let server: ReturnType<typeof Bun.serve>;
let baseUrl = "";
let jwksRequests = 0;
let discoveryRequests = 0;
let discoveryStatus = 200;

beforeAll(async () => {
  signingKey = await generateKeyPair("RS256");
  otherKey = await generateKeyPair("RS256");
  const publicJwk = await exportJWK(signingKey.publicKey);
  publicJwk.kid = "test-key";
  publicJwk.alg = "RS256";
  publicJwk.use = "sig";

  server = Bun.serve({
    hostname: "127.0.0.1",
    port: 0,
    fetch(request) {
      const url = new URL(request.url);
      if (url.pathname === "/keys") {
        jwksRequests += 1;
        return Response.json({ keys: [publicJwk] });
      }
      if (url.pathname === "/issuer/.well-known/openid-configuration") {
        discoveryRequests += 1;
        if (discoveryStatus !== 200) {
          return new Response("unavailable", { status: discoveryStatus });
        }
        return Response.json({
          issuer: `${baseUrl}/issuer`,
          jwks_uri: `${baseUrl}/keys`,
        });
      }
      return new Response("not found", { status: 404 });
    },
  });
  baseUrl = `http://127.0.0.1:${server.port}`;
});

afterAll(() => {
  server.stop(true);
});

beforeEach(() => {
  jwksRequests = 0;
  discoveryRequests = 0;
  discoveryStatus = 200;
});

function makeVerifier(overrides: Partial<OidcVerifierOptions> = {}): OidcVerifier {
  return createOidcVerifier({
    issuer: ISSUER,
    audience: AUDIENCE,
    jwksUrl: `${baseUrl}/keys`,
    ...overrides,
  });
}

interface TokenOptions {
  claims?: JWTPayload;
  header?: JWSHeaderParameters;
  issuer?: string;
  audience?: string;
  subject?: string | null;
  expiresAt?: number | string;
  notBefore?: number | string;
  key?: typeof signingKey.privateKey;
}

async function signToken(options: TokenOptions = {}): Promise<string> {
  const jwt = new SignJWT({ roles: ["announcement"], ...options.claims })
    .setProtectedHeader({ alg: "RS256", kid: "test-key", ...options.header })
    .setIssuer(options.issuer ?? ISSUER)
    .setAudience(options.audience ?? AUDIENCE)
    .setIssuedAt()
    .setExpirationTime(options.expiresAt ?? "5m");
  if (options.subject !== null) {
    jwt.setSubject(options.subject ?? "user-123");
  }
  if (options.notBefore !== undefined) {
    jwt.setNotBefore(options.notBefore);
  }
  return jwt.sign(options.key ?? signingKey.privateKey);
}

function base64UrlJson(value: unknown): string {
  return Buffer.from(JSON.stringify(value)).toString("base64url");
}

function unsignedToken(payload: JWTPayload): string {
  return `${base64UrlJson({ alg: "none", typ: "JWT" })}.${base64UrlJson(payload)}.`;
}

function requestWithToken(token?: string, headers: Record<string, string> = {}): Request {
  const allHeaders = new Headers(headers);
  if (token !== undefined) allHeaders.set("Authorization", `Bearer ${token}`);
  return new Request("http://localhost/v1/admin/announcements", { headers: allHeaders });
}

describe("createOidcVerifier", () => {
  test("verifies a token and returns identity with resolved roles", async () => {
    const verifier = makeVerifier();
    const token = await signToken({
      claims: { email: "alice@example.com", name: "Alice", roles: ["announcement", "viewer"] },
    });
    const identity = await verifier.verify(token);
    expect(identity).toEqual({
      subject: "user-123",
      email: "alice@example.com",
      name: "Alice",
      roles: ["announcement", "viewer"],
    });
    expect(jwksRequests).toBeGreaterThan(0);
  });

  test("maps roles and merges default roles", async () => {
    const verifier = makeVerifier({
      roleMap: {
        "ann-editors": "announcement",
        ops: ["announcement", "viewer"],
      },
      defaultRoles: ["viewer"],
    });

    const mapped = await verifier.verify(
      await signToken({ claims: { roles: ["ann-editors", "unmapped"] } }),
    );
    expect(mapped.roles).toEqual(["announcement", "unmapped", "viewer"]);

    const arrayMapped = await verifier.verify(await signToken({ claims: { roles: "ops" } }));
    expect(arrayMapped.roles).toEqual(["announcement", "viewer"]);

    const defaultsOnly = await verifier.verify(await signToken({ claims: { roles: [] } }));
    expect(defaultsOnly.roles).toEqual(["viewer"]);
  });

  test("accepts comma and space separated string role claims", async () => {
    const verifier = makeVerifier();
    const comma = await verifier.verify(
      await signToken({ claims: { roles: "viewer, announcement" } }),
    );
    expect(comma.roles).toEqual(["viewer", "announcement"]);

    const space = await verifier.verify(
      await signToken({ claims: { roles: "viewer announcement" } }),
    );
    expect(space.roles).toEqual(["viewer", "announcement"]);
  });

  test("uses email as subject when sub is absent and rejects tokens without either", async () => {
    const verifier = makeVerifier();
    const emailOnly = await verifier.verify(
      await signToken({ subject: null, claims: { email: "bob@example.com" } }),
    );
    expect(emailOnly.subject).toBe("bob@example.com");
    expect(emailOnly.email).toBe("bob@example.com");

    const noSubjectToken = await signToken({ subject: null, claims: { roles: ["announcement"] } });
    await expect(verifier.verify(noSubjectToken)).rejects.toBeInstanceOf(OidcVerificationError);
    try {
      await verifier.verify(noSubjectToken);
    } catch (error) {
      expect((error as OidcVerificationError).code).toBe("invalid_token");
      expect((error as Error).message).not.toContain(noSubjectToken);
    }
  });

  test("rejects expired, wrong audience/issuer, bad signature, unknown kid and disallowed algorithms", async () => {
    const verifier = makeVerifier();
    const nowSeconds = Math.floor(Date.now() / 1000);
    const hmacSecret = new TextEncoder().encode("super-secret");
    const hmacToken = await new SignJWT({ roles: ["announcement"] })
      .setProtectedHeader({ alg: "HS256" })
      .setIssuer(ISSUER)
      .setAudience(AUDIENCE)
      .setSubject("user-123")
      .setIssuedAt()
      .setExpirationTime("5m")
      .sign(hmacSecret);
    const noneToken = unsignedToken({
      iss: ISSUER,
      aud: AUDIENCE,
      sub: "user-123",
      roles: ["announcement"],
      exp: nowSeconds + 300,
    });

    const cases: Array<[string, string]> = [
      ["expired", await signToken({ expiresAt: nowSeconds - 120 })],
      ["not-before", await signToken({ notBefore: nowSeconds + 600 })],
      ["wrong audience", await signToken({ audience: "other-audience" })],
      ["wrong issuer", await signToken({ issuer: "https://other-issuer.example.test" })],
      ["bad signature", await signToken({ key: otherKey.privateKey })],
      ["unknown kid", await signToken({ header: { kid: "unknown-kid" } })],
      ["alg none", noneToken],
      ["alg HS256", hmacToken],
    ];

    for (const [label, token] of cases) {
      let caught: unknown;
      try {
        await verifier.verify(token);
      } catch (error) {
        caught = error;
      }
      expect(caught, label).toBeInstanceOf(OidcVerificationError);
      expect((caught as OidcVerificationError).code, label).toBe("invalid_token");
      expect((caught as Error).message, label).not.toContain(token);

      const authorized = await authorizeAdmin(requestWithToken(token), { oidc: verifier }, [
        "announcement",
      ]);
      expect(authorized.ok, label).toBe(false);
      if (!authorized.ok) {
        expect(authorized.error.status, label).toBe(401);
        expect(authorized.error.code, label).toBe("unauthorized");
      }
    }
  });

  test("discovers jwks_uri and caches the discovery document", async () => {
    const issuer = `${baseUrl}/issuer`;
    const verifier = createOidcVerifier({ issuer, audience: AUDIENCE });
    const token = await signToken({ issuer, claims: { roles: ["announcement"] } });

    const first = await verifier.verify(token);
    expect(first.subject).toBe("user-123");
    const second = await verifier.verify(token);
    expect(second.subject).toBe("user-123");
    expect(discoveryRequests).toBe(1);
    expect(jwksRequests).toBeGreaterThan(0);
  });

  test("retries discovery after a failure", async () => {
    const issuer = `${baseUrl}/issuer`;
    const verifier = createOidcVerifier({ issuer, audience: AUDIENCE });
    const token = await signToken({ issuer, claims: { roles: ["announcement"] } });

    discoveryStatus = 503;
    await expect(verifier.verify(token)).rejects.toMatchObject({ code: "discovery_failed" });
    expect(discoveryRequests).toBe(1);

    discoveryStatus = 200;
    const identity = await verifier.verify(token);
    expect(identity.subject).toBe("user-123");
    expect(discoveryRequests).toBe(2);
  });
});

describe("authorizeAdmin", () => {
  test("authorizes OIDC tokens with the required role and prefers email as actor", async () => {
    const verifier = makeVerifier();
    const token = await signToken({
      claims: { email: "alice@example.com", name: "Alice", roles: ["announcement"] },
    });
    const result = await authorizeAdmin(
      requestWithToken(token, { "X-Axl-Operator": "spoofed" }),
      { oidc: verifier },
      ["announcement"],
    );
    expect(result).toEqual({
      ok: true,
      actor: "alice@example.com",
      method: "oidc",
      roles: ["announcement"],
    });
  });

  test("falls back to subject when the OIDC token has no email", async () => {
    const verifier = makeVerifier();
    const token = await signToken({ claims: { name: "Alice", roles: ["announcement"] } });
    const result = await authorizeAdmin(requestWithToken(token), { oidc: verifier }, [
      "announcement",
    ]);
    expect(result).toEqual({
      ok: true,
      actor: "user-123",
      method: "oidc",
      roles: ["announcement"],
    });
  });

  test("returns 403 forbidden when the OIDC token lacks a required role", async () => {
    const verifier = makeVerifier();
    const token = await signToken({
      claims: { email: "viewer@example.com", roles: ["viewer"] },
    });
    const result = await authorizeAdmin(requestWithToken(token), { oidc: verifier }, [
      "announcement",
    ]);
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.error).toBeInstanceOf(ApiError);
      expect(result.error.status).toBe(403);
      expect(result.error.code).toBe("forbidden");
    }
  });

  test("the admin role satisfies any required roles", async () => {
    const verifier = makeVerifier();
    const token = await signToken({
      claims: { email: "root@example.com", roles: ["admin"] },
    });
    const result = await authorizeAdmin(requestWithToken(token), { oidc: verifier }, [
      "announcement",
      "billing",
    ]);
    expect(result).toEqual({
      ok: true,
      actor: "root@example.com",
      method: "oidc",
      roles: ["admin"],
    });
  });

  test("accepts the static admin token with operator header or admin default", async () => {
    const withHeader = await authorizeAdmin(
      requestWithToken("static-secret", { "X-Axl-Operator": "  alice  " }),
      { adminToken: "static-secret" },
      ["announcement"],
    );
    expect(withHeader).toEqual({
      ok: true,
      actor: "alice",
      method: "token",
      roles: ["admin"],
    });

    const defaultActor = await authorizeAdmin(
      requestWithToken("static-secret"),
      { adminToken: "static-secret" },
      ["announcement"],
    );
    expect(defaultActor).toEqual({
      ok: true,
      actor: "admin",
      method: "token",
      roles: ["admin"],
    });

    const customHeader = await authorizeAdmin(
      requestWithToken("static-secret", { "X-Operator": "bob" }),
      { adminToken: "static-secret", operatorHeader: "X-Operator" },
      ["announcement"],
    );
    expect(customHeader).toMatchObject({ ok: true, actor: "bob", method: "token" });
  });

  test("static token wins when configured and OIDC fallback handles other tokens", async () => {
    const verifier = makeVerifier();
    const oidcToken = await signToken({
      claims: { email: "alice@example.com", roles: ["announcement"] },
    });
    const options = { adminToken: "static-secret", oidc: verifier };

    const staticResult = await authorizeAdmin(
      requestWithToken("static-secret", { "X-Axl-Operator": "legacy" }),
      options,
      ["announcement"],
    );
    expect(staticResult).toEqual({
      ok: true,
      actor: "legacy",
      method: "token",
      roles: ["admin"],
    });

    const oidcResult = await authorizeAdmin(requestWithToken(oidcToken), options, ["announcement"]);
    expect(oidcResult).toEqual({
      ok: true,
      actor: "alice@example.com",
      method: "oidc",
      roles: ["announcement"],
    });
  });

  test("returns 401 for missing, malformed or invalid bearer tokens", async () => {
    const verifier = makeVerifier();
    const missing = await authorizeAdmin(new Request("http://localhost/"), { oidc: verifier }, [
      "announcement",
    ]);
    expect(missing.ok).toBe(false);
    if (!missing.ok) {
      expect(missing.error.status).toBe(401);
      expect(missing.error.code).toBe("unauthorized");
      expect(missing.error.headers["WWW-Authenticate"]).toBe("Bearer");
    }

    const malformed = await authorizeAdmin(
      new Request("http://localhost/", { headers: { Authorization: "Basic abc" } }),
      { adminToken: "static-secret" },
      ["announcement"],
    );
    expect(malformed.ok).toBe(false);
    if (!malformed.ok) expect(malformed.error.status).toBe(401);

    const wrongStatic = await authorizeAdmin(
      requestWithToken("wrong-token"),
      { adminToken: "static-secret" },
      ["announcement"],
    );
    expect(wrongStatic.ok).toBe(false);
    if (!wrongStatic.ok) expect(wrongStatic.error.status).toBe(401);

    const invalidOidc = await authorizeAdmin(requestWithToken("not-a-jwt"), { oidc: verifier }, [
      "announcement",
    ]);
    expect(invalidOidc.ok).toBe(false);
    if (!invalidOidc.ok) {
      expect(invalidOidc.error.status).toBe(401);
      expect(invalidOidc.error.code).toBe("unauthorized");
    }
  });

  test("returns 503 auth_unconfigured when neither token nor OIDC is configured", async () => {
    const result = await authorizeAdmin(requestWithToken("anything"), {}, ["announcement"]);
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.error).toBeInstanceOf(ApiError);
      expect(result.error.status).toBe(503);
      expect(result.error.code).toBe("auth_unconfigured");
    }
  });
});
