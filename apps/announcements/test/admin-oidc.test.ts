// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  OidcVerificationError,
  type OidcIdentity,
  type OidcVerifier,
} from "@axl-cloud/service-kit";
import {
  ADMIN_TOKEN,
  createHarness,
  makeWriteBody,
  readJson,
  sendRequest,
  type Harness,
} from "./helpers.ts";

function errorOf(body: Record<string, unknown>): Record<string, unknown> {
  return body.error as Record<string, unknown>;
}

const IDENTITIES: Record<string, OidcIdentity> = {
  "announcement-token": {
    subject: "user-1",
    email: "alice@example.com",
    name: "Alice",
    roles: ["announcement"],
  },
  "admin-token": {
    subject: "root",
    email: "root@example.com",
    roles: ["admin"],
  },
  "viewer-token": {
    subject: "viewer",
    email: "viewer@example.com",
    roles: ["viewer"],
  },
  "subject-token": {
    subject: "service-account",
    roles: ["announcement"],
  },
};

function fakeVerifier(identities: Record<string, OidcIdentity> = IDENTITIES): OidcVerifier {
  return {
    async verify(token: string): Promise<OidcIdentity> {
      const identity = identities[token];
      if (identity === undefined) {
        throw new OidcVerificationError("invalid_token", "Invalid OIDC token");
      }
      return identity;
    },
  };
}

function oidcHarness(): Harness {
  return createHarness({ adminToken: "", oidc: fakeVerifier() });
}

async function oidcRequest(
  harness: Harness,
  method: string,
  path: string,
  token: string,
  body?: unknown,
  extraHeaders: Record<string, string> = {},
): Promise<Response> {
  const headers: Record<string, string> = {
    Authorization: `Bearer ${token}`,
    ...extraHeaders,
  };
  const init: RequestInit = { method, headers };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(body);
  }
  return sendRequest(harness.app, path, init);
}

describe("admin OIDC authorization", () => {
  test("allows OIDC tokens with the announcement role to list and create", async () => {
    const harness = oidcHarness();

    const list = await oidcRequest(harness, "GET", "/v1/admin/announcements", "announcement-token");
    expect(list.status).toBe(200);
    expect(await readJson(list)).toEqual({ items: [], next_cursor: null });

    const create = await oidcRequest(
      harness,
      "POST",
      "/v1/admin/announcements",
      "announcement-token",
      { ...makeWriteBody(), operator: "body-spoof" },
      { "X-Axl-Operator": "header-spoof" },
    );
    expect(create.status).toBe(201);
    expect(create.headers.get("cache-control")).toBe("no-store");
    const created = await readJson(create);
    const id = String(created.id);

    const audit = await harness.repo.listAudit(id);
    expect(audit).toHaveLength(1);
    expect(audit[0]).toMatchObject({
      action: "create",
      actor: "alice@example.com",
      announcement_id: id,
    });

    const fetched = await oidcRequest(
      harness,
      "GET",
      `/v1/admin/announcements/${id}`,
      "announcement-token",
    );
    expect(fetched.status).toBe(200);
  });

  test("uses the OIDC actor for publish, update and delete while ignoring X-Axl-Operator", async () => {
    const harness = oidcHarness();
    const created = await readJson(
      await oidcRequest(
        harness,
        "POST",
        "/v1/admin/announcements",
        "announcement-token",
        makeWriteBody(),
      ),
    );
    const id = String(created.id);

    const updated = await oidcRequest(
      harness,
      "PATCH",
      `/v1/admin/announcements/${id}`,
      "announcement-token",
      makeWriteBody(),
      { "If-Match": '"1"', "X-Axl-Operator": "header-spoof" },
    );
    expect(updated.status).toBe(200);

    const published = await oidcRequest(
      harness,
      "POST",
      `/v1/admin/announcements/${id}/publish`,
      "announcement-token",
      undefined,
      { "X-Axl-Operator": "publisher-spoof" },
    );
    expect(published.status).toBe(200);

    const withdrawn = await oidcRequest(
      harness,
      "POST",
      `/v1/admin/announcements/${id}/withdraw`,
      "announcement-token",
      undefined,
      { "X-Axl-Operator": "withdrawer-spoof" },
    );
    expect(withdrawn.status).toBe(200);

    const audit = await harness.repo.listAudit(id);
    expect(audit.map((entry) => entry.action)).toEqual(["create", "update", "publish", "withdraw"]);
    expect(audit.map((entry) => entry.actor)).toEqual([
      "alice@example.com",
      "alice@example.com",
      "alice@example.com",
      "alice@example.com",
    ]);

    const draft = await readJson(
      await oidcRequest(
        harness,
        "POST",
        "/v1/admin/announcements",
        "announcement-token",
        makeWriteBody(),
      ),
    );
    const draftId = String(draft.id);
    const deleted = await oidcRequest(
      harness,
      "DELETE",
      `/v1/admin/announcements/${draftId}`,
      "announcement-token",
      undefined,
      { "If-Match": '"1"', "X-Axl-Operator": "remover-spoof" },
    );
    expect(deleted.status).toBe(204);
    const deleteAudit = await harness.repo.listAudit(draftId);
    expect(deleteAudit.at(-1)).toMatchObject({
      action: "delete",
      actor: "alice@example.com",
    });
  });

  test("uses the OIDC subject as actor when the identity has no email", async () => {
    const harness = oidcHarness();
    const create = await oidcRequest(
      harness,
      "POST",
      "/v1/admin/announcements",
      "subject-token",
      makeWriteBody(),
    );
    expect(create.status).toBe(201);
    const created = await readJson(create);
    const audit = await harness.repo.listAudit(String(created.id));
    expect(audit[0]?.actor).toBe("service-account");
  });

  test("allows the admin role for any announcement route", async () => {
    const harness = oidcHarness();
    const list = await oidcRequest(harness, "GET", "/v1/admin/announcements", "admin-token");
    expect(list.status).toBe(200);

    const create = await oidcRequest(
      harness,
      "POST",
      "/v1/admin/announcements",
      "admin-token",
      makeWriteBody(),
    );
    expect(create.status).toBe(201);
    const created = await readJson(create);
    const audit = await harness.repo.listAudit(String(created.id));
    expect(audit[0]?.actor).toBe("root@example.com");
  });

  test("returns 403 forbidden when the OIDC token lacks the announcement role", async () => {
    const harness = oidcHarness();

    const list = await oidcRequest(harness, "GET", "/v1/admin/announcements", "viewer-token");
    expect(list.status).toBe(403);
    expect(errorOf(await readJson(list)).code).toBe("forbidden");

    const create = await oidcRequest(
      harness,
      "POST",
      "/v1/admin/announcements",
      "viewer-token",
      makeWriteBody(),
    );
    expect(create.status).toBe(403);
    expect(errorOf(await readJson(create)).code).toBe("forbidden");
  });

  test("returns 401 for invalid or missing OIDC tokens", async () => {
    const harness = oidcHarness();

    const invalid = await oidcRequest(harness, "GET", "/v1/admin/announcements", "bogus-token");
    expect(invalid.status).toBe(401);
    expect(invalid.headers.get("www-authenticate")).toBe("Bearer");
    expect(errorOf(await readJson(invalid)).code).toBe("unauthorized");

    const missing = await sendRequest(harness.app, "/v1/admin/announcements");
    expect(missing.status).toBe(401);
    expect(errorOf(await readJson(missing)).code).toBe("unauthorized");
  });

  test("keeps the static ADMIN_TOKEN fallback working alongside OIDC", async () => {
    const harness = createHarness({ oidc: fakeVerifier() });

    const list = await sendRequest(harness.app, "/v1/admin/announcements", {
      headers: { Authorization: `Bearer ${ADMIN_TOKEN}` },
    });
    expect(list.status).toBe(200);

    const created = await sendRequest(harness.app, "/v1/admin/announcements", {
      method: "POST",
      headers: {
        Authorization: `Bearer ${ADMIN_TOKEN}`,
        "Content-Type": "application/json",
        "X-Axl-Operator": "legacy-operator",
      },
      body: JSON.stringify(makeWriteBody()),
    });
    expect(created.status).toBe(201);
    const createdBody = await readJson(created);
    const audit = await harness.repo.listAudit(String(createdBody.id));
    expect(audit[0]?.actor).toBe("legacy-operator");

    const defaultActor = await sendRequest(harness.app, "/v1/admin/announcements", {
      method: "POST",
      headers: {
        Authorization: `Bearer ${ADMIN_TOKEN}`,
        "Content-Type": "application/json",
      },
      body: JSON.stringify(makeWriteBody()),
    });
    expect(defaultActor.status).toBe(201);
    const defaultBody = await readJson(defaultActor);
    expect((await harness.repo.listAudit(String(defaultBody.id)))[0]?.actor).toBe("admin");

    const oidcList = await oidcRequest(
      harness,
      "GET",
      "/v1/admin/announcements",
      "announcement-token",
    );
    expect(oidcList.status).toBe(200);
  });

  test("returns 503 auth_unconfigured when neither token nor OIDC is configured", async () => {
    const harness = createHarness({ adminToken: "" });
    const response = await sendRequest(harness.app, "/v1/admin/announcements");
    expect(response.status).toBe(503);
    expect(errorOf(await readJson(response)).code).toBe("auth_unconfigured");
  });
});
