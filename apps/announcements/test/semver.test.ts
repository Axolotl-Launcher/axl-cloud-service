// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  compareSemVer,
  parseExactSemVerRange,
  parseSemVer,
  parseSemVerRange,
  satisfiesSemVerRange,
  tryParseSemVerRange,
} from "../src/semver.ts";

describe("SemVer parsing", () => {
  test("parses strict versions with prerelease and build metadata", () => {
    const parsed = parseSemVer("1.2.3-beta.1+build.5");
    expect(parsed).toEqual({
      major: 1,
      minor: 2,
      patch: 3,
      prerelease: ["beta", "1"],
      build: ["build", "5"],
    });
    expect(parseSemVer("0.0.0")).toBeDefined();
  });

  test("rejects malformed versions", () => {
    for (const value of [
      "1.2",
      "1.2.3.4",
      "01.2.3",
      "v1.2.3",
      "1.2.3-",
      "1.2.3+",
      "1.2.3-01",
      " 1.2.3",
    ]) {
      expect(parseSemVer(value)).toBeUndefined();
    }
  });
});

describe("SemVer precedence", () => {
  test("orders prerelease identifiers per SemVer 2.0.0", () => {
    const ordered = [
      "1.0.0-alpha",
      "1.0.0-alpha.1",
      "1.0.0-alpha.beta",
      "1.0.0-beta",
      "1.0.0-beta.2",
      "1.0.0-beta.11",
      "1.0.0-rc.1",
      "1.0.0",
    ].map((value) => {
      const parsed = parseSemVer(value);
      if (parsed === undefined) throw new Error(value);
      return parsed;
    });
    for (let index = 1; index < ordered.length; index += 1) {
      const previous = ordered[index - 1];
      const current = ordered[index];
      if (previous === undefined || current === undefined) throw new Error("missing");
      expect(compareSemVer(previous, current)).toBe(-1);
      expect(compareSemVer(current, previous)).toBe(1);
    }
  });

  test("ignores build metadata", () => {
    expect(satisfiesSemVerRange("1.2.3+foo", "=1.2.3+bar")).toBe(true);
    expect(satisfiesSemVerRange("1.2.3+foo", "1.2.3")).toBe(true);
  });
});

describe("SemVer ranges", () => {
  test("supports whitespace AND ranges, comparators and exact versions", () => {
    expect(satisfiesSemVerRange("1.5.0", ">=1.0.0 <2.0.0")).toBe(true);
    expect(satisfiesSemVerRange("2.0.0", ">=1.0.0 <2.0.0")).toBe(false);
    expect(satisfiesSemVerRange("1.2.3", "1.2.3")).toBe(true);
    expect(satisfiesSemVerRange("1.2.4", "=1.2.3")).toBe(false);
    expect(satisfiesSemVerRange("1.2.3", "> 1.2.2 <= 1.2.3")).toBe(true);
    expect(satisfiesSemVerRange("1.2.3", ">1.2.3")).toBe(false);
  });

  test("supports OR, wildcard, caret and tilde", () => {
    expect(satisfiesSemVerRange("1.2.3", "*")).toBe(true);
    expect(satisfiesSemVerRange("1.0.0-beta.1", "*")).toBe(false);
    expect(satisfiesSemVerRange("2.0.0", "1.0.0 || 2.0.0")).toBe(true);
    expect(satisfiesSemVerRange("2.0.0", "<1.0.0 || >=2.0.0")).toBe(true);
    expect(satisfiesSemVerRange("1.9.9", "^1.2.3")).toBe(true);
    expect(satisfiesSemVerRange("2.0.0", "^1.2.3")).toBe(false);
    expect(satisfiesSemVerRange("0.2.9", "^0.2.3")).toBe(true);
    expect(satisfiesSemVerRange("0.3.0", "^0.2.3")).toBe(false);
    expect(satisfiesSemVerRange("0.0.3", "^0.0.3")).toBe(true);
    expect(satisfiesSemVerRange("0.0.4", "^0.0.3")).toBe(false);
    expect(satisfiesSemVerRange("1.2.9", "~1.2.3")).toBe(true);
    expect(satisfiesSemVerRange("1.3.0", "~1.2.3")).toBe(false);
  });

  test("handles prerelease comparators", () => {
    expect(satisfiesSemVerRange("1.0.0-beta.2", ">=1.0.0-beta.1")).toBe(true);
    expect(satisfiesSemVerRange("1.0.0-beta.2", ">=0.9.0")).toBe(false);
    expect(satisfiesSemVerRange("1.0.0", ">=1.0.0-beta.1")).toBe(true);
  });

  test("rejects invalid ranges with clear errors", () => {
    for (const value of [
      "",
      "   ",
      ">=1.0",
      "1.x",
      ">=1.0.0 ||",
      "~",
      "1.2.3 - 2.0.0",
      ">>1.0.0",
    ]) {
      expect(() => parseSemVerRange(value)).toThrow();
      expect(tryParseSemVerRange(value)).toBeUndefined();
    }
  });

  test("extracts exact versions from exact ranges", () => {
    expect(parseExactSemVerRange("1.9.4")).toBe("1.9.4");
    expect(parseExactSemVerRange("=1.9.4")).toBe("1.9.4");
    expect(parseExactSemVerRange(">=1.0.0 <2.0.0")).toBeUndefined();
    expect(parseExactSemVerRange("*")).toBeUndefined();
  });
});
