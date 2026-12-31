// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/signing"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

func verifySignedFeed(t *testing.T, body []byte, pub ed25519.PublicKey) map[string]any {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		t.Fatalf("decode feed JSON: %v", err)
	}
	sigText, _ := obj["signature"].(string)
	if sigText == "" {
		t.Fatal("feed has no signature")
	}
	sig, err := base64.StdEncoding.DecodeString(sigText)
	if err != nil || len(sig) != ed25519.SignatureSize {
		t.Fatalf("signature is not base64 Ed25519: %v", err)
	}
	keyID, _ := obj["key_id"].(string)
	if err := signing.VerifyFeed(body, func(id string) (ed25519.PublicKey, bool) {
		if id == keyID {
			return pub, true
		}
		return nil, false
	}); err != nil {
		t.Fatalf("VerifyFeed: %v", err)
	}
	canonicalPayload, err := signing.CanonicalPayloadFromFeed(body)
	if err != nil {
		t.Fatalf("CanonicalPayloadFromFeed: %v", err)
	}
	if !ed25519.Verify(pub, canonicalPayload, sig) {
		t.Fatal("Ed25519 verification over canonical payload failed")
	}
	// The response itself must be canonical JSON.
	canonicalResponse, err := signing.CanonicalizeJSON(body)
	if err != nil {
		t.Fatalf("CanonicalizeJSON(response): %v", err)
	}
	if !bytes.Equal(canonicalResponse, body) {
		t.Fatalf("feed response is not canonical JSON:\n got: %s\nwant: %s", body, canonicalResponse)
	}
	return obj
}

func feedObject(t *testing.T, env *testEnv) (map[string]any, []byte) {
	t.Helper()
	rec := env.do(http.MethodGet, "/v1/security/feed", env.feedHeaders(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("feed status = %d body=%s", rec.Code, rec.Body.String())
	}
	return verifySignedFeed(t, rec.Body.Bytes(), env.signer.PublicKey()), rec.Body.Bytes()
}

func TestFeedClientContextValidation(t *testing.T) {
	env := newTestEnv(t)
	cases := []struct {
		name    string
		path    string
		headers map[string]string
	}{
		{"no context", "/v1/security/feed", nil},
		{"missing version header", "/v1/security/feed", map[string]string{HeaderSource: "auto"}},
		{"missing source header", "/v1/security/feed", map[string]string{HeaderLauncherVersion: "1.10.0"}},
		{"missing both query", "/v1/security/feed?source=auto", nil},
		{"missing source query", "/v1/security/feed?launcher_version=1.10.0", nil},
		{"blank source header", "/v1/security/feed", map[string]string{HeaderSource: "   ", HeaderLauncherVersion: "1.10.0"}},
		{"source too long", "/v1/security/feed", map[string]string{HeaderSource: strings.Repeat("a", 65), HeaderLauncherVersion: "1.10.0"}},
		{"source contains space", "/v1/security/feed", map[string]string{HeaderSource: "auto update", HeaderLauncherVersion: "1.10.0"}},
		{"source contains control", "/v1/security/feed", map[string]string{HeaderSource: "auto\x01", HeaderLauncherVersion: "1.10.0"}},
		{"version too long", "/v1/security/feed", map[string]string{HeaderSource: "auto", HeaderLauncherVersion: strings.Repeat("1", 65)}},
		{"version contains space", "/v1/security/feed", map[string]string{HeaderSource: "auto", HeaderLauncherVersion: "1.10 beta"}},
		{"query source too long", "/v1/security/feed?source=" + strings.Repeat("a", 65) + "&launcher_version=1.10.0", nil},
		{"invalid header wins over valid query", "/v1/security/feed?source=auto&launcher_version=1.10.0", map[string]string{HeaderSource: "bad source"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.do(http.MethodGet, tc.path, tc.headers, nil)
			expectError(t, rec, http.StatusBadRequest, "invalid_client_context")
			if rec.Header().Get("ETag") != "" {
				t.Fatal("error response must not carry a feed ETag")
			}
		})
	}

	// Header form.
	rec := env.do(http.MethodGet, "/v1/security/feed", map[string]string{HeaderSource: "manual", HeaderLauncherVersion: "1.10.0"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("header form status = %d body=%s", rec.Code, rec.Body.String())
	}
	// Query form.
	rec = env.do(http.MethodGet, "/v1/security/feed?source=website&launcher_version=2.0.0-beta.1%2Bbuild", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("query form status = %d body=%s", rec.Code, rec.Body.String())
	}
	// Mixed form: header source + query version, legacy launcher version accepted.
	rec = env.do(http.MethodGet, "/v1/security/feed?launcher_version=v1.4.0", map[string]string{HeaderSource: "mirror"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("mixed form status = %d body=%s", rec.Code, rec.Body.String())
	}
	// HEAD request also works and returns headers without a body.
	rec = env.do(http.MethodHead, "/v1/security/feed", env.feedHeaders(), nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD status=%d bodyLen=%d", rec.Code, rec.Body.Len())
	}
	if rec.Header().Get("ETag") == "" || rec.Header().Get("Cache-Control") == "" || rec.Header().Get("Content-Length") == "" {
		t.Fatalf("HEAD headers missing: %v", rec.Header())
	}
}

func TestFeedEmptyValidSignedAndCached(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(http.MethodGet, "/v1/security/feed", env.feedHeaders(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=60, s-maxage=300, stale-while-revalidate=600" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	if origin := rec.Header().Get("Access-Control-Allow-Origin"); origin != "*" {
		t.Fatalf("CORS origin = %q", origin)
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Fatal("missing X-Request-ID")
	}
	tag := rec.Header().Get("ETag")
	if len(tag) != 66 || tag[0] != '"' || tag[len(tag)-1] != '"' {
		t.Fatalf("ETag = %q", tag)
	}
	obj := verifySignedFeed(t, rec.Body.Bytes(), env.signer.PublicKey())
	if len(obj) != 6 {
		t.Fatalf("feed keys = %v", obj)
	}
	wantKeys := []string{"advisories", "issued_at", "key_id", "rules", "rules_revision", "signature"}
	for _, key := range wantKeys {
		if _, ok := obj[key]; !ok {
			t.Fatalf("feed missing key %q", key)
		}
	}
	if obj["rules_revision"] != "0" {
		t.Fatalf("rules_revision = %v", obj["rules_revision"])
	}
	if obj["issued_at"] != "2027-01-01T12:00:00Z" {
		t.Fatalf("issued_at = %v", obj["issued_at"])
	}
	if obj["key_id"] != testKeyID {
		t.Fatalf("key_id = %v", obj["key_id"])
	}
	if got := asSlice(t, obj["advisories"]); len(got) != 0 {
		t.Fatalf("advisories = %v", got)
	}
	if got := asSlice(t, obj["rules"]); len(got) != 0 {
		t.Fatalf("rules = %v", got)
	}

	// Deterministic bytes across identical requests and clock advances.
	body1 := rec.Body.Bytes()
	env.advance(10 * time.Minute)
	rec2 := env.do(http.MethodGet, "/v1/security/feed", env.feedHeaders(), nil)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second feed status = %d", rec2.Code)
	}
	if !bytes.Equal(rec2.Body.Bytes(), body1) {
		t.Fatal("feed bytes changed without a content mutation")
	}
	if rec2.Header().Get("ETag") != tag {
		t.Fatalf("ETag changed without a content mutation: %q vs %q", rec2.Header().Get("ETag"), tag)
	}

	// If-None-Match matching and non-matching.
	rec304 := env.do(http.MethodGet, "/v1/security/feed", map[string]string{
		HeaderSource:          "auto",
		HeaderLauncherVersion: "1.10.0",
		"If-None-Match":       tag,
	}, nil)
	if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
		t.Fatalf("304 status=%d bodyLen=%d", rec304.Code, rec304.Body.Len())
	}
	if rec304.Header().Get("ETag") != tag || rec304.Header().Get("Cache-Control") == "" {
		t.Fatalf("304 headers missing: %v", rec304.Header())
	}
	rec200 := env.do(http.MethodGet, "/v1/security/feed", map[string]string{
		HeaderSource:          "auto",
		HeaderLauncherVersion: "1.10.0",
		"If-None-Match":       `"deadbeef"`,
	}, nil)
	if rec200.Code != http.StatusOK || rec200.Body.Len() == 0 {
		t.Fatalf("mismatched If-None-Match status = %d", rec200.Code)
	}
}

func TestFeedCORSAndOptions(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(http.MethodOptions, "/v1/security/feed", map[string]string{
		"Origin":                         "https://launcher.example",
		"Access-Control-Request-Method":  "GET",
		"Access-Control-Request-Headers": "If-None-Match, X-Axl-Source, X-Axl-Launcher-Version",
	}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("allow origin = %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}
	if !strings.Contains(rec.Header().Get("Access-Control-Allow-Methods"), "GET") {
		t.Fatalf("allow methods = %q", rec.Header().Get("Access-Control-Allow-Methods"))
	}
	plain := env.do(http.MethodOptions, "/v1/security/feed", nil, nil)
	if plain.Code != http.StatusNoContent {
		t.Fatalf("plain OPTIONS status = %d", plain.Code)
	}
	if plain.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("plain OPTIONS allow origin = %q", plain.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestFeedContentsRevocationAndDeterminism(t *testing.T) {
	env := newTestEnv(t)
	advA, etagA, _ := env.createAdvisory(validAdvisoryBody())
	ruleA, ruleAEtag, _ := env.createRule(advA, validRuleBody(advA))
	env.advance(time.Minute)
	// Revoke ruleA explicitly (false-positive correction).
	rec := env.do(http.MethodPost, "/v1/admin/security/rules/"+ruleA+"/revoke", env.adminHeaders(map[string]string{"If-Match": ruleAEtag}), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke rule status = %d body=%s", rec.Code, rec.Body.String())
	}
	env.advance(time.Minute)
	advB, _, _ := env.createAdvisory(validAdvisoryBody())
	env.createRule(advB, validRuleBody(advB))
	env.advance(time.Minute)
	revokeB := env.do(http.MethodPost, "/v1/admin/security/advisories/"+advB+"/revoke", env.adminHeaders(map[string]string{"If-Match": `"1"`}), nil)
	if revokeB.Code != http.StatusOK {
		t.Fatalf("revoke advisory status = %d body=%s", revokeB.Code, revokeB.Body.String())
	}
	env.advance(time.Minute)
	advC, advCEtag, _ := env.createAdvisory(validAdvisoryBody())
	ruleC, _, _ := env.createRule(advC, validRuleBody(advC))
	env.advance(time.Minute)
	// Revise advC so revised_at/status revised appear in the feed.
	patchC := env.do(http.MethodPatch, "/v1/admin/security/advisories/"+advC, env.adminHeaders(map[string]string{"If-Match": advCEtag}), validAdvisoryBody())
	if patchC.Code != http.StatusOK {
		t.Fatalf("patch advisory status = %d body=%s", patchC.Code, patchC.Body.String())
	}
	lastMutation := env.now

	rec = env.do(http.MethodGet, "/v1/security/feed", env.feedHeaders(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("feed status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.Bytes()
	obj := verifySignedFeed(t, body, env.signer.PublicKey())
	// Mutations: create A, create ruleA, revoke ruleA, create B, create ruleB,
	// revoke B (cascade), create C, create ruleC, patch C = 9.
	if obj["rules_revision"] != "9" {
		t.Fatalf("rules_revision = %v, want 9", obj["rules_revision"])
	}
	wantIssued := lastMutation.UTC().Format(time.RFC3339)
	if obj["issued_at"] != wantIssued {
		t.Fatalf("issued_at = %v, want %v", obj["issued_at"], wantIssued)
	}
	advisories := asSlice(t, obj["advisories"])
	if len(advisories) != 3 {
		t.Fatalf("expected 3 advisories in feed, got %d", len(advisories))
	}
	ids := []string{advA, advB, advC}
	sort.Strings(ids)
	for i, raw := range advisories {
		a := raw.(map[string]any)
		if a["id"] != ids[i] {
			t.Fatalf("advisory order mismatch at %d: %v", i, a["id"])
		}
		if a["status"] == "revoked" && a["revoked_at"] == nil {
			t.Fatalf("revoked advisory missing revoked_at: %v", a)
		}
		if a["status"] == "revised" && a["revised_at"] == nil {
			t.Fatalf("revised advisory missing revised_at: %v", a)
		}
	}
	var statusByID = map[string]string{}
	for _, raw := range advisories {
		a := raw.(map[string]any)
		statusByID[a["id"].(string)] = a["status"].(string)
		for key := range a {
			switch key {
			case "id", "title", "summary", "severity", "impact", "remediation", "references", "published_at", "revised_at", "revoked_at", "status":
			default:
				t.Fatalf("unexpected advisory field %q in feed", key)
			}
		}
	}
	if statusByID[advA] != "active" || statusByID[advB] != "revoked" || statusByID[advC] != "revised" {
		t.Fatalf("advisory statuses = %v", statusByID)
	}
	rules := asSlice(t, obj["rules"])
	if len(rules) != 1 {
		t.Fatalf("expected only one active rule in feed, got %d: %v", len(rules), rules)
	}
	ruleObj := rules[0].(map[string]any)
	if ruleObj["id"] != ruleC {
		t.Fatalf("feed rule id = %v, want %v", ruleObj["id"], ruleC)
	}
	if _, hasStatus := ruleObj["status"]; hasStatus {
		t.Fatal("feed rule must not expose status field")
	}
	wantRuleKeys := []string{"id", "advisory_id", "action", "match", "remediation"}
	if len(ruleObj) != len(wantRuleKeys) {
		t.Fatalf("feed rule keys = %v", ruleObj)
	}
	for _, key := range wantRuleKeys {
		if _, ok := ruleObj[key]; !ok {
			t.Fatalf("feed rule missing key %q", key)
		}
	}
	remediation := ruleObj["remediation"].(map[string]any)
	if remediation["message"] != "Upgrade or disable the affected mod." {
		t.Fatalf("rule remediation = %v", remediation)
	}
	match := ruleObj["match"].(map[string]any)
	pred := match["predicate"].(map[string]any)
	if pred["component"] != "minecraft" || pred["version_range"] != ">=1.20.1 <1.21.0" {
		t.Fatalf("feed rule match = %v", match)
	}

	// Deterministic bytes and ETag for the same revision.
	rec2 := env.do(http.MethodGet, "/v1/security/feed", env.feedHeaders(), nil)
	if !bytes.Equal(rec2.Body.Bytes(), body) || rec2.Header().Get("ETag") != rec.Header().Get("ETag") {
		t.Fatal("feed is not deterministic for the same revision")
	}
	// Another mutation changes revision, issued_at and ETag.
	env.advance(2 * time.Minute)
	rec3 := env.do(http.MethodPatch, "/v1/admin/security/advisories/"+advA, env.adminHeaders(map[string]string{"If-Match": etagA}), validAdvisoryBody())
	if rec3.Code != http.StatusOK {
		t.Fatalf("patch advA status = %d body=%s", rec3.Code, rec3.Body.String())
	}
	rec4 := env.do(http.MethodGet, "/v1/security/feed", env.feedHeaders(), nil)
	if rec4.Header().Get("ETag") == rec.Header().Get("ETag") {
		t.Fatal("ETag did not change after mutation")
	}
	obj4 := verifySignedFeed(t, rec4.Body.Bytes(), env.signer.PublicKey())
	if obj4["rules_revision"] != "10" || obj4["issued_at"] == obj["issued_at"] {
		t.Fatalf("feed after mutation: revision=%v issued=%v", obj4["rules_revision"], obj4["issued_at"])
	}
}

func TestFeedMaxAgeCapConfiguration(t *testing.T) {
	env := newTestEnvWith(t, testAdminToken, func(opts *Options) {
		opts.FeedMaxAge = 30 * time.Second
	})
	rec := env.do(http.MethodGet, "/v1/security/feed", env.feedHeaders(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got, want := rec.Header().Get("Cache-Control"), "public, max-age=30, s-maxage=30, stale-while-revalidate=30"; got != want {
		t.Fatalf("Cache-Control = %q, want %q", got, want)
	}
}

func TestFeedWithEphemeralSigner(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	st := store.NewMemoryStoreAt(now)
	signer, err := signing.FromConfig(nil, "", nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "EPHEMERAL") {
		t.Fatalf("expected ephemeral key warning, got %q", buf.String())
	}
	cfg := servicekit.DefaultConfig("axl-security-test")
	cfg.LogLevel = "error"
	srv, err := servicekit.New(cfg, servicekit.WithLogWriter(io.Discard), servicekit.WithAccessLog(false), servicekit.WithMetrics(false))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Register(srv.Echo, st, signer, Options{FeedMaxAge: time.Hour, Now: func() time.Time { return now }}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://example.test/v1/security/feed", nil)
	req.Header.Set(HeaderSource, "auto")
	req.Header.Set(HeaderLauncherVersion, "1.10.0")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	obj := verifySignedFeed(t, rec.Body.Bytes(), signer.PublicKey())
	if obj["key_id"] != signer.KeyID() {
		t.Fatalf("key_id = %v, want %q", obj["key_id"], signer.KeyID())
	}
}
