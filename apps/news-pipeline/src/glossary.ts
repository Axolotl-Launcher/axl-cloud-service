// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { isRecord, type GlossaryTerm } from "./types.ts";

/** Absolute path of the bundled zh-CN glossary shipped with this package. */
export function bundledGlossaryPath(): string {
  return fileURLToPath(new URL("../glossary/zh-CN.json", import.meta.url));
}

export interface LoadedGlossary {
  lang: string;
  version: number;
  source?: string | undefined;
  terms: GlossaryTerm[];
}

function parseGlossary(raw: unknown, path: string): LoadedGlossary {
  const container = Array.isArray(raw) ? { terms: raw } : raw;
  if (!isRecord(container) || !Array.isArray(container["terms"])) {
    throw new Error(`Invalid glossary file ${path}: expected an object with a terms array`);
  }
  const terms: GlossaryTerm[] = [];
  const seen = new Set<string>();
  for (const item of container["terms"]) {
    if (!isRecord(item)) {
      throw new Error(`Invalid glossary file ${path}: every term must be an object`);
    }
    const source = item["source"];
    const target = item["target"];
    if (typeof source !== "string" || source.trim() === "") {
      throw new Error(`Invalid glossary file ${path}: term source must be a non-empty string`);
    }
    if (typeof target !== "string" || target.trim() === "") {
      throw new Error(`Invalid glossary file ${path}: term target must be a non-empty string`);
    }
    const normalizedSource = source.trim();
    if (seen.has(normalizedSource)) continue;
    seen.add(normalizedSource);
    const note = typeof item["note"] === "string" ? item["note"] : undefined;
    terms.push({ source: normalizedSource, target: target.trim(), note });
  }
  if (terms.length === 0) {
    throw new Error(`Invalid glossary file ${path}: glossary has no terms`);
  }
  return {
    lang: typeof container["lang"] === "string" ? container["lang"] : "zh-CN",
    version: typeof container["version"] === "number" ? container["version"] : 1,
    source: typeof container["source"] === "string" ? container["source"] : undefined,
    terms,
  };
}

/**
 * Loads a glossary JSON file (`{lang, version, source, terms:[{source,target,note?}]}`
 * or a bare term array). When `path` is omitted/empty the bundled
 * `glossary/zh-CN.json` is used.
 */
export function loadGlossary(path?: string | undefined): LoadedGlossary {
  const resolved = path !== undefined && path.trim() !== "" ? path.trim() : bundledGlossaryPath();
  let rawText: string;
  try {
    rawText = readFileSync(resolved, "utf8");
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    throw new Error(`Failed to read glossary file ${resolved}: ${message}`);
  }
  let raw: unknown;
  try {
    raw = JSON.parse(rawText) as unknown;
  } catch {
    throw new Error(`Failed to parse glossary JSON in ${resolved}`);
  }
  return parseGlossary(raw, resolved);
}
