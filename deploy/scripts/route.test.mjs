// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

import test from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

import * as route from "./route.mjs";

const CLI_PATH = fileURLToPath(new URL("./route.mjs", import.meta.url));

function exampleDoc() {
  return JSON.parse(fs.readFileSync(route.EXAMPLE_ROUTING_FILE, "utf8"));
}

function makeTempDir(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "axl-route-test-"));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

function silenceConsole(t) {
  const originalLog = console.log;
  const originalError = console.error;
  console.log = () => {};
  console.error = () => {};
  t.after(() => {
    console.log = originalLog;
    console.error = originalError;
  });
}

async function startServer(handler) {
  const server = http.createServer(handler);
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  const address = server.address();
  return {
    server,
    url: `http://127.0.0.1:${address.port}`,
    close: () =>
      new Promise((resolve) => {
        server.closeAllConnections?.();
        server.close(() => resolve());
      }),
  };
}

function runCli(args) {
  return spawnSync(process.execPath, [CLI_PATH, ...args], {
    encoding: "utf8",
    timeout: 30000,
  });
}

test("routing example file validates and resolves every class", () => {
  const doc = exampleDoc();
  assert.deepEqual(route.validateRoutingConfig(doc), []);

  const resolved = route.resolveClasses(doc);
  assert.equal(Object.keys(resolved).length, route.ROUTE_CLASSES.length);
  for (const cls of route.ROUTE_CLASSES) {
    const upstream = route.CLASS_UPSTREAM[cls];
    assert.equal(resolved[cls].upstream, upstream);
    assert.equal(resolved[cls].profile, "new");
    assert.equal(resolved[cls].url, doc.profiles[upstream].new);
  }
  assert.equal(resolved["updates.public"].profile, "new");
  assert.equal(resolved["admin.ui"].upstream, "axoadmin");
  for (const upstream of route.UPSTREAMS) {
    assert.ok(doc.profiles[upstream], `example missing upstream ${upstream}`);
    assert.ok(doc.profiles[upstream].new, `example missing profile new for ${upstream}`);
  }
});

test("validateRoutingConfig rejects invalid documents mirroring gateway rules", () => {
  const cases = [
    {
      name: "unknown top-level field",
      mutate: (doc) => {
        doc.extra = true;
      },
      want: "unknown field",
    },
    {
      name: "unknown upstream sponsors",
      mutate: (doc) => {
        doc.profiles.sponsors = { new: "http://sponsors:8089" };
      },
      want: "unknown upstream",
    },
    {
      name: "unknown route class",
      mutate: (doc) => {
        doc.classes["updates.future"] = "new";
      },
      want: "unknown route class",
    },
    {
      name: "class references missing profile",
      mutate: (doc) => {
        doc.classes["updates.public"] = "canary";
      },
      want: "not defined for upstream updates",
    },
    {
      name: "omitted class default new missing",
      mutate: (doc) => {
        delete doc.profiles.news.new;
        delete doc.classes["news.public"];
      },
      want: 'profile "new" is not defined for upstream news',
    },
    {
      name: "missing profiles object",
      mutate: (doc) => {
        delete doc.profiles;
      },
      want: "profiles object is required",
    },
    {
      name: "null upstream map",
      mutate: (doc) => {
        doc.profiles.updates = null;
      },
      want: "must be an object",
    },
    {
      name: "profile name uppercase",
      mutate: (doc) => {
        doc.profiles.updates.New = "http://updates:9999";
      },
      want: "invalid profile name",
    },
    {
      name: "profile name too long",
      mutate: (doc) => {
        doc.profiles.updates["a".repeat(33)] = "http://updates:9999";
      },
      want: "invalid profile name",
    },
    {
      name: "profile name leading dash",
      mutate: (doc) => {
        doc.profiles.updates["-blue"] = "http://updates:9999";
      },
      want: "invalid profile name",
    },
    {
      name: "URL ftp scheme",
      mutate: (doc) => {
        doc.profiles.updates.blue = "ftp://updates-blue:8082";
      },
      want: "http or https",
    },
    {
      name: "URL relative",
      mutate: (doc) => {
        doc.profiles.updates.blue = "/updates";
      },
      want: "http or https",
    },
    {
      name: "URL credentials",
      mutate: (doc) => {
        doc.profiles.updates.blue = "http://user:secret@updates-blue:8082";
      },
      want: "credentials",
    },
    {
      name: "URL query",
      mutate: (doc) => {
        doc.profiles.updates.blue = "http://updates-blue:8082?x=1";
      },
      want: "query or fragment",
    },
    {
      name: "URL fragment",
      mutate: (doc) => {
        doc.profiles.updates.blue = "http://updates-blue:8082#frag";
      },
      want: "query or fragment",
    },
    {
      name: "URL surrounding whitespace",
      mutate: (doc) => {
        doc.profiles.updates.blue = " http://updates-blue:8082";
      },
      want: "whitespace",
    },
    {
      name: "negative revision",
      mutate: (doc) => {
        doc.revision = -1;
      },
      want: "revision",
    },
    {
      name: "non-integer revision",
      mutate: (doc) => {
        doc.revision = 1.5;
      },
      want: "revision",
    },
    {
      name: "null revision",
      mutate: (doc) => {
        doc.revision = null;
      },
      want: "revision",
    },
    {
      name: "classes not object",
      mutate: (doc) => {
        doc.classes = [];
      },
      want: "classes must be an object",
    },
    {
      name: "class value not string",
      mutate: (doc) => {
        doc.classes["updates.public"] = 42;
      },
      want: "invalid profile name",
    },
  ];

  for (const tc of cases) {
    const doc = exampleDoc();
    tc.mutate(doc);
    const errors = route.validateRoutingConfig(doc);
    assert.ok(errors.length > 0, `${tc.name} should produce validation errors`);
    assert.ok(
      errors.some((message) => message.includes(tc.want)),
      `${tc.name}: errors ${JSON.stringify(errors)} should include ${JSON.stringify(tc.want)}`,
    );
  }

  assert.deepEqual(route.validateRoutingConfig([]), ["routing document must be a JSON object"]);
  assert.deepEqual(route.validateRoutingConfig(null), ["routing document must be a JSON object"]);
  assert.ok(route.validateRoutingConfig({ profiles: {}, classes: {} }).length > 0);
});

test("validateRoutingConfig allows revision omitted and non-object classes omitted", () => {
  const doc = exampleDoc();
  delete doc.revision;
  assert.deepEqual(route.validateRoutingConfig(doc), []);
  assert.equal(route.resolveClasses(doc)["updates.public"].profile, "new");
});

test("applySetToConfig computes affected classes and bumps revision", () => {
  const doc = exampleDoc();
  const single = route.applySetToConfig(doc, "updates.public", "legacy");
  assert.equal(single.revision, 2);
  assert.deepEqual(single.affected, ["updates.public"]);
  assert.equal(single.config.classes["updates.public"], "legacy");
  assert.equal(single.config.classes["updates.admin"], "new");
  assert.deepEqual(route.validateRoutingConfig(single.config), []);
  // Input document is not mutated.
  assert.equal(doc.classes["updates.public"], "new");
  assert.equal(doc.revision, 1);

  // all = classes whose upstream defines the profile.
  const partial = exampleDoc();
  for (const upstream of route.UPSTREAMS) {
    if (upstream !== "updates") {
      delete partial.profiles[upstream].blue;
    }
  }
  assert.deepEqual(route.validateRoutingConfig(partial), []);
  const allBlue = route.applySetToConfig(partial, "all", "blue");
  assert.deepEqual(
    [...allBlue.affected].sort(),
    ["updates.admin", "updates.public", "updates.webhook"].sort(),
  );
  for (const cls of allBlue.affected) {
    assert.equal(allBlue.config.classes[cls], "blue");
  }

  assert.throws(
    () => route.applySetToConfig(partial, "all", "nothing"),
    /not defined for any upstream/,
  );
  assert.throws(
    () => route.applySetToConfig(doc, "updates.public", "nothing"),
    /not defined for upstream/,
  );
  assert.throws(() => route.applySetToConfig(doc, "unknown.class", "new"), /unknown route class/);
  assert.throws(() => route.applySetToConfig(doc, "updates.public", "Bad"), /invalid profile name/);
});

test("applySetSlotToConfig validates upstream/profile/URL and updates profiles", () => {
  const doc = exampleDoc();
  const result = route.applySetSlotToConfig(doc, "updates", "blue", "http://updates-blue-new:8082");
  assert.equal(result.revision, 2);
  assert.equal(result.config.profiles.updates.blue, "http://updates-blue-new:8082");
  assert.equal(result.config.profiles.updates.new, doc.profiles.updates.new);
  assert.deepEqual(result.config.classes, doc.classes);
  assert.deepEqual(route.validateRoutingConfig(result.config), []);

  const added = route.applySetSlotToConfig(
    doc,
    "mirrors",
    "canary",
    "https://mirrors-canary.example/base",
  );
  assert.equal(added.config.profiles.mirrors.canary, "https://mirrors-canary.example/base");

  assert.throws(
    () => route.applySetSlotToConfig(doc, "sponsors", "new", "http://x:1"),
    /unknown upstream/,
  );
  assert.throws(
    () => route.applySetSlotToConfig(doc, "updates", "Bad", "http://x:1"),
    /invalid profile name/,
  );
  assert.throws(
    () => route.applySetSlotToConfig(doc, "updates", "blue", "ftp://x:1"),
    /invalid URL/,
  );
  assert.throws(
    () => route.applySetSlotToConfig(doc, "updates", "blue", "http://u:p@x:1"),
    /credentials/,
  );
});

test("atomic set rewrites JSON, bumps revision, appends history and leaves no temp files", async (t) => {
  silenceConsole(t);
  const dir = makeTempDir(t);
  const file = path.join(dir, "routing.json");
  const history = path.join(dir, "routing-history.jsonl");
  fs.copyFileSync(route.EXAMPLE_ROUTING_FILE, file);

  const { opts } = route.parseArgs([
    "--file",
    file,
    "--history",
    history,
    "set",
    "updates.public",
    "legacy",
  ]);
  opts.noVerify = true;
  opts.noWait = true;
  const code = await route.runSet(opts, "updates.public", "legacy");
  assert.equal(code, 0);

  const updated = route.loadRoutingConfig(file);
  assert.equal(updated.revision, 2);
  assert.equal(updated.classes["updates.public"], "legacy");
  assert.equal(updated.classes["updates.admin"], "new");
  assert.equal(updated.profiles.updates.new, exampleDoc().profiles.updates.new);
  assert.deepEqual(route.validateRoutingConfig(updated), []);

  const historyLines = fs
    .readFileSync(history, "utf8")
    .trim()
    .split("\n")
    .map((line) => JSON.parse(line));
  assert.equal(historyLines.length, 1);
  const entry = historyLines[0];
  assert.equal(entry.action, "set");
  assert.deepEqual(entry.classes, ["updates.public"]);
  assert.equal(entry.profile, "legacy");
  assert.equal(entry.revision, 2);
  assert.ok(typeof entry.time === "string" && !Number.isNaN(Date.parse(entry.time)));
  assert.ok(typeof entry.user === "string" && entry.user.length > 0);

  const tempFiles = fs.readdirSync(dir).filter((name) => name.includes(".tmp-"));
  assert.deepEqual(tempFiles, []);
});

test("set via --no-wait option and direct opts works and records history each time", async (t) => {
  silenceConsole(t);
  const dir = makeTempDir(t);
  const file = path.join(dir, "routing.json");
  const history = path.join(dir, "custom-history.jsonl");
  fs.copyFileSync(route.EXAMPLE_ROUTING_FILE, file);

  const first = await route.runSet(
    { file, gateway: route.DEFAULT_GATEWAY, history, noVerify: true, noWait: true },
    "updates.public",
    "legacy",
  );
  assert.equal(first, 0);
  const second = await route.runSet(
    { file, gateway: route.DEFAULT_GATEWAY, history, noVerify: true, noWait: true },
    "updates.public",
    "new",
  );
  assert.equal(second, 0);
  const updated = route.loadRoutingConfig(file);
  assert.equal(updated.revision, 3);
  assert.equal(updated.classes["updates.public"], "new");
  const lines = fs
    .readFileSync(history, "utf8")
    .trim()
    .split("\n")
    .map((line) => JSON.parse(line));
  assert.equal(lines.length, 2);
  assert.equal(lines[1].revision, 3);
  assert.equal(lines[1].profile, "new");
});

test("health checks try candidate paths per upstream and accept 2xx only", async (t) => {
  const seen = [];
  const updates = await startServer((req, res) => {
    seen.push(req.url);
    if (req.url === "/api/health") {
      res.writeHead(404).end("missing");
      return;
    }
    if (req.url === "/healthz") {
      res.writeHead(200).end("ok");
      return;
    }
    res.writeHead(500).end("unexpected");
  });
  t.after(updates.close);

  const result = await route.checkUrlHealth(updates.url, "updates");
  assert.equal(result.ok, true);
  assert.equal(result.path, "/healthz");
  assert.equal(result.status, 200);
  assert.equal(result.attempts.length, 2);
  assert.equal(result.attempts[0].status, 404);
  assert.deepEqual(seen, ["/api/health", "/healthz"]);

  const assets = await startServer((req, res) => {
    if (req.url === "/healthz") {
      res.writeHead(404).end("missing");
      return;
    }
    if (req.url === "/api/health") {
      res.writeHead(200).end("ok");
      return;
    }
    res.writeHead(500).end("unexpected");
  });
  t.after(assets.close);
  const assetsResult = await route.checkUrlHealth(assets.url, "assets");
  assert.equal(assetsResult.ok, true);
  assert.equal(assetsResult.path, "/api/health");

  const announcements = await startServer((req, res) => {
    if (req.url === "/healthz") {
      res.writeHead(404).end("missing");
      return;
    }
    if (req.url === "/api/public/announcements?version=0.0.0&channel=stable") {
      res.writeHead(200).end("ok");
      return;
    }
    res.writeHead(500).end("unexpected");
  });
  t.after(announcements.close);
  const announcementsResult = await route.checkUrlHealth(announcements.url, "announcements");
  assert.equal(announcementsResult.ok, true);
  assert.equal(announcementsResult.path, "/api/public/announcements?version=0.0.0&channel=stable");

  const axoadmin = await startServer((req, res) => {
    if (req.url === "/api/health") {
      res.writeHead(204).end();
      return;
    }
    res.writeHead(404).end();
  });
  t.after(axoadmin.close);
  const axoadminResult = await route.checkUrlHealth(axoadmin.url, "axoadmin");
  assert.equal(axoadminResult.ok, true);
  assert.equal(axoadminResult.status, 204);

  const failing = await startServer((req, res) => {
    res.writeHead(503).end("down");
  });
  t.after(failing.close);
  const failingResult = await route.checkUrlHealth(failing.url, "mirrors");
  assert.equal(failingResult.ok, false);
  assert.equal(failingResult.attempts.length, 1);
  assert.ok(failingResult.error.includes("/healthz"));
  assert.ok(route.formatHealthResult(failingResult).startsWith("FAIL"));
  assert.ok(route.formatHealthResult(result).startsWith("OK"));
});

test("health checks time out slow upstreams", async (t) => {
  const slow = await startServer((req, res) => {
    // Never respond until the client aborts.
    res.on("close", () => {});
  });
  t.after(slow.close);
  const result = await route.checkUrlHealth(slow.url, "mirrors", { timeoutMs: 80 });
  assert.equal(result.ok, false);
  assert.equal(result.attempts.length, 1);
  assert.match(result.attempts[0].error, /timeout/);
});

test("healthCheckUrls groups by unique URL and unions upstream candidates", async (t) => {
  const server = await startServer((req, res) => {
    if (req.url === "/api/health" || req.url === "/healthz") {
      res.writeHead(200).end("ok");
      return;
    }
    res.writeHead(404).end();
  });
  t.after(server.close);

  const { ok, results } = await route.healthCheckUrls([
    { url: server.url, upstream: "updates" },
    { url: server.url, upstream: "assets" },
    { url: server.url, upstream: "updates" },
  ]);
  assert.equal(ok, true);
  assert.equal(results.length, 1);
  assert.deepEqual(results[0].upstreams, ["updates", "assets"]);
});

test("runSet verifies targets before writing and aborts on failure", async (t) => {
  silenceConsole(t);
  const dir = makeTempDir(t);
  const file = path.join(dir, "routing.json");
  const history = path.join(dir, "routing-history.jsonl");

  const healthy = await startServer((req, res) => {
    if (req.url === "/api/health") {
      res.writeHead(404).end();
      return;
    }
    if (req.url === "/healthz") {
      res.writeHead(200).end("ok");
      return;
    }
    res.writeHead(404).end();
  });
  t.after(healthy.close);
  const broken = await startServer((req, res) => {
    res.writeHead(500).end("down");
  });
  t.after(broken.close);

  const doc = exampleDoc();
  doc.profiles.updates.legacy = healthy.url;
  doc.profiles.updates.green = broken.url;
  fs.writeFileSync(file, `${JSON.stringify(doc, null, 2)}\n`);

  const opts = {
    file,
    gateway: "http://127.0.0.1:1",
    history,
    noVerify: false,
    noWait: true,
  };

  const failed = await route.runSet(opts, "updates.public", "green");
  assert.equal(failed, 1);
  assert.equal(route.loadRoutingConfig(file).revision, 1);
  assert.equal(fs.existsSync(history), false);

  const succeeded = await route.runSet(opts, "updates.public", "legacy");
  assert.equal(succeeded, 0);
  const updated = route.loadRoutingConfig(file);
  assert.equal(updated.revision, 2);
  assert.equal(updated.classes["updates.public"], "legacy");
});

test("runSetSlot verifies new target unless --no-verify and writes history", async (t) => {
  silenceConsole(t);
  const dir = makeTempDir(t);
  const file = path.join(dir, "routing.json");
  const history = path.join(dir, "routing-history.jsonl");
  fs.copyFileSync(route.EXAMPLE_ROUTING_FILE, file);

  const updates = await startServer((req, res) => {
    if (req.url === "/api/health") {
      res.writeHead(200).end("ok");
      return;
    }
    res.writeHead(404).end();
  });
  t.after(updates.close);
  const broken = await startServer((req, res) => {
    res.writeHead(503).end("down");
  });
  t.after(broken.close);

  const opts = {
    file,
    gateway: "http://127.0.0.1:1",
    history,
    noVerify: false,
    noWait: true,
  };

  const failed = await route.runSetSlot(opts, "updates", "canary", broken.url);
  assert.equal(failed, 1);
  assert.equal(route.loadRoutingConfig(file).revision, 1);
  assert.equal(fs.existsSync(history), false);

  const succeeded = await route.runSetSlot(opts, "updates", "canary", updates.url);
  assert.equal(succeeded, 0);
  const updated = route.loadRoutingConfig(file);
  assert.equal(updated.revision, 2);
  assert.equal(updated.profiles.updates.canary, updates.url);
  const entry = JSON.parse(fs.readFileSync(history, "utf8").trim());
  assert.equal(entry.action, "set-slot");
  assert.equal(entry.upstream, "updates");
  assert.equal(entry.profile, "canary");
  assert.equal(entry.url, updates.url);
  assert.equal(entry.revision, 2);

  const skipped = await route.runSetSlot(
    { ...opts, noVerify: true },
    "assets",
    "canary",
    "http://127.0.0.1:1",
  );
  assert.equal(skipped, 0);
  assert.equal(route.loadRoutingConfig(file).profiles.assets.canary, "http://127.0.0.1:1");
  assert.equal(route.loadRoutingConfig(file).revision, 3);
});

test("gateway status fetch and reload wait poll until revision catches up", async (t) => {
  let revision = 1;
  const gateway = await startServer((req, res) => {
    if (req.url !== "/internal/routing") {
      res.writeHead(404).end();
      return;
    }
    res.writeHead(200, { "content-type": "application/json" }).end(
      JSON.stringify({
        enabled: true,
        source: "/etc/axl-cloud/routing.json",
        revision,
        loaded_at: "2027-01-01T00:00:00Z",
        last_error: "",
        classes: {},
      }),
    );
  });
  t.after(gateway.close);

  const status = await route.fetchGatewayStatus(gateway.url);
  assert.equal(status.revision, 1);

  setTimeout(() => {
    revision = 2;
  }, 60);
  const result = await route.waitForGatewayRevision(gateway.url, 2, {
    timeoutMs: 1000,
    intervalMs: 15,
  });
  assert.equal(result.ok, true);
  assert.equal(result.reachable, true);
  assert.equal(result.status.revision, 2);
});

test("gateway reload wait distinguishes unreachable from reachable timeout", async (t) => {
  const stale = await startServer((req, res) => {
    res.writeHead(200, { "content-type": "application/json" }).end(
      JSON.stringify({
        enabled: true,
        revision: 1,
        classes: {},
      }),
    );
  });
  t.after(stale.close);

  const timedOut = await route.waitForGatewayRevision(stale.url, 5, {
    timeoutMs: 120,
    intervalMs: 15,
  });
  assert.equal(timedOut.ok, false);
  assert.equal(timedOut.reachable, true);
  assert.equal(timedOut.timedOut, true);
  assert.equal(timedOut.status.revision, 1);

  const unreachable = await route.waitForGatewayRevision("http://127.0.0.1:1", 2, {
    timeoutMs: 200,
    intervalMs: 15,
    fetchImpl: async () => {
      throw new Error("connect ECONNREFUSED");
    },
  });
  assert.equal(unreachable.ok, false);
  assert.equal(unreachable.reachable, false);
  assert.match(unreachable.error, /unreachable|ECONNREFUSED/);

  const errorServer = await startServer((req, res) => {
    res.writeHead(500).end("boom");
  });
  t.after(errorServer.close);
  await assert.rejects(() => route.fetchGatewayStatus(errorServer.url), /HTTP 500/);

  const badJson = await startServer((req, res) => {
    res.writeHead(200, { "content-type": "application/json" }).end("not json");
  });
  t.after(badJson.close);
  await assert.rejects(() => route.fetchGatewayStatus(badJson.url), /invalid JSON/);
});

test("runSet waits for gateway reload, warns and exits 0 when unreachable", async (t) => {
  const dir = makeTempDir(t);
  const file = path.join(dir, "routing.json");
  const history = path.join(dir, "routing-history.jsonl");

  const gateway = await startServer((req, res) => {
    res.writeHead(200, { "content-type": "application/json" }).end(
      JSON.stringify({
        enabled: true,
        revision: 2,
        classes: {},
      }),
    );
  });
  t.after(gateway.close);

  silenceConsole(t);
  const opts = {
    file: file,
    gateway: gateway.url,
    history,
    noVerify: true,
    noWait: false,
  };
  fs.copyFileSync(route.EXAMPLE_ROUTING_FILE, file);
  const code = await route.runSet(opts, "updates.public", "legacy");
  assert.equal(code, 0);
  assert.equal(route.loadRoutingConfig(file).revision, 2);

  // Unreachable gateway: warn and still exit 0 after the file is written.
  const unreachableOpts = {
    file,
    gateway: "http://127.0.0.1:1",
    history,
    noVerify: true,
    noWait: false,
  };
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, init) => {
    if (String(url).includes("/internal/routing") && String(url).startsWith("http://127.0.0.1:1")) {
      throw new Error("connect ECONNREFUSED");
    }
    return originalFetch(url, init);
  };
  t.after(() => {
    globalThis.fetch = originalFetch;
  });
  const unreachableCode = await route.runSet(unreachableOpts, "updates.public", "new");
  assert.equal(unreachableCode, 0);
  assert.equal(route.loadRoutingConfig(file).revision, 3);
});

test("runVerify reports missing profile and checks targets", async (t) => {
  silenceConsole(t);
  const dir = makeTempDir(t);
  const file = path.join(dir, "routing.json");
  const updates = await startServer((req, res) => {
    res.writeHead(200).end("ok");
  });
  t.after(updates.close);
  const doc = exampleDoc();
  for (const upstream of route.UPSTREAMS) {
    doc.profiles[upstream].new = updates.url;
  }
  fs.writeFileSync(file, `${JSON.stringify(doc, null, 2)}\n`);

  const opts = {
    file,
    gateway: "http://127.0.0.1:1",
    history: path.join(dir, "h.jsonl"),
    noVerify: false,
    noWait: false,
  };
  const ok = await route.runVerify(opts, "updates.public", "new");
  assert.equal(ok, 0);

  const missing = await route.runVerify(opts, "updates.public", "canary");
  assert.equal(missing, 1);

  const allOk = await route.runVerify(opts, "all", "new");
  assert.equal(allOk, 0);
});

test("CLI help, init, list, verify, set and set-slot exit codes", (t) => {
  const help = runCli(["--help"]);
  assert.equal(help.status, 0);
  assert.match(help.stdout, /Commands:/);
  assert.match(help.stdout, /set-slot/);

  const dir = makeTempDir(t);
  const file = path.join(dir, "routing.json");
  const history = path.join(dir, "routing-history.jsonl");

  const init = runCli(["--file", file, "init"]);
  assert.equal(init.status, 0, init.stderr);
  assert.deepEqual(JSON.parse(fs.readFileSync(file, "utf8")), exampleDoc());

  const initAgain = runCli(["--file", file, "init"]);
  assert.notEqual(initAgain.status, 0);
  assert.match(initAgain.stderr, /--force/);

  const forced = runCli(["--file", file, "init", "--force"]);
  assert.equal(forced.status, 0, forced.stderr);

  const list = runCli(["--file", file, "list"]);
  assert.equal(list.status, 0, list.stderr);
  assert.match(list.stdout, /upstreams\/profiles:/);
  assert.match(list.stdout, /updates\.public/);

  const verifyMissing = runCli(["--file", file, "verify", "updates.public", "canary"]);
  assert.equal(verifyMissing.status, 1);
  assert.match(verifyMissing.stdout, /FAIL updates\.public/);

  const set = runCli([
    "--file",
    file,
    "--history",
    history,
    "set",
    "updates.public",
    "legacy",
    "--no-verify",
    "--no-wait",
  ]);
  assert.equal(set.status, 0, set.stderr);
  const updated = route.loadRoutingConfig(file);
  assert.equal(updated.revision, 2);
  assert.equal(updated.classes["updates.public"], "legacy");

  const setSlotBadUrl = runCli([
    "--file",
    file,
    "set-slot",
    "updates",
    "canary",
    "ftp://bad",
    "--no-verify",
    "--no-wait",
  ]);
  assert.equal(setSlotBadUrl.status, 1);
  assert.match(setSlotBadUrl.stderr, /invalid URL/);

  const setSlot = runCli([
    "--file",
    file,
    "--history",
    history,
    "set-slot",
    "updates",
    "canary",
    "http://127.0.0.1:1",
    "--no-verify",
    "--no-wait",
  ]);
  assert.equal(setSlot.status, 0, setSlot.stderr);
  const afterSlot = route.loadRoutingConfig(file);
  assert.equal(afterSlot.revision, 3);
  assert.equal(afterSlot.profiles.updates.canary, "http://127.0.0.1:1");
});

test("main returns usage errors and status works against fake gateway", async (t) => {
  silenceConsole(t);
  const dir = makeTempDir(t);
  const file = path.join(dir, "routing.json");
  fs.copyFileSync(route.EXAMPLE_ROUTING_FILE, file);

  const gateway = await startServer((req, res) => {
    res.writeHead(200, { "content-type": "application/json" }).end(
      JSON.stringify({
        enabled: true,
        source: file,
        revision: 1,
        loaded_at: "2027-01-01T00:00:00Z",
        last_error: "",
        classes: route.resolveClasses(exampleDoc()),
      }),
    );
  });
  t.after(gateway.close);

  const statusCode = await route.main(["--file", file, "--gateway", gateway.url, "status"]);
  assert.equal(statusCode, 0);
  const mismatchGateway = await startServer((req, res) => {
    res.writeHead(200, { "content-type": "application/json" }).end(
      JSON.stringify({
        enabled: true,
        revision: 99,
        loaded_at: "2027-01-01T00:00:00Z",
        last_error: "",
        classes: {},
      }),
    );
  });
  t.after(mismatchGateway.close);
  const mismatchCode = await route.main([
    "--file",
    file,
    "--gateway",
    mismatchGateway.url,
    "status",
  ]);
  assert.equal(mismatchCode, 0);

  assert.equal(await route.main(["--file", file, "nope"]), 2);
  assert.equal(await route.main(["--file", file]), 2);
  assert.equal(
    route.parseArgs(["--file", file]).opts.history,
    path.join(dir, "routing-history.jsonl"),
  );
});

test("gatewayProbeFetch probes targets through the gateway and falls back on 404/unreachable", async (t) => {
  const probed = [];
  const gateway = await startServer((req, res) => {
    const parsed = new URL(req.url, "http://gateway.local");
    if (parsed.pathname !== "/internal/probe") {
      res.writeHead(404).end();
      return;
    }
    const target = parsed.searchParams.get("url");
    probed.push(target);
    const targetPath = new URL(target).pathname;
    if (target.startsWith("http://ghost:8082")) {
      res
        .writeHead(200, { "content-type": "application/json" })
        .end(JSON.stringify({ ok: false, status: 0, error: "dial tcp: no such host" }));
      return;
    }
    if (targetPath === "/api/health") {
      res
        .writeHead(200, { "content-type": "application/json" })
        .end(JSON.stringify({ ok: false, status: 404 }));
      return;
    }
    res
      .writeHead(200, { "content-type": "application/json" })
      .end(JSON.stringify({ ok: true, status: 200 }));
  });
  t.after(gateway.close);

  const fetchImpl = route.gatewayProbeFetch(gateway.url);
  const healthy = await route.checkUrlHealth("http://updates:8082", "updates", { fetchImpl });
  assert.equal(healthy.ok, true);
  assert.equal(healthy.path, "/healthz");
  assert.equal(healthy.status, 200);
  assert.ok(probed.some((target) => target === "http://updates:8082/api/health"));
  assert.ok(probed.some((target) => target === "http://updates:8082/healthz"));

  const unreachable = await route.checkUrlHealth("http://ghost:8082", "updates", { fetchImpl });
  assert.equal(unreachable.ok, false);
  assert.match(unreachable.error, /no such host/);

  const direct = await startServer((req, res) => {
    res.writeHead(200).end("ok");
  });
  t.after(direct.close);
  const legacyGateway = await startServer((req, res) => {
    res.writeHead(404).end("not found");
  });
  t.after(legacyGateway.close);
  const fallback = await route.checkUrlHealth("127.0.0.1", "updates", {
    fetchImpl: route.gatewayProbeFetch(legacyGateway.url),
  });
  assert.equal(fallback.ok, false); // no server on port 80, proves 404 got a direct attempt
  const fallbackDirect = await route.checkUrlHealth(direct.url, "updates", {
    fetchImpl: route.gatewayProbeFetch(legacyGateway.url),
  });
  assert.equal(fallbackDirect.ok, true);
});

test("runSet verifies compose-internal targets through the gateway probe", async (t) => {
  silenceConsole(t);
  const dir = makeTempDir(t);
  const file = path.join(dir, "routing.json");
  const history = path.join(dir, "routing-history.jsonl");
  const probed = [];
  const gateway = await startServer((req, res) => {
    const parsed = new URL(req.url, "http://gateway.local");
    if (parsed.pathname !== "/internal/probe") {
      res.writeHead(404).end();
      return;
    }
    const target = parsed.searchParams.get("url");
    probed.push(target);
    res
      .writeHead(200, { "content-type": "application/json" })
      .end(JSON.stringify({ ok: true, status: 200 }));
  });
  t.after(gateway.close);

  const doc = exampleDoc();
  assert.equal(doc.profiles.updates.new, "http://updates:8082");
  fs.writeFileSync(file, `${JSON.stringify(doc, null, 2)}\n`);

  const code = await route.runSet(
    {
      file,
      gateway: gateway.url,
      history,
      noVerify: false,
      noWait: true,
    },
    "updates.public",
    "new",
  );
  assert.equal(code, 0);
  assert.ok(probed.length > 0);
  assert.ok(probed.every((target) => target.startsWith("http://updates:8082/")));
  assert.equal(route.loadRoutingConfig(file).revision, 2);
});
