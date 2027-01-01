<!-- SPDX-FileCopyrightText: 2026 Axolotl Team -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# Security service (`@axl-cloud/security`)

Go 1.27 + Echo v5 service (via `packages/go/servicekit`) that distributes a
versioned, Ed25519-signed "security & compatibility list" and hosts the
administration API for advisories and local-evaluation rules.

Launchers fetch `GET /v1/security/feed` independently of update checks (only
declaring a request source and launcher version — it works with auto-update
disabled), verify the signature locally, evaluate the rules against each game
instance and act on the highest matching action (`warn`, `block_install`,
`block_launch`). The wire contract is
`packages/contracts/spec/security.v1.yaml`.

## Configuration

All configuration comes from environment variables. `SERVICE_*`, `LOG_LEVEL`,
`ADMIN_TOKEN`, `HTTP_ADDR` and `INTERNAL_ADDR` follow the shared `servicekit`
conventions; optional `OIDC_*` variables enable OIDC role-based admin
authorization (`security` role, with static `ADMIN_TOKEN` as break-glass
fallback).

| Variable                           | Default        | Notes                                                                                                                                                                                                                                            |
| ---------------------------------- | -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `SERVICE_NAME`                     | `axl-security` | Service name used in logs, health and metrics.                                                                                                                                                                                                   |
| `SECURITY_HTTP_ADDR` / `HTTP_ADDR` | `:8085`        | Public listener (`SECURITY_HTTP_ADDR` wins).                                                                                                                                                                                                     |
| `INTERNAL_ADDR`                    | `:9095`        | Internal `/metrics` listener; set empty to disable.                                                                                                                                                                                              |
| `DATABASE_URL`                     | empty          | PostgreSQL DSN. Empty → in-memory store + warning (dev/tests only, data is not persisted). The service runs embedded goose migrations on startup; `go run ./cmd/security migrate` applies them only.                                             |
| `ADMIN_TOKEN`                      | empty          | Static break-glass admin bearer token (full admin). Empty and OIDC disabled → admin routes respond `503 admin_auth_unconfigured`.                                                                                                                |
| `OIDC_*`                           | empty          | Optional OIDC access-token authorization (`OIDC_ISSUER`, `OIDC_AUDIENCE`, `OIDC_JWKS_URL`, `OIDC_ROLE_CLAIM`, `OIDC_ROLE_MAP`, `OIDC_DEFAULT_ROLES`); admin routes require role `security` (or `admin`). See `packages/go/servicekit/README.md`. |
| `SECURITY_SIGNING_KEY`             | empty          | 32-byte Ed25519 seed as 64 hex chars or base64url (with or without padding). Malformed values fail startup.                                                                                                                                      |
| `SECURITY_SIGNING_KEY_FILE`        | empty          | Path to a file containing the same seed format (surrounding whitespace ignored, max 4 KiB). Used only when `SECURITY_SIGNING_KEY` is unset. Prefer this over the env variable in production.                                                     |
| `SECURITY_KEY_ID`                  | derived        | Key identifier sent in the feed. Default: `key-<first 8 hex chars of SHA-256(public key)>`. Explicit values must match `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`.                                                                                      |
| `SECURITY_PREVIOUS_PUBLIC_KEYS`    | empty          | Optional JSON object `{"<old-key-id>":"<base64 32-byte Ed25519 public key>"}` kept for rotation verification (`signing.Signer.VerifyFeed`). Not embedded in the signed feed (the contract forbids extra feed fields).                            |
| `SECURITY_FEED_MAX_AGE`            | `1h`           | Go duration (or positive integer seconds). Caps the feed `Cache-Control` freshness hints (see below). Must be positive.                                                                                                                          |
| `LOG_LEVEL`                        | `info`         | `debug`, `info`, `warn` or `error`.                                                                                                                                                                                                              |
| `SERVICE_VERSION`                  | empty          | Deployed version reported by `/healthz`.                                                                                                                                                                                                         |

### Generating a signing seed

The seed is the 32-byte Ed25519 seed (not the 64-byte expanded private key),
e.g. what `libsodium`'s `crypto_sign_seed_keypair` expects:

```sh
# Hex (64 characters), accepted directly:
openssl rand -hex 32

# Base64url (43/44 characters). Note: plain `openssl rand -base64 32`
# uses the standard alphabet (+ /) which this service rejects; convert it:
openssl rand -base64 32 | tr '+/' '-_' | tr -d '='

# Write to a key file and point SECURITY_SIGNING_KEY_FILE at it:
openssl rand -base64 32 | tr '+/' '-_' | tr -d '=' > /etc/axl-security/signing.key
chmod 600 /etc/axl-security/signing.key
```

If neither `SECURITY_SIGNING_KEY` nor `SECURITY_SIGNING_KEY_FILE` is set, the
service generates an ephemeral key at startup and logs a prominent warning
(`EPHEMERAL Ed25519 signing key`). Never use an ephemeral key in production:
`key_id` and feed signatures change on every restart.

### Key rotation

1. Generate a new seed and set `SECURITY_SIGNING_KEY` (or the key file) and a
   new `SECURITY_KEY_ID`.
2. Move the previous key id and its **public** key into
   `SECURITY_PREVIOUS_PUBLIC_KEYS` (standard base64 with padding recommended;
   unpadded/base64url are also accepted):
   `{"prod-2026":"<base64 public key>"}`. The current key id must not appear in
   this map.
3. Restart the service. New feeds are signed with the new key and carry the new
   `key_id`; `signing.Signer.VerifyFeed` and `signing.VerifyFeed` accept the
   current and previous public keys.
4. Ship launchers with both public keys pinned (keyed by `key_id`), then remove
   the retired entry from `SECURITY_PREVIOUS_PUBLIC_KEYS` once all launchers
   trust the new key.

`SignedSecurityFeed` has `additionalProperties: false` and no
`previous_key_ids` field in `security.v1.yaml`, so previous key ids are not
included in the feed. Distribute public keys/key ids out of band with launcher
releases.

## Public feed: `GET` / `HEAD` `/v1/security/feed`

### Client context

The caller must declare both values, either as headers or as query parameters
(query is the fallback, headers win when both are supplied):

| Value            | Header                   | Query              | Validation                                                                                        |
| ---------------- | ------------------------ | ------------------ | ------------------------------------------------------------------------------------------------- |
| Request source   | `X-Axl-Source`           | `source`           | 1–64 printable non-whitespace characters (e.g. `auto`, `manual`, `website`, `mirror`, `unknown`). |
| Launcher version | `X-Axl-Launcher-Version` | `launcher_version` | 1–64 printable non-whitespace characters (for example `1.10.0` or `2.0.0-beta.1+build`).          |

Missing or invalid context returns `400` with the shared envelope and code
`invalid_client_context`. The schema only bounds the launcher version length
(no pattern), so the service deliberately does not enforce strict SemVer there
to avoid blocking legacy launchers; values with whitespace/control characters
or longer than 64 characters are rejected. The context does not alter the feed
body.

### Response

- `200 OK`: signed feed (`application/json; charset=utf-8`).
- `304 Not Modified`: matching `If-None-Match` against the strong ETag.
- `Content-Type`, `ETag` (strong SHA-256 of the response bytes), `Cache-Control`
  and CORS `Access-Control-Allow-Origin: *` on success and 304. `OPTIONS`
  preflight requests return `204`.
- `Cache-Control: public, max-age=60, s-maxage=300, stale-while-revalidate=600`
  by default. `SECURITY_FEED_MAX_AGE` caps each directive:
  `max-age=min(60s, max_age)`, `s-maxage=min(300s, max_age)`,
  `stale-while-revalidate=min(600s, max_age)`.

Feed contents (deterministic, sorted by id):

- `rules_revision`: decimal string; monotonic feed revision stored in
  `security.feed_meta.rules_revision`. It starts at `0` and increments by
  exactly one on every advisory or rule mutation (including cascade revokes,
  which count once for the transaction).
- `issued_at`: RFC 3339 timestamp of the last content revision
  (`feed_meta.updated_at`, truncated to seconds), **not** the request time.
  Identical revision + content therefore produces identical bytes and ETag.
- `key_id`: current signing key id.
- `advisories`: **all** advisories in every status (`active`, `revised`,
  `revoked`) so clients can display revisions and reconcile revocations;
  `revised_at`/`revoked_at` are omitted while unset.
- `rules`: **active** rules of non-revoked advisories only. Revoked rules and
  rules of revoked advisories are omitted. The feed is a complete snapshot:
  launchers must drop any previously seen rule that is absent from the latest
  feed (false-positive correction). The `SecurityRule` schema has no `status`
  field, so omission is the only way to express rule revocation.
- `signature`: standard base64 (with padding) Ed25519 signature over the
  canonical payload (see below).

A signature covers the **entire** feed; clients must reject unsigned or
invalid feeds and may cache the response using the ETag.

### Canonical JSON and signature verification

The canonical JSON profile is a deterministic subset of RFC 8785 (JCS) that
covers everything in the feed:

1. UTF-8, no BOM, no insignificant whitespace.
2. Object keys sorted lexicographically by UTF-8 bytes (all feed keys are
   ASCII, so byte order and code point order coincide).
3. Arrays keep their order.
4. Strings use minimal RFC 8259 escaping: `"` → `\"`, `\` → `\\`,
   U+0008 → `\b`, U+0009 → `\t`, U+000A → `\n`, U+000C → `\f`,
   U+000D → `\r`, any other code point below U+0020 → `\u00xx` (lowercase
   hex). All other characters — including `<`, `>`, `&`, U+2028 and U+2029 —
   are emitted as raw UTF-8.
5. No feed field uses JSON numbers, booleans or null; the encoder passes
   validated number literals through unchanged if ever used.

Signing input: parse the feed object, **remove the `signature` member**, encode
the remaining object with the canonical profile and sign those bytes with
Ed25519 (`ed25519.Sign(privateKey, canonicalPayload)`). The response body is the
canonical JSON of the full feed document including `signature`, so the
canonical signing input is also the response bytes with the `"signature"`
member removed. `signature` is standard base64 (`base64.StdEncoding`), 64
decoded bytes.

Reference verification outline (see `internal/signing` for the complete Go
implementation, including `VerifyFeed` and `CanonicalPayloadFromFeed`):

```go
// feedBody: raw response body from GET /v1/security/feed.
// pub: pinned Ed25519 public key for doc["key_id"].
var doc map[string]any
dec := json.NewDecoder(bytes.NewReader(feedBody))
dec.UseNumber()
if err := dec.Decode(&doc); err != nil { return err }

sig, err := base64.StdEncoding.DecodeString(doc["signature"].(string))
if err != nil || len(sig) != ed25519.SignatureSize { return errors.New("bad signature") }
delete(doc, "signature")

canonical, err := canonicalJSON(doc) // rules 1-5 above
if err != nil { return err }
if !ed25519.Verify(pub, canonical, sig) { return errors.New("invalid feed signature") }
```

The repository tests verify the signature with `crypto/ed25519` directly,
check that the response bytes are canonical, and check that the payload is
stable for identical revisions.

## Rule expression DSL

`RuleExpr` (from `security.v1.yaml`) is recursive; every object contains
exactly one of four variants:

```json
{ "all": [ RuleExpr, ... ] }
{ "any": [ RuleExpr, ... ] }
{ "not": RuleExpr }
{ "predicate": {
    "component": "minecraft" | "loader" | "mod",
    "loader_type": "fabric|forge|neoforge|quilt|liteloader|rift",   // required iff component = loader
    "mod_id": "example-mod",                                        // required iff component = mod
    "version_range": ">=1.20.1 <1.21.0"
} }
```

Validation rules:

- `all` / `any` arrays must be non-empty; `not` takes exactly one child.
- Maximum nesting depth: 32 levels (root = 1). Maximum total expression nodes
  (including leaf predicates): 256.
- No unknown fields, duplicate keys or `null` values at any level.
- `component` is one of `minecraft`, `loader`, `mod`.
- `loader_type` is **required** when `component` is `loader` (per contract
  description), forbidden otherwise, and restricted to the allowlist
  `fabric`, `forge`, `neoforge`, `quilt`, `liteloader`, `rift`.
- `mod_id` is required when `component` is `mod`, forbidden otherwise, and must
  match `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`.
- `version_range` is required, at most 256 characters, and must pass the
  strict range parser below.

Evaluation semantics against an inventory
`{minecraft:{version}, loader?:{type,version}, mods?:[{id,version}]}`:

- `predicate.component = minecraft`: matches the instance's Minecraft version.
- `predicate.component = loader`: requires an installed loader whose `type`
  equals `loader_type` case-insensitively (for example `Fabric` matches
  `fabric`) and whose version satisfies `version_range`. A missing loader never
  matches.
- `predicate.component = mod`: true if **any** installed mod has an `id` equal
  to `mod_id` case-insensitively (ASCII mod ids, exact match otherwise) **and**
  a version satisfying `version_range`. Other mods are ignored.
- `all`: every child matches; `any`: at least one child matches; `not`:
  inverts its child.
- `version_range`: evaluated with strict SemVer 2.0.0 precedence; build
  metadata is ignored for comparison. Component versions in inventories must
  be strict SemVer 2.0.0 (`1.20.1`, `0.15.0-beta.2+build`); a component whose
  version is not strict SemVer (e.g. snapshot `23w31a`) simply never matches a
  version range.

### `version_range` grammar

Whitespace-separated comparators are combined with AND; `||` separates OR alternatives
(max 16). Each comparator supports:

- exact full version: `1.2.3`, `=1.2.3` (build metadata allowed and ignored);
- comparators: `>`, `>=`, `<`, `<=`, `=`;
- caret and tilde: `^1.2.3`, `^0.2.3`, `~1.2.3`;
- partial/wildcard shorthands: `1`, `1.2`, `1.2.x`, `1.x`, `*` (wildcards only
  in trailing position);
- hyphen ranges with full strict SemVer endpoints:
  `1.20.1 - 1.20.4` (inclusive `>=1.20.1 <=1.20.4`).

Not accepted (returns `validation_failed` with `details.reason =
"invalid_version_range"`): empty ranges, leading `v`, `!=`, `=>`, `=<`, `~>`,
comma-separated AND, loose/partial SemVer in hyphen endpoints, malformed
prerelease/build identifiers, leading zeros, unsupported characters or length
over 256.

Prerelease versions follow npm-style semantics (via
`github.com/Masterminds/semver/v3`): a version with a prerelease tag only
matches an OR alternative that contains at least one comparator with a
prerelease tag. For example `>=2.0.0-beta.1 <2.0.0` matches `2.0.0-beta.2`,
while `>=2.0.0 <2.1.0` does not match `2.1.0-alpha.1`. Add an explicit
prerelease bound when prereleases should be matched.

### Action priority

When multiple rules match an instance, the launcher (and the admin dry-run)
uses the highest-priority action:

`block_launch` (3) > `block_install` (2) > `warn` (1)

### Shared evaluation test vectors

`packages/contracts/testdata/security-eval-vectors.json` is the shared contract
for launcher evaluators. The security test suite loads it directly
(`internal/domain/vectors_test.go`) and runs every case through this service's
evaluator.

```json
{
  "version": 1,
  "cases": [
    {
      "name": "unique-case-name",
      "rule": { "id": "optional-single-rule", "action": "warn", "match": {/* RuleExpr */} },
      "rules": [{ "id": "r1", "action": "block_install", "match": {/* RuleExpr */} }],
      "inventory": {
        "minecraft": { "version": "1.20.1" },
        "loader": { "type": "fabric", "version": "0.15.11" },
        "mods": [{ "id": "example-mod", "version": "1.5.0" }]
      },
      "expected": {
        "matched_rule_ids": ["r1"],
        "action": "block_install",
        "error": "invalid_version_range"
      }
    }
  ]
}
```

- A case provides either `rule` (singular; `id` defaults to `rule` and
  `action` to `warn`) or `rules` (array; each rule needs a unique `id`).
- `inventory.loader` and `inventory.mods` are optional.
- Without `expected.error`: all rule `match` expressions must parse, the rules
  are evaluated against `inventory`, and `expected.matched_rule_ids` must equal
  the matched ids **sorted lexicographically**; `expected.action` is the
  highest-priority matching action or `null` when nothing matches.
- With `expected.error`: parsing the rule must fail with a validation error
  whose reason equals that string (for example `invalid_version_range`).
- `version` is currently `1`.

## Administration API

All `/v1/admin/security/*` routes require role `security` via
`servicekit.RequireRoles("security")`: a valid OIDC access token carrying role
`security` (or `admin`) is accepted, and the static `ADMIN_TOKEN` remains a
constant-time break-glass full-admin fallback. When neither `ADMIN_TOKEN` nor
OIDC is configured, admin routes respond `503 admin_auth_unconfigured`; missing
or invalid credentials → `401 unauthorized` with `WWW-Authenticate`; valid
tokens lacking the role → `403 forbidden` (`insufficient role`). The actor is
`servicekit.Operator(c)` (OIDC `email` claim, fallback `sub`) when present,
otherwise `X-Axl-Operator` (default `admin`, max 128 characters; longer →
`400 invalid_operator`). All admin responses carry `Cache-Control: no-store`.

For Cloudflare Access set `OIDC_ISSUER=https://<team>.cloudflareaccess.com`,
`OIDC_AUDIENCE=<Access app AUD tag>`,
`OIDC_JWKS_URL=https://<team>.cloudflareaccess.com/cdn-cgi/access/certs`, and
either map Access groups via `OIDC_ROLE_MAP`
(e.g. `{"Security Team":["security"]}`) or set
`OIDC_DEFAULT_ROLES=security` when the Access application itself restricts
membership.

Every mutation writes audit rows in `security.audit_logs` atomically with the
change (`actor`, `action`, `entity_type`, `entity_id`, before/after JSON,
`request_id`, `created_at`).

Routes (contract paths unless marked additive):

| Method  | Path                                        | Notes                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| ------- | ------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `GET`   | `/v1/admin/security/advisories`             | Query `status`, `severity`, `limit` (1–100, default 20), `cursor`. Returns `AdvisoryPage` sorted by id; `items` is `[]` when empty, `next_cursor` is `null` on the last page. Includes every status.                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| `POST`  | `/v1/admin/security/advisories`             | Body `AdvisoryWrite` → `201 Advisory`, server-allocated id `adv_<ULID>`, status `active`, revision 1, ETag `"1"`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `PATCH` | `/v1/admin/security/advisories/{id}`        | Body `AdvisoryWrite` replaces the editable document; requires `If-Match`. Active → `revised` (already revised stays `revised`), sets `revised_at`, bumps revision and feed revision. Revoked advisories conflict (`409 revision_conflict`).                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `POST`  | `/v1/admin/security/advisories/{id}/revoke` | Requires `If-Match`; sets `revoked`, `revoked_at`, bumps revision; cascades all active rules of the advisory to `revoked` in the same transaction and bumps the feed revision once. Already revoked → `409 revision_conflict`. Its rules disappear from the public feed while the advisory remains visible with `status: "revoked"`.                                                                                                                                                                                                                                                                                                                         |
| `GET`   | `/v1/admin/security/rules`                  | Query `advisory_id`, `limit`, `cursor`. Returns `SecurityRulePage` sorted by id (includes revoked rules; the contract `SecurityRule` schema has no status field).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `POST`  | `/v1/admin/security/rules`                  | Body `SecurityRuleWrite` → `201 SecurityRule`, id `rule_<ULID>`, status active, revision 1. Referenced advisory missing or revoked → `409 advisory_not_found` / `advisory_revoked`. At most 50 active rules per advisory (`400 validation_failed`, reason `rules_limit_exceeded`).                                                                                                                                                                                                                                                                                                                                                                           |
| `PATCH` | `/v1/admin/security/rules/{id}`             | Body `SecurityRuleWrite` replaces the editable fields; requires `If-Match`; bumps rule revision and feed revision. Revoked rules conflict. Target advisory must exist and not be revoked. Moves between advisories are subject to the 50-active-rule cap.                                                                                                                                                                                                                                                                                                                                                                                                    |
| `POST`  | `/v1/admin/security/rules/{id}/revoke`      | **Additive** false-positive correction. Requires `If-Match`; sets rule status `revoked`, `revoked_at`, bumps rule revision and feed revision. Returns an additive shape `{id, advisory_id, action, match, remediation, status, revision, revoked_at}` with `ETag` = new revision. Already revoked → `409 revision_conflict`.                                                                                                                                                                                                                                                                                                                                 |
| `POST`  | `/v1/admin/security/evaluate`               | **Additive** dry-run. Body `{ "inventory": { "minecraft": {"version": "..."}, "loader"?: {"type": "...", "version": "..."}, "mods"?: [{"id": "...", "version": "..."}] }, "rule_ids"?: ["rule_..."] }`. Evaluates all active rules of non-revoked advisories, or only the requested active rules (`rule_ids` omitted = all; `[]` = none; revoked rules are skipped; unknown id → `404 rule_not_found`). Response: `{ "matches": [ { "rule_id", "advisory_id", "action", "remediation": RuleRemediation, "advisory": { "title", "severity", "remediation" } } ], "action": "block_launch" \| "block_install" \| "warn" \| null }`, matches sorted by rule id. |

### Optimistic concurrency (`If-Match`)

`ETag` on every advisory/rule write response is the quoted numeric revision
(`"1"`, `"2"`, ...). `PATCH`/revoke endpoints require `If-Match` carrying that
revision (`"2"` or `2`; weak `W/"2"` is tolerated).

- Missing `If-Match` → `400 if_match_required`.
- Malformed `If-Match` → `400 if_match_invalid`.
- Revision mismatch or already-revoked resource → `409` with
  `{"error":{"code":"revision_conflict","message":"...","request_id":"...","details":{"current_revision":N}}}`
  (also used for attempts to edit a revoked advisory/rule, matching the
  contract `409` schema).

### Validation errors

Invalid advisory/rule documents return `400` with the shared error envelope:

```json
{
  "error": {
    "code": "validation_failed",
    "message": "human readable reason",
    "request_id": "...",
    "details": { "field": "match.predicate.version_range", "reason": "invalid_version_range" }
  }
}
```

`details.field` identifies the offending path (`references[0]`,
`remediation.fixed_versions[1].version`, `match.all[0].predicate.version_range`,
...). `details.reason` is one of `required`, `invalid_type`, `unknown_field`,
`duplicate_field`, `invalid_json`, `too_long`, `too_many`, `invalid_severity`,
`invalid_url`, `invalid_action`, `invalid_component`, `invalid_version`,
`invalid_version_range`, `invalid_loader_type`, `invalid_mod_id`,
`missing_field`, `unexpected_field`, `missing_variant`, `multiple_variants`,
`empty_expression`, `depth_exceeded`, `too_many_nodes`,
`rules_limit_exceeded`.

Limits enforced: advisory `title` 1–200, `summary` ≤2000, `impact` ≤10000,
`remediation` ≤10000, `references` ≤20 URLs (http/https, absolute, no
credentials, ≤2048 chars each); rule remediation `message` ≤2000,
`fixed_versions` ≤50 (strict SemVer 2.0.0 versions, components
`minecraft|loader|mod`), `hint`/`restore_hint`/`modpack_locked_hint` ≤500,
`disable_component` follows the component field rules (`mod_id` required for
`mod`, `loader_type` required for `loader`, neither allowed otherwise). List
query errors use `400 invalid_query` or `400 invalid_cursor`.

## Data model (PostgreSQL schema `security`, migration `00001`)

- `advisories` — `id` (pk, `adv_<ULID>`), `title`, `summary`, `severity`
  (`low|medium|high|critical`), `impact`, `remediation`, `references jsonb`
  (default `[]`), `status` (`active|revised|revoked`), `published_at`,
  `revised_at`, `revoked_at`, `revision`, `created_at`, `updated_at`.
- `rules` — `id` (pk, `rule_<ULID>`), `advisory_id` (FK → advisories, cascade),
  `action` (`warn|block_install|block_launch`), `match jsonb` (RuleExpr),
  `remediation jsonb` (RuleRemediation), `status` (`active|revoked`),
  `revision`, `created_at`, `updated_at`, `revoked_at`.
- `audit_logs` — `id` bigserial, `actor`, `action`, `entity_type`,
  `entity_id`, `before jsonb`, `after jsonb`, `request_id`, `created_at`.
  Actions: `create_advisory`, `update_advisory`, `revoke_advisory`,
  `create_rule`, `update_rule`, `revoke_rule`, `revoke_rule_cascade`.
- `feed_meta` — single row (`id = 1`): monotonic `rules_revision bigint` and
  `updated_at` (used as feed `issued_at`).

`MemoryStore` implements the same semantics for tests/dev (`NewMemoryStoreAt`
allows a fixed clock). `PostgresStore` uses `pgx/v5` with a connection pool and
runs each mutation in a transaction that locks the advisory/rule rows, bumps
`feed_meta`, and inserts audit rows atomically. Snapshots use a `REPEATABLE
READ READ ONLY` transaction so revision, `issued_at`, advisories and rules are
consistent.

## Testing

From `apps/security` with `GOWORK=off`:

```powershell
$env:GOWORK='off'
go mod tidy
gofmt -l .
go vet ./...
go test -race -count=1 ./...
go build ./...
```

From the repository root:

```sh
pnpm exec turbo run check --filter=@axl-cloud/security
```

PostgreSQL integration tests (`internal/store/postgres_integration_test.go`)
run only when `TEST_DATABASE_URL` is set; otherwise they are skipped.

## Limitations and follow-ups

- Admin authorization supports OIDC access tokens with the `security` role
  (or `admin`) and a static break-glass `ADMIN_TOKEN` fallback; audit operators
  prefer `servicekit.Operator(c)` (OIDC `email`, fallback `sub`), then
  `X-Axl-Operator`. Finer-grained per-action permissions remain a follow-up.
- Admin list endpoints load advisories/rules and apply filtering/pagination in
  memory (`cursor` encodes the last returned id; keep filters identical across
  pages). Move to SQL keyset pagination when the catalog grows.
- Revoked advisories and rules are retained indefinitely; there is no
  retention/compaction job. The public feed includes all advisories but omits
  revoked rules (snapshot semantics).
- No separate revision history table: `audit_logs` before/after snapshots are
  the change history. There is no admin UI/endpoint to read audit logs in this
  service yet (the gateway/admin console can query the database).
- `SECURITY_PREVIOUS_PUBLIC_KEYS` is used only by the verification helper;
  there is no public key discovery endpoint and no `previous_key_ids` field in
  the feed because the contract schema is closed.
- Rate limiting is not implemented inside the service; the gateway/edge is
  expected to enforce it (contract responses include the standard 429 shape).
- The canonical JSON profile covers the feed's strings, arrays and objects. It
  intentionally does not canonicalize arbitrary JSON numbers (none appear in
  the feed) beyond validating their grammar.
- Evaluation is a dry-run admin helper; production evaluation happens inside
  the launcher using the same DSL semantics and the shared test vectors.
- Inventory component versions must be strict SemVer 2.0.0; non-SemVer
  versions never satisfy a version range. Launcher context versions are not
  SemVer-validated by design for legacy compatibility.
