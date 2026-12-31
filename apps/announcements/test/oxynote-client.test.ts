// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { describe, expect, test } from "bun:test";
import {
  OxynoteClient,
  OxynoteMcpError,
  extractJsonRpcMessage,
  parseSseEvents,
  type OxynoteFetchLike,
} from "../src/oxynote-client.ts";

interface CapturedRequest {
  url: string;
  init: RequestInit | undefined;
}

function sseResponse(payloads: unknown[], status = 200): Response {
  const body = payloads
    .map((payload) => `event: message\ndata: ${JSON.stringify(payload)}\n\n`)
    .join("");
  return new Response(body, {
    status,
    headers: { "content-type": "text/event-stream" },
  });
}

function toolResult(id: number, text: string): unknown {
  return {
    jsonrpc: "2.0",
    id,
    result: { content: [{ type: "text", text }] },
  };
}

describe("Oxynote MCP client", () => {
  test("parses SSE events including multiple data lines", () => {
    const sse =
      'event: message\ndata: {"jsonrpc":"2.0",\ndata: "id":1,"result":{"ok":true}}\n\n' +
      "event: ping\ndata: ignored\n\n";
    expect(parseSseEvents(sse)).toEqual([
      '{"jsonrpc":"2.0",\n"id":1,"result":{"ok":true}}',
      "ignored",
    ]);
    const message = extractJsonRpcMessage(sse, "text/event-stream", 1);
    expect(message.result).toEqual({ ok: true });
  });

  test("selects the JSON-RPC response with matching id among multiple events", () => {
    const sse =
      'event: message\ndata: {"jsonrpc":"2.0","id":99,"result":{"content":[]}}\n\n' +
      'event: message\ndata: {"jsonrpc":"2.0","id":2,"result":{"content":[]}}\n\n';
    const message = extractJsonRpcMessage(sse, "text/event-stream; charset=utf-8", 2);
    expect(message.id).toBe(2);
    expect(message.error).toBeUndefined();
    expect(() => extractJsonRpcMessage(sse, "text/event-stream", 3)).toThrow("id 3");
  });

  test("accepts plain JSON responses", () => {
    const body = JSON.stringify({ jsonrpc: "2.0", id: 1, result: { content: [] } });
    expect(extractJsonRpcMessage(body, "application/json", 1).result).toEqual({ content: [] });
  });

  test("listDocuments sends tools/call and flattens children recursively", async () => {
    const calls: CapturedRequest[] = [];
    const fetchImpl: OxynoteFetchLike = async (input, init) => {
      calls.push({ url: String(input), init });
      const payload = {
        documents: [
          {
            id: "doc-1",
            name: "Root",
            role: "editor",
            branches: [{ id: "branch-1", name: "main", protected: true, default: true }],
            children: [
              {
                id: "doc-2",
                name: "Child",
                branches: [{ id: "branch-2", default: true }],
                children: [
                  {
                    id: "doc-3",
                    name: "Grandchild",
                    branches: [{ id: "branch-3", default: false }],
                    children: [],
                  },
                ],
              },
            ],
          },
        ],
      };
      return sseResponse([toolResult(1, JSON.stringify(payload))]);
    };
    const client = new OxynoteClient({
      url: "http://oxynote:8080/core/api/mcp",
      token: "token-123",
      fetch: fetchImpl,
    });
    const docs = await client.listDocuments();
    expect(docs).toEqual([
      {
        id: "doc-1",
        name: "Root",
        branches: [{ id: "branch-1", name: "main", protected: true, default: true }],
      },
      { id: "doc-2", name: "Child", branches: [{ id: "branch-2", default: true }] },
      { id: "doc-3", name: "Grandchild", branches: [{ id: "branch-3", default: false }] },
    ]);

    expect(calls).toHaveLength(1);
    const call = calls[0]!;
    expect(call.url).toBe("http://oxynote:8080/core/api/mcp");
    expect(call.init?.method).toBe("POST");
    const headers = call.init?.headers as Record<string, string>;
    expect(headers.Authorization).toBe("Bearer token-123");
    expect(headers["Content-Type"]).toBe("application/json");
    expect(headers.Accept).toBe("application/json, text/event-stream");
    expect(JSON.parse(String(call.init?.body))).toEqual({
      jsonrpc: "2.0",
      id: 1,
      method: "tools/call",
      params: { name: "list_documents", arguments: {} },
    });
  });

  test("getDocument sends document_id and branch_id and parses the document", async () => {
    const calls: CapturedRequest[] = [];
    const fetchImpl: OxynoteFetchLike = async (input, init) => {
      calls.push({ url: String(input), init });
      const payload = {
        document_id: "doc-1",
        name: "Announcement",
        updated_at: "2026-06-01T00:00:00.000Z",
        role: "editor",
        branches: [{ id: "branch-1", name: "main", protected: false, default: true }],
        tags: [{ id: "tag-1", name: "axl-announcement", color: "blue" }],
        content: "<p>Body</p>",
      };
      return sseResponse([toolResult(1, JSON.stringify(payload))]);
    };
    const client = new OxynoteClient({
      url: "http://oxynote/core/api/mcp",
      token: "token",
      fetch: fetchImpl,
    });
    const document = await client.getDocument("doc-1", "branch-1");
    expect(document).toEqual({
      document_id: "doc-1",
      name: "Announcement",
      updated_at: "2026-06-01T00:00:00.000Z",
      role: "editor",
      branches: [{ id: "branch-1", name: "main", protected: false, default: true }],
      tags: [{ id: "tag-1", name: "axl-announcement", color: "blue" }],
      content: "<p>Body</p>",
    });
    expect(JSON.parse(String(calls[0]?.init?.body))).toEqual({
      jsonrpc: "2.0",
      id: 1,
      method: "tools/call",
      params: {
        name: "get_document",
        arguments: { document_id: "doc-1", branch_id: "branch-1" },
      },
    });
  });

  test("handles non-2xx responses with clear status errors without leaking the token", async () => {
    for (const status of [401, 403, 503]) {
      const client = new OxynoteClient({
        url: "http://oxynote/core/api/mcp",
        token: "super-secret-token",
        fetch: async () => new Response("nope", { status }),
      });
      try {
        await client.listDocuments();
        throw new Error("expected error");
      } catch (error) {
        expect(error).toBeInstanceOf(OxynoteMcpError);
        const mcpError = error as OxynoteMcpError;
        expect(mcpError.code).toBe("mcp_http_error");
        expect(mcpError.status).toBe(status);
        expect(mcpError.message).toContain(String(status));
        expect(mcpError.message).not.toContain("super-secret-token");
      }
    }
  });

  test("throws JSON-RPC errors and MCP tool errors", async () => {
    const rpcClient = new OxynoteClient({
      url: "http://oxynote/core/api/mcp",
      token: "token",
      fetch: async () =>
        sseResponse([
          {
            jsonrpc: "2.0",
            id: 1,
            error: { code: -32601, message: "Method not found" },
          },
        ]),
    });
    await expect(rpcClient.listDocuments()).rejects.toMatchObject({
      code: "mcp_rpc_error",
      message: expect.stringContaining("Method not found"),
    });

    const toolErrorClient = new OxynoteClient({
      url: "http://oxynote/core/api/mcp",
      token: "token",
      fetch: async () =>
        sseResponse([
          {
            jsonrpc: "2.0",
            id: 1,
            result: { isError: true, content: [{ type: "text", text: "permission denied" }] },
          },
        ]),
    });
    await expect(toolErrorClient.listDocuments()).rejects.toMatchObject({
      code: "mcp_tool_error",
      message: expect.stringContaining("permission denied"),
    });
  });

  test("rejects malformed tool payloads", async () => {
    for (const payload of [
      { jsonrpc: "2.0", id: 1, result: { content: [] } },
      {
        jsonrpc: "2.0",
        id: 1,
        result: { content: [{ type: "text", text: "not json" }] },
      },
      toolResult(1, JSON.stringify({ documents: "not-an-array" })),
      toolResult(1, JSON.stringify({ documents: [{ id: "missing-name", branches: [] }] })),
    ]) {
      const client = new OxynoteClient({
        url: "http://oxynote/core/api/mcp",
        token: "token",
        fetch: async () => sseResponse([payload]),
      });
      await expect(client.listDocuments()).rejects.toMatchObject({
        code: "mcp_protocol_error",
      });
    }

    const invalidDocument = new OxynoteClient({
      url: "http://oxynote/core/api/mcp",
      token: "token",
      fetch: async () => sseResponse([toolResult(1, JSON.stringify({ name: "No content" }))]),
    });
    await expect(invalidDocument.getDocument("doc", "branch")).rejects.toMatchObject({
      code: "mcp_protocol_error",
      message: expect.stringContaining("content"),
    });
  });

  test("times out slow requests", async () => {
    const client = new OxynoteClient({
      url: "http://oxynote/core/api/mcp",
      token: "token",
      timeoutMs: 15,
      fetch: async (_input, init) =>
        new Promise<Response>((_resolve, reject) => {
          init?.signal?.addEventListener("abort", () => reject(new Error("aborted")));
        }),
    });
    await expect(client.listDocuments()).rejects.toMatchObject({
      code: "mcp_timeout",
    });
  });
});
