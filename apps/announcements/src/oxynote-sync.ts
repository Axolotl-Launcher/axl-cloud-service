// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { AnnouncementRecord, Targeting } from "./model.ts";
import type {
  OxynoteDocument,
  OxynoteDocumentSummary,
  OxynoteMcpClient,
} from "./oxynote-client.ts";
import { OxynoteMcpError } from "./oxynote-client.ts";
import {
  OxynoteContentError,
  assertSupportedOxynoteElements,
  convertOxynoteMarkdown,
  extractOxynoteMetadata,
  parseOxynoteXml,
  type XmlNode,
} from "./oxynote-content.ts";
import type { OxynoteDesiredFields } from "./oxynote-change.ts";
import type { AnnouncementRepository } from "./repository.ts";
import { validateAnnouncementWrite, type ValidatedAnnouncementWrite } from "./validation.ts";

export const OXYNOTE_SYNC_ACTOR = "oxynote-sync";
export const OXYNOTE_SOURCE_REF_PREFIX = "oxynote:";
const ANNOUNCEMENT_KEY_RE = /^[a-z0-9][a-z0-9-]{0,63}$/;

const METADATA_KEYS = new Set([
  "key",
  "lang",
  "default_lang",
  "placements",
  "priority",
  "type",
  "targeting",
  "starts_at",
  "ends_at",
  "notify_on_edit",
  "summary",
  "action_label",
  "action_url",
]);

export interface OxynoteSyncError {
  document_id?: string | undefined;
  code: string;
  message: string;
}

export type OxynoteSyncGroupAction = "created" | "updated" | "unchanged" | "withdrawn" | "rejected";

export interface OxynoteSyncGroupResult {
  key: string;
  action: OxynoteSyncGroupAction;
  announcement_id?: string | undefined;
  revision?: number | undefined;
  errors?: OxynoteSyncError[] | undefined;
}

export interface OxynoteSyncCounts {
  created: number;
  updated: number;
  unchanged: number;
  withdrawn: number;
  rejected: number;
}

export interface OxynoteSyncSummary {
  started_at: string;
  finished_at: string;
  ok: boolean;
  documents_scanned: number;
  tagged_documents: number;
  groups: OxynoteSyncGroupResult[];
  counts: OxynoteSyncCounts;
  error?: { code: string; message: string } | undefined;
}

export interface OxynoteSyncStatus {
  enabled: boolean;
  interval_seconds: number;
  tag: string;
  last_run: OxynoteSyncSummary | null;
  running: boolean;
}

export interface OxynoteSyncController {
  run(): Promise<OxynoteSyncSummary>;
  status(): OxynoteSyncStatus;
}

export class OxynoteSyncInProgressError extends Error {
  readonly code = "sync_in_progress";

  constructor() {
    super("An Oxynote sync run is already in progress");
    this.name = "OxynoteSyncInProgressError";
  }
}

export class OxynoteSyncDisabledError extends Error {
  readonly code = "oxynote_sync_disabled";

  constructor() {
    super("Oxynote sync is not configured");
    this.name = "OxynoteSyncDisabledError";
  }
}

/** Status/trigger controller used when Oxynote sync is not configured. */
export class DisabledOxynoteSyncController implements OxynoteSyncController {
  private readonly intervalSeconds: number;
  private readonly tag: string;

  constructor(intervalSeconds = 0, tag = "axl-announcement") {
    this.intervalSeconds = intervalSeconds;
    this.tag = tag;
  }

  async run(): Promise<OxynoteSyncSummary> {
    throw new OxynoteSyncDisabledError();
  }

  status(): OxynoteSyncStatus {
    return {
      enabled: false,
      interval_seconds: this.intervalSeconds,
      tag: this.tag,
      last_run: null,
      running: false,
    };
  }
}

export interface OxynoteSyncRunnerOptions {
  repo: AnnouncementRepository;
  client: OxynoteMcpClient;
  tag: string;
  now?: (() => Date) | undefined;
  actor?: string | undefined;
  intervalSeconds?: number | undefined;
}

interface FetchedDocument {
  summary: OxynoteDocumentSummary;
  document: OxynoteDocument;
}

interface ParsedDocument {
  documentId: string;
  documentName: string;
  metadata: Record<string, unknown>;
  markdown: string | null;
  contentError: OxynoteContentError | undefined;
  normalized: ValidatedAnnouncementWrite | undefined;
}

interface ValidPlan {
  desired: OxynoteDesiredFields;
  notifyOnEdit: boolean;
}

function emptyCounts(): OxynoteSyncCounts {
  return { created: 0, updated: 0, unchanged: 0, withdrawn: 0, rejected: 0 };
}

function countGroups(groups: readonly OxynoteSyncGroupResult[]): OxynoteSyncCounts {
  const counts = emptyCounts();
  for (const group of groups) counts[group.action] += 1;
  return counts;
}

function normalizeContentError(error: unknown, fallbackCode: string): OxynoteContentError {
  if (error instanceof OxynoteContentError) return error;
  const message = error instanceof Error ? error.message : String(error);
  return new OxynoteContentError(fallbackCode, message);
}

function canonicalTargeting(targeting: Targeting): string {
  const channels = targeting.channels === undefined ? null : [...targeting.channels].sort();
  const platforms =
    targeting.platforms === undefined
      ? null
      : targeting.platforms
          .map((platform) => platform.toLowerCase())
          .slice()
          .sort();
  const packageKinds =
    targeting.package_kinds === undefined ? null : [...targeting.package_kinds].sort();
  return JSON.stringify({
    all: targeting.all === true ? true : null,
    channels,
    version_range: targeting.version_range ?? null,
    platforms,
    package_kinds: packageKinds,
    recommended_version_range: targeting.recommended_version_range ?? null,
  });
}

function sharedFieldDifferences(
  first: ValidatedAnnouncementWrite,
  other: ValidatedAnnouncementWrite,
): string[] {
  const differing: string[] = [];
  if (
    JSON.stringify([...first.placements].sort()) !== JSON.stringify([...other.placements].sort())
  ) {
    differing.push("placements");
  }
  if (first.priority !== other.priority) differing.push("priority");
  if (first.type !== other.type) differing.push("type");
  if (canonicalTargeting(first.targeting) !== canonicalTargeting(other.targeting)) {
    differing.push("targeting");
  }
  if (first.starts_at !== other.starts_at) differing.push("starts_at");
  if (first.ends_at !== other.ends_at) differing.push("ends_at");
  return differing;
}

function metadataLang(metadata: Record<string, unknown>): string {
  return metadata.lang === undefined ? "zh-CN" : String(metadata.lang);
}

function translationInputForDocument(document: ParsedDocument): Record<string, unknown> {
  return {
    lang: document.metadata.lang === undefined ? "zh-CN" : document.metadata.lang,
    title: document.documentName,
    summary: document.metadata.summary,
    content_markdown: document.markdown,
    action_label: document.metadata.action_label,
    action_url: document.metadata.action_url,
  };
}

function writeInputForDocument(document: ParsedDocument): Record<string, unknown> {
  return {
    translations: [translationInputForDocument(document)],
    placements: document.metadata.placements,
    priority: document.metadata.priority,
    type: document.metadata.type,
    targeting: document.metadata.targeting,
    starts_at: document.metadata.starts_at,
    ends_at: document.metadata.ends_at,
    notify_on_edit: document.metadata.notify_on_edit,
  };
}

function writeInputForGroup(
  documents: readonly ParsedDocument[],
  defaultLang: string,
  notifyOnEdit: boolean,
): Record<string, unknown> {
  const first = documents[0];
  return {
    translations: documents.map(translationInputForDocument),
    placements: first?.metadata.placements,
    priority: first?.metadata.priority,
    type: first?.metadata.type,
    targeting: first?.metadata.targeting,
    starts_at: first?.metadata.starts_at,
    ends_at: first?.metadata.ends_at,
    default_lang: defaultLang,
    notify_on_edit: notifyOnEdit,
  };
}

function groupResultBase(key: string, action: OxynoteSyncGroupAction): OxynoteSyncGroupResult {
  return { key, action };
}

/**
 * Synchronizes approved Oxynote announcement documents (default branches
 * carrying the configured tag) into the repository. Only one run executes at
 * a time; the last run summary is kept in memory.
 */
export class OxynoteSyncRunner implements OxynoteSyncController {
  private readonly repo: AnnouncementRepository;
  private readonly client: OxynoteMcpClient;
  private readonly tag: string;
  private readonly now: () => Date;
  private readonly actor: string;
  private readonly intervalSeconds: number;
  private running = false;
  private lastRun: OxynoteSyncSummary | null = null;

  constructor(options: OxynoteSyncRunnerOptions) {
    this.repo = options.repo;
    this.client = options.client;
    this.tag = options.tag;
    this.now = options.now ?? (() => new Date());
    this.actor = options.actor ?? OXYNOTE_SYNC_ACTOR;
    this.intervalSeconds = options.intervalSeconds ?? 60;
  }

  status(): OxynoteSyncStatus {
    return {
      enabled: true,
      interval_seconds: this.intervalSeconds,
      tag: this.tag,
      last_run: this.lastRun,
      running: this.running,
    };
  }

  private fatalSummary(
    startedAt: string,
    documentsScanned: number,
    taggedDocuments: number,
    groups: OxynoteSyncGroupResult[],
    error: unknown,
  ): OxynoteSyncSummary {
    const code =
      error instanceof OxynoteMcpError || error instanceof OxynoteContentError
        ? error.code
        : "sync_failed";
    const message = error instanceof Error ? error.message : String(error);
    return {
      started_at: startedAt,
      finished_at: this.now().toISOString(),
      ok: false,
      documents_scanned: documentsScanned,
      tagged_documents: taggedDocuments,
      groups,
      counts: countGroups(groups),
      error: { code, message },
    };
  }

  async run(): Promise<OxynoteSyncSummary> {
    if (this.running) throw new OxynoteSyncInProgressError();
    this.running = true;
    const startedAt = this.now().toISOString();
    const requestId = `${OXYNOTE_SYNC_ACTOR}:${startedAt}`;
    let summary: OxynoteSyncSummary;
    try {
      summary = await this.execute(startedAt, requestId);
    } catch (error) {
      summary = this.fatalSummary(startedAt, 0, 0, [], error);
    } finally {
      this.running = false;
    }
    this.lastRun = summary;
    return summary;
  }

  private async execute(startedAt: string, requestId: string): Promise<OxynoteSyncSummary> {
    const operationNow = (): string => this.now().toISOString();
    let documentsScanned = 0;
    let taggedDocuments = 0;

    let summaries: OxynoteDocumentSummary[];
    try {
      summaries = await this.client.listDocuments();
    } catch (error) {
      return this.fatalSummary(startedAt, 0, 0, [], error);
    }
    documentsScanned = summaries.length;

    const fetched: FetchedDocument[] = [];
    try {
      for (const summary of summaries) {
        const defaultBranch = summary.branches.find((branch) => branch.default === true);
        if (defaultBranch === undefined) continue;
        const document = await this.client.getDocument(summary.id, defaultBranch.id);
        fetched.push({ summary, document });
        if (document.tags.some((tag) => tag.name === this.tag)) taggedDocuments += 1;
      }
    } catch (error) {
      return this.fatalSummary(startedAt, documentsScanned, taggedDocuments, [], error);
    }

    const groupDocuments = new Map<string, ParsedDocument[]>();
    const unkeyedRejected: OxynoteSyncGroupResult[] = [];

    const rejectUnkeyed = (documentId: string, error: OxynoteContentError): void => {
      const result = groupResultBase(documentId, "rejected");
      result.errors = [{ document_id: documentId, code: error.code, message: error.message }];
      unkeyedRejected.push(result);
    };

    for (const entry of fetched) {
      const { summary, document } = entry;
      if (!document.tags.some((tag) => tag.name === this.tag)) continue;
      const documentId = summary.id;

      let nodes: XmlNode[];
      try {
        nodes = parseOxynoteXml(document.content);
      } catch (error) {
        rejectUnkeyed(documentId, normalizeContentError(error, "invalid_content_xml"));
        continue;
      }

      let bodyNodes: XmlNode[];
      let metadata: Record<string, unknown>;
      try {
        const parts = extractOxynoteMetadata(nodes);
        metadata = parts.metadata;
        bodyNodes = parts.body;
      } catch (error) {
        let contentError = normalizeContentError(error, "invalid_metadata");
        if (contentError.code === "invalid_metadata") {
          try {
            assertSupportedOxynoteElements(nodes);
          } catch (scanError) {
            contentError = normalizeContentError(scanError, "unsupported_block");
          }
        }
        rejectUnkeyed(documentId, contentError);
        continue;
      }

      const rawKey = metadata.key;
      if (typeof rawKey !== "string") {
        rejectUnkeyed(
          documentId,
          new OxynoteContentError("invalid_metadata", "metadata.key must be a string"),
        );
        continue;
      }

      let markdown: string | null = null;
      let contentError: OxynoteContentError | undefined;
      try {
        markdown = convertOxynoteMarkdown(bodyNodes);
      } catch (error) {
        contentError = normalizeContentError(error, "unsupported_block");
      }

      const parsed: ParsedDocument = {
        documentId,
        documentName: document.name,
        metadata,
        markdown,
        contentError,
        normalized: undefined,
      };
      const existing = groupDocuments.get(rawKey);
      if (existing === undefined) groupDocuments.set(rawKey, [parsed]);
      else existing.push(parsed);
    }

    const sortedKeys = [...groupDocuments.keys()].sort();
    const rejectedByKey = new Map<string, OxynoteSyncGroupResult>();
    const validPlans = new Map<string, ValidPlan>();

    for (const key of sortedKeys) {
      const documents = groupDocuments.get(key);
      if (documents === undefined) continue;
      const errors: OxynoteSyncError[] = [];

      if (!ANNOUNCEMENT_KEY_RE.test(key)) {
        errors.push({
          code: "invalid_metadata",
          message: "metadata.key must match ^[a-z0-9][a-z0-9-]{0,63}$",
        });
      }

      const seenLanguages = new Map<string, string>();
      for (const document of documents) {
        const rawLang = document.metadata.lang;
        if (rawLang !== undefined && typeof rawLang !== "string") {
          errors.push({
            document_id: document.documentId,
            code: "invalid_metadata",
            message: "metadata.lang must be a string",
          });
        } else {
          const langKey = (rawLang === undefined ? "zh-CN" : rawLang).trim().toLowerCase();
          const firstDocument = seenLanguages.get(langKey);
          if (firstDocument !== undefined) {
            errors.push({
              document_id: document.documentId,
              code: "duplicate_lang",
              message: `duplicate language "${metadataLang(document.metadata)}" (already used by ${firstDocument})`,
            });
          } else {
            seenLanguages.set(langKey, document.documentId);
          }
        }
      }

      for (const document of documents) {
        for (const metadataKey of Object.keys(document.metadata)) {
          if (!METADATA_KEYS.has(metadataKey)) {
            errors.push({
              document_id: document.documentId,
              code: "invalid_metadata",
              message: `metadata.${metadataKey}: unknown metadata field`,
            });
          }
        }
        if (
          document.metadata.default_lang !== undefined &&
          typeof document.metadata.default_lang !== "string"
        ) {
          errors.push({
            document_id: document.documentId,
            code: "invalid_metadata",
            message: "metadata.default_lang must be a string",
          });
        }
        if (document.contentError !== undefined) {
          errors.push({
            document_id: document.documentId,
            code: document.contentError.code,
            message: document.contentError.message,
          });
          continue;
        }
        const outcome = validateAnnouncementWrite(writeInputForDocument(document), {
          defaultLangFallback: metadataLang(document.metadata).trim() || "zh-CN",
        });
        if (!outcome.ok) {
          for (const message of outcome.errors) {
            errors.push({
              document_id: document.documentId,
              code: "validation_failed",
              message,
            });
          }
          continue;
        }
        document.normalized = outcome.value;
      }

      if (errors.length > 0) {
        const result = groupResultBase(key, "rejected");
        result.errors = errors;
        rejectedByKey.set(key, result);
        continue;
      }

      const first = documents[0];
      if (first?.normalized === undefined) {
        const result = groupResultBase(key, "rejected");
        result.errors = [{ code: "validation_failed", message: "group has no valid documents" }];
        rejectedByKey.set(key, result);
        continue;
      }
      for (let index = 1; index < documents.length; index += 1) {
        const document = documents[index];
        if (document?.normalized === undefined) continue;
        const differences = sharedFieldDifferences(first.normalized, document.normalized);
        for (const field of differences) {
          errors.push({
            document_id: document.documentId,
            code: "metadata_mismatch",
            message: `shared metadata field "${field}" differs from ${first.documentId}`,
          });
        }
      }

      const explicitDefaults: Array<{ value: string; documentId: string }> = [];
      for (const document of documents) {
        if (typeof document.metadata.default_lang === "string") {
          explicitDefaults.push({
            value: document.metadata.default_lang.trim(),
            documentId: document.documentId,
          });
        }
      }
      const distinctDefaults = new Set(explicitDefaults.map((entry) => entry.value));
      let explicitDefaultLang: string | undefined;
      if (distinctDefaults.size > 1) {
        const firstValue = explicitDefaults[0]?.value;
        const offending = explicitDefaults.find((entry) => entry.value !== firstValue);
        errors.push({
          document_id: offending?.documentId ?? first.documentId,
          code: "metadata_mismatch",
          message: 'shared metadata field "default_lang" differs between documents',
        });
      } else if (distinctDefaults.size === 1) {
        explicitDefaultLang = explicitDefaults[0]?.value;
      }

      if (errors.length > 0) {
        const result = groupResultBase(key, "rejected");
        result.errors = errors;
        rejectedByKey.set(key, result);
        continue;
      }

      const firstLang = first.normalized.translations[0]?.lang ?? "zh-CN";
      const groupDefaultLang = explicitDefaultLang ?? firstLang;
      const notifyOnEdit = documents.some((document) => document.metadata.notify_on_edit === true);
      const finalOutcome = validateAnnouncementWrite(
        writeInputForGroup(documents, groupDefaultLang, notifyOnEdit),
      );
      if (!finalOutcome.ok) {
        const result = groupResultBase(key, "rejected");
        result.errors = finalOutcome.errors.map((message) => ({
          code: "validation_failed",
          message,
        }));
        rejectedByKey.set(key, result);
        continue;
      }
      const value = finalOutcome.value;
      validPlans.set(key, {
        desired: {
          placements: value.placements,
          priority: value.priority,
          type: value.type,
          default_lang: value.default_lang,
          targeting: value.targeting,
          starts_at: value.starts_at,
          ends_at: value.ends_at,
          translations: value.translations,
        },
        notifyOnEdit: value.notify_on_edit,
      });
    }

    let existingRecords: AnnouncementRecord[];
    try {
      existingRecords = await this.repo.listBySource("oxynote");
    } catch (error) {
      return this.fatalSummary(startedAt, documentsScanned, taggedDocuments, [], error);
    }

    const groups: OxynoteSyncGroupResult[] = [];
    try {
      for (const key of sortedKeys) {
        const plan = validPlans.get(key);
        if (plan !== undefined) {
          const result = await this.repo.saveOxynote({
            source_ref: `${OXYNOTE_SOURCE_REF_PREFIX}${key}`,
            actor: this.actor,
            request_id: requestId,
            now: operationNow(),
            notifyOnEdit: plan.notifyOnEdit,
            ...plan.desired,
          });
          const groupResult = groupResultBase(key, result.kind);
          groupResult.announcement_id = result.announcement.id;
          groupResult.revision = result.announcement.revision;
          groups.push(groupResult);
          continue;
        }
        const rejected = rejectedByKey.get(key);
        if (rejected !== undefined) groups.push(rejected);
      }
      for (const result of unkeyedRejected) groups.push(result);

      const presentKeys = new Set(groupDocuments.keys());
      const withdrawnGroups: OxynoteSyncGroupResult[] = [];
      // If a tagged document is too malformed to expose a metadata key, do not
      // risk withdrawing records whose key we can no longer identify.
      const allowWithdrawals = unkeyedRejected.length === 0;
      if (allowWithdrawals) {
        for (const record of existingRecords) {
          if (record.source_ref === null) continue;
          if (!record.source_ref.startsWith(OXYNOTE_SOURCE_REF_PREFIX)) continue;
          const key = record.source_ref.slice(OXYNOTE_SOURCE_REF_PREFIX.length);
          if (presentKeys.has(key)) continue;
          if (record.status === "withdrawn") continue;
          const result = await this.repo.withdraw(record.id, {
            actor: this.actor,
            request_id: requestId,
            now: operationNow(),
          });
          if (result.kind === "ok") {
            const groupResult = groupResultBase(key, "withdrawn");
            groupResult.announcement_id = result.announcement.id;
            groupResult.revision = result.announcement.revision;
            withdrawnGroups.push(groupResult);
          }
        }
      }
      for (const result of withdrawnGroups) groups.push(result);
    } catch (error) {
      return this.fatalSummary(startedAt, documentsScanned, taggedDocuments, groups, error);
    }
    groups.sort((left, right) => {
      if (left.key === right.key) return left.action.localeCompare(right.action);
      return left.key < right.key ? -1 : 1;
    });

    const summary: OxynoteSyncSummary = {
      started_at: startedAt,
      finished_at: this.now().toISOString(),
      ok: true,
      documents_scanned: documentsScanned,
      tagged_documents: taggedDocuments,
      groups,
      counts: countGroups(groups),
    };
    return summary;
  }
}
