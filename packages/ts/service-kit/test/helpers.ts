// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { ServiceInstance } from "../src/index.ts";

/** Lets Elysia's setImmediate-scheduled afterResponse hooks run. */
export async function flushAfterResponse(): Promise<void> {
  await new Promise<void>((resolve) => {
    setImmediate(resolve);
  });
}

/** Dispatches a request through `app.handle` and waits for access-log/metrics hooks. */
export async function send(
  app: ServiceInstance,
  input: string | Request,
  init?: RequestInit,
): Promise<Response> {
  const request = typeof input === "string" ? new Request(`http://localhost${input}`, init) : input;
  const response = await app.handle(request);
  await flushAfterResponse();
  return response;
}

/** Reads a JSON response body with a loose type for assertions. */
export async function readJson(response: Response): Promise<Record<string, unknown>> {
  return (await response.json()) as Record<string, unknown>;
}

export { createService, type ServiceInstance } from "../src/index.ts";
