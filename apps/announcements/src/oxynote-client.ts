// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

export class OxynoteMcpError extends Error {
  readonly code: string;
  readonly status: number | undefined;

  constructor(code: string, message: string, status?: number) {
    super(message);
    this.name = "OxynoteMcpError";
    this.code = code;
    this.status = status;
  }
}

export interface OxynoteBranch {
  id: string;
  name?: string | undefined;
  protected?: boolean | undefined;
  default?: boolean | undefined;
}

export interface OxynoteDocumentSummary {
  id: string;
  name: string;
  branches: OxynoteBranch[];
}

export interface OxynoteTag {
  id?: string | undefined;
  name: string;
  color?: string | undefined;
}

export interface OxynoteDocument {
  document_id: string;
  name: string;
  branches: OxynoteBranch[];
  tags: OxynoteTag[];
  content: string;
  updated_at?: string | undefined;
  parent_id?: string | undefined;
  role?: string | undefined;
}

export interface OxynoteMcpClient {
  listDocuments(): Promise<OxynoteDocumentSummary[]>;
  getDocument(documentId: string, branchId: string): Promise<OxynoteDocument>;
}

export type OxynoteFetchLike = (
  input: string | URL | Request,
  init?: RequestInit,
) => Promise<Response>;

export interface OxynoteClientOptions {
  url: string;
  token: string;
  timeoutMs?: number;
  fetch?: OxynoteFetchLike;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function protocolError(message: string): OxynoteMcpError {
  return new OxynoteMcpError("mcp_protocol_error", message);
}

/**
 * Extracts SSE `data:` payloads. Multiple `data:` lines in one event are
 * joined with newlines per the SSE specification.
 */
export function parseSseEvents(text: string): string[] {
  const normalized = text.replace(/\r\n?/g, "\n");
  const events = normalized.split(/\n\n+/);
  const payloads: string[] = [];
  for (const block of events) {
    const dataLines: string[] = [];
    for (const line of block.split("\n")) {
      if (!line.startsWith("data:")) continue;
      const raw = line.slice(5);
      dataLines.push(raw.startsWith(" ") ? raw.slice(1) : raw);
    }
    if (dataLines.length > 0) payloads.push(dataLines.join("\n"));
  }
  return payloads;
}

function tryParseJson(text: string): unknown {
  try {
    return JSON.parse(text) as unknown;
  } catch {
    return undefined;
  }
}

export interface JsonRpcMessage {
  id: number;
  result?: unknown;
  error?: { code?: unknown; message?: unknown };
}

/** Extracts the JSON-RPC response matching `requestId` from SSE or plain JSON. */
export function extractJsonRpcMessage(
  rawBody: string,
  contentType: string | null,
  requestId: number,
): JsonRpcMessage {
  const candidates: unknown[] = [];
  const addText = (text: string): void => {
    const trimmed = text.trim();
    if (trimmed === "") return;
    const parsed = tryParseJson(trimmed);
    if (parsed !== undefined) candidates.push(parsed);
  };

  const isSse = contentType !== null && contentType.toLowerCase().includes("text/event-stream");
  if (isSse || /(^|\n)data:/.test(rawBody)) {
    for (const payload of parseSseEvents(rawBody)) {
      const parsed = tryParseJson(payload);
      if (parsed !== undefined) {
        candidates.push(parsed);
        continue;
      }
      for (const line of payload.split("\n")) addText(line);
    }
    for (const line of rawBody.replace(/\r\n?/g, "\n").split("\n")) {
      if (line.startsWith("data:")) addText(line.slice(5));
    }
  }
  addText(rawBody);

  for (const candidate of candidates) {
    if (!isRecord(candidate)) continue;
    if (candidate.id !== requestId) continue;
    if (typeof candidate.result === "undefined" && typeof candidate.error === "undefined") continue;
    const message: JsonRpcMessage = { id: requestId };
    if ("result" in candidate) message.result = candidate.result;
    if ("error" in candidate) {
      const error = candidate.error;
      if (isRecord(error)) {
        message.error = { code: error.code, message: error.message };
      } else {
        message.error = { message: error };
      }
    }
    return message;
  }
  throw protocolError(`Oxynote MCP response did not contain a JSON-RPC object for id ${requestId}`);
}

function parseBranch(raw: unknown): OxynoteBranch {
  if (!isRecord(raw) || typeof raw.id !== "string" || raw.id === "") {
    throw protocolError("Oxynote branch entry is missing a string id");
  }
  const branch: OxynoteBranch = { id: raw.id };
  if (typeof raw.name === "string") branch.name = raw.name;
  if (typeof raw.protected === "boolean") branch.protected = raw.protected;
  if (typeof raw.default === "boolean") branch.default = raw.default;
  return branch;
}

function parseBranches(raw: unknown): OxynoteBranch[] {
  if (raw === undefined) return [];
  if (!Array.isArray(raw)) throw protocolError("Oxynote branches must be an array");
  return raw.map(parseBranch);
}

function flattenDocumentSummaries(rawDocuments: unknown, output: OxynoteDocumentSummary[]): void {
  if (!Array.isArray(rawDocuments)) {
    throw protocolError("Oxynote list_documents result must contain a documents array");
  }
  for (const raw of rawDocuments) {
    if (!isRecord(raw)) throw protocolError("Oxynote document entry must be an object");
    if (typeof raw.id !== "string" || raw.id === "") {
      throw protocolError("Oxynote document entry is missing a string id");
    }
    if (typeof raw.name !== "string") {
      throw protocolError("Oxynote document entry is missing a string name");
    }
    output.push({
      id: raw.id,
      name: raw.name,
      branches: parseBranches(raw.branches),
    });
    if (raw.children !== undefined) {
      flattenDocumentSummaries(raw.children, output);
    }
  }
}

function parseTags(raw: unknown): OxynoteTag[] {
  if (raw === undefined) return [];
  if (!Array.isArray(raw)) throw protocolError("Oxynote tags must be an array");
  const tags: OxynoteTag[] = [];
  for (const item of raw) {
    if (!isRecord(item) || typeof item.name !== "string") {
      throw protocolError("Oxynote tag entry is missing a string name");
    }
    const tag: OxynoteTag = { name: item.name };
    if (typeof item.id === "string") tag.id = item.id;
    if (typeof item.color === "string") tag.color = item.color;
    tags.push(tag);
  }
  return tags;
}

/**
 * Minimal Oxynote MCP client using JSON-RPC `tools/call` over streamable HTTP
 * (SSE or JSON responses). The bearer token is only sent in the Authorization
 * header and never included in error messages.
 */
export class OxynoteClient implements OxynoteMcpClient {
  private readonly url: string;
  private readonly token: string;
  private readonly timeoutMs: number;
  private readonly fetchImpl: OxynoteFetchLike;
  private nextRequestId = 1;

  constructor(options: OxynoteClientOptions) {
    this.url = options.url;
    this.token = options.token;
    this.timeoutMs = options.timeoutMs ?? 20_000;
    this.fetchImpl = options.fetch ?? ((input, init) => globalThis.fetch(input, init));
  }

  private async callTool(name: string, args: Record<string, unknown>): Promise<unknown> {
    const requestId = this.nextRequestId;
    this.nextRequestId += 1;
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), this.timeoutMs);
    let response: Response;
    let bodyText: string;
    try {
      try {
        response = await this.fetchImpl(this.url, {
          method: "POST",
          headers: {
            Authorization: `Bearer ${this.token}`,
            "Content-Type": "application/json",
            Accept: "application/json, text/event-stream",
          },
          body: JSON.stringify({
            jsonrpc: "2.0",
            id: requestId,
            method: "tools/call",
            params: { name, arguments: args },
          }),
          signal: controller.signal,
        });
      } catch (error) {
        if (controller.signal.aborted) {
          throw new OxynoteMcpError(
            "mcp_timeout",
            `Oxynote MCP request timed out after ${this.timeoutMs} ms`,
          );
        }
        const message = error instanceof Error ? error.message : String(error);
        throw new OxynoteMcpError("mcp_network_error", `Oxynote MCP request failed: ${message}`);
      }
      if (!response.ok) {
        const statusText = response.statusText === "" ? "" : ` ${response.statusText}`;
        throw new OxynoteMcpError(
          "mcp_http_error",
          `Oxynote MCP request failed with HTTP ${response.status}${statusText}`,
          response.status,
        );
      }
      try {
        bodyText = await response.text();
      } catch (error) {
        if (controller.signal.aborted) {
          throw new OxynoteMcpError(
            "mcp_timeout",
            `Oxynote MCP request timed out after ${this.timeoutMs} ms`,
          );
        }
        const message = error instanceof Error ? error.message : String(error);
        throw new OxynoteMcpError("mcp_network_error", `Oxynote MCP response failed: ${message}`);
      }
    } finally {
      clearTimeout(timer);
    }

    const message = extractJsonRpcMessage(
      bodyText,
      response.headers.get("content-type"),
      requestId,
    );
    if (message.error !== undefined) {
      const rawMessage = message.error.message;
      const rawCode = message.error.code;
      const detail =
        typeof rawMessage === "string" && rawMessage !== "" ? rawMessage : "unknown JSON-RPC error";
      const codePart =
        typeof rawCode === "number" || typeof rawCode === "string" ? ` (code ${rawCode})` : "";
      throw new OxynoteMcpError("mcp_rpc_error", `Oxynote MCP error: ${detail}${codePart}`);
    }

    const result = message.result;
    if (!isRecord(result)) throw protocolError("Oxynote MCP tool result must be an object");
    const content = result.content;
    const firstContent = Array.isArray(content) ? content[0] : undefined;
    const text =
      isRecord(firstContent) &&
      firstContent.type === "text" &&
      typeof firstContent.text === "string"
        ? firstContent.text
        : undefined;
    if (result.isError === true) {
      throw new OxynoteMcpError(
        "mcp_tool_error",
        `Oxynote MCP tool ${name} failed: ${text ?? "tool error"}`,
      );
    }
    if (text === undefined) {
      throw protocolError(`Oxynote MCP tool ${name} result is missing content[0].text`);
    }
    const parsed = tryParseJson(text);
    if (parsed === undefined) {
      throw protocolError(`Oxynote MCP tool ${name} result is not valid JSON`);
    }
    return parsed;
  }

  async listDocuments(): Promise<OxynoteDocumentSummary[]> {
    const result = await this.callTool("list_documents", {});
    if (!isRecord(result)) throw protocolError("Oxynote list_documents result must be an object");
    const output: OxynoteDocumentSummary[] = [];
    flattenDocumentSummaries(result.documents, output);
    return output;
  }

  async getDocument(documentId: string, branchId: string): Promise<OxynoteDocument> {
    const result = await this.callTool("get_document", {
      document_id: documentId,
      branch_id: branchId,
    });
    if (!isRecord(result)) throw protocolError("Oxynote get_document result must be an object");
    if (typeof result.name !== "string") {
      throw protocolError("Oxynote get_document result is missing a string name");
    }
    if (typeof result.content !== "string") {
      throw protocolError("Oxynote get_document result is missing string content");
    }
    const document: OxynoteDocument = {
      document_id: typeof result.document_id === "string" ? result.document_id : documentId,
      name: result.name,
      branches: parseBranches(result.branches),
      tags: parseTags(result.tags),
      content: result.content,
    };
    if (typeof result.updated_at === "string") document.updated_at = result.updated_at;
    if (typeof result.parent_id === "string") document.parent_id = result.parent_id;
    if (typeof result.role === "string") document.role = result.role;
    return document;
  }
}
