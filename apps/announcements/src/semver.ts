// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

/**
 * Small strict SemVer 2.0.0 parser and range evaluator.
 *
 * Supported range grammar:
 *   range      := alternative ( "||" alternative )*
 *   alternative:= comparator ( whitespace comparator )* | "*"
 *   comparator := ( ">=" | "<=" | ">" | "<" | "=" | "^" | "~" | "" ) version
 *
 * Build metadata is ignored for precedence. Prerelease versions follow the
 * SemVer rule: a prerelease version can only satisfy an alternative that
 * contains a comparator with a prerelease version on the same major/minor/patch
 * tuple. `*` does not match prerelease versions.
 */

export interface SemVer {
  major: number;
  minor: number;
  patch: number;
  prerelease: string[];
  build: string[];
}

export type RangeOperator = ">" | ">=" | "<" | "<=" | "=";

export interface RangeComparator {
  operator: RangeOperator;
  version: SemVer;
}

export type SemVerRangeAlternative =
  | { kind: "any" }
  | { kind: "comparators"; comparators: RangeComparator[] };

export interface SemVerRange {
  raw: string;
  alternatives: SemVerRangeAlternative[];
}

const NUMERIC_IDENTIFIER = /^(?:0|[1-9][0-9]*)$/;
const PRERELEASE_IDENTIFIER = /^[0-9A-Za-z-]+$/;
const BUILD_IDENTIFIER = /^[0-9A-Za-z-]+$/;

const SEMVER_RE =
  /^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z.-]+))?(?:\+([0-9A-Za-z.-]+))?$/;

function parseIdentifierList(value: string, numericAware: boolean): string[] | undefined {
  const parts = value.split(".");
  if (parts.length === 0) return undefined;
  for (const part of parts) {
    if (part === "") return undefined;
    if (numericAware) {
      if (!PRERELEASE_IDENTIFIER.test(part)) return undefined;
      if (/^[0-9]+$/.test(part) && !NUMERIC_IDENTIFIER.test(part)) return undefined;
    } else if (!BUILD_IDENTIFIER.test(part)) {
      return undefined;
    }
  }
  return parts;
}

/** Parses a strict `major.minor.patch[-prerelease][+build]` version. */
export function parseSemVer(input: string): SemVer | undefined {
  const match = SEMVER_RE.exec(input);
  if (match === null) return undefined;
  const majorRaw = match[1];
  const minorRaw = match[2];
  const patchRaw = match[3];
  if (majorRaw === undefined || minorRaw === undefined || patchRaw === undefined) return undefined;
  const major = Number(majorRaw);
  const minor = Number(minorRaw);
  const patch = Number(patchRaw);
  if (
    !Number.isSafeInteger(major) ||
    !Number.isSafeInteger(minor) ||
    !Number.isSafeInteger(patch)
  ) {
    return undefined;
  }
  let prerelease: string[] = [];
  if (match[4] !== undefined) {
    const parsed = parseIdentifierList(match[4], true);
    if (parsed === undefined) return undefined;
    prerelease = parsed;
  }
  let build: string[] = [];
  if (match[5] !== undefined) {
    const parsed = parseIdentifierList(match[5], false);
    if (parsed === undefined) return undefined;
    build = parsed;
  }
  return { major, minor, patch, prerelease, build };
}

function compareNumericIdentifiers(left: string, right: string): number {
  if (left.length !== right.length) return left.length < right.length ? -1 : 1;
  if (left === right) return 0;
  return left < right ? -1 : 1;
}

function comparePrerelease(left: string[], right: string[]): number {
  if (left.length === 0 && right.length === 0) return 0;
  if (left.length === 0) return 1; // release has higher precedence than prerelease
  if (right.length === 0) return -1;
  const length = Math.min(left.length, right.length);
  for (let index = 0; index < length; index += 1) {
    const a = left[index];
    const b = right[index];
    if (a === undefined || b === undefined) continue;
    if (a === b) continue;
    const aNumeric = /^[0-9]+$/.test(a);
    const bNumeric = /^[0-9]+$/.test(b);
    if (aNumeric && bNumeric) return compareNumericIdentifiers(a, b);
    if (aNumeric) return -1;
    if (bNumeric) return 1;
    return a < b ? -1 : 1;
  }
  if (left.length === right.length) return 0;
  return left.length < right.length ? -1 : 1;
}

/** Compares two versions by SemVer precedence, ignoring build metadata. */
export function compareSemVer(left: SemVer, right: SemVer): number {
  if (left.major !== right.major) return left.major < right.major ? -1 : 1;
  if (left.minor !== right.minor) return left.minor < right.minor ? -1 : 1;
  if (left.patch !== right.patch) return left.patch < right.patch ? -1 : 1;
  return comparePrerelease(left.prerelease, right.prerelease);
}

function version(major: number, minor: number, patch: number): SemVer {
  return { major, minor, patch, prerelease: [], build: [] };
}

function comparator(operator: RangeOperator, target: SemVer): RangeComparator {
  return { operator, version: target };
}

function expandCaret(base: SemVer): RangeComparator[] {
  if (base.major > 0) {
    return [comparator(">=", base), comparator("<", version(base.major + 1, 0, 0))];
  }
  if (base.minor > 0) {
    return [comparator(">=", base), comparator("<", version(0, base.minor + 1, 0))];
  }
  return [comparator(">=", base), comparator("<", version(0, 0, base.patch + 1))];
}

function expandTilde(base: SemVer): RangeComparator[] {
  return [comparator(">=", base), comparator("<", version(base.major, base.minor + 1, 0))];
}

const OPERATOR_PREFIXES = [">=", "<=", ">", "<", "=", "^", "~"] as const;

function parseAlternative(rawAlternative: string): SemVerRangeAlternative {
  const trimmed = rawAlternative.trim();
  if (trimmed === "") throw new Error("empty range alternative");
  if (trimmed === "*") return { kind: "any" };
  if (trimmed.includes("*")) {
    throw new Error("wildcards are only supported as a standalone `*` range");
  }

  const tokens = trimmed.split(/\s+/);
  const comparators: RangeComparator[] = [];
  let index = 0;
  while (index < tokens.length) {
    let token = tokens[index];
    index += 1;
    if (token === undefined) break;
    let operatorText = "";
    for (const prefix of OPERATOR_PREFIXES) {
      if (token.startsWith(prefix)) {
        operatorText = prefix;
        token = token.slice(prefix.length);
        break;
      }
    }
    if (token === "") {
      const next = tokens[index];
      if (next === undefined) throw new Error(`missing version after operator ${operatorText}`);
      token = next;
      index += 1;
    }
    const parsed = parseSemVer(token);
    if (parsed === undefined) {
      throw new Error(`invalid version or comparator: ${tokens[index - 1] ?? token}`);
    }
    switch (operatorText) {
      case "":
      case "=":
        comparators.push(comparator("=", parsed));
        break;
      case ">":
      case ">=":
      case "<":
      case "<=":
        comparators.push(comparator(operatorText, parsed));
        break;
      case "^":
        comparators.push(...expandCaret(parsed));
        break;
      case "~":
        comparators.push(...expandTilde(parsed));
        break;
      default:
        throw new Error(`unsupported operator: ${operatorText}`);
    }
  }
  if (comparators.length === 0) throw new Error("empty range alternative");
  return { kind: "comparators", comparators };
}

/** Parses a SemVer range expression, throwing a descriptive Error when invalid. */
export function parseSemVerRange(input: string): SemVerRange {
  const trimmed = input.trim();
  if (trimmed === "") throw new Error("range must not be empty");
  const parts = trimmed.split("||");
  if (parts.length === 0) throw new Error("range must not be empty");
  const alternatives: SemVerRangeAlternative[] = [];
  for (const part of parts) {
    try {
      alternatives.push(parseAlternative(part));
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      throw new Error(`invalid SemVer range: ${message}`);
    }
  }
  return { raw: trimmed, alternatives };
}

/** Returns undefined instead of throwing when a range is invalid. */
export function tryParseSemVerRange(input: string): SemVerRange | undefined {
  try {
    return parseSemVerRange(input);
  } catch {
    return undefined;
  }
}

function testComparator(candidate: SemVer, entry: RangeComparator): boolean {
  const comparison = compareSemVer(candidate, entry.version);
  switch (entry.operator) {
    case "=":
      return comparison === 0;
    case ">":
      return comparison > 0;
    case ">=":
      return comparison >= 0;
    case "<":
      return comparison < 0;
    case "<=":
      return comparison <= 0;
  }
}

function satisfiesAlternative(candidate: SemVer, alternative: SemVerRangeAlternative): boolean {
  if (alternative.kind === "any") return candidate.prerelease.length === 0;
  for (const entry of alternative.comparators) {
    if (!testComparator(candidate, entry)) return false;
  }
  if (candidate.prerelease.length > 0) {
    const allowed = alternative.comparators.some(
      (entry) =>
        entry.version.prerelease.length > 0 &&
        entry.version.major === candidate.major &&
        entry.version.minor === candidate.minor &&
        entry.version.patch === candidate.patch,
    );
    if (!allowed) return false;
  }
  return true;
}

/** Evaluates whether `candidate` satisfies the parsed or textual range. */
export function satisfiesSemVerRange(
  candidate: SemVer | string,
  range: SemVerRange | string,
): boolean {
  let parsedCandidate: SemVer | undefined;
  if (typeof candidate === "string") {
    parsedCandidate = parseSemVer(candidate.trim());
  } else {
    parsedCandidate = candidate;
  }
  if (parsedCandidate === undefined) return false;
  let parsedRange: SemVerRange;
  if (typeof range === "string") {
    try {
      parsedRange = parseSemVerRange(range);
    } catch {
      return false;
    }
  } else {
    parsedRange = range;
  }
  return parsedRange.alternatives.some((alternative) =>
    satisfiesAlternative(parsedCandidate, alternative),
  );
}

/**
 * Returns the exact version when the range selects a single exact version
 * (`1.2.3` or `=1.2.3`), otherwise undefined.
 */
export function parseExactSemVerRange(input: string): string | undefined {
  const trimmed = input.trim();
  const match = /^(?:=\s*)?(.+)$/.exec(trimmed);
  if (match === null) return undefined;
  const versionText = match[1];
  if (versionText === undefined) return undefined;
  const parsed = parseSemVer(versionText);
  if (parsed === undefined) return undefined;
  return versionText;
}
