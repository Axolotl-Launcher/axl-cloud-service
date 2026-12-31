// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  ApiError,
  assertBearer,
  badRequest,
  createLogger,
  createService,
  notFound,
  sendConditional,
  strongEtag,
  type CreateServiceOptions,
  type Logger,
  type OpenApiOptions,
  type ServiceInstance,
} from "@axl-cloud/service-kit";
import { DEFAULT_SERVICE_VERSION } from "./config.ts";
import {
  ANNOUNCEMENT_STATUSES,
  type AnnouncementList,
  type AnnouncementPage,
  type AnnouncementRecord,
  type AnnouncementStatus,
  type LegacyChannel,
  type LegacyAnnouncementList,
  normalizeChannel,
} from "./model.ts";
import { serializeAnnouncement, serializeLegacyAnnouncement } from "./presenters.ts";
import type {
  AdminCursor,
  AnnouncementRepository,
  WithdrawResult,
  PublishResult,
  DeleteResult,
} from "./repository.ts";
import { decodeAdminCursor, encodeAdminCursor } from "./repository.ts";
import {
  UnavailableRecommendedVersionResolver,
  type RecommendedVersionResolver,
} from "./resolver.ts";
import { parseSemVer } from "./semver.ts";
import {
  compareAnnouncementsForDelivery,
  legacyAnnouncementMatches,
  matchesBasicTargeting,
  matchesRecommendedVersionRange,
  type ClientTargetContext,
} from "./targeting.ts";
import {
  DisabledOxynoteSyncController,
  OxynoteSyncDisabledError,
  OxynoteSyncInProgressError,
  type OxynoteSyncController,
} from "./oxynote-sync.ts";
import {
  VERSION_MAX_LENGTH,
  extractOperator,
  isValidLanguageTag,
  validateAnnouncementWrite,
} from "./validation.ts";

export const LEGACY_CACHE_CONTROL =
  "public, max-age=7200, s-maxage=7200, stale-while-revalidate=86400";
export const LEGACY_CDN_CACHE_CONTROL = "public, max-age=7200";
export const V1_CACHE_CONTROL = "public, max-age=60, s-maxage=300, stale-while-revalidate=600";
export const MAX_DELIVERED_ANNOUNCEMENTS = 200;
export const DEFAULT_ADMIN_LIST_LIMIT = 20;
export const MAX_ADMIN_LIST_LIMIT = 100;

export interface CreateAppDependencies {
  repo: AnnouncementRepository;
  resolver?: RecommendedVersionResolver | undefined;
  adminToken?: string | undefined;
  now?: (() => Date) | undefined;
  logger?: Logger | undefined;
  version?: string | undefined;
  openapi?: OpenApiOptions | undefined;
  requestTimeoutMs?: number | undefined;
  oxynoteSync?: OxynoteSyncController | undefined;
}

const IF_MATCH_RE = /^(?:W\/)?(?:"([0-9]+)"|([0-9]+))$/i;

/** Parses a bare, quoted or weak `If-Match` revision header. */
export function parseIfMatchRevision(header: string | null): number | undefined {
  if (header === null) return undefined;
  const match = IF_MATCH_RE.exec(header.trim());
  if (match === null) return undefined;
  const raw = match[1] ?? match[2];
  if (raw === undefined) return undefined;
  const parsed = Number(raw);
  if (!Number.isSafeInteger(parsed) || parsed < 0) return undefined;
  return parsed;
}

function invalidClientContext(message: string): ApiError {
  return badRequest("invalid_client_context", message);
}

function revisionConflict(currentRevision: number): ApiError {
  return new ApiError(409, "revision_conflict", "Announcement revision does not match If-Match", {
    details: { current_revision: currentRevision },
  });
}

function parsePathId(raw: string | undefined): string {
  if (raw === undefined || raw.length === 0 || raw.length > 100) {
    throw badRequest("validation_failed", "id must be between 1 and 100 characters");
  }
  return raw;
}

function readIfMatchRequired(request: Request): number {
  const raw = request.headers.get("if-match");
  if (raw === null || raw.trim() === "") {
    throw badRequest("if_match_required", "If-Match header is required");
  }
  const revision = parseIfMatchRevision(raw);
  if (revision === undefined) {
    throw badRequest("if_match_required", "If-Match header must carry the current revision");
  }
  return revision;
}

function readIfMatchOptional(request: Request): number | undefined {
  const raw = request.headers.get("if-match");
  if (raw === null || raw.trim() === "") return undefined;
  const revision = parseIfMatchRevision(raw);
  if (revision === undefined) {
    throw badRequest("if_match_required", "If-Match header must carry the current revision");
  }
  return revision;
}

function readOperatorHeader(request: Request): string {
  const raw = request.headers.get("x-axl-operator");
  if (raw === null) return "admin";
  const trimmed = raw.trim();
  if (trimmed === "") return "admin";
  if (trimmed.length > 128) {
    throw badRequest("validation_failed", "X-Axl-Operator header must be at most 128 characters");
  }
  return trimmed;
}

function readActor(request: Request, body: unknown): string {
  const rawHeader = request.headers.get("x-axl-operator");
  if (rawHeader !== null && rawHeader.trim() !== "") {
    return readOperatorHeader(request);
  }
  let candidate: unknown = body;
  if (typeof candidate === "string") {
    try {
      candidate = JSON.parse(candidate) as unknown;
    } catch {
      candidate = undefined;
    }
  }
  if (typeof candidate === "object" && candidate !== null && !Array.isArray(candidate)) {
    const rawOperator = (candidate as Record<string, unknown>).operator;
    if (rawOperator !== undefined && rawOperator !== null) {
      if (typeof rawOperator !== "string") {
        throw badRequest("validation_failed", "operator: must be a string");
      }
      const trimmed = rawOperator.trim();
      if (trimmed === "" || trimmed.length > 128) {
        throw badRequest("validation_failed", "operator: must be 1-128 characters");
      }
      return trimmed;
    }
  }
  return "admin";
}

async function resolveJsonBody(body: unknown, request: Request): Promise<unknown> {
  if (body !== undefined) {
    if (typeof body !== "string") return body;
    if (body.trim() === "") {
      throw badRequest("validation_failed", "Request body must be a JSON object");
    }
    try {
      return JSON.parse(body) as unknown;
    } catch {
      throw badRequest("validation_failed", "Request body must be valid JSON");
    }
  }
  let text: string;
  try {
    text = await request.text();
  } catch {
    throw badRequest("validation_failed", "Request body must be a JSON object");
  }
  if (text.trim() === "") {
    throw badRequest("validation_failed", "Request body must be a JSON object");
  }
  try {
    return JSON.parse(text) as unknown;
  } catch {
    throw badRequest("validation_failed", "Request body must be valid JSON");
  }
}

function parseLimitParam(raw: string | null, fallback: number, max: number): number {
  if (raw === null || raw.trim() === "") return fallback;
  const trimmed = raw.trim();
  if (!/^[0-9]+$/.test(trimmed)) {
    throw badRequest("validation_failed", `limit must be an integer between 1 and ${max}`);
  }
  const parsed = Number(trimmed);
  if (!Number.isSafeInteger(parsed) || parsed < 1 || parsed > max) {
    throw badRequest("validation_failed", `limit must be an integer between 1 and ${max}`);
  }
  return parsed;
}

function parseOptionalQueryString(params: URLSearchParams, name: string): string | undefined {
  const raw = params.get(name);
  if (raw === null) return undefined;
  const trimmed = raw.trim();
  return trimmed === "" ? undefined : trimmed;
}

function parseOptionalLangParam(
  params: URLSearchParams,
  name: string,
  errorCode: string,
): string | undefined {
  const value = parseOptionalQueryString(params, name);
  if (value === undefined) return undefined;
  if (!isValidLanguageTag(value)) {
    throw badRequest(errorCode, `${name} must be a valid BCP 47 language tag`);
  }
  return value;
}

function setAdminHeaders(
  headers: Record<string, string | number>,
  record?: AnnouncementRecord,
): void {
  headers["Cache-Control"] = "no-store";
  if (record !== undefined) headers["ETag"] = `"${record.revision}"`;
}

/**
 * Builds the Elysia application. All external dependencies (repository,
 * recommended-version resolver, admin token, clock, logger) are injectable so
 * tests run deterministically.
 */
export function createApp(deps: CreateAppDependencies): ServiceInstance {
  const repo = deps.repo;
  const resolver = deps.resolver ?? new UnavailableRecommendedVersionResolver();
  const adminToken = deps.adminToken;
  const now = deps.now ?? (() => new Date());
  const version = deps.version ?? DEFAULT_SERVICE_VERSION;
  const logger = deps.logger ?? createLogger({ service: "announcements", level: "info" });
  const oxynoteSync = deps.oxynoteSync ?? new DisabledOxynoteSyncController();

  const serviceOptions: CreateServiceOptions = {
    name: "announcements",
    version,
    logger,
    corsPublic: true,
    readinessChecks: [
      {
        name: "database",
        check: async () => {
          try {
            return await repo.ping();
          } catch {
            return false;
          }
        },
      },
    ],
  };
  if (deps.openapi !== undefined) serviceOptions.openapi = deps.openapi;
  if (deps.requestTimeoutMs !== undefined) serviceOptions.requestTimeoutMs = deps.requestTimeoutMs;

  const app = createService(serviceOptions);

  const assertAdmin = (request: Request): void => {
    assertBearer(request, adminToken);
  };

  app.get("/api/public/announcements", async ({ request }) => {
    const params = new URL(request.url).searchParams;
    const nowIso = now().toISOString();

    const version = parseOptionalQueryString(params, "version");
    if (version !== undefined && version.length > VERSION_MAX_LENGTH) {
      throw badRequest(
        "validation_failed",
        `version must be at most ${VERSION_MAX_LENGTH} characters`,
      );
    }

    let channel: LegacyChannel | undefined;
    const rawChannel = parseOptionalQueryString(params, "channel");
    if (rawChannel !== undefined) {
      if (rawChannel !== "stable" && rawChannel !== "beta") {
        throw badRequest("validation_failed", "channel must be stable or beta");
      }
      channel = rawChannel;
    }

    const active = await repo.listActive(nowIso);
    const matched = active
      .filter((record) => legacyAnnouncementMatches(record, { version, channel, now: nowIso }))
      .sort(compareAnnouncementsForDelivery)
      .slice(0, MAX_DELIVERED_ANNOUNCEMENTS);
    const body: LegacyAnnouncementList = {
      announcements: matched.map(serializeLegacyAnnouncement),
    };
    const json = JSON.stringify(body);
    return sendConditional(request, body, {
      etag: strongEtag(json),
      cacheControl: LEGACY_CACHE_CONTROL,
      headers: {
        "Cloudflare-CDN-Cache-Control": LEGACY_CDN_CACHE_CONTROL,
        "CDN-Cache-Control": LEGACY_CDN_CACHE_CONTROL,
        "Access-Control-Allow-Origin": "*",
      },
    });
  });

  app.get("/v1/announcements", async ({ request }) => {
    const params = new URL(request.url).searchParams;
    const nowIso = now().toISOString();

    const version = parseOptionalQueryString(params, "version");
    if (version === undefined) throw invalidClientContext("version is required");
    if (version.length > VERSION_MAX_LENGTH) {
      throw invalidClientContext(`version must be at most ${VERSION_MAX_LENGTH} characters`);
    }
    const parsedVersion = parseSemVer(version);
    if (parsedVersion === undefined) {
      throw invalidClientContext("version must be a valid SemVer version");
    }

    const rawChannel = parseOptionalQueryString(params, "channel");
    if (rawChannel === undefined) throw invalidClientContext("channel is required");
    const channel = normalizeChannel(rawChannel);
    if (channel === undefined) {
      throw invalidClientContext("channel must be one of release, beta, canary, stable");
    }

    const platform = parseOptionalQueryString(params, "platform");
    if (platform !== undefined && platform.length > 32) {
      throw invalidClientContext("platform must be at most 32 characters");
    }
    const packageKind = parseOptionalQueryString(params, "package_kind");
    if (packageKind !== undefined && packageKind.length > 32) {
      throw invalidClientContext("package_kind must be at most 32 characters");
    }

    let installId: string | undefined;
    const rawInstallId = params.get("install_id");
    if (rawInstallId !== null) {
      const trimmed = rawInstallId.trim();
      if (trimmed === "" || trimmed.length > 128) {
        throw invalidClientContext("install_id must be between 1 and 128 characters");
      }
      installId = trimmed;
    }

    let lang = "zh-CN";
    const rawLang = params.get("lang");
    if (rawLang !== null) {
      const trimmed = rawLang.trim();
      if (!isValidLanguageTag(trimmed)) {
        throw badRequest("validation_failed", "lang must be a valid BCP 47 language tag");
      }
      lang = trimmed;
    }

    let priorityOnly = false;
    const rawPriority = params.get("priority");
    if (rawPriority !== null && rawPriority.trim() !== "") {
      const normalized = rawPriority.trim().toLowerCase();
      if (normalized === "true" || normalized === "1") priorityOnly = true;
      else if (normalized === "false" || normalized === "0") priorityOnly = false;
      else throw badRequest("validation_failed", "priority must be true or false");
    }

    const active = await repo.listActive(nowIso);
    const targetContext: ClientTargetContext = {
      version: parsedVersion,
      channel,
      platform,
      packageKind,
    };
    const matched: AnnouncementRecord[] = [];
    const recommendedCandidates: AnnouncementRecord[] = [];
    for (const record of active) {
      if (priorityOnly && record.priority !== "high" && record.priority !== "critical") continue;
      if (!matchesBasicTargeting(record.targeting, targetContext)) continue;
      if (record.targeting.all === true) {
        matched.push(record);
        continue;
      }
      if (record.targeting.recommended_version_range !== undefined) {
        recommendedCandidates.push(record);
      } else {
        matched.push(record);
      }
    }

    if (recommendedCandidates.length > 0) {
      let recommendedVersion: string | null = null;
      try {
        recommendedVersion = await resolver.resolve({
          version,
          channel,
          platform,
          package_kind: packageKind,
          install_id: installId,
          priority: priorityOnly,
        });
      } catch {
        recommendedVersion = null;
      }
      for (const record of recommendedCandidates) {
        if (matchesRecommendedVersionRange(record.targeting, recommendedVersion)) {
          matched.push(record);
        }
      }
    }

    matched.sort(compareAnnouncementsForDelivery);
    const limited = matched.slice(0, MAX_DELIVERED_ANNOUNCEMENTS);
    const body: AnnouncementList = {
      announcements: limited.map((record) => serializeAnnouncement(record, nowIso, lang)),
    };
    const json = JSON.stringify(body);
    return sendConditional(request, body, {
      etag: strongEtag(json),
      cacheControl: V1_CACHE_CONTROL,
      headers: { "Access-Control-Allow-Origin": "*" },
    });
  });

  app.get("/v1/admin/announcements", async ({ request, set }) => {
    assertAdmin(request);
    const params = new URL(request.url).searchParams;
    const nowIso = now().toISOString();

    let status: AnnouncementStatus | undefined;
    const rawStatus = parseOptionalQueryString(params, "status");
    if (rawStatus !== undefined) {
      if (!(ANNOUNCEMENT_STATUSES as readonly string[]).includes(rawStatus)) {
        throw badRequest(
          "validation_failed",
          `status must be one of ${ANNOUNCEMENT_STATUSES.join(", ")}`,
        );
      }
      status = rawStatus as AnnouncementStatus;
    }

    const lang = parseOptionalLangParam(params, "lang", "validation_failed");

    let version: string | undefined;
    const rawVersion = parseOptionalQueryString(params, "version");
    if (rawVersion !== undefined) {
      if (rawVersion.length > VERSION_MAX_LENGTH) {
        throw badRequest(
          "validation_failed",
          `version must be at most ${VERSION_MAX_LENGTH} characters`,
        );
      }
      if (parseSemVer(rawVersion) === undefined) {
        throw badRequest("validation_failed", "version must be a valid SemVer version");
      }
      version = rawVersion;
    }

    const limit = parseLimitParam(
      params.get("limit"),
      DEFAULT_ADMIN_LIST_LIMIT,
      MAX_ADMIN_LIST_LIMIT,
    );

    let cursor: AdminCursor | undefined;
    const rawCursor = params.get("cursor");
    if (rawCursor !== null && rawCursor !== "") {
      const decoded = decodeAdminCursor(rawCursor);
      if (decoded === undefined) {
        throw badRequest("validation_failed", "cursor is invalid");
      }
      cursor = decoded;
    }

    const result = await repo.list({
      status,
      lang,
      version,
      limit,
      cursor,
      now: nowIso,
    });
    setAdminHeaders(set.headers);
    const page: AnnouncementPage = {
      items: result.items.map((record) =>
        serializeAnnouncement(record, nowIso, record.default_lang),
      ),
      next_cursor: result.nextCursor === null ? null : encodeAdminCursor(result.nextCursor),
    };
    return page;
  });

  app.post("/v1/admin/announcements", async ({ request, requestId, set, body }) => {
    assertAdmin(request);
    const parsed = await resolveJsonBody(body, request);
    const extraction = extractOperator(request, parsed);
    if (!extraction.ok) throw badRequest("validation_failed", extraction.message);
    const outcome = validateAnnouncementWrite(extraction.value.body, {
      defaultLangFallback: "zh-CN",
    });
    if (!outcome.ok) throw badRequest("validation_failed", outcome.errors.join("; "));
    const nowIso = now().toISOString();
    const value = outcome.value;
    const record = await repo.create({
      actor: extraction.value.actor,
      request_id: requestId,
      now: nowIso,
      placements: value.placements,
      priority: value.priority,
      type: value.type,
      default_lang: value.default_lang,
      targeting: value.targeting,
      starts_at: value.starts_at,
      ends_at: value.ends_at,
      translations: value.translations,
      source: "native",
      source_ref: null,
    });
    set.status = 201;
    setAdminHeaders(set.headers, record);
    return serializeAnnouncement(record, nowIso, record.default_lang);
  });

  app.patch("/v1/admin/announcements/:id", async ({ request, params, requestId, set, body }) => {
    assertAdmin(request);
    const id = parsePathId(params.id);
    const expectedRevision = readIfMatchRequired(request);
    const existing = await repo.get(id);
    if (existing === null) throw notFound("Announcement not found");
    if (existing.revision !== expectedRevision) {
      throw revisionConflict(existing.revision);
    }

    const parsed = await resolveJsonBody(body, request);
    const extraction = extractOperator(request, parsed);
    if (!extraction.ok) throw badRequest("validation_failed", extraction.message);
    const outcome = validateAnnouncementWrite(extraction.value.body, {
      defaultLangFallback: existing.default_lang,
    });
    if (!outcome.ok) throw badRequest("validation_failed", outcome.errors.join("; "));
    const value = outcome.value;
    const nowIso = now().toISOString();
    const result = await repo.update(id, {
      expectedRevision,
      notifyOnEdit: value.notify_on_edit,
      actor: extraction.value.actor,
      request_id: requestId,
      now: nowIso,
      placements: value.placements,
      priority: value.priority,
      type: value.type,
      default_lang: value.default_lang,
      targeting: value.targeting,
      starts_at: value.starts_at,
      ends_at: value.ends_at,
      translations: value.translations,
    });
    if (result.kind === "not_found") throw notFound("Announcement not found");
    if (result.kind === "conflict") throw revisionConflict(result.currentRevision);
    setAdminHeaders(set.headers, result.announcement);
    return serializeAnnouncement(result.announcement, nowIso, result.announcement.default_lang);
  });

  app.delete("/v1/admin/announcements/:id", async ({ request, params, requestId, set, body }) => {
    assertAdmin(request);
    const id = parsePathId(params.id);
    const expectedRevision = readIfMatchOptional(request);
    const actor = readActor(request, body);
    const nowIso = now().toISOString();
    const result: DeleteResult = await repo.deleteDraft(id, {
      expectedRevision,
      actor,
      request_id: requestId,
      now: nowIso,
    });
    if (result.kind === "not_found") throw notFound("Announcement not found");
    if (result.kind === "conflict") throw revisionConflict(result.currentRevision);
    if (result.kind === "not_draft") {
      throw new ApiError(409, "announcement_not_draft", "Only draft announcements can be deleted");
    }
    setAdminHeaders(set.headers);
    return new Response(null, { status: 204 });
  });

  app.get("/v1/admin/announcements/:id", async ({ request, params, set }) => {
    assertAdmin(request);
    const id = parsePathId(params.id);
    const record = await repo.get(id);
    if (record === null) throw notFound("Announcement not found");
    setAdminHeaders(set.headers, record);
    return serializeAnnouncement(record, now().toISOString(), record.default_lang);
  });

  app.post(
    "/v1/admin/announcements/:id/publish",
    async ({ request, params, requestId, set, body }) => {
      assertAdmin(request);
      const id = parsePathId(params.id);
      const expectedRevision = readIfMatchOptional(request);
      const actor = readActor(request, body);
      const nowIso = now().toISOString();
      const result: PublishResult = await repo.publish(id, {
        expectedRevision,
        actor,
        request_id: requestId,
        now: nowIso,
      });
      if (result.kind === "not_found") throw notFound("Announcement not found");
      if (result.kind === "conflict") throw revisionConflict(result.currentRevision);
      if (result.kind === "invalid_state") {
        throw new ApiError(
          409,
          "announcement_not_draft",
          result.status === "withdrawn"
            ? "Withdrawn announcements cannot be published"
            : "Only draft announcements can be published",
        );
      }
      setAdminHeaders(set.headers, result.announcement);
      return serializeAnnouncement(result.announcement, nowIso, result.announcement.default_lang);
    },
  );

  app.post(
    "/v1/admin/announcements/:id/withdraw",
    async ({ request, params, requestId, set, body }) => {
      assertAdmin(request);
      const id = parsePathId(params.id);
      const expectedRevision = readIfMatchOptional(request);
      const actor = readActor(request, body);
      const nowIso = now().toISOString();
      const result: WithdrawResult = await repo.withdraw(id, {
        expectedRevision,
        actor,
        request_id: requestId,
        now: nowIso,
      });
      if (result.kind === "not_found") throw notFound("Announcement not found");
      if (result.kind === "conflict") throw revisionConflict(result.currentRevision);
      if (result.kind === "invalid_state") {
        throw new ApiError(
          409,
          "announcement_not_published",
          "Only published announcements can be withdrawn",
        );
      }
      if (result.kind === "ok" || result.kind === "noop") {
        setAdminHeaders(set.headers, result.announcement);
        return serializeAnnouncement(result.announcement, nowIso, result.announcement.default_lang);
      }
      throw notFound("Announcement not found");
    },
  );

  app.get("/internal/oxynote/status", ({ request, set }) => {
    assertAdmin(request);
    set.headers["Cache-Control"] = "no-store";
    return oxynoteSync.status();
  });

  app.post("/internal/oxynote/sync", async ({ request, set }) => {
    assertAdmin(request);
    if (!oxynoteSync.status().enabled) {
      throw new ApiError(503, "oxynote_sync_disabled", "Oxynote sync is not configured");
    }
    try {
      const summary = await oxynoteSync.run();
      set.headers["Cache-Control"] = "no-store";
      return summary;
    } catch (error) {
      if (
        error instanceof OxynoteSyncInProgressError ||
        (error instanceof Error &&
          "code" in error &&
          (error as { code?: unknown }).code === "sync_in_progress")
      ) {
        throw new ApiError(409, "sync_in_progress", "An Oxynote sync run is already in progress");
      }
      if (
        error instanceof OxynoteSyncDisabledError ||
        (error instanceof Error &&
          "code" in error &&
          (error as { code?: unknown }).code === "oxynote_sync_disabled")
      ) {
        throw new ApiError(503, "oxynote_sync_disabled", "Oxynote sync is not configured");
      }
      throw error;
    }
  });

  return app;
}

export { HttpRecommendedVersionResolver } from "./resolver.ts";
export { UnavailableRecommendedVersionResolver, type RecommendedVersionResolver };
