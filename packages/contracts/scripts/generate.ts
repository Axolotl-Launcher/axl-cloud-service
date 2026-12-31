// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Generates TypeScript and Go contract types from the OpenAPI 3.1 specs in
// spec/*.yaml.
//
//   bun run scripts/generate.ts           write generated files
//   bun run scripts/generate.ts --check   compare without modifying the tree
//
// TypeScript output uses the openapi-typescript Node API. Go output uses
// `go tool oapi-codegen -generate types` from packages/go/contracts. Schemas
// shared identically by several specs (for example ErrorEnvelope) are emitted
// once into the single Go `gen` package; every other spec excludes them.

import { spawnSync } from "node:child_process";
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { isDeepStrictEqual } from "node:util";
import openapiTS, { astToString } from "openapi-typescript";

// REUSE-IgnoreStart
const SPDX_TS = [
  "// SPDX-FileCopyrightText: 2026 Axolotl Team",
  "// SPDX-License-Identifier: AGPL-3.0-or-later",
].join("\n");
const SPDX_GO = [
  "// SPDX-FileCopyrightText: 2026 Axolotl Team",
  "// SPDX-License-Identifier: AGPL-3.0-or-later",
].join("\n");
// REUSE-IgnoreEnd

const packageDir = resolve(import.meta.dir, "..");
const repoRoot = resolve(packageDir, "../..");
const specDir = join(packageDir, "spec");
const tsOutDir = join(packageDir, "src/generated");
const goModuleDir = resolve(repoRoot, "packages/go/contracts");
const goOutDir = join(goModuleDir, "gen");

interface SpecInfo {
  readonly name: string;
  readonly specRel: string;
  readonly specPath: string;
  readonly tsRel: string;
  readonly tsPath: string;
  readonly goRel: string;
  readonly goPath: string;
  excludeSchemas: string[];
}

interface BunWithYaml {
  readonly YAML?: { parse(input: string): unknown };
}

function parseYaml(text: string): unknown {
  const yaml = (Bun as unknown as BunWithYaml).YAML;
  if (!yaml) throw new Error("Bun.YAML is required (Bun >= 1.5)");
  return yaml.parse(text);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function normalizeNewlines(text: string): string {
  return text.replaceAll("\r\n", "\n");
}

function collectKeys(value: unknown): string[] {
  return isRecord(value) ? Object.keys(value).sort() : [];
}

function collectComponentKeys(doc: unknown, section: string): string[] {
  if (!isRecord(doc) || !isRecord(doc.components)) return [];
  return collectKeys(doc.components[section]);
}

function collectOperationIds(doc: unknown): string[] {
  const ids: string[] = [];
  if (!isRecord(doc) || !isRecord(doc.paths)) return ids;
  for (const pathItem of Object.values(doc.paths)) {
    if (!isRecord(pathItem)) continue;
    for (const [method, operation] of Object.entries(pathItem)) {
      if (!HTTP_METHODS.has(method) || !isRecord(operation)) continue;
      const operationId = operation.operationId;
      if (typeof operationId === "string" && operationId.length > 0) ids.push(operationId);
    }
  }
  return ids;
}

const HTTP_METHODS = new Set(["get", "put", "post", "delete", "options", "head", "patch", "trace"]);

function discoverSpecs(): { specs: SpecInfo[]; docs: Map<string, unknown> } {
  const names = readdirSync(specDir, { withFileTypes: true })
    .filter((entry) => entry.isFile() && entry.name.endsWith(".yaml"))
    .map((entry) => entry.name)
    .sort();
  if (names.length === 0) throw new Error(`No OpenAPI specs found in ${specDir}`);

  const docs = new Map<string, unknown>();
  const specs: SpecInfo[] = [];
  for (const file of names) {
    const name = file.slice(0, -".yaml".length);
    const specPath = join(specDir, file);
    docs.set(name, parseYaml(readFileSync(specPath, "utf8")));
    specs.push({
      name,
      specRel: `spec/${file}`,
      specPath,
      tsRel: `packages/contracts/src/generated/${name}.ts`,
      tsPath: join(tsOutDir, `${name}.ts`),
      goRel: `packages/go/contracts/gen/${name}.gen.go`,
      goPath: join(goOutDir, `${name}.gen.go`),
      excludeSchemas: [],
    });
  }
  return { specs, docs };
}

function assertUniqueOperations(specs: SpecInfo[], docs: Map<string, unknown>): void {
  const owners = new Map<string, string[]>();
  for (const spec of specs) {
    const doc = docs.get(spec.name);
    for (const id of collectOperationIds(doc)) {
      const list = owners.get(id) ?? [];
      list.push(spec.name);
      owners.set(id, list);
    }
  }
  for (const [id, list] of owners) {
    if (list.length > 1) {
      throw new Error(
        `operationId "${id}" is used by multiple specs (${list.join(", ")}); ` +
          "generated Go params types would collide in package gen",
      );
    }
  }
}

function assertUniqueParameterComponents(specs: SpecInfo[], docs: Map<string, unknown>): void {
  const owners = new Map<string, string[]>();
  for (const spec of specs) {
    for (const key of collectComponentKeys(docs.get(spec.name), "parameters")) {
      const list = owners.get(key) ?? [];
      list.push(spec.name);
      owners.set(key, list);
    }
  }
  for (const [key, list] of owners) {
    if (list.length > 1) {
      throw new Error(
        `components.parameters "${key}" is defined in multiple specs (${list.join(", ")}); ` +
          "oapi-codegen would emit duplicate alias types in package gen, so rename it",
      );
    }
  }
}

function assignSharedSchemas(specs: SpecInfo[], docs: Map<string, unknown>): void {
  const definitions = new Map<string, { spec: string; schema: unknown }[]>();
  for (const spec of specs) {
    if (!isRecord(docs.get(spec.name))) continue;
    const components = (docs.get(spec.name) as Record<string, unknown>).components;
    if (!isRecord(components) || !isRecord(components.schemas)) continue;
    for (const [schemaName, schema] of Object.entries(components.schemas)) {
      const list = definitions.get(schemaName) ?? [];
      list.push({ spec: spec.name, schema });
      definitions.set(schemaName, list);
    }
  }

  for (const [schemaName, list] of definitions) {
    if (list.length < 2) continue;
    const first = list[0];
    if (!first) continue;
    for (const entry of list.slice(1)) {
      if (!isDeepStrictEqual(first.schema, entry.schema)) {
        throw new Error(
          `components.schemas "${schemaName}" differs between ${first.spec} and ${entry.spec}; ` +
            "shared schemas must be identical because Go emits them once in package gen",
        );
      }
    }
    // The alphabetically first spec that defines the shared schema owns it.
    for (const spec of specs) {
      if (spec.name !== first.spec && list.some((entry) => entry.spec === spec.name)) {
        spec.excludeSchemas.push(schemaName);
      }
    }
  }
  for (const spec of specs) spec.excludeSchemas.sort();
}

function tsHeader(spec: SpecInfo): string {
  return [
    SPDX_TS,
    `// Generated from ${spec.specRel} by scripts/generate.ts. Do not edit.`,
    "",
  ].join("\n");
}

function goHeader(): string {
  return `${SPDX_GO}\n\n`;
}

async function generateTs(spec: SpecInfo): Promise<string> {
  const ast = await openapiTS(pathToFileURL(spec.specPath), { alphabetize: false });
  const body = normalizeNewlines(astToString(ast));
  const withTrailingNewline = body.endsWith("\n") ? body : `${body}\n`;
  return `${tsHeader(spec)}${withTrailingNewline}`;
}

function generateGo(spec: SpecInfo, tempDir: string): string {
  const tempOut = join(tempDir, `${spec.name}.gen.go`);
  const args = [
    "tool",
    "oapi-codegen",
    "-config",
    join(goModuleDir, "oapi-codegen.yaml"),
    "-generate",
    "types",
    "-package",
    "gen",
  ];
  if (spec.excludeSchemas.length > 0) {
    args.push("-exclude-schemas", spec.excludeSchemas.join(","));
  }
  args.push("-o", tempOut, spec.specPath);

  const env: Record<string, string | undefined> = { ...process.env, GOWORK: "off" };
  const result = spawnSync("go", args, { cwd: goModuleDir, env, encoding: "utf8" });
  if (result.error) {
    throw new Error(
      `failed to spawn go tool oapi-codegen for ${spec.specRel}: ${result.error.message}`,
    );
  }
  if (result.status !== 0) {
    throw new Error(
      `oapi-codegen failed for ${spec.specRel} (exit ${result.status ?? "unknown"}):\n` +
        `${result.stderr}${result.stdout}`,
    );
  }
  const raw = normalizeNewlines(readFileSync(tempOut, "utf8"));
  const body = raw.endsWith("\n") ? raw : `${raw}\n`;
  return `${goHeader()}${body}`;
}

function isUpToDate(path: string, expected: string): boolean {
  if (!existsSync(path)) return false;
  return normalizeNewlines(readFileSync(path, "utf8")) === expected;
}

async function main(): Promise<void> {
  const checkOnly = process.argv.includes("--check");
  const { specs, docs } = discoverSpecs();
  assertUniqueOperations(specs, docs);
  assertUniqueParameterComponents(specs, docs);
  assignSharedSchemas(specs, docs);

  const tempDir = mkdtempSync(join(tmpdir(), "axl-contracts-"));
  try {
    const outputs: { rel: string; path: string; content: string }[] = [];
    for (const spec of specs) {
      outputs.push({ rel: spec.tsRel, path: spec.tsPath, content: await generateTs(spec) });
      outputs.push({ rel: spec.goRel, path: spec.goPath, content: generateGo(spec, tempDir) });
    }

    if (checkOnly) {
      const drifted: string[] = [];
      for (const output of outputs) {
        if (!existsSync(output.path)) drifted.push(`  - ${output.rel} (missing)`);
        else if (!isUpToDate(output.path, output.content))
          drifted.push(`  - ${output.rel} (out of date)`);
      }
      if (drifted.length > 0) {
        console.error("Generated contract files are out of date:");
        console.error(drifted.join("\n"));
        console.error(
          "Run `bun run scripts/generate.ts` (or `pnpm contracts:generate`) and commit the result.",
        );
        process.exitCode = 1;
        return;
      }
      console.log(`contracts up to date: ${specs.length} specs, ${outputs.length} generated files`);
      return;
    }

    mkdirSync(tsOutDir, { recursive: true });
    mkdirSync(goOutDir, { recursive: true });
    let written = 0;
    for (const output of outputs) {
      if (isUpToDate(output.path, output.content)) continue;
      writeFileSync(output.path, output.content, "utf8");
      written += 1;
    }
    console.log(
      `generated ${outputs.length} files from ${specs.length} specs (${written} written, ` +
        `${outputs.length - written} unchanged)`,
    );
  } finally {
    rmSync(tempDir, { recursive: true, force: true });
  }
}

await main();
