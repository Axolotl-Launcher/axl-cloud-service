// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

export const MAX_URL_LENGTH = 2048;

export interface SafeHttpUrl {
  /** Original trimmed URL string. */
  url: string;
  /** Lowercase hostname. */
  domain: string;
}

export interface ParseHttpUrlOptions {
  /** Reject URLs carrying a fragment (`#...`). Used for legacy action URLs. */
  forbidFragment?: boolean;
}

function containsControlOrSpace(value: string): boolean {
  if (/\s/.test(value)) return true;
  for (let index = 0; index < value.length; index += 1) {
    const code = value.charCodeAt(index);
    if (code < 0x20 || code === 0x7f) return true;
  }
  return false;
}

/**
 * Validates an absolute http(s) URL without embedded credentials. Returns the
 * trimmed URL and its hostname, or null when the URL is unsafe or malformed.
 */
export function parseHttpUrl(input: string, options: ParseHttpUrlOptions = {}): SafeHttpUrl | null {
  const trimmed = input.trim();
  if (trimmed === "" || trimmed.length > MAX_URL_LENGTH) return null;
  if (containsControlOrSpace(trimmed)) return null;
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return null;
  if (parsed.hostname === "") return null;
  if (parsed.username !== "" || parsed.password !== "") return null;
  if (options.forbidFragment === true && parsed.hash !== "") return null;
  return { url: trimmed, domain: parsed.hostname.toLowerCase() };
}
