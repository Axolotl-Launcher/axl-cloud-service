#!/usr/bin/env node
// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Routing file management CLI for the Axolotl cloud gateway. It edits the
// hot-reloaded routing.json (legacy/new/blue/green profiles), validates it with
// the same schema as the gateway, health-checks target URLs (through the
// gateway's internal /internal/probe endpoint when available) and waits for the
// gateway internal /internal/routing revision to catch up.

import {
  appendFileSync,
  closeSync,
  existsSync,
  fsyncSync,
  mkdirSync,
  openSync,
  readFileSync,
  renameSync,
  unlinkSync,
  writeSync,
} from "node:fs";
import { userInfo } from "node:os";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
export const REPO_ROOT = path.resolve(SCRIPT_DIR, "..", "..");
export const DEFAULT_ROUTING_FILE = path.join(REPO_ROOT, "deploy", "routing", "routing.json");
export const EXAMPLE_ROUTING_FILE = path.join(
  REPO_ROOT,
  "deploy",
  "routing",
  "routing.example.json",
);
export const DEFAULT_GATEWAY = "http://127.0.0.1:9090";

export const ROUTE_CLASSES = [
  "admin.ui",
  "announcements.public",
  "announcements.admin",
  "updates.public",
  "updates.admin",
  "updates.webhook",
  "assets.download",
  "downloads.public",
  "mirrors.agent",
  "mirrors.admin",
  "security.public",
  "security.admin",
  "news.public",
  "analytics.admin",
];

export const CLASS_UPSTREAM = {
  "admin.ui": "axoadmin",
  "announcements.public": "announcements",
  "announcements.admin": "announcements",
  "updates.public": "updates",
  "updates.admin": "updates",
  "updates.webhook": "updates",
  "assets.download": "assets",
  "downloads.public": "mirrors",
  "mirrors.agent": "mirrors",
  "mirrors.admin": "mirrors",
  "security.public": "security",
  "security.admin": "security",
  "news.public": "news",
  "analytics.admin": "analytics",
};

export const UPSTREAMS = [
  "updates",
  "assets",
  "announcements",
  "mirrors",
  "security",
  "news",
  "analytics",
  "axoadmin",
];

export const HEALTH_PATHS = {
  axoadmin: ["/api/health"],
  updates: ["/api/health", "/healthz"],
  assets: ["/healthz", "/api/health"],
  announcements: ["/healthz", "/api/public/announcements?version=0.0.0&channel=stable"],
  mirrors: ["/healthz"],
  security: ["/healthz"],
  news: ["/healthz"],
  analytics: ["/healthz"],
};

export const PROFILE_NAME_RE = /^[a-z0-9][a-z0-9_-]{0,31}$/;

export class CliError extends Error {
  constructor(message, exitCode = 1) {
    super(message);
    this.name = "CliError";
    this.exitCode = exitCode;
  }
}

export class RoutingValidationError extends CliError {
  constructor(errors) {
    super(`invalid routing config:\n  - ${errors.join("\n  - ")}`, 1);
    this.name = "RoutingValidationError";
    this.errors = errors;
  }
}

export function isPlainObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

export function validateUrl(raw) {
  if (typeof raw !== "string") {
    return "URL must be a string";
  }
  if (raw === "") {
    return "URL must not be empty";
  }
  if (raw.trim() !== raw) {
    return "URL must not have leading or trailing whitespace";
  }
  if (!/^https?:\/\//.test(raw)) {
    return "URL must use http or https";
  }
  if (/[\s\u0000-\u001f]/.test(raw)) {
    return "URL must not contain whitespace or control characters";
  }
  if (raw.includes("?") || raw.includes("#")) {
    return "URL must not include a query or fragment";
  }
  let parsed;
  try {
    parsed = new URL(raw);
  } catch {
    return "URL is invalid";
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    return "URL must use http or https";
  }
  if (!parsed.hostname) {
    return "URL must include a host";
  }
  const authority = raw.slice(raw.indexOf("://") + 3).split("/")[0];
  if (authority.includes("@") || parsed.username || parsed.password) {
    return "URL must not include credentials";
  }
  if (parsed.search || parsed.hash) {
    return "URL must not include a query or fragment";
  }
  return null;
}

export function validateProfileName(profile) {
  return typeof profile === "string" && PROFILE_NAME_RE.test(profile);
}

export function validateUpstream(upstream) {
  return typeof upstream === "string" && UPSTREAMS.includes(upstream);
}

function hasProfile(config, upstream, profile) {
  if (!isPlainObject(config) || !isPlainObject(config.profiles)) {
    return false;
  }
  const entries = config.profiles[upstream];
  return isPlainObject(entries) && Object.prototype.hasOwnProperty.call(entries, profile);
}

export function validateRoutingConfig(doc) {
  const errors = [];
  const add = (message) => errors.push(message);

  if (!isPlainObject(doc)) {
    return ["routing document must be a JSON object"];
  }

  for (const key of Object.keys(doc)) {
    if (!["revision", "profiles", "classes"].includes(key)) {
      add(`unknown field "${key}"`);
    }
  }

  if (Object.prototype.hasOwnProperty.call(doc, "revision")) {
    if (!Number.isInteger(doc.revision) || doc.revision < 0) {
      add("revision must be an integer >= 0");
    }
  }

  const profiles = doc.profiles;
  if (!isPlainObject(profiles)) {
    add("profiles object is required");
  } else {
    for (const [upstream, entries] of Object.entries(profiles)) {
      if (!validateUpstream(upstream)) {
        add(`profiles: unknown upstream "${upstream}"`);
        continue;
      }
      if (!isPlainObject(entries)) {
        add(`profiles.${upstream} must be an object`);
        continue;
      }
      for (const [profile, rawUrl] of Object.entries(entries)) {
        if (!validateProfileName(profile)) {
          add(`profiles.${upstream}: invalid profile name "${profile}"`);
        }
        const urlError = validateUrl(rawUrl);
        if (urlError) {
          add(`profiles.${upstream}.${profile}: ${urlError}`);
        }
      }
    }
  }

  const classes = doc.classes;
  const explicit = new Map();
  if (classes !== undefined && !isPlainObject(classes)) {
    add("classes must be an object");
  } else if (isPlainObject(classes)) {
    for (const [cls, profile] of Object.entries(classes)) {
      const upstream = CLASS_UPSTREAM[cls];
      if (!upstream) {
        add(`classes: unknown route class "${cls}"`);
        continue;
      }
      if (!validateProfileName(profile)) {
        add(`classes.${cls}: invalid profile name ${JSON.stringify(profile)}`);
        continue;
      }
      explicit.set(cls, profile);
      if (isPlainObject(profiles) && !hasProfile({ profiles }, upstream, profile)) {
        add(`classes.${cls}: profile "${profile}" is not defined for upstream ${upstream}`);
      }
    }
  }

  for (const cls of ROUTE_CLASSES) {
    const upstream = CLASS_UPSTREAM[cls];
    const profile = explicit.get(cls) ?? "new";
    if (isPlainObject(profiles) && !hasProfile({ profiles }, upstream, profile)) {
      add(`classes.${cls}: profile "${profile}" is not defined for upstream ${upstream}`);
    }
  }

  return [...new Set(errors)];
}

export function resolveClasses(config) {
  const resolved = {};
  for (const cls of ROUTE_CLASSES) {
    const upstream = CLASS_UPSTREAM[cls];
    const profile =
      isPlainObject(config.classes) && Object.prototype.hasOwnProperty.call(config.classes, cls)
        ? config.classes[cls]
        : "new";
    resolved[cls] = {
      upstream,
      profile,
      url: config.profiles?.[upstream]?.[profile] ?? "",
    };
  }
  return resolved;
}

export function loadRoutingConfig(file) {
  let raw;
  try {
    raw = readFileSync(file, "utf8");
  } catch (err) {
    if (err && err.code === "ENOENT") {
      throw new CliError(`routing file not found: ${file} (run "route.mjs init" first)`, 1);
    }
    throw new CliError(`failed to read routing file ${file}: ${err.message}`, 1);
  }
  let doc;
  try {
    doc = JSON.parse(raw);
  } catch (err) {
    throw new CliError(`invalid routing JSON in ${file}: ${err.message}`, 1);
  }
  const errors = validateRoutingConfig(doc);
  if (errors.length > 0) {
    throw new RoutingValidationError(errors);
  }
  return doc;
}

const sleepBuffer = new Int32Array(new SharedArrayBuffer(4));

function syncSleep(ms) {
  Atomics.wait(sleepBuffer, 0, 0, ms);
}

function renameWithRetry(from, to) {
  const retryable = new Set(["EPERM", "EACCES", "EBUSY"]);
  let lastError;
  for (let attempt = 0; attempt < 20; attempt += 1) {
    try {
      renameSync(from, to);
      return;
    } catch (err) {
      lastError = err;
      if (!retryable.has(err?.code)) {
        throw err;
      }
      syncSleep(25);
    }
  }
  throw lastError;
}

export function atomicWriteText(file, text) {
  const target = path.resolve(file);
  const dir = path.dirname(target);
  mkdirSync(dir, { recursive: true });
  const tmp = path.join(
    dir,
    `.${path.basename(target)}.tmp-${process.pid}-${Date.now()}-${Math.random().toString(16).slice(2)}`,
  );
  const fd = openSync(tmp, "w");
  try {
    writeSync(fd, text);
    fsyncSync(fd);
  } finally {
    closeSync(fd);
  }
  try {
    renameWithRetry(tmp, target);
  } catch (err) {
    try {
      unlinkSync(tmp);
    } catch {
      // best-effort cleanup
    }
    throw err;
  }
}

export function atomicWriteConfig(file, config) {
  atomicWriteText(file, `${JSON.stringify(config, null, 2)}\n`);
}

export function appendHistory(historyFile, entry) {
  const target = path.resolve(historyFile);
  mkdirSync(path.dirname(target), { recursive: true });
  appendFileSync(target, `${JSON.stringify(entry)}\n`, "utf8");
}

export function currentUser() {
  try {
    const info = userInfo();
    if (info && info.username) {
      return info.username;
    }
  } catch {
    // fall through to environment variables
  }
  return process.env.USER || process.env.USERNAME || "unknown";
}

export function computeAffectedClasses(config, classOrAll, profile) {
  if (!validateProfileName(profile)) {
    throw new CliError(
      `invalid profile name "${profile}" (must match [a-z0-9][a-z0-9_-]{0,31})`,
      1,
    );
  }
  if (classOrAll === "all") {
    const affected = ROUTE_CLASSES.filter((cls) =>
      hasProfile(config, CLASS_UPSTREAM[cls], profile),
    );
    if (affected.length === 0) {
      throw new CliError(`profile "${profile}" is not defined for any upstream`, 1);
    }
    return affected;
  }
  if (!Object.prototype.hasOwnProperty.call(CLASS_UPSTREAM, classOrAll)) {
    throw new CliError(`unknown route class "${classOrAll}"`, 1);
  }
  const upstream = CLASS_UPSTREAM[classOrAll];
  if (!hasProfile(config, upstream, profile)) {
    throw new CliError(
      `profile "${profile}" is not defined for upstream ${upstream} (class ${classOrAll})`,
      1,
    );
  }
  return [classOrAll];
}

function revisionOf(config) {
  return Object.prototype.hasOwnProperty.call(config, "revision") ? config.revision : 0;
}

export function applySetToConfig(config, classOrAll, profile) {
  const affected = computeAffectedClasses(config, classOrAll, profile);
  const revision = revisionOf(config) + 1;
  const classes = { ...(isPlainObject(config.classes) ? config.classes : {}) };
  for (const cls of affected) {
    classes[cls] = profile;
  }
  const next = {
    revision,
    profiles: config.profiles,
    classes,
  };
  const errors = validateRoutingConfig(next);
  if (errors.length > 0) {
    throw new RoutingValidationError(errors);
  }
  return { config: next, affected, revision };
}

export function applySetSlotToConfig(config, upstream, profile, rawUrl) {
  if (!validateUpstream(upstream)) {
    throw new CliError(
      `unknown upstream "${upstream}" (expected one of: ${UPSTREAMS.join(", ")})`,
      1,
    );
  }
  if (!validateProfileName(profile)) {
    throw new CliError(
      `invalid profile name "${profile}" (must match [a-z0-9][a-z0-9_-]{0,31})`,
      1,
    );
  }
  const urlError = validateUrl(rawUrl);
  if (urlError) {
    throw new CliError(`invalid URL: ${urlError}`, 1);
  }
  const revision = revisionOf(config) + 1;
  const profiles = {};
  for (const [name, entries] of Object.entries(config.profiles ?? {})) {
    profiles[name] = { ...entries };
  }
  if (!profiles[upstream]) {
    profiles[upstream] = {};
  }
  profiles[upstream][profile] = rawUrl;
  const next = {
    revision,
    profiles,
    classes: isPlainObject(config.classes) ? config.classes : {},
  };
  const errors = validateRoutingConfig(next);
  if (errors.length > 0) {
    throw new RoutingValidationError(errors);
  }
  return { config: next, revision };
}

function joinUrl(base, candidatePath) {
  const trimmed = base.endsWith("/") ? base.slice(0, -1) : base;
  return `${trimmed}${candidatePath}`;
}

function candidatesForUpstreams(upstreams) {
  const candidates = [];
  for (const upstream of upstreams) {
    for (const candidate of HEALTH_PATHS[upstream] ?? []) {
      if (!candidates.includes(candidate)) {
        candidates.push(candidate);
      }
    }
  }
  return candidates;
}

async function cancelBody(response) {
  try {
    if (response && response.body && typeof response.body.cancel === "function") {
      await response.body.cancel();
    }
  } catch {
    // ignore body cancellation errors
  }
}

// Builds a fetch-compatible function that asks the gateway's internal
// listener to probe target URLs from inside the compose network. This lets the
// CLI run on the deploy host where compose service names (updates, assets, ...)
// are not resolvable. Falls back to a direct fetch when the gateway is
// unreachable or predates /internal/probe (404/405).
export function gatewayProbeFetch(gateway, options = {}) {
  const gatewayFetch = options.fetchImpl ?? fetch;
  const directFetch = options.directFetch ?? fetch;
  const base = String(gateway).replace(/\/+$/, "");
  return async (targetUrl, init = {}) => {
    const timeoutMs = options.timeoutMs ?? 5000;
    let response;
    try {
      response = await gatewayFetch(
        `${base}/internal/probe?url=${encodeURIComponent(targetUrl)}&timeout_ms=${timeoutMs}`,
        {
          method: "GET",
          headers: { accept: "application/json" },
          signal: AbortSignal.timeout(timeoutMs + 2000),
        },
      );
    } catch {
      return directFetch(targetUrl, init);
    }
    if (response.status === 404 || response.status === 405) {
      await cancelBody(response);
      return directFetch(targetUrl, init);
    }
    if (!response.ok) {
      const status = response.status;
      await cancelBody(response);
      throw new Error(`gateway probe returned HTTP ${status}`);
    }
    let payload;
    try {
      payload = await response.json();
    } catch {
      throw new Error("gateway probe returned invalid JSON");
    }
    if (!payload || typeof payload !== "object" || typeof payload.status !== "number") {
      throw new Error("gateway probe returned an invalid response");
    }
    if (payload.status >= 200 && payload.status < 300) {
      return { status: payload.status, body: null };
    }
    if (payload.status > 0) {
      return { status: payload.status, body: null };
    }
    const err = new Error(payload.error || "gateway probe failed");
    if (payload.timeout) {
      err.name = "TimeoutError";
    }
    throw err;
  };
}

export async function checkUrlHealth(url, upstreamOrUpstreams, options = {}) {
  const upstreams = Array.isArray(upstreamOrUpstreams)
    ? upstreamOrUpstreams
    : [upstreamOrUpstreams];
  const timeoutMs = options.timeoutMs ?? 5000;
  const fetchImpl = options.fetchImpl ?? fetch;
  const candidates = candidatesForUpstreams(upstreams);
  const attempts = [];
  for (const candidatePath of candidates) {
    const target = joinUrl(url, candidatePath);
    try {
      const response = await fetchImpl(target, {
        method: "GET",
        redirect: "manual",
        signal: AbortSignal.timeout(timeoutMs),
      });
      const status = response.status;
      await cancelBody(response);
      if (status >= 200 && status < 300) {
        attempts.push({ path: candidatePath, status, ok: true });
        return { ok: true, url, upstreams, path: candidatePath, status, attempts };
      }
      attempts.push({ path: candidatePath, status, ok: false, error: `HTTP ${status}` });
    } catch (err) {
      const message =
        err && (err.name === "TimeoutError" || err.name === "AbortError")
          ? `timeout after ${timeoutMs}ms`
          : (err?.message ?? String(err));
      attempts.push({ path: candidatePath, ok: false, error: message });
    }
  }
  const lastAttempt = attempts[attempts.length - 1];
  const summary = attempts
    .map((attempt) => `${attempt.path}: ${attempt.ok ? "ok" : attempt.error}`)
    .join("; ");
  return {
    ok: false,
    url,
    upstreams,
    attempts,
    error: summary || "no health check candidates",
    lastPath: lastAttempt?.path,
  };
}

export async function healthCheckUrls(entries, options = {}) {
  const groups = new Map();
  for (const entry of entries) {
    const upstreams = entry.upstreams ?? [entry.upstream];
    if (!groups.has(entry.url)) {
      groups.set(entry.url, { url: entry.url, upstreams: [] });
    }
    for (const upstream of upstreams) {
      if (upstream && !groups.get(entry.url).upstreams.includes(upstream)) {
        groups.get(entry.url).upstreams.push(upstream);
      }
    }
  }
  const results = [];
  for (const group of groups.values()) {
    results.push(await checkUrlHealth(group.url, group.upstreams, options));
  }
  return { ok: results.every((result) => result.ok), results };
}

export function describeHealthFailure(result) {
  if (!result || !Array.isArray(result.attempts) || result.attempts.length === 0) {
    return result?.error ?? "no attempts";
  }
  return result.attempts
    .map((attempt) => `${attempt.path}: ${attempt.ok ? "ok" : attempt.error}`)
    .join("; ");
}

export function formatHealthResult(result) {
  const upstreams = (result.upstreams ?? []).join(",");
  if (result.ok) {
    return `OK   ${result.url} [${upstreams}] ${result.path} -> HTTP ${result.status}`;
  }
  return `FAIL ${result.url} [${upstreams}] ${describeHealthFailure(result)}`;
}

function targetsForClasses(config, classes, profileFor) {
  const entries = [];
  for (const cls of classes) {
    const upstream = CLASS_UPSTREAM[cls];
    const profile = profileFor(cls);
    const url = config.profiles?.[upstream]?.[profile];
    if (typeof url !== "string") {
      continue;
    }
    entries.push({ url, upstream });
  }
  return entries;
}

export async function fetchGatewayStatus(gateway, options = {}) {
  const timeoutMs = options.timeoutMs ?? 2000;
  const fetchImpl = options.fetchImpl ?? fetch;
  const base = String(gateway).replace(/\/+$/, "");
  let response;
  try {
    response = await fetchImpl(`${base}/internal/routing`, {
      headers: { accept: "application/json" },
      signal: AbortSignal.timeout(timeoutMs),
    });
  } catch (err) {
    const error = new Error(`gateway unreachable: ${err?.message ?? String(err)}`);
    error.reachable = false;
    throw error;
  }
  if (!response.ok) {
    const error = new Error(`gateway GET /internal/routing returned HTTP ${response.status}`);
    error.reachable = true;
    throw error;
  }
  try {
    return await response.json();
  } catch (err) {
    const error = new Error(
      `gateway /internal/routing returned invalid JSON: ${err?.message ?? String(err)}`,
    );
    error.reachable = true;
    throw error;
  }
}

const defaultSleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

export async function waitForGatewayRevision(gateway, targetRevision, options = {}) {
  const timeoutMs = options.timeoutMs ?? 10000;
  const intervalMs = options.intervalMs ?? 250;
  const fetchImpl = options.fetchImpl ?? fetch;
  const sleep = options.sleep ?? defaultSleep;
  const deadline = Date.now() + timeoutMs;
  let reachable = false;
  let lastStatus = null;
  let lastError = null;

  while (true) {
    const remaining = deadline - Date.now();
    try {
      const status = await fetchGatewayStatus(gateway, {
        timeoutMs: Math.min(2000, Math.max(200, remaining > 0 ? remaining : 200)),
        fetchImpl,
      });
      reachable = true;
      lastStatus = status;
      lastError = null;
      if (Number.isFinite(status?.revision) && status.revision >= targetRevision) {
        return { ok: true, reachable: true, status };
      }
    } catch (err) {
      if (!err || !err.reachable) {
        return { ok: false, reachable: false, error: err?.message ?? "gateway unreachable" };
      }
      reachable = true;
      lastError = err;
    }
    if (Date.now() >= deadline) {
      break;
    }
    await sleep(Math.min(intervalMs, Math.max(0, deadline - Date.now())));
  }

  if (!reachable) {
    return { ok: false, reachable: false, error: lastError?.message ?? "gateway unreachable" };
  }
  return {
    ok: false,
    reachable: true,
    timedOut: true,
    status: lastStatus,
    error: lastError?.message ?? "timed out waiting for gateway reload",
  };
}

export function parseArgs(argv) {
  const opts = {
    file: null,
    gateway: null,
    history: null,
    force: false,
    noVerify: false,
    noWait: false,
    verify: false,
    help: false,
  };
  const positional = [];
  const takeValue = (flag, index) => {
    const value = argv[index + 1];
    if (value === undefined || value.startsWith("-")) {
      throw new CliError(`missing value for ${flag}`, 2);
    }
    return value;
  };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === "--help" || arg === "-h") {
      opts.help = true;
    } else if (arg === "--force") {
      opts.force = true;
    } else if (arg === "--no-verify") {
      opts.noVerify = true;
    } else if (arg === "--verify") {
      opts.verify = true;
    } else if (arg === "--no-wait") {
      opts.noWait = true;
    } else if (arg === "--file") {
      opts.file = takeValue(arg, i);
      i += 1;
    } else if (arg.startsWith("--file=")) {
      opts.file = arg.slice("--file=".length);
    } else if (arg === "--gateway") {
      opts.gateway = takeValue(arg, i);
      i += 1;
    } else if (arg.startsWith("--gateway=")) {
      opts.gateway = arg.slice("--gateway=".length);
    } else if (arg === "--history") {
      opts.history = takeValue(arg, i);
      i += 1;
    } else if (arg.startsWith("--history=")) {
      opts.history = arg.slice("--history=".length);
    } else if (arg === "--") {
      positional.push(...argv.slice(i + 1));
      break;
    } else if (arg.startsWith("-") && arg !== "-") {
      throw new CliError(`unknown option ${arg}`, 2);
    } else {
      positional.push(arg);
    }
  }
  if (!opts.file) {
    opts.file = DEFAULT_ROUTING_FILE;
  }
  if (!opts.gateway) {
    opts.gateway = DEFAULT_GATEWAY;
  }
  opts.gateway = opts.gateway.replace(/\/+$/, "");
  if (!opts.history) {
    opts.history = path.join(path.dirname(path.resolve(opts.file)), "routing-history.jsonl");
  }
  if (opts.file === "") {
    throw new CliError("--file must not be empty", 2);
  }
  return { opts, positional };
}

function normalizeOpts(opts = {}) {
  const file = opts.file || DEFAULT_ROUTING_FILE;
  const gateway = (opts.gateway || DEFAULT_GATEWAY).replace(/\/+$/, "");
  const history =
    opts.history || path.join(path.dirname(path.resolve(file)), "routing-history.jsonl");
  return {
    force: false,
    noVerify: false,
    noWait: false,
    verify: false,
    help: false,
    ...opts,
    file,
    gateway,
    history,
  };
}

export function helpText() {
  return `Usage: node deploy/scripts/route.mjs [options] <command> [args]

Manage the gateway hot-reloaded routing file (legacy/new/blue/green profiles).

Options (accepted before or after the command):
  --file <path>       Routing JSON file (default: ${DEFAULT_ROUTING_FILE})
  --gateway <url>     Gateway base URL for /internal/routing (default: ${DEFAULT_GATEWAY})
  --history <path>    History JSONL file (default: <file dir>/routing-history.jsonl)
  --force             init: overwrite an existing routing file
  --no-verify         set/set-slot: skip target health checks
  --no-wait           set/set-slot: do not wait for gateway reload
  --verify            set-slot: verify new target (default; kept for symmetry)
  -h, --help          Show this help

Commands:
  init [--force]                              Copy routing.example.json to routing.json
  status                                      Show file and live gateway routing status
  verify <class|all> <profile>                Health-check profile targets for classes
  set <class|all> <profile> [--no-verify] [--no-wait]
                                              Switch classes to a profile and bump revision
  set-slot <upstream> <profile> <url> [--no-verify] [--no-wait]
                                              Add/update an upstream profile URL
  list                                        List upstreams, profiles and class mapping

Exit codes: 0 success, 1 validation/verification/reload failure, 2 usage error.`;
}

export function runInit(rawOpts) {
  const opts = normalizeOpts(rawOpts);
  const target = opts.file;
  const existed = existsSync(target);
  if (existed && !opts.force) {
    throw new CliError(`refusing to overwrite existing ${target} (pass --force)`, 1);
  }
  let raw;
  try {
    raw = readFileSync(EXAMPLE_ROUTING_FILE, "utf8");
  } catch (err) {
    throw new CliError(
      `cannot read example routing file ${EXAMPLE_ROUTING_FILE}: ${err.message}`,
      1,
    );
  }
  let doc;
  try {
    doc = JSON.parse(raw);
  } catch (err) {
    throw new CliError(`example routing file is invalid JSON: ${err.message}`, 1);
  }
  const errors = validateRoutingConfig(doc);
  if (errors.length > 0) {
    throw new CliError(`example routing file failed validation: ${errors.join("; ")}`, 1);
  }
  atomicWriteText(target, raw);
  console.log(`${existed ? "overwrote" : "created"} ${target} from ${EXAMPLE_ROUTING_FILE}`);
  return 0;
}

function printResolvedClasses(config, prefix = "") {
  const resolved = resolveClasses(config);
  for (const cls of ROUTE_CLASSES) {
    const item = resolved[cls];
    console.log(
      `${prefix}${cls} -> upstream=${item.upstream} profile=${item.profile} url=${item.url}`,
    );
  }
}

export async function runStatus(rawOpts) {
  const opts = normalizeOpts(rawOpts);
  let config;
  try {
    config = loadRoutingConfig(opts.file);
  } catch (err) {
    if (err instanceof CliError) {
      throw err;
    }
    throw new CliError(err.message, 1);
  }
  const revision = revisionOf(config);
  console.log(`routing file: ${opts.file}`);
  console.log(`revision: ${revision}`);
  console.log("classes:");
  printResolvedClasses(config, "  ");
  try {
    const live = await fetchGatewayStatus(opts.gateway, { timeoutMs: 3000 });
    const liveRevision = live?.revision;
    console.log(`gateway: ${opts.gateway}`);
    console.log(`gateway revision: ${liveRevision} (loaded_at: ${live?.loaded_at || "-"})`);
    if (live?.last_error) {
      console.log(`gateway last_error: ${live.last_error}`);
    }
    const liveClasses = isPlainObject(live?.classes) ? live.classes : {};
    console.log("gateway classes:");
    for (const cls of ROUTE_CLASSES) {
      const item = liveClasses[cls];
      if (!item) {
        continue;
      }
      console.log(
        `  ${cls} -> upstream=${item.upstream} profile=${item.profile ?? ""} url=${item.url ?? ""}`,
      );
    }
    for (const cls of Object.keys(liveClasses)) {
      if (!ROUTE_CLASSES.includes(cls)) {
        const item = liveClasses[cls];
        console.log(
          `  ${cls} -> upstream=${item.upstream} profile=${item.profile ?? ""} url=${item.url ?? ""}`,
        );
      }
    }
    if (liveRevision !== revision) {
      console.error(
        `warning: routing file revision ${revision} does not match gateway revision ${liveRevision}`,
      );
    }
  } catch (err) {
    console.error(`gateway: ${err.message}`);
  }
  return 0;
}

export async function runVerify(rawOpts, classArg, profileArg) {
  if (!classArg || !profileArg) {
    throw new CliError("usage: route.mjs verify <class|all> <profile>", 2);
  }
  const opts = normalizeOpts(rawOpts);
  const config = loadRoutingConfig(opts.file);
  if (!validateProfileName(profileArg)) {
    throw new CliError(
      `invalid profile name "${profileArg}" (must match [a-z0-9][a-z0-9_-]{0,31})`,
      1,
    );
  }
  let selected;
  if (classArg === "all") {
    selected = [...ROUTE_CLASSES];
  } else if (Object.prototype.hasOwnProperty.call(CLASS_UPSTREAM, classArg)) {
    selected = [classArg];
  } else {
    throw new CliError(`unknown route class "${classArg}" (use "all" for every class)`, 1);
  }

  let ok = true;
  const entries = [];
  for (const cls of selected) {
    const upstream = CLASS_UPSTREAM[cls];
    if (!hasProfile(config, upstream, profileArg)) {
      console.log(`FAIL ${cls} [${upstream}] profile "${profileArg}" is not defined`);
      ok = false;
      continue;
    }
    entries.push({ url: config.profiles[upstream][profileArg], upstream });
  }

  if (entries.length > 0) {
    const check = await healthCheckUrls(entries, {
      fetchImpl: gatewayProbeFetch(opts.gateway),
    });
    for (const result of check.results) {
      console.log(formatHealthResult(result));
    }
    if (!check.ok) {
      ok = false;
    }
  }
  return ok ? 0 : 1;
}

async function verifyEntries(entries, gateway) {
  const check = await healthCheckUrls(entries, {
    fetchImpl: gatewayProbeFetch(gateway),
  });
  for (const result of check.results) {
    console.log(formatHealthResult(result));
  }
  return check.ok;
}

async function waitForReload(opts, targetRevision) {
  if (opts.noWait) {
    console.log("skipped gateway reload wait (--no-wait)");
    return 0;
  }
  const result = await waitForGatewayRevision(opts.gateway, targetRevision, {
    timeoutMs: 10000,
    intervalMs: 250,
  });
  if (result.ok) {
    console.log(`gateway reloaded: revision ${result.status.revision} (target ${targetRevision})`);
    return 0;
  }
  if (!result.reachable) {
    console.error(
      `warning: gateway ${opts.gateway} is unreachable (${result.error}); file updated, reload not confirmed`,
    );
    return 0;
  }
  const current = Number.isFinite(result.status?.revision) ? result.status.revision : "unknown";
  console.error(
    `error: timed out waiting for gateway revision >= ${targetRevision} (gateway revision: ${current})`,
  );
  return 1;
}

export async function runSet(rawOpts, classArg, profileArg) {
  if (!classArg || !profileArg) {
    throw new CliError("usage: route.mjs set <class|all> <profile> [--no-verify] [--no-wait]", 2);
  }
  const opts = normalizeOpts(rawOpts);
  const config = loadRoutingConfig(opts.file);
  const { config: next, affected, revision } = applySetToConfig(config, classArg, profileArg);

  if (!opts.noVerify) {
    const entries = targetsForClasses(next, affected, () => profileArg);
    console.log(`verifying ${affected.length} class(es) on profile "${profileArg}":`);
    if (!(await verifyEntries(entries, opts.gateway))) {
      console.error("error: verification failed; routing file was not modified");
      return 1;
    }
  }

  atomicWriteConfig(opts.file, next);
  appendHistory(opts.history, {
    time: new Date().toISOString(),
    user: currentUser(),
    action: "set",
    classes: affected,
    profile: profileArg,
    revision,
  });
  console.log(`set ${affected.join(", ")} -> profile "${profileArg}" (revision ${revision})`);
  return waitForReload(opts, revision);
}

export async function runSetSlot(rawOpts, upstream, profile, rawUrl) {
  if (!upstream || !profile || !rawUrl) {
    throw new CliError(
      "usage: route.mjs set-slot <upstream> <profile> <url> [--no-verify] [--no-wait]",
      2,
    );
  }
  const opts = normalizeOpts(rawOpts);
  const config = loadRoutingConfig(opts.file);
  const { config: next, revision } = applySetSlotToConfig(config, upstream, profile, rawUrl);

  if (!opts.noVerify) {
    console.log(`verifying ${upstream} ${profile} target ${rawUrl}:`);
    if (!(await verifyEntries([{ url: rawUrl, upstream }], opts.gateway))) {
      console.error("error: verification failed; routing file was not modified");
      return 1;
    }
  }

  atomicWriteConfig(opts.file, next);
  appendHistory(opts.history, {
    time: new Date().toISOString(),
    user: currentUser(),
    action: "set-slot",
    upstream,
    profile,
    url: rawUrl,
    revision,
  });
  console.log(`set-slot ${upstream}/${profile} = ${rawUrl} (revision ${revision})`);
  return waitForReload(opts, revision);
}

export function runList(rawOpts) {
  const opts = normalizeOpts(rawOpts);
  const config = loadRoutingConfig(opts.file);
  console.log(`routing file: ${opts.file}`);
  console.log(`revision: ${revisionOf(config)}`);
  console.log("upstreams/profiles:");
  for (const upstream of UPSTREAMS) {
    const entries = isPlainObject(config.profiles?.[upstream]) ? config.profiles[upstream] : null;
    if (!entries) {
      console.log(`  ${upstream}: (none)`);
      continue;
    }
    const listing = Object.entries(entries)
      .map(([profile, url]) => `${profile}=${url}`)
      .join(", ");
    console.log(`  ${upstream}: ${listing}`);
  }
  console.log("classes:");
  printResolvedClasses(config, "  ");
  return 0;
}

export async function main(argv = process.argv.slice(2)) {
  let parsed;
  try {
    parsed = parseArgs(argv);
  } catch (err) {
    console.error(`error: ${err.message}`);
    return err instanceof CliError ? err.exitCode : 2;
  }
  const { opts, positional } = parsed;
  if (opts.help) {
    console.log(helpText());
    return 0;
  }
  if (positional.length === 0) {
    console.error(helpText());
    return 2;
  }
  const [command, ...args] = positional;
  try {
    switch (command) {
      case "init":
        if (args.length > 0) {
          throw new CliError("usage: route.mjs init [--force]", 2);
        }
        return runInit(opts);
      case "status":
        if (args.length > 0) {
          throw new CliError("usage: route.mjs status", 2);
        }
        return await runStatus(opts);
      case "verify":
        if (args.length !== 2) {
          throw new CliError("usage: route.mjs verify <class|all> <profile>", 2);
        }
        return await runVerify(opts, args[0], args[1]);
      case "set":
        if (args.length !== 2) {
          throw new CliError(
            "usage: route.mjs set <class|all> <profile> [--no-verify] [--no-wait]",
            2,
          );
        }
        return await runSet(opts, args[0], args[1]);
      case "set-slot":
        if (args.length !== 3) {
          throw new CliError(
            "usage: route.mjs set-slot <upstream> <profile> <url> [--no-verify] [--no-wait]",
            2,
          );
        }
        return await runSetSlot(opts, args[0], args[1], args[2]);
      case "list":
        if (args.length > 0) {
          throw new CliError("usage: route.mjs list", 2);
        }
        return runList(opts);
      default:
        throw new CliError(`unknown command "${command}"`, 2);
    }
  } catch (err) {
    if (err instanceof CliError) {
      console.error(`error: ${err.message}`);
      return err.exitCode;
    }
    console.error(`error: ${err?.message ?? String(err)}`);
    return 1;
  }
}

const directRun =
  process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url;

if (directRun) {
  main()
    .then((code) => {
      process.exitCode = code;
    })
    .catch((err) => {
      console.error(`error: ${err?.message ?? String(err)}`);
      process.exitCode = 1;
    });
}
