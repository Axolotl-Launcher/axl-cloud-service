// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  ADMIN_TOKEN,
  adminRequest,
  createDraft,
  createHarness,
  makeWriteBody,
  readJson,
  sendRequest,
} from "./helpers.ts";

const NOW = "2026-06-01T12:00:00.000Z";

function errorOf(body: Record<string, unknown>): Record<string, unknown> {
  return body.error as Record<string, unknown>;
}

describe("admin authentication", () => {
  test("returns 503 auth_unconfigured when ADMIN_TOKEN is not configured", async () => {
    const harness = createHarness({ adminToken: "" });
    const response = await sendRequest(harness.app, "/v1/admin/announcements");
    expect(response.status).toBe(503);
    const body = await readJson(response);
    expect(errorOf(body).code).toBe("auth_unconfigured");
    expect(errorOf(body).request_id).toBe(response.headers.get("x-request-id"));

    const write = await sendRequest(harness.app, "/v1/admin/announcements", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(makeWriteBody()),
    });
    expect(write.status).toBe(503);
    expect(errorOf(await readJson(write)).code).toBe("auth_unconfigured");
  });

  test("returns 401 for missing or wrong bearer tokens", async () => {
    const harness = createHarness();
    const missing = await sendRequest(harness.app, "/v1/admin/announcements");
    expect(missing.status).toBe(401);
    expect(missing.headers.get("www-authenticate")).toBe("Bearer");
    expect(errorOf(await readJson(missing)).code).toBe("unauthorized");

    const wrong = await sendRequest(harness.app, "/v1/admin/announcements", {
      headers: { Authorization: "Bearer wrong-token" },
    });
    expect(wrong.status).toBe(401);
    expect(errorOf(await readJson(wrong)).code).toBe("unauthorized");

    const ok = await sendRequest(harness.app, "/v1/admin/announcements", {
      headers: { Authorization: `Bearer ${ADMIN_TOKEN}` },
    });
    expect(ok.status).toBe(200);
  });
});

describe("admin create and validation", () => {
  test("creates a draft with revision/notify_revision 1, ETag and audit", async () => {
    const harness = createHarness();
    harness.clock.set(NOW);
    const response = await adminRequest(
      harness,
      "POST",
      "/v1/admin/announcements",
      makeWriteBody(),
      { "X-Request-ID": "req-create", "X-Axl-Operator": "alice" },
    );
    expect(response.status).toBe(201);
    expect(response.headers.get("etag")).toBe('"1"');
    expect(response.headers.get("cache-control")).toBe("no-store");
    const body = await readJson(response);
    const id = String(body.id);
    expect(id).not.toBe("");
    expect(body.status).toBe("draft");
    expect(body.revision).toBe(1);
    expect(body.notify_revision).toBe(1);
    expect(body.placements).toEqual(["banner", "list"]);
    expect(body.priority).toBe("normal");
    expect(body.type).toBeNull();
    expect(body.targeting).toEqual({ all: true });
    expect(body.starts_at).toBe(NOW);
    expect("ends_at" in body).toBe(false);
    expect("published_at" in body).toBe(false);
    expect(body.updated_at).toBe(NOW);
    expect("source" in body).toBe(false);
    expect(body.resolved).toEqual({
      lang: "zh-CN",
      title: "欢迎使用 Axolotl",
      summary: "启动器公告摘要",
      content_html: expect.any(String),
      links: [{ url: "https://axlmc.org/docs", domain: "axlmc.org", label: "文档" }],
    });

    const audit = await harness.repo.listAudit(id);
    expect(audit).toHaveLength(1);
    expect(audit[0]).toMatchObject({
      action: "create",
      actor: "alice",
      announcement_id: id,
      request_id: "req-create",
      created_at: NOW,
      before: null,
    });
    expect(audit[0]?.after?.id).toBe(id);

    // Body operator and body operator precedence.
    const viaBody = await readJson(
      await adminRequest(harness, "POST", "/v1/admin/announcements", {
        ...makeWriteBody(),
        operator: "bob",
      }),
    );
    expect((await harness.repo.listAudit(String(viaBody.id)))[0]?.actor).toBe("bob");

    const headerWins = await readJson(
      await adminRequest(
        harness,
        "POST",
        "/v1/admin/announcements",
        { ...makeWriteBody(), operator: "bob" },
        { "X-Axl-Operator": "carol" },
      ),
    );
    expect((await harness.repo.listAudit(String(headerWins.id)))[0]?.actor).toBe("carol");

    const defaultActor = await createDraft(harness);
    expect((await harness.repo.listAudit(String(defaultActor.id)))[0]?.actor).toBe("admin");
  });

  test("supports default_lang and rejects translations without the default language", async () => {
    const harness = createHarness();
    const custom = await adminRequest(harness, "POST", "/v1/admin/announcements", {
      ...makeWriteBody(),
      default_lang: "en",
      translations: [
        {
          lang: "en",
          title: "Hello",
          content_markdown: "Body",
        },
      ],
    });
    expect(custom.status).toBe(201);
    const customBody = await readJson(custom);
    expect((customBody.resolved as Record<string, unknown>).lang).toBe("en");

    const missingDefault = await adminRequest(harness, "POST", "/v1/admin/announcements", {
      ...makeWriteBody(),
      default_lang: "fr",
      translations: [
        {
          lang: "en",
          title: "Hello",
          content_markdown: "Body",
        },
      ],
    });
    expect(missingDefault.status).toBe(400);
    const body = await readJson(missingDefault);
    expect(errorOf(body).code).toBe("validation_failed");
    expect(String(errorOf(body).message)).toContain("default_lang");
  });

  test("rejects invalid documents with 400 validation_failed and writes no audit", async () => {
    const harness = createHarness();
    const invalidBodies: unknown[] = [
      { ...makeWriteBody(), unknown_field: true },
      makeWriteBody({
        translations: [
          {
            lang: "zh-CN",
            title: "Title",
            content_markdown: "Body",
            action_label: "Only label",
          },
        ],
      }),
      makeWriteBody({
        translations: [
          {
            lang: "zh-CN",
            title: "Title",
            content_markdown: "Body",
            action_label: "Go",
            action_url: "javascript:alert(1)",
          },
        ],
      }),
      makeWriteBody({
        translations: [
          {
            lang: "zh-CN",
            title: "Title",
            content_markdown: "Body",
            action_label: "Go",
            action_url: "https://user:{{PASSWORD_5r0z3c5s}}@example.com",
          },
        ],
      }),
      makeWriteBody({ placements: [] }),
      makeWriteBody({ priority: "extreme" }),
      makeWriteBody({
        starts_at: "2026-06-02T00:00:00Z",
        ends_at: "2026-06-01T00:00:00Z",
      }),
    ];
    for (const invalid of invalidBodies) {
      const response = await adminRequest(harness, "POST", "/v1/admin/announcements", invalid);
      expect(response.status).toBe(400);
      const body = await readJson(response);
      expect(errorOf(body).code).toBe("validation_failed");
    }

    const malformed = await sendRequest(harness.app, "/v1/admin/announcements", {
      method: "POST",
      headers: {
        Authorization: `Bearer ${ADMIN_TOKEN}`,
        "content-type": "application/json",
      },
      body: "{not-json",
    });
    expect(malformed.status).toBe(400);
    expect(errorOf(await readJson(malformed)).code).toBe("bad_request");

    const list = await readJson(await adminRequest(harness, "GET", "/v1/admin/announcements"));
    expect(list.items).toEqual([]);
    expect(await harness.repo.listAudit()).toEqual([]);
  });

  test("accepts notify_on_edit on create but does not bump notify_revision", async () => {
    const harness = createHarness();
    const created = await readJson(
      await adminRequest(harness, "POST", "/v1/admin/announcements", {
        ...makeWriteBody(),
        notify_on_edit: true,
      }),
    );
    expect(created.status).toBe("draft");
    expect(created.notify_revision).toBe(1);
    expect(created.revision).toBe(1);
  });
});

describe("admin publish/withdraw lifecycle", () => {
  test("transitions draft -> scheduled -> active -> withdrawn with audit and idempotence", async () => {
    const harness = createHarness();
    harness.clock.set("2026-06-01T12:00:00.000Z");
    const created = await createDraft(harness, {
      ...makeWriteBody(),
      starts_at: "2026-06-02T00:00:00.000Z",
      ends_at: "2026-06-03T00:00:00.000Z",
    });
    const id = String(created.id);

    const publishResponse = await adminRequest(
      harness,
      "POST",
      `/v1/admin/announcements/${id}/publish`,
      undefined,
      { "X-Request-ID": "req-pub", "X-Axl-Operator": "publisher" },
    );
    expect(publishResponse.status).toBe(200);
    expect(publishResponse.headers.get("etag")).toBe('"2"');
    expect(publishResponse.headers.get("cache-control")).toBe("no-store");
    const published = await readJson(publishResponse);
    expect(published.status).toBe("scheduled");
    expect(published.revision).toBe(2);
    expect(published.published_at).toBe("2026-06-01T12:00:00.000Z");
    expect(published.starts_at).toBe("2026-06-02T00:00:00.000Z");
    expect(published.ends_at).toBe("2026-06-03T00:00:00.000Z");

    const again = await adminRequest(harness, "POST", `/v1/admin/announcements/${id}/publish`);
    expect(again.status).toBe(409);
    expect(errorOf(await readJson(again)).code).toBe("announcement_not_draft");

    harness.clock.set("2026-06-02T01:00:00.000Z");
    const active = await readJson(
      await adminRequest(harness, "GET", `/v1/admin/announcements/${id}`),
    );
    expect(active.status).toBe("active");

    const withdrawResponse = await adminRequest(
      harness,
      "POST",
      `/v1/admin/announcements/${id}/withdraw`,
      undefined,
      { "X-Request-ID": "req-withdraw", "X-Axl-Operator": "reviewer" },
    );
    expect(withdrawResponse.status).toBe(200);
    expect(withdrawResponse.headers.get("etag")).toBe('"3"');
    const withdrawn = await readJson(withdrawResponse);
    expect(withdrawn.status).toBe("withdrawn");
    expect(withdrawn.revision).toBe(3);
    expect(withdrawn.ends_at).toBe("2026-06-03T00:00:00.000Z");

    const withdrawAgain = await adminRequest(
      harness,
      "POST",
      `/v1/admin/announcements/${id}/withdraw`,
    );
    expect(withdrawAgain.status).toBe(200);
    expect(withdrawAgain.headers.get("etag")).toBe('"3"');
    const withdrawnAgain = await readJson(withdrawAgain);
    expect(withdrawnAgain.revision).toBe(3);

    const publishWithdrawn = await adminRequest(
      harness,
      "POST",
      `/v1/admin/announcements/${id}/publish`,
    );
    expect(publishWithdrawn.status).toBe(409);
    expect(errorOf(await readJson(publishWithdrawn)).code).toBe("announcement_not_draft");

    const audit = await harness.repo.listAudit(id);
    expect(audit.map((entry) => entry.action)).toEqual(["create", "publish", "withdraw"]);
    expect(audit[1]?.actor).toBe("publisher");
    expect(audit[1]?.request_id).toBe("req-pub");
    expect(audit[1]?.before?.status).toBe("draft");
    expect(audit[1]?.after?.status).toBe("published");
    expect(audit[2]?.actor).toBe("reviewer");
    expect(audit[2]?.before?.status).toBe("published");
    expect(audit[2]?.after?.status).toBe("withdrawn");
  });

  test("withdrawing an open-ended published announcement sets ends_at to the withdrawal time", async () => {
    const harness = createHarness();
    harness.clock.set("2026-06-01T12:00:00.000Z");
    const created = await createDraft(harness, makeWriteBody());
    const id = String(created.id);
    const published = await readJson(
      await adminRequest(harness, "POST", `/v1/admin/announcements/${id}/publish`),
    );
    expect(published.status).toBe("active");
    expect(published.revision).toBe(2);

    harness.clock.set("2026-06-01T13:00:00.000Z");
    const withdrawn = await readJson(
      await adminRequest(harness, "POST", `/v1/admin/announcements/${id}/withdraw`),
    );
    expect(withdrawn.status).toBe("withdrawn");
    expect(withdrawn.ends_at).toBe("2026-06-01T13:00:00.000Z");

    const draft = await createDraft(harness);
    const withdrawDraft = await adminRequest(
      harness,
      "POST",
      `/v1/admin/announcements/${String(draft.id)}/withdraw`,
    );
    expect(withdrawDraft.status).toBe(409);
    expect(errorOf(await readJson(withdrawDraft)).code).toBe("announcement_not_published");
  });

  test("publish marks announcements expired once the window closes", async () => {
    const harness = createHarness();
    harness.clock.set("2026-06-01T12:00:00.000Z");
    const created = await createDraft(harness, {
      ...makeWriteBody(),
      ends_at: "2026-06-01T12:30:00.000Z",
    });
    const id = String(created.id);
    await adminRequest(harness, "POST", `/v1/admin/announcements/${id}/publish`);
    harness.clock.set("2026-06-01T12:30:00.000Z");
    const expired = await readJson(
      await adminRequest(harness, "GET", `/v1/admin/announcements/${id}`),
    );
    expect(expired.status).toBe("expired");

    const list = await readJson(
      await adminRequest(harness, "GET", "/v1/admin/announcements?status=expired"),
    );
    expect((list.items as Array<Record<string, unknown>>).map((item) => item.id)).toEqual([id]);
  });

  test("publish/withdraw accept optional If-Match and return revision conflicts", async () => {
    const harness = createHarness();
    const created = await createDraft(harness);
    const id = String(created.id);
    const missing = await adminRequest(
      harness,
      "POST",
      `/v1/admin/announcements/${id}/publish`,
      undefined,
      {
        "If-Match": '"2"',
      },
    );
    expect(missing.status).toBe(409);
    const conflictBody = await readJson(missing);
    expect(errorOf(conflictBody)).toEqual({
      code: "revision_conflict",
      message: expect.any(String),
      request_id: expect.any(String),
      details: { current_revision: 1 },
    });

    const malformed = await adminRequest(
      harness,
      "POST",
      `/v1/admin/announcements/${id}/publish`,
      undefined,
      { "If-Match": "not-a-revision" },
    );
    expect(malformed.status).toBe(400);
    expect(errorOf(await readJson(malformed)).code).toBe("if_match_required");

    const ok = await adminRequest(
      harness,
      "POST",
      `/v1/admin/announcements/${id}/publish`,
      undefined,
      {
        "If-Match": '"1"',
      },
    );
    expect(ok.status).toBe(200);
    expect((await readJson(ok)).revision).toBe(2);

    const withdrawConflict = await adminRequest(
      harness,
      "POST",
      `/v1/admin/announcements/${id}/withdraw`,
      undefined,
      { "If-Match": "1" },
    );
    expect(withdrawConflict.status).toBe(409);
    expect(errorOf(await readJson(withdrawConflict)).details as Record<string, unknown>).toEqual({
      current_revision: 2,
    });
  });
});

describe("admin PATCH and optimistic concurrency", () => {
  test("requires If-Match and rejects mismatched revisions with current_revision details", async () => {
    const harness = createHarness();
    const created = await createDraft(harness);
    const id = String(created.id);

    const missing = await adminRequest(
      harness,
      "PATCH",
      `/v1/admin/announcements/${id}`,
      makeWriteBody(),
    );
    expect(missing.status).toBe(400);
    expect(errorOf(await readJson(missing)).code).toBe("if_match_required");

    const malformed = await adminRequest(
      harness,
      "PATCH",
      `/v1/admin/announcements/${id}`,
      makeWriteBody(),
      { "If-Match": "nope" },
    );
    expect(malformed.status).toBe(400);
    expect(errorOf(await readJson(malformed)).code).toBe("if_match_required");

    const mismatch = await adminRequest(
      harness,
      "PATCH",
      `/v1/admin/announcements/${id}`,
      makeWriteBody(),
      { "If-Match": '"2"' },
    );
    expect(mismatch.status).toBe(409);
    expect(mismatch.headers.get("x-request-id")).not.toBeNull();
    const body = await readJson(mismatch);
    expect(errorOf(body)).toEqual({
      code: "revision_conflict",
      message: expect.any(String),
      request_id: mismatch.headers.get("x-request-id"),
      details: { current_revision: 1 },
    });

    const missingId = await adminRequest(
      harness,
      "PATCH",
      "/v1/admin/announcements/00000000-0000-4000-8000-000000000000",
      makeWriteBody(),
      { "If-Match": '"1"' },
    );
    expect(missingId.status).toBe(404);
    expect(errorOf(await readJson(missingId)).code).toBe("not_found");
  });

  test("replaces editable fields atomically, bumps revision and writes before/after audit", async () => {
    const harness = createHarness();
    harness.clock.set(NOW);
    const created = await createDraft(harness);
    const id = String(created.id);

    const replacement = makeWriteBody({
      placements: ["list"],
      priority: "high",
      type: "modal",
      targeting: { channels: ["beta"], version_range: ">=1.9.0 <2.0.0" },
      starts_at: "2026-06-01T13:00:00Z",
      ends_at: "2026-06-02T13:00:00Z",
      notify_on_edit: true,
      operator: "editor",
      translations: [
        {
          lang: "zh-CN",
          title: "更新后的标题",
          summary: null,
          content_markdown: "新的 **正文**",
        },
      ],
    });
    harness.clock.set("2026-06-01T12:05:00.000Z");
    const response = await adminRequest(
      harness,
      "PATCH",
      `/v1/admin/announcements/${id}`,
      replacement,
      { "If-Match": '"1"', "X-Request-ID": "req-patch" },
    );
    expect(response.status).toBe(200);
    expect(response.headers.get("etag")).toBe('"2"');
    expect(response.headers.get("cache-control")).toBe("no-store");
    const updated = await readJson(response);
    expect(updated.revision).toBe(2);
    expect(updated.notify_revision).toBe(1);
    expect(updated.placements).toEqual(["list"]);
    expect(updated.priority).toBe("high");
    expect(updated.type).toBe("modal");
    expect(updated.targeting).toEqual({
      channels: ["beta"],
      version_range: ">=1.9.0 <2.0.0",
    });
    expect(updated.starts_at).toBe("2026-06-01T13:00:00.000Z");
    expect(updated.ends_at).toBe("2026-06-02T13:00:00.000Z");
    expect(updated.updated_at).toBe("2026-06-01T12:05:00.000Z");
    expect((updated.resolved as Record<string, unknown>).title).toBe("更新后的标题");

    const audit = await harness.repo.listAudit(id);
    expect(audit.map((entry) => entry.action)).toEqual(["create", "update"]);
    const updateEntry = audit[1]!;
    expect(updateEntry.actor).toBe("editor");
    expect(updateEntry.request_id).toBe("req-patch");
    expect(updateEntry.before?.priority).toBe("normal");
    expect(updateEntry.after?.priority).toBe("high");
    expect(updateEntry.before?.placements).toEqual(["banner", "list"]);
    expect(updateEntry.after?.placements).toEqual(["list"]);

    // Omitting optional fields resets them to null while preserving default_lang.
    const reset = await adminRequest(
      harness,
      "PATCH",
      `/v1/admin/announcements/${id}`,
      makeWriteBody(),
      { "If-Match": 'W/"2"' },
    );
    expect(reset.status).toBe(200);
    const resetBody = await readJson(reset);
    expect(resetBody.revision).toBe(3);
    expect(resetBody.type).toBeNull();
    expect("ends_at" in resetBody).toBe(false);
    expect(resetBody.updated_at).toBe("2026-06-01T12:05:00.000Z");

    // Bare number If-Match form.
    harness.clock.set("2026-06-01T12:06:00.000Z");
    const bare = await adminRequest(
      harness,
      "PATCH",
      `/v1/admin/announcements/${id}`,
      makeWriteBody(),
      { "If-Match": "3" },
    );
    expect(bare.status).toBe(200);
    expect((await readJson(bare)).revision).toBe(4);

    // Stale write after another edit returns the latest revision.
    const stale = await adminRequest(
      harness,
      "PATCH",
      `/v1/admin/announcements/${id}`,
      makeWriteBody(),
      { "If-Match": '"3"' },
    );
    expect(stale.status).toBe(409);
    expect(errorOf(await readJson(stale)).details as Record<string, unknown>).toEqual({
      current_revision: 4,
    });
  });

  test("preserves default_lang on PATCH when omitted and rejects invalid bodies", async () => {
    const harness = createHarness();
    const createdResponse = await adminRequest(harness, "POST", "/v1/admin/announcements", {
      ...makeWriteBody(),
      default_lang: "fr",
      translations: [{ lang: "fr", title: "Bonjour", content_markdown: "Texte" }],
    });
    expect(createdResponse.status).toBe(201);
    const id = String((await readJson(createdResponse)).id);

    const { targeting: _removedTargeting, ...invalidPatch } = makeWriteBody({
      translations: [{ lang: "fr", title: "Salut", content_markdown: "Texte" }],
    });
    const invalid = await adminRequest(
      harness,
      "PATCH",
      `/v1/admin/announcements/${id}`,
      invalidPatch,
      { "If-Match": '"1"' },
    );
    expect(invalid.status).toBe(400);
    expect(errorOf(await readJson(invalid)).code).toBe("validation_failed");

    const valid = await adminRequest(
      harness,
      "PATCH",
      `/v1/admin/announcements/${id}`,
      makeWriteBody({
        translations: [{ lang: "fr", title: "Salut", content_markdown: "Texte" }],
      }),
      { "If-Match": '"1"' },
    );
    expect(valid.status).toBe(200);
    const body = await readJson(valid);
    expect((body.resolved as Record<string, unknown>).lang).toBe("fr");
  });

  test("bumps notify_revision only when notify_on_edit is true on a published announcement", async () => {
    const harness = createHarness();
    harness.clock.set(NOW);
    const created = await createDraft(harness);
    const id = String(created.id);

    const draftPatch = await readJson(
      await adminRequest(
        harness,
        "PATCH",
        `/v1/admin/announcements/${id}`,
        {
          ...makeWriteBody(),
          notify_on_edit: true,
        },
        { "If-Match": '"1"' },
      ),
    );
    expect(draftPatch.revision).toBe(2);
    expect(draftPatch.notify_revision).toBe(1);

    const published = await readJson(
      await adminRequest(harness, "POST", `/v1/admin/announcements/${id}/publish`),
    );
    expect(published.revision).toBe(3);
    expect(published.notify_revision).toBe(1);

    const noNotify = await readJson(
      await adminRequest(
        harness,
        "PATCH",
        `/v1/admin/announcements/${id}`,
        {
          ...makeWriteBody(),
          notify_on_edit: false,
        },
        { "If-Match": '"3"' },
      ),
    );
    expect(noNotify.revision).toBe(4);
    expect(noNotify.notify_revision).toBe(1);

    const notify = await readJson(
      await adminRequest(
        harness,
        "PATCH",
        `/v1/admin/announcements/${id}`,
        {
          ...makeWriteBody(),
          notify_on_edit: true,
        },
        { "If-Match": '"4"' },
      ),
    );
    expect(notify.revision).toBe(5);
    expect(notify.notify_revision).toBe(2);

    const defaultNoNotify = await readJson(
      await adminRequest(harness, "PATCH", `/v1/admin/announcements/${id}`, makeWriteBody(), {
        "If-Match": '"5"',
      }),
    );
    expect(defaultNoNotify.revision).toBe(6);
    expect(defaultNoNotify.notify_revision).toBe(2);

    const audit = await harness.repo.listAudit(id);
    expect(audit.map((entry) => entry.action)).toEqual([
      "create",
      "update",
      "publish",
      "update",
      "update",
      "update",
    ]);
  });
});

describe("admin DELETE", () => {
  test("deletes drafts with 204 and records delete audit", async () => {
    const harness = createHarness();
    const created = await createDraft(harness);
    const id = String(created.id);

    const response = await adminRequest(
      harness,
      "DELETE",
      `/v1/admin/announcements/${id}`,
      undefined,
      { "X-Axl-Operator": "remover", "X-Request-ID": "req-delete" },
    );
    expect(response.status).toBe(204);
    expect(response.headers.get("cache-control")).toBe("no-store");
    expect(await response.text()).toBe("");

    const get = await adminRequest(harness, "GET", `/v1/admin/announcements/${id}`);
    expect(get.status).toBe(404);

    const audit = await harness.repo.listAudit(id);
    expect(audit.map((entry) => entry.action)).toEqual(["create", "delete"]);
    const deleteEntry = audit[1]!;
    expect(deleteEntry.actor).toBe("remover");
    expect(deleteEntry.request_id).toBe("req-delete");
    expect(deleteEntry.before?.id).toBe(id);
    expect(deleteEntry.after).toBeNull();

    const again = await adminRequest(harness, "DELETE", `/v1/admin/announcements/${id}`);
    expect(again.status).toBe(404);
    expect(errorOf(await readJson(again)).code).toBe("not_found");
  });

  test("rejects deleting published/withdrawn announcements with 409 announcement_not_draft", async () => {
    const harness = createHarness();
    const created = await createDraft(harness);
    const id = String(created.id);
    await adminRequest(harness, "POST", `/v1/admin/announcements/${id}/publish`);

    const publishedDelete = await adminRequest(harness, "DELETE", `/v1/admin/announcements/${id}`);
    expect(publishedDelete.status).toBe(409);
    expect(errorOf(await readJson(publishedDelete)).code).toBe("announcement_not_draft");

    await adminRequest(harness, "POST", `/v1/admin/announcements/${id}/withdraw`);
    const withdrawnDelete = await adminRequest(harness, "DELETE", `/v1/admin/announcements/${id}`);
    expect(withdrawnDelete.status).toBe(409);
    expect(errorOf(await readJson(withdrawnDelete)).code).toBe("announcement_not_draft");
  });

  test("validates optional If-Match on DELETE", async () => {
    const harness = createHarness();
    const created = await createDraft(harness);
    const id = String(created.id);
    const conflict = await adminRequest(
      harness,
      "DELETE",
      `/v1/admin/announcements/${id}`,
      undefined,
      { "If-Match": '"2"' },
    );
    expect(conflict.status).toBe(409);
    expect(errorOf(await readJson(conflict)).code).toBe("revision_conflict");

    const ok = await adminRequest(harness, "DELETE", `/v1/admin/announcements/${id}`, undefined, {
      "If-Match": '"1"',
    });
    expect(ok.status).toBe(204);
  });
});

describe("admin GET/list", () => {
  test("lists with stable cursor pagination, filters and no-store headers", async () => {
    const harness = createHarness();
    harness.clock.set("2026-06-01T10:00:00.000Z");
    const draft = await createDraft(harness, makeWriteBody());

    harness.clock.set("2026-06-01T10:01:00.000Z");
    const active = await createDraft(harness, {
      ...makeWriteBody(),
      translations: [{ lang: "en", title: "English", content_markdown: "Body" }],
      default_lang: "en",
      targeting: { version_range: ">=2.0.0" },
    });
    await adminRequest(harness, "POST", `/v1/admin/announcements/${String(active.id)}/publish`);

    harness.clock.set("2026-06-01T10:02:00.000Z");
    const scheduled = await createDraft(harness, {
      ...makeWriteBody(),
      starts_at: "2026-06-02T10:00:00.000Z",
    });
    await adminRequest(harness, "POST", `/v1/admin/announcements/${String(scheduled.id)}/publish`);

    harness.clock.set("2026-06-01T10:03:00.000Z");
    const withdrawn = await createDraft(harness, makeWriteBody());
    await adminRequest(harness, "POST", `/v1/admin/announcements/${String(withdrawn.id)}/publish`);
    await adminRequest(harness, "POST", `/v1/admin/announcements/${String(withdrawn.id)}/withdraw`);

    harness.clock.set(NOW);

    const listResponse = await adminRequest(harness, "GET", "/v1/admin/announcements?limit=2");
    expect(listResponse.status).toBe(200);
    expect(listResponse.headers.get("cache-control")).toBe("no-store");
    const page1 = await readJson(listResponse);
    expect(Object.keys(page1).sort()).toEqual(["items", "next_cursor"]);
    const page1Items = page1.items as Array<Record<string, unknown>>;
    expect(page1Items).toHaveLength(2);
    expect(page1Items.map((item) => item.id)).toEqual([withdrawn.id, scheduled.id]);
    expect(page1Items[0]?.status).toBe("withdrawn");
    expect(page1Items[1]?.status).toBe("scheduled");
    expect(typeof page1.next_cursor).toBe("string");

    const page2 = await readJson(
      await adminRequest(
        harness,
        "GET",
        `/v1/admin/announcements?limit=2&cursor=${encodeURIComponent(String(page1.next_cursor))}`,
      ),
    );
    const page2Items = page2.items as Array<Record<string, unknown>>;
    expect(page2Items.map((item) => item.id)).toEqual([active.id, draft.id]);
    expect(page2.next_cursor).toBeNull();

    const filter = async (query: string) => {
      const result = await readJson(
        await adminRequest(harness, "GET", `/v1/admin/announcements?${query}`),
      );
      return (result.items as Array<Record<string, unknown>>).map((item) => item.id);
    };

    expect(await filter("status=draft")).toEqual([draft.id]);
    expect(await filter("status=active")).toEqual([active.id]);
    expect(await filter("status=scheduled")).toEqual([scheduled.id]);
    expect(await filter("status=withdrawn")).toEqual([withdrawn.id]);
    expect(await filter("status=expired")).toEqual([]);
    expect(await filter("lang=en")).toEqual([active.id]);
    expect(await filter("lang=zh-CN")).toEqual([withdrawn.id, scheduled.id, draft.id]);
    expect(await filter("version=2.5.0")).toEqual([
      withdrawn.id,
      scheduled.id,
      active.id,
      draft.id,
    ]);
    expect(await filter("version=1.0.0")).toEqual([withdrawn.id, scheduled.id, draft.id]);
  });

  test("single GET returns ETag and 404 for unknown ids", async () => {
    const harness = createHarness();
    const created = await createDraft(harness);
    const id = String(created.id);
    const response = await adminRequest(harness, "GET", `/v1/admin/announcements/${id}`);
    expect(response.status).toBe(200);
    expect(response.headers.get("etag")).toBe('"1"');
    expect(response.headers.get("cache-control")).toBe("no-store");
    expect((await readJson(response)).id).toBe(id);

    const missing = await adminRequest(
      harness,
      "GET",
      "/v1/admin/announcements/00000000-0000-4000-8000-000000000000",
    );
    expect(missing.status).toBe(404);
    expect(errorOf(await readJson(missing)).code).toBe("not_found");

    const tooLong = await adminRequest(
      harness,
      "GET",
      `/v1/admin/announcements/${"a".repeat(101)}`,
    );
    expect(tooLong.status).toBe(400);
    expect(errorOf(await readJson(tooLong)).code).toBe("validation_failed");
  });

  test("rejects malformed admin list query parameters", async () => {
    const harness = createHarness();
    const queries = [
      "status=published",
      "limit=0",
      "limit=101",
      "limit=abc",
      "lang=bad_tag",
      "version=not-semver",
      "cursor=not-a-cursor",
    ];
    for (const query of queries) {
      const response = await adminRequest(harness, "GET", `/v1/admin/announcements?${query}`);
      expect(response.status).toBe(400);
      expect(errorOf(await readJson(response)).code).toBe("validation_failed");
    }
  });

  test("expires announcements without mutating stored status", async () => {
    const harness = createHarness();
    harness.clock.set("2026-06-01T10:00:00.000Z");
    const created = await createDraft(harness, {
      ...makeWriteBody(),
      ends_at: "2026-06-01T10:30:00.000Z",
    });
    const id = String(created.id);
    await adminRequest(harness, "POST", `/v1/admin/announcements/${id}/publish`);
    harness.clock.set("2026-06-01T11:00:00.000Z");
    const listed = await readJson(
      await adminRequest(harness, "GET", "/v1/admin/announcements?status=expired"),
    );
    const items = listed.items as Array<Record<string, unknown>>;
    expect(items.map((item) => item.id)).toEqual([id]);
    expect(items[0]?.status).toBe("expired");
  });
});
