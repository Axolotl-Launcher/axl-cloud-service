// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { createLogger, type Logger } from "@axl-cloud/service-kit";
import { createApp } from "../src/app.ts";
import { MemoryRepository } from "../src/memory-repository.ts";
import type {
  AnnouncementRecord,
  AnnouncementType,
  Placement,
  Priority,
  Targeting,
  Translation,
} from "../src/model.ts";
import type { OxynoteSyncController } from "../src/oxynote-sync.ts";
import type { AnnouncementRepository } from "../src/repository.ts";
import type { RecommendedVersionResolver } from "../src/resolver.ts";

export const ADMIN_TOKEN = "test-admin-token";

export interface TestClock {
  now(): Date;
  set(iso: string): void;
  advance(milliseconds: number): void;
  iso(): string;
}

export function createTestClock(initialIso = "2026-06-01T12:00:00.000Z"): TestClock {
  let currentMs = Date.parse(initialIso);
  return {
    now: () => new Date(currentMs),
    set: (iso: string) => {
      currentMs = Date.parse(iso);
    },
    advance: (milliseconds: number) => {
      currentMs += milliseconds;
    },
    iso: () => new Date(currentMs).toISOString(),
  };
}

export function silentLogger(): Logger {
  return createLogger({
    service: "announcements-test",
    level: "error",
    write: () => {},
  });
}

export interface HarnessOptions {
  repo?: AnnouncementRepository;
  resolver?: RecommendedVersionResolver;
  adminToken?: string | undefined;
  clock?: TestClock;
  oxynoteSync?: OxynoteSyncController;
}

export interface Harness {
  app: ReturnType<typeof createApp>;
  repo: AnnouncementRepository;
  clock: TestClock;
  adminToken: string;
}

export interface WriteBody {
  translations: Array<Record<string, unknown>>;
  placements: string[];
  priority: string;
  type?: string | null;
  targeting: Record<string, unknown>;
  starts_at?: string | null;
  ends_at?: string | null;
  notify_on_edit?: boolean;
  default_lang?: string;
  [key: string]: unknown;
}

export function makeWriteBody(overrides: Partial<WriteBody> = {}): WriteBody {
  return {
    translations: [
      {
        lang: "zh-CN",
        title: "欢迎使用 Axolotl",
        summary: "启动器公告摘要",
        content_markdown: "# 欢迎\n\n请阅读 [文档](https://axlmc.org/docs)。",
        action_label: "查看详情",
        action_url: "https://axlmc.org/announcement",
      },
    ],
    placements: ["banner", "list"],
    priority: "normal",
    targeting: { all: true },
    ...overrides,
  };
}

export function createHarness(options: HarnessOptions = {}): Harness {
  const clock = options.clock ?? createTestClock();
  const repo = options.repo ?? new MemoryRepository();
  const adminToken = "adminToken" in options ? (options.adminToken ?? "") : ADMIN_TOKEN;
  const app = createApp({
    repo,
    resolver: options.resolver,
    adminToken,
    now: () => clock.now(),
    logger: silentLogger(),
    openapi: { enabled: false },
    oxynoteSync: options.oxynoteSync,
  });
  return { app, repo, clock, adminToken };
}

export async function sendRequest(
  app: Harness["app"],
  path: string,
  init: RequestInit = {},
): Promise<Response> {
  return app.handle(new Request(`http://localhost${path}`, init));
}

export async function readJson(response: Response): Promise<Record<string, unknown>> {
  const text = await response.text();
  if (text === "") return {};
  return JSON.parse(text) as Record<string, unknown>;
}

export async function adminRequest(
  harness: Harness,
  method: string,
  path: string,
  body?: unknown,
  extraHeaders: Record<string, string> = {},
): Promise<Response> {
  const headers: Record<string, string> = {
    Authorization: `Bearer ${harness.adminToken}`,
    ...extraHeaders,
  };
  const init: RequestInit = { method, headers };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(body);
  }
  return sendRequest(harness.app, path, init);
}

export async function createDraft(
  harness: Harness,
  body: WriteBody = makeWriteBody(),
): Promise<Record<string, unknown>> {
  const response = await adminRequest(harness, "POST", "/v1/admin/announcements", body);
  if (response.status !== 201) {
    throw new Error(`createDraft failed: ${response.status} ${await response.text()}`);
  }
  return readJson(response);
}

export async function createPublished(
  harness: Harness,
  body: WriteBody = makeWriteBody(),
): Promise<Record<string, unknown>> {
  const created = await createDraft(harness, body);
  const id = String(created.id);
  const response = await adminRequest(harness, "POST", `/v1/admin/announcements/${id}/publish`);
  if (response.status !== 200) {
    throw new Error(`publish failed: ${response.status} ${await response.text()}`);
  }
  return readJson(response);
}

export function makeTranslation(overrides: Partial<Translation> = {}): Translation {
  return {
    lang: "zh-CN",
    title: "默认标题",
    summary: null,
    content_markdown: "默认正文",
    action_label: null,
    action_url: null,
    ...overrides,
  };
}

export interface SeedOptions {
  placements?: Placement[];
  priority?: Priority;
  type?: AnnouncementType | null;
  default_lang?: string;
  targeting?: Targeting;
  starts_at?: string | null;
  ends_at?: string | null;
  translations?: Translation[];
  createdAt?: string;
  publishedAt?: string;
  publish?: boolean;
}

/** Seeds a record directly through the repository with deterministic timestamps. */
export async function seedAnnouncement(
  harness: Harness,
  options: SeedOptions = {},
): Promise<AnnouncementRecord> {
  const createdAt = options.createdAt ?? harness.clock.iso();
  const created = await harness.repo.create({
    actor: "seed",
    request_id: null,
    now: createdAt,
    placements: options.placements ?? ["banner", "list"],
    priority: options.priority ?? "normal",
    type: options.type ?? null,
    default_lang: options.default_lang ?? "zh-CN",
    targeting: options.targeting ?? { all: true },
    starts_at: options.starts_at ?? null,
    ends_at: options.ends_at ?? null,
    translations: options.translations ?? [makeTranslation()],
  });
  if (options.publish === false) return created;
  const publishedAt = options.publishedAt ?? createdAt;
  const published = await harness.repo.publish(created.id, {
    actor: "seed",
    request_id: null,
    now: publishedAt,
  });
  if (published.kind !== "ok") throw new Error("seed publish failed");
  return published.announcement;
}
