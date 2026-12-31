// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  DEFAULT_HOST,
  DEFAULT_OXYNOTE_ANNOUNCEMENT_TAG,
  DEFAULT_OXYNOTE_SYNC_INTERVAL_SECONDS,
  DEFAULT_OXYNOTE_SYNC_TIMEOUT_MS,
  DEFAULT_PORT,
  DEFAULT_SERVICE_VERSION,
  loadConfig,
} from "../src/config.ts";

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
    expect(config.oxynoteMcpUrl).toBeUndefined();
    expect(config.oxynoteMcpToken).toBeUndefined();
    expect(config.oxynoteAnnouncementTag).toBe(DEFAULT_OXYNOTE_ANNOUNCEMENT_TAG);
    expect(config.oxynoteSyncIntervalSeconds).toBe(DEFAULT_OXYNOTE_SYNC_INTERVAL_SECONDS);
    expect(config.oxynoteSyncTimeoutMs).toBe(DEFAULT_OXYNOTE_SYNC_TIMEOUT_MS);
    expect(config.oxynoteSyncOnStart).toBe(true);
  });

  test("reads Oxynote configuration and parses durations", () => {
    const config = loadConfig({
      OXYNOTE_MCP_URL: "http://127.0.0.1:8080/core/api/mcp",
      OXYNOTE_MCP_TOKEN: "token",
      OXYNOTE_ANNOUNCEMENT_TAG: "  announcements  ",
      OXYNOTE_SYNC_INTERVAL: "2m",
      OXYNOTE_SYNC_TIMEOUT: "1500ms",
      OXYNOTE_SYNC_ON_START: "false",
    });
    expect(config.oxynoteMcpUrl).toBe("http://127.0.0.1:8080/core/api/mcp");
    expect(config.oxynoteMcpToken).toBe("token");
    expect(config.oxynoteAnnouncementTag).toBe("announcements");
    expect(config.oxynoteSyncIntervalSeconds).toBe(120);
    expect(config.oxynoteSyncTimeoutMs).toBe(1500);
    expect(config.oxynoteSyncOnStart).toBe(false);

    const durationCases: Array<[string, number]> = [
      ["0", 0],
      ["30", 30],
      ["45s", 45],
      ["1m", 60],
      ["2h", 7200],
    ];
    for (const [raw, expected] of durationCases) {
      expect(loadConfig({ OXYNOTE_SYNC_INTERVAL: raw }).oxynoteSyncIntervalSeconds).toBe(expected);
    }
    const timeoutCases: Array<[string, number]> = [
      ["5s", 5000],
      ["500ms", 500],
      ["30", 30000],
      ["2m", 120000],
    ];
    for (const [raw, expected] of timeoutCases) {
      expect(loadConfig({ OXYNOTE_SYNC_TIMEOUT: raw }).oxynoteSyncTimeoutMs).toBe(expected);
    }
  });

  test("requires OXYNOTE_MCP_TOKEN when OXYNOTE_MCP_URL is set", () => {
    expect(() => loadConfig({ OXYNOTE_MCP_URL: "http://127.0.0.1:8080/core/api/mcp" })).toThrow(
      "OXYNOTE_MCP_TOKEN",
    );
    expect(() =>
      loadConfig({ OXYNOTE_MCP_URL: "ftp://oxynote/core/api/mcp", OXYNOTE_MCP_TOKEN: "token" }),
    ).toThrow("OXYNOTE_MCP_URL");
    expect(() =>
      loadConfig({
        OXYNOTE_MCP_URL: "http://user:{{PASSWORD_x}}@oxynote/core/api/mcp",
        OXYNOTE_MCP_TOKEN: "token",
      }),
    ).toThrow("credentials");
  });

  test("rejects invalid Oxynote durations, tags and booleans", () => {
    expect(() => loadConfig({ OXYNOTE_SYNC_INTERVAL: "-1" })).toThrow("OXYNOTE_SYNC_INTERVAL");
    expect(() => loadConfig({ OXYNOTE_SYNC_INTERVAL: "1.5s" })).toThrow("OXYNOTE_SYNC_INTERVAL");
    expect(() => loadConfig({ OXYNOTE_SYNC_INTERVAL: "2d" })).toThrow("OXYNOTE_SYNC_INTERVAL");
    expect(() => loadConfig({ OXYNOTE_SYNC_TIMEOUT: "0" })).toThrow("OXYNOTE_SYNC_TIMEOUT");
    expect(() => loadConfig({ OXYNOTE_SYNC_TIMEOUT: "abc" })).toThrow("OXYNOTE_SYNC_TIMEOUT");
    expect(() => loadConfig({ OXYNOTE_SYNC_ON_START: "maybe" })).toThrow("OXYNOTE_SYNC_ON_START");
    expect(() => loadConfig({ OXYNOTE_ANNOUNCEMENT_TAG: "   " })).toThrow(
      "OXYNOTE_ANNOUNCEMENT_TAG",
    );
    expect(() => loadConfig({ OXYNOTE_ANNOUNCEMENT_TAG: "x".repeat(129) })).toThrow(
      "OXYNOTE_ANNOUNCEMENT_TAG",
    );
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
