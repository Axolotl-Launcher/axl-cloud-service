// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import { existsSync, readFileSync, readdirSync } from "node:fs";
import { join, resolve } from "node:path";
import { isDeepStrictEqual } from "node:util";

// REUSE-IgnoreStart
const SPDX_LINES = [
  "SPDX-FileCopyrightText: 2026 Axolotl Team",
  "SPDX-License-Identifier: AGPL-3.0-or-later",
];
// REUSE-IgnoreEnd

const HTTP_METHODS = ["get", "put", "post", "delete", "options", "head", "patch", "trace"] as const;

type HttpMethod = (typeof HTTP_METHODS)[number];

interface SpecCase {
  readonly name: string;
  readonly namespace: string;
  readonly paths: Readonly<Record<string, readonly HttpMethod[]>>;
  readonly symbols: readonly string[];
}

const SPECS: readonly SpecCase[] = [
  {
    name: "analytics.v1",
    namespace: "analyticsV1",
    paths: {
      "/v1/admin/analytics/overview": ["get"],
      "/v1/admin/analytics/breakdown": ["get"],
      "/v1/admin/analytics/failures": ["get"],
      "/v1/admin/analytics/active": ["get"],
      "/v1/admin/analytics/traffic": ["get"],
      "/v1/admin/analytics/requests": ["get"],
    },
    symbols: [
      "AnalyticsOverview",
      "AnalyticsBreakdown",
      "AnalyticsFailures",
      "AnalyticsActive",
      "AnalyticsTraffic",
      "AnalyticsRawEvent",
      "AnalyticsRawRequests",
    ],
  },
  {
    name: "announcements.v1",
    namespace: "announcementsV1",
    paths: {
      "/api/public/announcements": ["get"],
      "/v1/announcements": ["get"],
      "/v1/admin/announcements": ["get", "post"],
      "/v1/admin/announcements/{id}": ["get", "patch", "delete"],
      "/v1/admin/announcements/{id}/publish": ["post"],
      "/v1/admin/announcements/{id}/withdraw": ["post"],
    },
    symbols: ["LegacyAnnouncement", "Announcement", "AnnouncementWrite", "RevisionConflictError"],
  },
  {
    name: "downloads.v1",
    namespace: "downloadsV1",
    paths: {
      "/dist/{version}/{filename}": ["get", "head", "options"],
      "/dl/{artifact_id}": ["get"],
      "/v1/downloads/resolve": ["get"],
      "/v1/mirror-agent/heartbeat": ["post"],
      "/v1/mirror-agent/manifest": ["get"],
      "/v1/mirror-agent/purge-ack": ["post"],
      "/v1/mirror-agent/artifacts": ["post"],
      "/v1/admin/mirrors": ["get", "post"],
      "/v1/admin/mirrors/{id}": ["get", "patch", "delete"],
      "/v1/admin/mirrors/{id}/token/rotate": ["post"],
      "/v1/admin/mirrors/{id}/artifacts": ["get"],
      "/v1/admin/purges": ["get"],
      "/v1/admin/revocations": ["get"],
      "/v1/admin/audit": ["get"],
    },
    symbols: [
      "DownloadResolveResponse",
      "DownloadCandidate",
      "MirrorManifest",
      "Mirror",
      "MirrorResponse",
      "MirrorHeartbeatRequest",
    ],
  },
  {
    name: "news.v1",
    namespace: "newsV1",
    paths: {
      "/v1/news/feed": ["get"],
      "/v1/news/articles/{id}": ["get"],
      "/v1/news/changes": ["get"],
    },
    symbols: ["NewsItem", "NewsArticle", "NewsChange", "NewsFeed"],
  },
  {
    name: "security.v1",
    namespace: "securityV1",
    paths: {
      "/v1/security/feed": ["get"],
      "/v1/admin/security/advisories": ["get", "post"],
      "/v1/admin/security/advisories/{id}": ["patch"],
      "/v1/admin/security/advisories/{id}/revoke": ["post"],
      "/v1/admin/security/rules": ["get", "post"],
      "/v1/admin/security/rules/{id}": ["patch"],
      "/v1/admin/security/rules/{id}/revoke": ["post"],
      "/v1/admin/security/evaluate": ["post"],
    },
    symbols: [
      "SignedSecurityFeed",
      "Advisory",
      "SecurityRule",
      "RuleExpr",
      "RevokedSecurityRule",
      "EvaluateRequest",
      "EvaluateResponse",
    ],
  },
  {
    name: "updates.v1",
    namespace: "updatesV1",
    paths: {
      "/api/health": ["get"],
      "/latest": ["get"],
      "/api/versions": ["get"],
      "/api/versions/{version}": ["get"],
      "/api/downloads/latest": ["get"],
      "/api/downloads/{version}": ["get"],
      "/v1/updates/check": ["get"],
      "/v1/updates/recheck": ["post"],
      "/v1/updates/notices": ["get"],
      "/v1/admin/versions": ["get", "post"],
      "/v1/admin/versions/{version}": ["get", "patch"],
      "/v1/admin/versions/{version}/tasks": ["get"],
      "/v1/admin/versions/{version}/readiness": ["get"],
      "/v1/admin/versions/{version}/plans": ["get"],
      "/v1/admin/versions/{version}/plans/{channel}/{platform}/{package_kind}": ["put"],
      "/v1/admin/versions/{version}/revoke": ["post"],
      "/v1/admin/tasks/{id}/retry": ["post"],
      "/v1/admin/min-supported": ["get"],
      "/v1/admin/min-supported/{channel}/{target}": ["put"],
      "/v1/admin/min-supported/{channel}/{platform}/{package_kind}": ["put"],
      "/api/webhook/release": ["post"],
      "/api/webhooks/github": ["post"],
      "/api/admin/versions/{version}/revoke": ["post"],
      "/api/admin/versions/{version}/restore": ["post"],
      "/api/admin/versions/{version}/force-update": ["patch"],
      "/api/admin/versions/{version}": ["delete"],
      "/api/admin/versions/{version}/cleanup": ["post"],
      "/api/admin/audit-logs": ["get"],
      "/api/admin/stats": ["get"],
    },
    symbols: [
      "TauriManifest",
      "UpdateCheckResponse",
      "UpdateRecommendation",
      "VersionSummary",
      "VersionDetail",
      "ChannelPlan",
      "MinSupportedRule",
      "MinSupportedRuleList",
      "ClientContextError",
      "ReleaseTask",
      "VersionReadiness",
      "LegacyWebhookPayload",
      "LegacyVersion",
      "LegacyDownloadCatalog",
    ],
  },
];

const packageDir = resolve(import.meta.dir, "..");
const repoRoot = resolve(packageDir, "../..");
const specDir = join(packageDir, "spec");
const tsOutDir = join(packageDir, "src/generated");
const goModuleDir = join(repoRoot, "packages/go/contracts");
const goOutDir = join(goModuleDir, "gen");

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

function readSpecText(name: string): string {
  return readFileSync(join(specDir, `${name}.yaml`), "utf8");
}

function loadSpec(name: string): Record<string, unknown> {
  const doc = parseYaml(readSpecText(name));
  if (!isRecord(doc)) throw new Error(`${name} did not parse to an object`);
  return doc;
}

function specNamesOnDisk(): string[] {
  return readdirSync(specDir)
    .filter((file) => file.endsWith(".yaml"))
    .map((file) => file.replace(/\.yaml$/, ""))
    .sort();
}

function expectSpdxHeader(text: string, label: string): void {
  const [first, second] = text.split("\n");
  expect(first, `${label} line 1`).toBe(`// ${SPDX_LINES[0]}`);
  expect(second, `${label} line 2`).toBe(`// ${SPDX_LINES[1]}`);
}

function collectRefs(value: unknown, refs: string[]): void {
  if (Array.isArray(value)) {
    for (const item of value) collectRefs(item, refs);
    return;
  }
  if (!isRecord(value)) return;
  for (const [key, child] of Object.entries(value)) {
    if (key === "$ref" && typeof child === "string") refs.push(child);
    else collectRefs(child, refs);
  }
}

function resolvePointer(doc: unknown, ref: string): { found: boolean; value?: unknown } {
  const pointer = ref.slice(1); // drop leading '#'
  if (!pointer.startsWith("/")) return { found: false };
  let current: unknown = doc;
  for (const rawSegment of pointer.slice(1).split("/")) {
    const segment = rawSegment.replaceAll("~1", "/").replaceAll("~0", "~");
    if (Array.isArray(current)) {
      const index = Number(segment);
      if (!Number.isInteger(index) || index < 0 || index >= current.length) return { found: false };
      current = current[index];
    } else if (isRecord(current) && Object.hasOwn(current, segment)) {
      current = current[segment];
    } else {
      return { found: false };
    }
  }
  return { found: true, value: current };
}

function operationAt(
  doc: Record<string, unknown>,
  path: string,
  method: HttpMethod,
): Record<string, unknown> {
  const paths = doc.paths;
  if (!isRecord(paths)) throw new Error("paths is not an object");
  const pathItem = paths[path];
  if (!isRecord(pathItem)) throw new Error(`missing path ${path}`);
  const operation = pathItem[method];
  if (!isRecord(operation)) throw new Error(`missing operation ${method} ${path}`);
  return operation;
}

describe("OpenAPI specs", () => {
  test("every spec on disk is covered by the contract test table", () => {
    expect(specNamesOnDisk()).toEqual(SPECS.map((spec) => spec.name).sort());
  });

  for (const spec of SPECS) {
    describe(`${spec.name}.yaml`, () => {
      const text = readSpecText(spec.name);
      const doc = loadSpec(spec.name);

      test("is a standalone OpenAPI 3.1.0 document with SPDX header and license", () => {
        expect(text.startsWith(`# ${SPDX_LINES[0]}\n# ${SPDX_LINES[1]}\n`)).toBe(true);
        expect(doc.openapi).toBe("3.1.0");
        const servers = doc.servers;
        expect(Array.isArray(servers)).toBe(true);
        const firstServer = Array.isArray(servers) ? servers[0] : undefined;
        expect(isRecord(firstServer) && firstServer.url).toBe("https://api.axlmc.org");
        const info = doc.info;
        expect(isRecord(info)).toBe(true);
        if (isRecord(info)) {
          expect(typeof info.title).toBe("string");
          expect(info.version).toBe("0.1.0");
          expect(isRecord(info.license) && info.license.name).toBe("AGPL-3.0-or-later");
        }
        expect(Array.isArray(doc.tags) && doc.tags.length > 0).toBe(true);
      });

      test("every local $ref resolves and no external refs are used", () => {
        const refs: string[] = [];
        collectRefs(doc, refs);
        expect(refs.length).toBeGreaterThan(0);
        for (const ref of refs) {
          expect(ref.startsWith("#/"), `external ref ${ref}`).toBe(true);
          expect(resolvePointer(doc, ref).found, `unresolved ref ${ref}`).toBe(true);
        }
      });

      test("declares the expected paths and methods", () => {
        const paths = doc.paths;
        expect(isRecord(paths)).toBe(true);
        if (!isRecord(paths)) return;
        for (const [path, methods] of Object.entries(spec.paths)) {
          const pathItem = paths[path];
          expect(isRecord(pathItem), `missing path ${path}`).toBe(true);
          if (!isRecord(pathItem)) continue;
          for (const method of methods) {
            expect(isRecord(pathItem[method]), `missing ${method} ${path}`).toBe(true);
          }
        }
      });

      test("every operation has operationId, tags, summary, X-Request-ID and JSON errors", () => {
        const paths = doc.paths;
        if (!isRecord(paths)) throw new Error("paths is not an object");
        const operationIds = new Set<string>();
        let operationCount = 0;

        for (const [path, pathItem] of Object.entries(paths)) {
          if (!isRecord(pathItem)) throw new Error(`path ${path} is not an object`);
          for (const method of HTTP_METHODS) {
            const operation = pathItem[method];
            if (!isRecord(operation)) continue;
            operationCount += 1;
            const label = `${method.toUpperCase()} ${path}`;

            expect(typeof operation.operationId, `${label} operationId`).toBe("string");
            if (typeof operation.operationId === "string") {
              expect(
                operationIds.has(operation.operationId),
                `duplicate ${operation.operationId}`,
              ).toBe(false);
              operationIds.add(operation.operationId);
            }
            expect(
              Array.isArray(operation.tags) && operation.tags.length > 0,
              `${label} tags`,
            ).toBe(true);
            expect(typeof operation.summary, `${label} summary`).toBe("string");

            const responses = operation.responses;
            if (!isRecord(responses)) throw new Error(`${label} has no responses`);
            expect(Object.keys(responses).length, `${label} responses`).toBeGreaterThan(0);

            for (const [status, response] of Object.entries(responses)) {
              if (!isRecord(response))
                throw new Error(`${label} ${status} response is not an object`);
              expect(typeof response.description, `${label} ${status} description`).toBe("string");
              const headers = response.headers;
              expect(
                isRecord(headers) && isRecord(headers["X-Request-ID"]),
                `${label} ${status} lacks X-Request-ID`,
              ).toBe(true);
              // HEAD responses never carry a body, so they only document status and headers.
              if (method !== "head" && (status.startsWith("4") || status.startsWith("5"))) {
                const content = response.content;
                const json = isRecord(content) ? content["application/json"] : undefined;
                const schema = isRecord(json) ? json.schema : undefined;
                const ref = isRecord(schema) ? schema.$ref : undefined;
                expect(
                  typeof ref === "string" && ref.startsWith("#/components/schemas/"),
                  `${label} ${status} lacks error schema ref`,
                ).toBe(true);
              }
            }
          }
        }
        expect(operationCount).toBeGreaterThan(0);
      });

      test("defines the shared ErrorEnvelope and X-Request-ID header", () => {
        const components = doc.components;
        expect(isRecord(components)).toBe(true);
        if (!isRecord(components)) return;
        const schemas = components.schemas;
        const headers = components.headers;
        expect(isRecord(schemas)).toBe(true);
        expect(isRecord(headers)).toBe(true);
        if (!isRecord(schemas) || !isRecord(headers)) return;

        const errorDetail = schemas.ErrorDetail;
        expect(isRecord(errorDetail)).toBe(true);
        if (isRecord(errorDetail) && isRecord(errorDetail.properties)) {
          expect(Object.keys(errorDetail.properties).sort()).toEqual([
            "code",
            "message",
            "request_id",
          ]);
          expect(errorDetail.required).toEqual(["code", "message", "request_id"]);
        }
        const errorEnvelope = schemas.ErrorEnvelope;
        expect(isRecord(errorEnvelope)).toBe(true);
        if (isRecord(errorEnvelope) && isRecord(errorEnvelope.properties)) {
          expect(Object.keys(errorEnvelope.properties)).toEqual(["error"]);
          expect(errorEnvelope.required).toEqual(["error"]);
          const errorProp = errorEnvelope.properties.error;
          expect(isRecord(errorProp) && errorProp.$ref).toBe("#/components/schemas/ErrorDetail");
        }
        const requestId = headers.RequestId;
        expect(isRecord(requestId) && requestId.required).toBe(true);
      });
    });
  }

  test("shared schemas are identical across every spec that defines them", () => {
    const sharedNames = ["ErrorDetail", "ErrorEnvelope", "RevisionConflictError"];
    for (const schemaName of sharedNames) {
      const definitions: { spec: string; schema: unknown }[] = [];
      for (const spec of SPECS) {
        const doc = loadSpec(spec.name);
        const components = doc.components;
        if (!isRecord(components) || !isRecord(components.schemas)) continue;
        if (Object.hasOwn(components.schemas, schemaName)) {
          definitions.push({ spec: spec.name, schema: components.schemas[schemaName] });
        }
      }
      expect(definitions.length).toBeGreaterThan(1);
      const [first, ...rest] = definitions;
      for (const entry of rest) {
        expect(
          isDeepStrictEqual(first?.schema, entry.schema),
          `${schemaName} differs between ${first?.spec} and ${entry.spec}`,
        ).toBe(true);
      }
    }
  });

  test("legacy announcements keep the parseAnnouncements field set and limits", () => {
    const doc = loadSpec("announcements.v1");
    const components = doc.components;
    if (!isRecord(components) || !isRecord(components.schemas)) throw new Error("no schemas");
    const legacy = components.schemas.LegacyAnnouncement;
    expect(isRecord(legacy)).toBe(true);
    if (!isRecord(legacy)) return;
    expect(legacy.required).toEqual([
      "id",
      "title",
      "summary",
      "content",
      "type",
      "priority",
      "starts_at",
      "ends_at",
      "target_version",
      "target_channel",
      "action_label",
      "action_url",
      "published_at",
      "updated_at",
    ]);
    expect(isRecord(legacy.properties) && Object.keys(legacy.properties).sort()).toEqual(
      [...(legacy.required as string[])].sort(),
    );
    const list = components.schemas.LegacyAnnouncementList;
    if (!isRecord(list) || !isRecord(list.properties) || !isRecord(list.properties.announcements)) {
      throw new Error("LegacyAnnouncementList is malformed");
    }
    expect(list.properties.announcements.maxItems).toBe(200);
  });

  test("revision conflicts use code revision_conflict with current_revision details", () => {
    const doc = loadSpec("announcements.v1");
    const components = doc.components;
    if (!isRecord(components) || !isRecord(components.schemas)) throw new Error("no schemas");
    const conflict = components.schemas.RevisionConflictError;
    const serialized = JSON.stringify(conflict);
    expect(serialized).toContain('"revision_conflict"');
    expect(serialized).toContain('"current_revision"');
    expect(serialized).toContain('"details"');
  });

  test("updates spec preserves legacy /latest and v1 update check details", () => {
    const doc = loadSpec("updates.v1");
    const components = doc.components;
    if (!isRecord(components) || !isRecord(components.schemas)) throw new Error("no schemas");
    const schemas = components.schemas;
    expect(isRecord(schemas.TauriManifest)).toBe(true);
    expect(isRecord(schemas.UpdateCheckResponse)).toBe(true);
    expect(isRecord(schemas.ClientContextError)).toBe(true);
    const manifestFields =
      isRecord(schemas.TauriManifest) && isRecord(schemas.TauriManifest.properties)
        ? Object.keys(schemas.TauriManifest.properties)
        : [];
    expect(manifestFields.sort()).toEqual(
      ["force_update", "notes", "platforms", "pub_date", "published_at", "version"].sort(),
    );
    const health = operationAt(doc, "/api/health", "get");
    expect(isRecord(health.responses) && isRecord(health.responses["200"])).toBe(true);
  });
});

describe("generated TypeScript", () => {
  for (const spec of SPECS) {
    test(`${spec.name}.ts has SPDX header, paths, components, operations and symbols`, () => {
      const file = join(tsOutDir, `${spec.name}.ts`);
      expect(existsSync(file)).toBe(true);
      const text = readFileSync(file, "utf8");
      expectSpdxHeader(text, `${spec.name}.ts`);
      expect(text).toContain(
        `// Generated from spec/${spec.name}.yaml by scripts/generate.ts. Do not edit.`,
      );
      expect(text).toContain("export interface paths");
      expect(text).toContain("export interface components");
      expect(text).toContain("export interface operations");
      for (const path of Object.keys(spec.paths)) {
        expect(text, `path ${path}`).toContain(`"${path}"`);
      }
      for (const symbol of spec.symbols) {
        expect(text, `symbol ${symbol}`).toContain(`${symbol}:`);
      }
    });
  }

  test("src/index.ts re-exports every generated namespace", async () => {
    const indexText = readFileSync(join(packageDir, "src/index.ts"), "utf8");
    expectSpdxHeader(indexText, "src/index.ts");
    for (const spec of SPECS) {
      expect(indexText).toContain(
        `export * as ${spec.namespace} from "./generated/${spec.name}.ts";`,
      );
    }
    const loaded = (await import("../src/index.ts")) as Record<string, unknown>;
    for (const spec of SPECS) {
      expect(typeof loaded[spec.namespace], `runtime export ${spec.namespace}`).toBe("object");
    }
  });
});

describe("generated Go", () => {
  test("every spec has a generated Go file with SPDX header and oapi-codegen marker", () => {
    for (const spec of SPECS) {
      const file = join(goOutDir, `${spec.name}.gen.go`);
      expect(existsSync(file)).toBe(true);
      const text = readFileSync(file, "utf8");
      expectSpdxHeader(text, `${spec.name}.gen.go`);
      expect(text).toContain("Code generated by github.com/oapi-codegen/oapi-codegen/v2");
      expect(text).toContain("DO NOT EDIT.");
      expect(text).toContain("package gen");
      for (const symbol of spec.symbols) {
        expect(text, `Go type ${symbol}`).toMatch(
          new RegExp(`^type ${symbol} (struct|string|int|bool|\\[|map|interface)`, "m"),
        );
      }
    }
    const docFile = join(goOutDir, "doc.go");
    expect(existsSync(docFile)).toBe(true);
    const docText = readFileSync(docFile, "utf8");
    expectSpdxHeader(docText, "gen/doc.go");
    expect(docText).toContain("package gen");
  });

  test("shared Go types are emitted once and no top-level type name collides", () => {
    const typeOwners = new Map<string, string[]>();
    const files = readdirSync(goOutDir)
      .filter((file) => file.endsWith(".gen.go"))
      .sort();
    expect(files).toEqual(SPECS.map((spec) => `${spec.name}.gen.go`).sort());

    const sharedNames = ["ErrorDetail", "ErrorEnvelope", "RevisionConflictError"];
    for (const file of files) {
      const text = readFileSync(join(goOutDir, file), "utf8");
      for (const match of text.matchAll(/^type (\w+)/gm)) {
        const name = match[1];
        if (!name) continue;
        const owners = typeOwners.get(name) ?? [];
        owners.push(file);
        typeOwners.set(name, owners);
      }
    }
    for (const [name, owners] of typeOwners) {
      expect(owners.length, `type ${name} declared in ${owners.join(", ")}`).toBe(1);
    }
    for (const name of sharedNames) {
      expect(typeOwners.has(name), `missing shared Go type ${name}`).toBe(true);
    }
  });

  test("go.mod keeps the oapi-codegen tool directive and runtime requirement", () => {
    const goMod = readFileSync(join(goModuleDir, "go.mod"), "utf8");
    expect(goMod).toContain("tool github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen");
    expect(goMod).toContain("github.com/oapi-codegen/runtime");
  });

  test("oapi-codegen config enables unique enum prefixes", () => {
    const config = readFileSync(join(goModuleDir, "oapi-codegen.yaml"), "utf8");
    expect(config).toContain("always-prefix-enum-values: true");
  });
});
