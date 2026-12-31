// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  boolEnv,
  intEnv,
  loadEnvConfig,
  optionalEnv,
  parseLogLevel,
  requireEnv,
} from "../src/index.ts";

describe("environment helpers", () => {
  test("requireEnv returns values and names missing variables without values", () => {
    expect(requireEnv("DATABASE_URL", { DATABASE_URL: "postgres://local/db" })).toBe(
      "postgres://local/db",
    );
    expect(() => requireEnv("DATABASE_URL", {})).toThrow(
      "Missing required environment variable: DATABASE_URL",
    );
    expect(() => requireEnv("TOKEN", { TOKEN: "" })).toThrow(/TOKEN/);
  });

  test("loadEnvConfig validates all required names in one error", () => {
    expect(loadEnvConfig(["A", "B"], { A: "1", B: "2", C: "ignored" })).toEqual({ A: "1", B: "2" });
    let message = "";
    try {
      loadEnvConfig(["DATABASE_URL", "REDIS_URL", "PRESENT"], { PRESENT: "value", REDIS_URL: "" });
    } catch (error) {
      message = error instanceof Error ? error.message : String(error);
    }
    expect(message).toContain("DATABASE_URL");
    expect(message).toContain("REDIS_URL");
    expect(message).not.toContain("PRESENT");
    expect(message).not.toContain("value");
  });

  test("optionalEnv supports (name, env), fallbacks and empty values", () => {
    expect(optionalEnv("MISSING", {})).toBeUndefined();
    expect(optionalEnv("PRESENT", { PRESENT: "yes" })).toBe("yes");
    expect(optionalEnv("EMPTY", { EMPTY: "" })).toBeUndefined();
    expect(optionalEnv("MISSING", "fallback", {})).toBe("fallback");
    expect(optionalEnv("EMPTY", "fallback", { EMPTY: "" })).toBe("fallback");
    expect(optionalEnv("PRESENT", "fallback", { PRESENT: "value" })).toBe("value");
    expect(optionalEnv("MISSING", {}, "fallback")).toBe("fallback");
    expect(optionalEnv("PRESENT", { PRESENT: "value" }, "fallback")).toBe("value");
  });

  test("intEnv parses integers, falls back and never echoes invalid values", () => {
    expect(intEnv("PORT", 3000, {})).toBe(3000);
    expect(intEnv("PORT", 3000, { PORT: "" })).toBe(3000);
    expect(intEnv("PORT", 3000, { PORT: "8080" })).toBe(8080);
    expect(intEnv("OFFSET", 0, { OFFSET: "-12" })).toBe(-12);
    let message = "";
    try {
      intEnv("PORT", 3000, { PORT: "not-a-number-secret" });
    } catch (error) {
      message = error instanceof Error ? error.message : String(error);
    }
    expect(message).toContain("PORT");
    expect(message).not.toContain("not-a-number-secret");
    expect(() => intEnv("PORT", 3000, { PORT: "1.5" })).toThrow(/PORT/);
  });

  test("boolEnv parses truthy/falsy strings and rejects invalid values", () => {
    expect(boolEnv("FLAG", false, {})).toBe(false);
    expect(boolEnv("FLAG", false, { FLAG: "true" })).toBe(true);
    expect(boolEnv("FLAG", false, { FLAG: "1" })).toBe(true);
    expect(boolEnv("FLAG", false, { FLAG: "YES" })).toBe(true);
    expect(boolEnv("FLAG", true, { FLAG: "off" })).toBe(false);
    expect(boolEnv("FLAG", true, { FLAG: "0" })).toBe(false);
    let message = "";
    try {
      boolEnv("FLAG", false, { FLAG: "secret-weird-value" });
    } catch (error) {
      message = error instanceof Error ? error.message : String(error);
    }
    expect(message).toContain("FLAG");
    expect(message).not.toContain("secret-weird-value");
  });

  test("parseLogLevel normalizes valid values and rejects unknown ones", () => {
    expect(parseLogLevel(undefined)).toBe("info");
    expect(parseLogLevel("")).toBe("info");
    expect(parseLogLevel("DEBUG")).toBe("debug");
    expect(parseLogLevel(" warn ")).toBe("warn");
    expect(parseLogLevel(undefined, "error")).toBe("error");
    expect(() => parseLogLevel("trace")).toThrow(/LOG_LEVEL/);
    try {
      parseLogLevel("secret-level");
    } catch (error) {
      expect(error instanceof Error ? error.message : "").not.toContain("secret-level");
    }
  });
});
