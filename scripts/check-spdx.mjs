#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Checks that tracked text files carry the repository SPDX header unless they
// are explicitly covered by REUSE.toml annotations. This is a lightweight
// local guard; `reuse lint` remains the full compliance check in CI.

import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";

const files = execFileSync("git", ["ls-files", "-z"], { encoding: "utf8" })
  .split("\0")
  .filter(Boolean);

const binaryExtensions =
  /\.(png|jpe?g|webp|ico|gif|woff2?|ttf|otf|pdf|zip|gz|tgz|exe|dll|so|dylib|wasm|sqlite3?)$/i;

const exemptExact = new Set([
  ".gitignore",
  ".gitattributes",
  ".editorconfig",
  "LICENSE",
  "README.md",
  "REUSE.toml",
  "pnpm-lock.yaml",
  "pnpm-workspace.yaml",
]);

function isExempt(path) {
  if (exemptExact.has(path)) return true;
  // AxoAdmin was imported as a whole; its licensing is covered by REUSE.toml.
  if (path.startsWith("apps/axoadmin/")) return true;
  if (path.endsWith(".json") || path.endsWith(".jsonc")) return true;
  if (path.startsWith("LICENSES/")) return true;
  if (path.endsWith("go.sum") || path.endsWith("go.work.sum")) return true;
  return false;
}

const failures = [];
for (const path of files) {
  if (isExempt(path) || binaryExtensions.test(path)) continue;
  let content;
  try {
    content = readFileSync(path, "utf8");
  } catch {
    continue;
  }
  const head = content.slice(0, 600);
  if (!/SPDX-FileCopyrightText:/.test(head) || !/SPDX-License-Identifier:/.test(head)) {
    failures.push(path);
  }
}

if (failures.length > 0) {
  console.error("Missing SPDX header in:");
  for (const path of failures) console.error(`  ${path}`);
  process.exit(1);
}
console.log(`SPDX headers OK (${files.length} tracked files checked)`);
