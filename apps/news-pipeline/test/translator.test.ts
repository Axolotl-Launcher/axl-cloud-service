// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { loadConfig } from "../src/config.ts";
import { loadGlossary } from "../src/glossary.ts";
import {
  buildSystemPrompt,
  createTranslator,
  MockTranslator,
  OpenAICompatibleTranslator,
  TranslatorError,
} from "../src/translator.ts";
import type { Block, GlossaryTerm, TranslationRequest } from "../src/types.ts";

const GLOSSARY: GlossaryTerm[] = loadGlossary().terms;
const SAMPLE_BLOCKS: Block[] = [
  { id: "title", kind: "title", html: "Minecraft Live returns" },
  { id: "summary", kind: "summary", html: "News about Creepers and the Nether." },
  {
    id: "b0",
    kind: "paragraph",
    html: '<p>Creepers &amp; <a href="https://www.minecraft.net/en-us/article/next">Endermen</a> in the <strong>Nether</strong>.</p>',
  },
  { id: "b1", kind: "code", html: "<pre><code>give @s diamond 64</code></pre>" },
];

function sampleRequest(promptVersion = "zh-CN-v1"): TranslationRequest {
  return { blocks: SAMPLE_BLOCKS, glossary: GLOSSARY, promptVersion };
}

describe("glossary and prompt", () => {
  test("bundled zh-CN glossary has accurate Minecraft terminology", () => {
    const glossary = loadGlossary();
    expect(glossary.lang).toBe("zh-CN");
    expect(glossary.terms.length).toBeGreaterThanOrEqual(25);
    const bySource = new Map(glossary.terms.map((term) => [term.source, term.target]));
    expect(bySource.get("Creeper")).toBe("苦力怕");
    expect(bySource.get("Enderman")).toBe("末影人");
    expect(bySource.get("Nether")).toBe("下界");
    expect(bySource.get("Redstone")).toBe("红石");
    expect(bySource.get("Ender Dragon")).toBe("末影龙");
    expect(bySource.get("Villager")).toBe("村民");
    expect(bySource.get("Bedrock Edition")).toBe("基岩版");
    expect(bySource.get("Java Edition")).toBe("Java 版");
    expect(bySource.get("snapshot")).toBe("快照");
    expect(bySource.get("mob")).toBe("生物");
    expect(bySource.get("biome")).toBe("生物群系");
    expect(bySource.get("texture")).toBe("纹理");
    expect(bySource.get("shader")).toBe("光影");
    expect(bySource.get("mod")).toBe("模组");
    expect(bySource.get("marketplace")).toBe("市场");
    expect(bySource.get("Realms")).toBe("Realms");
    expect(bySource.get("Minecoin")).toBe("我的硬币");
  });

  test("system prompt includes prompt version and glossary entries", () => {
    const prompt = buildSystemPrompt("zh-CN-v9", [
      { source: "Creeper", target: "苦力怕" },
      { source: "Redstone", target: "红石", note: "item/mechanic" },
    ]);
    expect(prompt).toContain("zh-CN-v9");
    expect(prompt).toContain("- Creeper => 苦力怕");
    expect(prompt).toContain("- Redstone => 红石 (item/mechanic)");
    expect(prompt).toContain("Do not wrap the JSON in code fences");
    const otherVersion = buildSystemPrompt("zh-CN-v10", []);
    expect(otherVersion).not.toContain("zh-CN-v9");
    expect(otherVersion).toContain("zh-CN-v10");
  });
});

describe("MockTranslator", () => {
  test("is deterministic and preserves structure, URLs and code", async () => {
    const translator = new MockTranslator();
    const first = await translator.translate(sampleRequest());
    const second = await translator.translate(sampleRequest());
    expect(first).toEqual(second);
    expect(first.model).toBe("mock-translator-v1");
    expect(first.blocks.map((block) => block.id)).toEqual(["title", "summary", "b0", "b1"]);
    expect(first.blocks[0]?.html.startsWith("[zh] ")).toBe(true);
    expect(first.blocks[0]?.html).toContain("译");
    const paragraph = first.blocks[2]?.html ?? "";
    expect(paragraph.startsWith("[zh] ")).toBe(true);
    expect(paragraph).toContain('<a href="https://www.minecraft.net/en-us/article/next">');
    expect(paragraph).toContain("<strong>");
    expect(paragraph).toContain("&amp;");
    expect(paragraph).not.toContain("Creepers");
    const code = first.blocks[3]?.html ?? "";
    expect(code).toBe("<pre><code>give @s diamond 64</code></pre>");
    expect(first.usage?.inputTokens).toBeGreaterThan(0);
    expect(first.usage?.outputTokens).toBeGreaterThan(0);
  });

  test("createTranslator selects mock or openai-compatible from config", async () => {
    const mockConfig = loadConfig({ NEWS_TRANSLATOR: "mock" });
    const mock = createTranslator(mockConfig, { fetch: fetch });
    expect(mock).toBeInstanceOf(MockTranslator);

    const openAiConfig = loadConfig({
      NEWS_TRANSLATOR: "openai-compatible",
      NEWS_TRANSLATOR_BASE_URL: "https://api.example.com/v1/",
      NEWS_TRANSLATOR_MODEL: "gpt-x",
      NEWS_TRANSLATOR_API_KEY: "sk-x",
    });
    const openAi = createTranslator(openAiConfig, { fetch: fetch });
    expect(openAi).toBeInstanceOf(OpenAICompatibleTranslator);
    expect((openAi as OpenAICompatibleTranslator).baseUrl).toBe("https://api.example.com/v1");
    expect((openAi as OpenAICompatibleTranslator).model).toBe("gpt-x");
  });
});

interface RecordedOpenAiRequest {
  path: string;
  method: string;
  authorization: string | null;
  body: Record<string, unknown>;
}

describe("OpenAICompatibleTranslator", () => {
  let server: ReturnType<typeof Bun.serve>;
  let baseUrl = "";
  let responder: (request: RecordedOpenAiRequest) => Response;
  const requests: RecordedOpenAiRequest[] = [];

  beforeAll(() => {
    server = Bun.serve({
      hostname: "127.0.0.1",
      port: 0,
      fetch: async (request) => {
        const url = new URL(request.url);
        const body = (await request.json()) as Record<string, unknown>;
        const recorded: RecordedOpenAiRequest = {
          path: url.pathname,
          method: request.method,
          authorization: request.headers.get("authorization"),
          body,
        };
        requests.push(recorded);
        return responder(recorded);
      },
    });
    baseUrl = `http://127.0.0.1:${server.port}/v1`;
  });

  afterAll(() => {
    server.stop(true);
  });

  function openAiResponse(
    content: string,
    options: { model?: string; usage?: Record<string, number> | null } = {},
  ): Response {
    const payload: Record<string, unknown> = {
      model: options.model ?? "fake-model-1",
      choices: [{ message: { role: "assistant", content } }],
    };
    if (options.usage !== null) {
      payload["usage"] = options.usage ?? { prompt_tokens: 123, completion_tokens: 45 };
    }
    return new Response(JSON.stringify(payload), {
      status: 200,
      headers: { "content-type": "application/json" },
    });
  }

  function createAdapter(apiKey: string | undefined): OpenAICompatibleTranslator {
    return new OpenAICompatibleTranslator({
      baseUrl,
      model: "test-model",
      apiKey,
      targetLang: "zh-CN",
      timeoutMs: 2000,
      fetch,
    });
  }

  test("sends system prompt + block payload and parses text/html blocks and usage", async () => {
    requests.length = 0;
    responder = (request) => {
      const messages = request.body["messages"] as Array<{ role: string; content: string }>;
      const user = JSON.parse(messages[1]?.content ?? "{}") as {
        blocks: Array<{ id: string; html: string }>;
      };
      const blocks = user.blocks.map((block) => ({ id: block.id, text: `译:${block.html}` }));
      return openAiResponse(JSON.stringify({ blocks }));
    };
    const adapter = createAdapter("sk-local-test");
    const result = await adapter.translate(sampleRequest("zh-CN-v7"));
    expect(requests).toHaveLength(1);
    const recorded = requests[0]!;
    expect(recorded.path).toBe("/v1/chat/completions");
    expect(recorded.method).toBe("POST");
    expect(recorded.authorization).toBe("Bearer sk-local-test");
    expect(recorded.body["model"]).toBe("test-model");
    expect(recorded.body).not.toHaveProperty("temperature");
    expect(recorded.body["response_format"]).toEqual({ type: "json_object" });
    const messages = recorded.body["messages"] as Array<{ role: string; content: string }>;
    expect(messages[0]?.role).toBe("system");
    expect(messages[0]?.content).toContain("zh-CN-v7");
    expect(messages[0]?.content).toContain("- Creeper => 苦力怕");
    expect(messages[0]?.content).toContain("- Enderman => 末影人");
    expect(messages[1]?.role).toBe("user");
    const userPayload = JSON.parse(messages[1]?.content ?? "{}") as {
      blocks: Array<{ id: string; kind: string; html: string }>;
    };
    expect(userPayload.blocks.map((block) => block.id)).toEqual(["title", "summary", "b0", "b1"]);
    expect(userPayload.blocks[2]?.html).toContain("<strong>Nether</strong>");

    expect(result.model).toBe("fake-model-1");
    expect(result.usage).toEqual({ inputTokens: 123, outputTokens: 45 });
    expect(result.blocks.map((block) => block.id)).toEqual(["title", "summary", "b0", "b1"]);
    expect(result.blocks[0]?.html).toBe("译:Minecraft Live returns");
    expect(result.blocks[0]?.kind).toBe("title");
    expect(result.blocks[2]?.kind).toBe("paragraph");
    expect(result.blocks[3]?.kind).toBe("code");
  });

  test("accepts fenced JSON and html fields, and estimates usage when omitted", async () => {
    responder = () =>
      openAiResponse(
        '```json\n{"blocks":[{"id":"title","html":"标题"},{"id":"summary","html":"摘要"},{"id":"b0","html":"<p>正文</p>"},{"id":"b1","html":"<pre><code>x</code></pre>"}]}\n```',
        { usage: null, model: "" },
      );
    const adapter = createAdapter(undefined);
    const result = await adapter.translate(sampleRequest());
    expect(result.model).toBe("test-model");
    expect(result.blocks[0]?.html).toBe("标题");
    expect(result.usage?.inputTokens).toBeGreaterThan(0);
    expect(result.usage?.outputTokens).toBeGreaterThan(0);
    const recorded = requests[requests.length - 1]!;
    expect(recorded.authorization).toBeNull();
  });

  test("maps non-2xx responses and malformed payloads to TranslatorError", async () => {
    const adapter = createAdapter("sk-local-test");
    const cases: Array<{ responder: () => Response; expected: string }> = [
      {
        responder: () =>
          new Response(JSON.stringify({ error: { message: "boom" } }), {
            status: 500,
            headers: { "content-type": "application/json" },
          }),
        expected: "HTTP 500",
      },
      {
        responder: () => new Response("<html>bad gateway</html>", { status: 502 }),
        expected: "HTTP 502",
      },
      {
        responder: () => new Response("not json at all", { status: 200 }),
        expected: "malformed JSON response",
      },
      {
        responder: () => openAiResponse("this is not json content"),
        expected: "malformed JSON content",
      },
      {
        responder: () => openAiResponse(JSON.stringify({ foo: "bar" })),
        expected: "missing blocks array",
      },
      {
        responder: () => openAiResponse(JSON.stringify({ blocks: [{ id: "title" }] })),
        expected: "missing html/text",
      },
      {
        responder: () =>
          new Response(JSON.stringify({ choices: [] }), {
            status: 200,
            headers: { "content-type": "application/json" },
          }),
        expected: "missing choices",
      },
    ];
    for (const testCase of cases) {
      responder = testCase.responder;
      let caught: unknown;
      try {
        await adapter.translate(sampleRequest());
      } catch (error) {
        caught = error;
      }
      expect(caught).toBeInstanceOf(TranslatorError);
      expect((caught as Error).message).toContain(testCase.expected);
    }
  });
});
