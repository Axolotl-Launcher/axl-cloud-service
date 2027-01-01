// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { DEFAULT_HOST, DEFAULT_PORT, DEFAULT_SERVICE_VERSION, loadConfig } from "../src/config.ts";

describe("loadConfig", () => {
  test("uses defaults for an empty environment", () => {
    const config = loadConfig({});
    expect(config.host).toBe(DEFAULT_HOST);
    expect(config.port).toBe(DEFAULT_PORT);
    expect(config.logLevel).toBe("info");
    expect(config.serviceVersion).toBe(DEFAULT_SERVICE_VERSION);
    expect(config.databaseUrl).toBeUndefined();
    expect(config.adminToken).toBeUndefined();
    expect(config.oidc).toBeUndefined();
    expect(config.updatesInternalUrl).toBeUndefined();
  });

  test("reads configured values", () => {
    const config = loadConfig({
      PORT: "9090",
      DATABASE_URL: "postgres://axl:axl@127.0.0.1:5432/axl_cloud",
      ADMIN_TOKEN: "secret",
      OIDC_ISSUER: "https://issuer.example.com",
      OIDC_AUDIENCE: "announcements",
      OIDC_JWKS_URL: "https://issuer.example.com/jwks",
      OIDC_ROLE_CLAIM: "groups",
      OIDC_ROLE_MAP: JSON.stringify({
        editors: "announcement",
        ops: ["announcement", "admin"],
      }),
      OIDC_DEFAULT_ROLES: "announcement, viewer",
      UPDATES_INTERNAL_URL: "http://updates:8081",
      UPDATES_INTERNAL_TOKEN: "internal",
      LOG_LEVEL: "DEBUG",
      SERVICE_VERSION: "1.2.3",
    });
    expect(config.port).toBe(9090);
    expect(config.databaseUrl).toBe("postgres://axl:axl@127.0.0.1:5432/axl_cloud");
    expect(config.adminToken).toBe("secret");
    expect(config.oidc).toEqual({
      issuer: "https://issuer.example.com",
      audience: "announcements",
      jwksUrl: "https://issuer.example.com/jwks",
      roleClaim: "groups",
      roleMap: { editors: "announcement", ops: ["announcement", "admin"] },
      defaultRoles: ["announcement", "viewer"],
    });
    expect(config.updatesInternalUrl).toBe("http://updates:8081");
    expect(config.updatesInternalToken).toBe("internal");
    expect(config.logLevel).toBe("debug");
    expect(config.serviceVersion).toBe("1.2.3");
  });

  test("defaults OIDC role claim and default roles", () => {
    const config = loadConfig({
      OIDC_ISSUER: "https://issuer.example.com/",
      OIDC_AUDIENCE: "announcements",
    });
    expect(config.oidc).toEqual({
      issuer: "https://issuer.example.com/",
      audience: "announcements",
      jwksUrl: undefined,
      roleClaim: "roles",
      roleMap: undefined,
      defaultRoles: [],
    });
  });

  test("treats empty optional values as unset", () => {
    const config = loadConfig({
      DATABASE_URL: "",
      ADMIN_TOKEN: "",
      OIDC_ISSUER: "",
      OIDC_AUDIENCE: "",
      OIDC_JWKS_URL: "",
      OIDC_ROLE_CLAIM: "",
      OIDC_ROLE_MAP: "",
      OIDC_DEFAULT_ROLES: "",
      UPDATES_INTERNAL_URL: "",
      UPDATES_INTERNAL_TOKEN: "",
      LOG_LEVEL: "",
      SERVICE_VERSION: "",
    });
    expect(config.databaseUrl).toBeUndefined();
    expect(config.adminToken).toBeUndefined();
    expect(config.oidc).toBeUndefined();
    expect(config.updatesInternalUrl).toBeUndefined();
    expect(config.serviceVersion).toBe("0.1.0");
  });

  test("rejects invalid values with variable names and without values", () => {
    expect(() => loadConfig({ PORT: "abc" })).toThrow("PORT");
    expect(() => loadConfig({ PORT: "70000" })).toThrow("PORT");
    expect(() => loadConfig({ LOG_LEVEL: "verbose" })).toThrow("LOG_LEVEL");
    expect(() => loadConfig({ DATABASE_URL: "mysql://secret-value" })).toThrow("DATABASE_URL");
    expect(() => loadConfig({ DATABASE_URL: "mysql://secret-value" })).not.toThrow("secret-value");
    expect(() => loadConfig({ UPDATES_INTERNAL_URL: "ftp://updates" })).toThrow(
      "UPDATES_INTERNAL_URL",
    );
    expect(() => loadConfig({ UPDATES_INTERNAL_URL: "http://user:pass@updates:8081" })).toThrow(
      "credentials",
    );
  });

  test("validates OIDC configuration", () => {
    expect(() => loadConfig({ OIDC_ISSUER: "https://issuer.example.com" })).toThrow(
      "OIDC_AUDIENCE",
    );
    expect(() => loadConfig({ OIDC_AUDIENCE: "announcements" })).toThrow("OIDC_ISSUER");
    expect(() => loadConfig({ OIDC_DEFAULT_ROLES: "announcement" })).toThrow("OIDC_ISSUER");
    expect(() => loadConfig({ OIDC_ROLE_CLAIM: "roles" })).toThrow("OIDC_AUDIENCE");
    expect(() =>
      loadConfig({
        OIDC_ISSUER: "ftp://issuer.example.com",
        OIDC_AUDIENCE: "announcements",
      }),
    ).toThrow("OIDC_ISSUER");
    expect(() =>
      loadConfig({
        OIDC_ISSUER: "https://issuer.example.com",
        OIDC_AUDIENCE: "announcements",
        OIDC_JWKS_URL: "ftp://issuer.example.com/jwks",
      }),
    ).toThrow("OIDC_JWKS_URL");
    expect(() =>
      loadConfig({
        OIDC_ISSUER: "https://issuer.example.com",
        OIDC_AUDIENCE: "announcements",
        OIDC_JWKS_URL: "https://user:pass@issuer.example.com/jwks",
      }),
    ).toThrow("credentials");
    for (const bad of [
      "not-json",
      "[]",
      "null",
      '"roles"',
      '{"a": 1}',
      '{"a": [1]}',
      '{"a": ""}',
      '{"": "announcement"}',
    ]) {
      expect(() =>
        loadConfig({
          OIDC_ISSUER: "https://issuer.example.com",
          OIDC_AUDIENCE: "announcements",
          OIDC_ROLE_MAP: bad,
        }),
      ).toThrow("OIDC_ROLE_MAP");
    }
    expect(() =>
      loadConfig({
        OIDC_ISSUER: "https://issuer.example.com",
        OIDC_AUDIENCE: "announcements",
        OIDC_ROLE_MAP: JSON.stringify({ secret: "sensitive-value" }),
      }),
    ).not.toThrow("sensitive-value");
  });
});
