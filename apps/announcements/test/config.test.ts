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
    expect(config.updatesInternalUrl).toBeUndefined();
  });

  test("reads configured values", () => {
    const config = loadConfig({
      PORT: "9090",
      DATABASE_URL: "postgres://axl:axl@127.0.0.1:5432/axl_cloud",
      ADMIN_TOKEN: "secret",
      UPDATES_INTERNAL_URL: "http://updates:8081",
      UPDATES_INTERNAL_TOKEN: "internal",
      LOG_LEVEL: "DEBUG",
      SERVICE_VERSION: "1.2.3",
    });
    expect(config.port).toBe(9090);
    expect(config.databaseUrl).toBe("postgres://axl:axl@127.0.0.1:5432/axl_cloud");
    expect(config.adminToken).toBe("secret");
    expect(config.updatesInternalUrl).toBe("http://updates:8081");
    expect(config.updatesInternalToken).toBe("internal");
    expect(config.logLevel).toBe("debug");
    expect(config.serviceVersion).toBe("1.2.3");
  });

  test("treats empty optional values as unset", () => {
    const config = loadConfig({
      DATABASE_URL: "",
      ADMIN_TOKEN: "",
      UPDATES_INTERNAL_URL: "",
      UPDATES_INTERNAL_TOKEN: "",
      LOG_LEVEL: "",
      SERVICE_VERSION: "",
    });
    expect(config.databaseUrl).toBeUndefined();
    expect(config.adminToken).toBeUndefined();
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
});
