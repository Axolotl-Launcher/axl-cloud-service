// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { AppConfig } from "./config.ts";
import { VOID_ELEMENTS } from "./html.ts";
import {
  isRecord,
  type Block,
  type FetchLike,
  type GlossaryTerm,
  type TranslationRequest,
  type TranslationResult,
  type TranslationUsage,
  type Translator,
} from "./types.ts";

export type {
  Block,
  GlossaryTerm,
  TranslationRequest,
  TranslationResult,
  TranslationUsage,
  Translator,
} from "./types.ts";

export const DEFAULT_MOCK_MODEL = "mock-translator-v1";

export class TranslatorError extends Error {
  readonly code = "translation_error";

  constructor(message: string) {
    super(message);
    this.name = "TranslatorError";
  }
}

/** Deterministic token estimate (4 chars per token, minimum 1). */
export function estimateTokens(text: string): number {
  return Math.max(1, Math.ceil(text.length / 4));
}

/**
 * Builds the versioned system prompt sent to translation providers. Includes
 * the prompt version string and every glossary entry so prompt/glossary
 * changes are observable in the request.
 */
export function buildSystemPrompt(
  promptVersion: string,
  glossary: readonly GlossaryTerm[],
): string {
  const glossaryLines = glossary.map(
    (term) =>
      `- ${term.source} => ${term.target}${term.note !== undefined && term.note !== "" ? ` (${term.note})` : ""}`,
  );
  return [
    `You are a professional Simplified Chinese (zh-CN) translator for official Minecraft news articles. Prompt version: ${promptVersion}.`,
    "",
    "Input is a JSON object with a `blocks` array. Each block has an `id`, a `kind` (`title`, `summary`, or a body kind such as `paragraph`, `heading`, `list`, `quote`, `figure`, `code`, `table`) and `html`.",
    "- `title` and `summary` blocks contain plain text without HTML markup; translate them into plain Simplified Chinese text.",
    "- Body blocks contain HTML. Translate only human-visible prose into natural Simplified Chinese for Minecraft players.",
    "",
    "Rules:",
    '1. Reply with exactly one JSON object, no markdown fences and no commentary: {"blocks":[{"id":"...","html":"..."}]}.',
    "2. Return every input block exactly once with the same `id` and order. Never add, remove, merge or split blocks.",
    "3. In body blocks keep the HTML structure identical: the same tags, the same `href` on links, the same `src` on images, the same multiset and order of links and images, and leave `<pre>` and `<code>` content unchanged. Never translate URLs, HTML attributes, CSS or code.",
    "4. Use the glossary consistently. Replace the English source term with the required zh-CN translation:",
    ...(glossaryLines.length > 0 ? glossaryLines : ["- (no glossary entries)"]),
    "5. Keep brand names such as Minecraft, Mojang, Microsoft, Java, Bedrock, Realms, Xbox and PlayStation as-is, but translate common game terms using the glossary.",
    "6. Do not wrap the JSON in code fences and do not add explanations.",
  ].join("\n");
}

function numberField(record: Record<string, unknown>, key: string): number | undefined {
  const value = record[key];
  if (typeof value === "number" && Number.isFinite(value) && value >= 0) return value;
  return undefined;
}

function parseContentJson(content: string): unknown {
  let trimmed = content.trim();
  const fenceMatch = /^```(?:json)?\s*([\s\S]*?)\s*```$/i.exec(trimmed);
  if (fenceMatch !== null) trimmed = (fenceMatch[1] ?? "").trim();
  try {
    return JSON.parse(trimmed) as unknown;
  } catch {
    throw new TranslatorError("Translator returned malformed JSON content");
  }
}

function extractMessageContent(data: Record<string, unknown>): string {
  const choices = data["choices"];
  if (!Array.isArray(choices) || choices.length === 0) {
    throw new TranslatorError("Translator response is missing choices");
  }
  const first = choices[0];
  if (!isRecord(first)) throw new TranslatorError("Translator response choice is malformed");
  const message = first["message"];
  if (!isRecord(message)) throw new TranslatorError("Translator response is missing message");
  const content = message["content"];
  if (typeof content === "string") return content;
  if (Array.isArray(content)) {
    const parts: string[] = [];
    for (const part of content) {
      if (isRecord(part) && typeof part["text"] === "string") parts.push(part["text"]);
    }
    if (parts.length > 0) return parts.join("");
  }
  throw new TranslatorError("Translator response is missing message content");
}

function parseUsage(
  data: Record<string, unknown>,
  fallbackInput: number,
  fallbackOutput: number,
): TranslationUsage {
  const raw = data["usage"];
  const input = isRecord(raw)
    ? (numberField(raw, "prompt_tokens") ?? numberField(raw, "input_tokens"))
    : undefined;
  const output = isRecord(raw)
    ? (numberField(raw, "completion_tokens") ?? numberField(raw, "output_tokens"))
    : undefined;
  const usage: TranslationUsage = {};
  usage.inputTokens = input ?? fallbackInput;
  usage.outputTokens = output ?? fallbackOutput;
  return usage;
}

export interface OpenAICompatibleTranslatorOptions {
  baseUrl: string;
  model: string;
  apiKey?: string | undefined;
  targetLang?: string | undefined;
  timeoutMs: number;
  fetch: FetchLike;
}

/**
 * Adapter for OpenAI-compatible `/chat/completions` endpoints. Sends the
 * versioned system prompt + glossary as the system message and the JSON block
 * payload as the user message; parses `{"blocks":[{id, html|text}]}` from the
 * assistant content. Non-2xx responses and malformed JSON raise
 * {@link TranslatorError} (mapped to `translation_error`).
 */
export class OpenAICompatibleTranslator implements Translator {
  readonly provider = "openai-compatible";
  readonly baseUrl: string;
  readonly model: string;
  readonly targetLang: string;
  readonly #apiKey: string | undefined;
  readonly #timeoutMs: number;
  readonly #fetch: FetchLike;

  constructor(options: OpenAICompatibleTranslatorOptions) {
    this.baseUrl = options.baseUrl.replace(/\/+$/g, "");
    this.model = options.model;
    this.targetLang = options.targetLang ?? "zh-CN";
    this.#apiKey = options.apiKey;
    this.#timeoutMs = options.timeoutMs;
    this.#fetch = options.fetch;
  }

  async translate(request: TranslationRequest): Promise<TranslationResult> {
    const systemPrompt = buildSystemPrompt(request.promptVersion, request.glossary);
    const userContent = JSON.stringify({
      target_lang: this.targetLang,
      prompt_version: request.promptVersion,
      blocks: request.blocks.map((block) => ({
        id: block.id,
        kind: block.kind,
        html: block.html,
      })),
    });
    const headers: Record<string, string> = {
      "Content-Type": "application/json",
      Accept: "application/json",
    };
    if (this.#apiKey !== undefined && this.#apiKey.trim() !== "") {
      headers["Authorization"] = `Bearer ${this.#apiKey}`;
    }
    const payload = {
      model: this.model,
      temperature: 0.2,
      messages: [
        { role: "system", content: systemPrompt },
        { role: "user", content: userContent },
      ],
      response_format: { type: "json_object" },
    };
    let response: Response;
    try {
      response = await this.#fetch(`${this.baseUrl}/chat/completions`, {
        method: "POST",
        headers,
        body: JSON.stringify(payload),
        signal: AbortSignal.timeout(this.#timeoutMs),
      });
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      throw new TranslatorError(`Translator request failed: ${message}`);
    }
    let rawBody: string;
    try {
      rawBody = await response.text();
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      throw new TranslatorError(`Failed reading translator response: ${message}`);
    }
    if (!response.ok) {
      const snippet = rawBody.replace(/\s+/g, " ").slice(0, 160);
      throw new TranslatorError(
        `Translator responded with HTTP ${response.status}${snippet !== "" ? `: ${snippet}` : ""}`,
      );
    }
    let data: unknown;
    try {
      data = JSON.parse(rawBody);
    } catch {
      throw new TranslatorError("Translator returned malformed JSON response");
    }
    if (!isRecord(data)) throw new TranslatorError("Translator response is not a JSON object");
    const content = extractMessageContent(data);
    const parsed = parseContentJson(content);
    if (!isRecord(parsed) || !Array.isArray(parsed["blocks"])) {
      throw new TranslatorError("Translator content is missing blocks array");
    }
    const kindById = new Map<string, Block["kind"]>();
    for (const block of request.blocks) kindById.set(block.id, block.kind);
    const blocks: Block[] = [];
    for (const item of parsed["blocks"]) {
      if (!isRecord(item) || typeof item["id"] !== "string") {
        throw new TranslatorError("Translator block is missing string id");
      }
      const id = item["id"];
      const html = typeof item["html"] === "string" ? item["html"] : undefined;
      const text = typeof item["text"] === "string" ? item["text"] : undefined;
      const value = html ?? text;
      if (value === undefined) {
        throw new TranslatorError(`Translator block ${id} is missing html/text`);
      }
      blocks.push({ id, kind: kindById.get(id) ?? "other", html: value });
    }
    const modelValue = data["model"];
    const model =
      typeof modelValue === "string" && modelValue.trim() !== "" ? modelValue : this.model;
    const usage = parseUsage(
      data,
      estimateTokens(systemPrompt + userContent),
      estimateTokens(content),
    );
    return { blocks, usage, model };
  }
}

function mockTranslatePlainText(text: string): string {
  if (text === "") return "";
  const replaced = text.replace(/[A-Za-z]+/g, (word) => "译".repeat(word.length));
  return replaced === text ? text : `[zh] ${replaced}`;
}

function mockTranslateBodyHtml(html: string): string {
  let out = "";
  let preserveDepth = 0;
  let changed = false;
  let i = 0;
  while (i < html.length) {
    const char = html[i] ?? "";
    if (char === "<") {
      const end = html.indexOf(">", i);
      const tagText = end === -1 ? html.slice(i) : html.slice(i, end + 1);
      const match = /^<(\/?)([a-zA-Z][a-zA-Z0-9:-]*)/.exec(tagText);
      if (match !== null) {
        const closing = match[1] === "/";
        const name = (match[2] ?? "").toLowerCase();
        const isVoid = VOID_ELEMENTS.has(name) || tagText.endsWith("/>");
        if (name === "pre" || name === "code") {
          if (closing) preserveDepth = Math.max(0, preserveDepth - 1);
          else if (!isVoid) preserveDepth += 1;
        }
      }
      out += tagText;
      i = end === -1 ? html.length : end + 1;
      continue;
    }
    if (char === "&") {
      const match = /^&(?:#x?[0-9a-fA-F]+|[a-zA-Z][a-zA-Z0-9]*);/.exec(html.slice(i));
      if (match !== null) {
        out += match[0];
        i += match[0].length;
        continue;
      }
    }
    let next = html.length;
    const nextLt = html.indexOf("<", i);
    const nextAmp = html.indexOf("&", i);
    if (nextLt !== -1) next = Math.min(next, nextLt);
    if (nextAmp !== -1) next = Math.min(next, nextAmp);
    if (next === i) {
      out += html[i] ?? "";
      i += 1;
      continue;
    }
    const text = html.slice(i, next);
    if (preserveDepth > 0) {
      out += text;
    } else {
      const replaced = text.replace(/[A-Za-z]+/g, (word) => "译".repeat(word.length));
      if (replaced !== text) changed = true;
      out += replaced;
    }
    i = next;
  }
  return changed ? `[zh] ${out}` : html;
}

function mockTranslateBlock(block: Block): Block {
  if (block.kind === "title" || block.kind === "summary") {
    return { id: block.id, kind: block.kind, html: mockTranslatePlainText(block.html) };
  }
  if (block.kind === "code") {
    return { id: block.id, kind: block.kind, html: block.html };
  }
  return { id: block.id, kind: block.kind, html: mockTranslateBodyHtml(block.html) };
}

/**
 * Deterministic offline translator for development and tests. Prefixes
 * translated blocks with `[zh] ` and replaces ASCII letter runs in visible
 * text with `译` repeated to the same length, leaving tags, URLs, entities and
 * `<pre>`/`<code>` content untouched.
 */
export class MockTranslator implements Translator {
  readonly provider = "mock";
  readonly model: string;

  constructor(model = DEFAULT_MOCK_MODEL) {
    this.model = model;
  }

  translate(request: TranslationRequest): Promise<TranslationResult> {
    const blocks = request.blocks.map(mockTranslateBlock);
    const inputChars =
      JSON.stringify(request.blocks).length + JSON.stringify(request.glossary).length;
    const usage: TranslationUsage = {
      inputTokens: estimateTokens("x".repeat(inputChars)),
      outputTokens: estimateTokens(JSON.stringify(blocks)),
    };
    return Promise.resolve({ blocks, usage, model: this.model });
  }
}

export function createTranslator(config: AppConfig, deps: { fetch: FetchLike }): Translator {
  if (config.translator === "mock") return new MockTranslator();
  if (config.translatorBaseUrl === undefined || config.translatorModel === undefined) {
    throw new Error(
      "Translator configuration is incomplete: NEWS_TRANSLATOR_BASE_URL and NEWS_TRANSLATOR_MODEL are required for openai-compatible",
    );
  }
  return new OpenAICompatibleTranslator({
    baseUrl: config.translatorBaseUrl,
    model: config.translatorModel,
    apiKey: config.translatorApiKey,
    targetLang: config.targetLang,
    timeoutMs: config.upstreamTimeoutMs,
    fetch: deps.fetch,
  });
}
