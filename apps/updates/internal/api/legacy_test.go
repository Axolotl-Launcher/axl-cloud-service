// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

func TestLegacyLatest(t *testing.T) {
	ts := newTestServer(t)
	seedVersion(t, ts.store, "1.9.0", domain.StatusPublished, []string{"release"},
		testArtifact("1.9.0", "u190", "updater", "windows", "x86_64", nil, true))
	seedVersion(t, ts.store, "1.10.0", domain.StatusPublished, []string{"release"},
		testArtifact("1.10.0", "u1100", "updater", "windows", "aarch64", nil, true))
	seedVersion(t, ts.store, "2.0.0-beta.1", domain.StatusPublished, []string{"beta"},
		testArtifact("2.0.0-beta.1", "ubeta", "updater", "windows", "x86_64", nil, true))
	// Staged rollout plans are ignored by legacy /latest.
	seedPlan(t, ts.store, "1.9.0", "release", "windows", "installer", 0, 0, true)

	t.Run("windows x64 skips arm64-only newer version", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/latest?platform=windows-x86_64", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		body := decodeJSON(t, rec)
		if body["version"] != "1.9.0" || body["notes"] != "Release notes for 1.9.0" || body["force_update"] != false {
			t.Fatalf("manifest wrong: %v", body)
		}
		if body["pub_date"] != "2026-12-31T09:00:00Z" || body["published_at"] != "2026-12-31T09:00:00Z" {
			t.Fatalf("dates wrong: %v", body)
		}
		platforms := body["platforms"].(map[string]any)
		if len(platforms) != 1 {
			t.Fatalf("platforms = %v", platforms)
		}
		entry := platforms["windows-x86_64"].(map[string]any)
		if entry["signature"] != "signature-u190" || entry["url"] != "https://dist.example/dist/1.9.0/u190.updater" {
			t.Fatalf("platform entry wrong: %v", entry)
		}
		if vary := rec.Header().Get("Vary"); vary != "X-Axolotl-Channel, X-Axolotl-Platform, X-Axolotl-Version" {
			t.Fatalf("Vary = %q", vary)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=0, s-maxage=30, must-revalidate" {
			t.Fatalf("Cache-Control = %q", cc)
		}
		if cdn := rec.Header().Get("Cloudflare-CDN-Cache-Control"); cdn != "public, max-age=30" {
			t.Fatalf("Cloudflare-CDN-Cache-Control = %q", cdn)
		}
		if tag := rec.Header().Get("ETag"); len(tag) != 66 || !strings.HasPrefix(tag, `"`) || !strings.HasSuffix(tag, `"`) {
			t.Fatalf("ETag = %q", tag)
		}
	})

	t.Run("header mode cache semantics", func(t *testing.T) {
		headers := map[string]string{
			"X-Axolotl-Channel":  "release",
			"X-Axolotl-Platform": "windows-x86_64",
			"X-Axolotl-Version":  "1.0.0",
		}
		rec := ts.do(http.MethodGet, "/latest", headers, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		if rec.Header().Get("Cache-Control") != "private, max-age=0, must-revalidate" {
			t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
		if rec.Header().Get("Cloudflare-CDN-Cache-Control") != "no-store" {
			t.Fatalf("Cloudflare-CDN-Cache-Control = %q", rec.Header().Get("Cloudflare-CDN-Cache-Control"))
		}
		if decodeJSON(t, rec)["version"] != "1.9.0" {
			t.Fatalf("version wrong")
		}
	})

	t.Run("header precedence over query", func(t *testing.T) {
		headers := map[string]string{
			"X-Axolotl-Channel":  "beta",
			"X-Axolotl-Platform": "windows-x86_64",
		}
		rec := ts.do(http.MethodGet, "/latest?channel=release&platform=windows-aarch64", headers, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		if decodeJSON(t, rec)["version"] != "2.0.0-beta.1" {
			t.Fatalf("expected beta prerelease, got %s", rec.Body.String())
		}
	})

	t.Run("empty header falls back to query", func(t *testing.T) {
		headers := map[string]string{
			"X-Axolotl-Channel":  "",
			"X-Axolotl-Platform": "",
		}
		rec := ts.do(http.MethodGet, "/latest?channel=beta&platform=windows-aarch64", headers, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		body := decodeJSON(t, rec)
		if body["version"] != "1.10.0" {
			t.Fatalf("expected 1.10.0, got %v", body["version"])
		}
		platforms := body["platforms"].(map[string]any)
		if _, ok := platforms["windows-aarch64"]; !ok || len(platforms) != 1 {
			t.Fatalf("platforms = %v", platforms)
		}
	})

	t.Run("current version and arm64-only yields 204", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/latest?channel=release&platform=windows-x86_64&current_version=1.9.0", nil, nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("204 must have empty body")
		}
		if rec.Header().Get("Vary") == "" {
			t.Fatal("Vary missing on 204")
		}
	})

	t.Run("unknown platform yields 204", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/latest?platform=solaris", nil, nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d", rec.Code)
		}
	})

	t.Run("invalid channel and version", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/latest?channel=nightly", nil, nil)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_channel" {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Vary") == "" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("error headers wrong: %v", rec.Header())
		}
		rec = ts.do(http.MethodGet, "/latest?current_version=v1.2.3", nil, nil)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_version" {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("etag conditional 304", func(t *testing.T) {
		first := ts.do(http.MethodGet, "/latest?platform=windows-x86_64", nil, nil)
		tag := first.Header().Get("ETag")
		if tag == "" {
			t.Fatal("missing etag")
		}
		rec := ts.do(http.MethodGet, "/latest?platform=windows-x86_64", map[string]string{
			"If-None-Match": `"bogus", W/` + tag,
		}, nil)
		if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
			t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("ETag") != tag || rec.Header().Get("Vary") == "" {
			t.Fatalf("304 headers wrong: %v", rec.Header())
		}
		// Wildcard matches.
		rec = ts.do(http.MethodGet, "/latest?platform=windows-x86_64", map[string]string{"If-None-Match": "*"}, nil)
		if rec.Code != http.StatusNotModified {
			t.Fatalf("wildcard status = %d", rec.Code)
		}
		// Cookie bypasses cacheable headers.
		rec = ts.do(http.MethodGet, "/latest?platform=windows-x86_64", map[string]string{"Cookie": "a=b"}, nil)
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("cookie cache headers = %q status=%d", rec.Header().Get("Cache-Control"), rec.Code)
		}
	})

	t.Run("head has no body", func(t *testing.T) {
		rec := ts.do(http.MethodHead, "/latest?platform=windows-x86_64", nil, nil)
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") == "" || rec.Header().Get("ETag") == "" {
			t.Fatalf("HEAD wrong: status=%d body=%q headers=%v", rec.Code, rec.Body.String(), rec.Header())
		}
	})

	t.Run("ambiguous updater platform is 500", func(t *testing.T) {
		ts2 := newTestServer(t)
		seedVersion(t, ts2.store, "3.0.0", domain.StatusPublished, []string{"release"},
			testArtifact("3.0.0", "u1", "updater", "windows", "x86_64", nil, true),
			testArtifact("3.0.0", "u2", "updater", "windows", "x86_64", nil, true))
		rec := ts2.do(http.MethodGet, "/latest?platform=windows-x86_64", nil, nil)
		if rec.Code != http.StatusInternalServerError || errorCode(t, rec) != "ambiguous_updater_platform" {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("universal darwin updater mapping", func(t *testing.T) {
		ts3 := newTestServer(t)
		universal := testArtifact("4.0.0", "macuni", "updater", "darwin", "universal", nil, true)
		seedVersion(t, ts3.store, "4.0.0", domain.StatusPublished, []string{"release"}, universal)
		rec := ts3.do(http.MethodGet, "/latest", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		platforms := decodeJSON(t, rec)["platforms"].(map[string]any)
		if len(platforms) != 2 {
			t.Fatalf("expected both darwin targets, got %v", platforms)
		}
		if _, ok := platforms["darwin-x86_64"]; !ok {
			t.Fatalf("missing darwin-x86_64: %v", platforms)
		}
		if _, ok := platforms["darwin-aarch64"]; !ok {
			t.Fatalf("missing darwin-aarch64: %v", platforms)
		}
		// Adding an explicit Intel updater keeps the universal one on aarch64 only.
		universal41 := testArtifact("4.1.0", "macuni", "updater", "darwin", "universal", nil, true)
		explicit := testArtifact("4.1.0", "macintel", "updater", "darwin", "x86_64", nil, true)
		seedVersion(t, ts3.store, "4.1.0", domain.StatusPublished, []string{"release"}, universal41, explicit)
		rec = ts3.do(http.MethodGet, "/latest?current_version=4.0.0", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		body := decodeJSON(t, rec)
		if body["version"] != "4.1.0" {
			t.Fatalf("version = %v", body["version"])
		}
		platforms = body["platforms"].(map[string]any)
		if platforms["darwin-x86_64"].(map[string]any)["signature"] != "signature-macintel" {
			t.Fatalf("darwin-x86_64 = %v", platforms["darwin-x86_64"])
		}
		if platforms["darwin-aarch64"].(map[string]any)["signature"] != "signature-macuni" {
			t.Fatalf("darwin-aarch64 = %v", platforms["darwin-aarch64"])
		}
	})
}

func TestLegacyVersions(t *testing.T) {
	ts := newTestServer(t)
	seedVersion(t, ts.store, "1.0.0", domain.StatusDraft, []string{"release"},
		testArtifact("1.0.0", "d100", "installer", "windows", "x86_64", nil, true))
	seedVersion(t, ts.store, "2.0.0", domain.StatusPublished, []string{"release"},
		testArtifact("2.0.0", "p200", "installer", "windows", "x86_64", nil, true))
	seedVersion(t, ts.store, "2.5.0", domain.StatusRevoked, []string{"beta"},
		testArtifact("2.5.0", "r250", "installer", "windows", "x86_64", nil, true))

	rec := ts.do(http.MethodGet, "/api/versions", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := decodeJSON(t, rec)
	versions := body["versions"].([]any)
	if len(versions) != 3 {
		t.Fatalf("versions len = %d", len(versions))
	}
	order := []string{}
	for _, item := range versions {
		m := item.(map[string]any)
		order = append(order, m["version"].(string))
	}
	if strings.Join(order, ",") != "2.5.0,2.0.0,1.0.0" {
		t.Fatalf("order = %v", order)
	}
	first := versions[0].(map[string]any)
	if first["channel"] != "beta" || first["status"] != "revoked" || first["release_tag"] != "" || first["release_id"] != "" {
		t.Fatalf("first version fields wrong: %v", first)
	}
	if first["published_at"] == nil {
		t.Fatalf("published_at must be set for revoked seeded version")
	}
	arts := first["artifacts"].([]any)
	if len(arts) != 1 {
		t.Fatalf("artifacts = %v", arts)
	}
	art := arts[0].(map[string]any)
	for _, key := range []string{"platform", "target_platforms", "architecture", "kind", "variant", "display_name", "sort_order", "is_public", "filename", "relative_path", "size", "sha256", "signature", "signature_filename", "content_type"} {
		if _, ok := art[key]; !ok {
			t.Fatalf("artifact missing %s: %v", key, art)
		}
	}
	if _, ok := art["id"]; ok {
		t.Fatalf("legacy artifact must not expose id: %v", art)
	}
	published := versions[1].(map[string]any)
	if published["channel"] != "release" || published["status"] != "published" || published["minimum_version"] != nil {
		t.Fatalf("published version fields wrong: %v", published)
	}

	rec = ts.do(http.MethodGet, "/api/versions/2.0.0", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status = %d", rec.Code)
	}
	single := decodeJSON(t, rec)
	if single["version"] != "2.0.0" || single["channel"] != "release" {
		t.Fatalf("detail wrong: %v", single)
	}
	rec = ts.do(http.MethodGet, "/api/versions/9.9.9", nil, nil)
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "version_not_found" {
		t.Fatalf("missing status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = ts.do(http.MethodGet, "/api/versions/not-semver", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("non-semver exact lookup status = %d", rec.Code)
	}
	rec = ts.do(http.MethodHead, "/api/versions", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") == "" {
		t.Fatalf("HEAD wrong: %d %q", rec.Code, rec.Body.String())
	}
}

func TestLegacyDownloads(t *testing.T) {
	ts := newTestServer(t)
	a1 := testArtifact("1.0.0", "a1", "installer", "windows", "x86_64", nil, true)
	a1.DisplayName = "Windows installer x64"
	a1.SortOrder = 10
	a2 := testArtifact("1.0.0", "a2", "installer", "windows", "aarch64", nil, true)
	a2.DisplayName = "Windows installer ARM"
	a2.SortOrder = 0
	a3 := testArtifact("1.0.0", "a3", "portable", "windows", "x86_64", nil, true)
	a3.DisplayName = "Windows portable"
	a4 := testArtifact("1.0.0", "a4", "installer", "linux", "x86_64", nil, true)
	a4.DisplayName = "Linux installer"
	a5 := testArtifact("1.0.0", "a5", "updater", "windows", "x86_64", nil, true)
	a6 := testArtifact("1.0.0", "a6", "signature", "windows", "x86_64", nil, true)
	a7 := testArtifact("1.0.0", "a7", "installer", "windows", "x86_64", nil, true)
	a7.IsPublic = false
	a8 := testArtifact("1.0.0", "a8", "installer", "windows", "x86_64", nil, true)
	a8.SHA256 = "zz"
	seedVersion(t, ts.store, "1.0.0", domain.StatusPublished, []string{"release"}, a1, a2, a3, a4, a5, a6, a7, a8)
	seedVersion(t, ts.store, "1.5.0", domain.StatusRevoked, []string{"release"},
		testArtifact("1.5.0", "rev", "installer", "windows", "x86_64", nil, true))
	seedVersion(t, ts.store, "2.0.0", domain.StatusDraft, []string{"release"},
		testArtifact("2.0.0", "draft", "installer", "windows", "x86_64", nil, true))
	seedVersion(t, ts.store, "2.1.0-beta.1", domain.StatusPublished, []string{"beta"},
		testArtifact("2.1.0-beta.1", "beta", "installer", "windows", "x86_64", nil, true))

	downloadIDs := func(body map[string]any) []string {
		ids := []string{}
		for _, d := range body["downloads"].([]any) {
			ids = append(ids, d.(map[string]any)["id"].(string))
		}
		return ids
	}

	t.Run("latest default excludes updater and sorts", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/api/downloads/latest", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		body := decodeJSON(t, rec)
		if body["version"] != "1.0.0" || body["channel"] != "release" || body["status"] != "published" || body["force_update"] != false || body["published_at"] == nil {
			t.Fatalf("catalog header wrong: %v", body)
		}
		ids := downloadIDs(body)
		if strings.Join(ids, ",") != "a1,a2,a3,a4" {
			t.Fatalf("download order = %v", ids)
		}
		downloads := body["downloads"].([]any)
		first := downloads[0].(map[string]any)
		if first["label"] != "Windows installer x64" || first["display_name"] != "Windows installer x64" || first["kind"] != "installer" || first["platform"] != "windows" || first["architecture"] != "x86_64" {
			t.Fatalf("first download wrong: %v", first)
		}
		if first["url"] != "https://dist.example/dist/1.0.0/a1.bin" || first["size"].(float64) != 1000 || first["sha256"] != a1.SHA256 || first["signature"] != nil || first["signature_filename"] != nil {
			t.Fatalf("first download fields wrong: %v", first)
		}
		tp := first["target_platforms"].([]any)
		if len(tp) != 1 || tp[0] != "windows" {
			t.Fatalf("target_platforms = %v", tp)
		}
		if _, ok := first["content_type"]; ok {
			t.Fatalf("content_type must be omitted from catalog: %v", first)
		}
		if tag := rec.Header().Get("ETag"); len(tag) != 64 || strings.Contains(tag, `"`) {
			t.Fatalf("catalog ETag = %q", tag)
		}
		if rec.Header().Get("Cache-Control") != "no-cache, max-age=0, must-revalidate" {
			t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
		for k, want := range map[string]string{
			"Access-Control-Allow-Origin":   "*",
			"Access-Control-Allow-Methods":  "GET, HEAD, OPTIONS",
			"Access-Control-Allow-Headers":  "Content-Type",
			"Access-Control-Expose-Headers": "ETag, X-Request-ID",
		} {
			if got := rec.Header().Get(k); got != want {
				t.Fatalf("%s = %q, want %q", k, got, want)
			}
		}
	})

	t.Run("include_updater appends updater", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/api/downloads/latest?include_updater=TRUE", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		ids := downloadIDs(decodeJSON(t, rec))
		if strings.Join(ids, ",") != "a1,a2,a3,a4,a5" {
			t.Fatalf("download order = %v", ids)
		}
	})

	t.Run("beta latest picks prerelease", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/api/downloads/latest?channel=beta", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		body := decodeJSON(t, rec)
		if body["version"] != "2.1.0-beta.1" || body["channel"] != "beta" {
			t.Fatalf("beta latest wrong: %v", body)
		}
	})

	t.Run("include_revoked auth on latest", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/api/downloads/latest?include_revoked=true", nil, nil)
		if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "invalid_admin_token" {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodGet, "/api/downloads/latest?include_revoked=true", authHeaders(), nil)
		if rec.Code != http.StatusOK || decodeJSON(t, rec)["version"] != "1.0.0" {
			t.Fatalf("latest still selects published only: %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("version catalog and revoked gating", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/api/downloads/1.0.0", nil, nil)
		if rec.Code != http.StatusOK || strings.Join(downloadIDs(decodeJSON(t, rec)), ",") != "a1,a2,a3,a4" {
			t.Fatalf("version catalog wrong: %d %s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodGet, "/api/downloads/1.5.0", nil, nil)
		if rec.Code != http.StatusNotFound || errorCode(t, rec) != "version_not_found" {
			t.Fatalf("revoked default status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodGet, "/api/downloads/1.5.0?include_revoked=true", nil, nil)
		if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "invalid_admin_token" {
			t.Fatalf("revoked auth status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodGet, "/api/downloads/1.5.0?include_revoked=true", authHeaders(), nil)
		if rec.Code != http.StatusOK || decodeJSON(t, rec)["status"] != "revoked" {
			t.Fatalf("revoked included status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodGet, "/api/downloads/2.0.0?include_revoked=true", authHeaders(), nil)
		if rec.Code != http.StatusNotFound || errorCode(t, rec) != "version_not_found" {
			t.Fatalf("draft with include_revoked status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodGet, "/api/downloads/2.1.0-beta.1", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("prerelease catalog status=%d", rec.Code)
		}
		rec = ts.do(http.MethodGet, "/api/downloads/v1.0.0", nil, nil)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_version" {
			t.Fatalf("invalid version path status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodGet, "/api/downloads/latest?channel=nightly", nil, nil)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_channel" {
			t.Fatalf("invalid channel status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("options and head", func(t *testing.T) {
		rec := ts.do(http.MethodOptions, "/api/downloads/latest", nil, nil)
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("OPTIONS wrong: %d %q %v", rec.Code, rec.Body.String(), rec.Header())
		}
		rec = ts.do(http.MethodHead, "/api/downloads/latest", nil, nil)
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("ETag") == "" {
			t.Fatalf("HEAD wrong: %d %q", rec.Code, rec.Body.String())
		}
	})

	t.Run("empty store 204 and unconfigured auth 503", func(t *testing.T) {
		empty := newTestServer(t)
		rec := empty.do(http.MethodGet, "/api/downloads/latest", nil, nil)
		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Fatalf("empty latest status=%d body=%q", rec.Code, rec.Body.String())
		}
		noAuth := newTestServerWithOptions(t, Options{}, "")
		rec = noAuth.do(http.MethodGet, "/api/downloads/latest?include_revoked=true", nil, nil)
		if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != "auth_not_configured" {
			t.Fatalf("unconfigured auth status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
}

func TestLegacyAdmin(t *testing.T) {
	ts := newTestServer(t)
	updater := testArtifact("1.0.0", "upd100", "updater", "windows", "x86_64", nil, true)
	publishedArtifact := testArtifact("1.0.0", "reg100", "installer", "windows", "x86_64", nil, true)
	seedVersion(t, ts.store, "1.0.0", domain.StatusPublished, []string{"release"}, publishedArtifact, updater)
	seedVersion(t, ts.store, "0.9.0", domain.StatusDraft, []string{"release"},
		testArtifact("0.9.0", "draft", "installer", "windows", "x86_64", nil, true))
	// Bad updater (no signature) for restore validation failure.
	badUpdater := testArtifact("1.1.0", "badupd", "updater", "windows", "x86_64", nil, true)
	badUpdater.Signature = nil
	seedVersion(t, ts.store, "1.1.0", domain.StatusRevoked, []string{"release"}, badUpdater)

	t.Run("auth errors and unconfigured token", func(t *testing.T) {
		rec := ts.do(http.MethodPost, "/api/admin/versions/1.0.0/revoke", nil, nil)
		if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "invalid_admin_token" {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodPost, "/api/admin/versions/1.0.0/revoke", map[string]string{"Authorization": "Bearer wrong"}, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong token status=%d", rec.Code)
		}
		noAuth := newTestServerWithOptions(t, Options{}, "")
		rec = noAuth.do(http.MethodPost, "/api/admin/versions/1.0.0/revoke", map[string]string{"Authorization": "Bearer x"}, nil)
		if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != "auth_not_configured" {
			t.Fatalf("unconfigured status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodGet, "/api/admin/audit-logs", nil, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("audit without auth status=%d", rec.Code)
		}
	})

	t.Run("version param and metadata validation", func(t *testing.T) {
		rec := ts.do(http.MethodPost, "/api/admin/versions/v1.2.3/revoke", authHeaders(), nil)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_version" {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodPost, "/api/admin/versions/9.9.9/revoke", authHeaders(), nil)
		if rec.Code != http.StatusNotFound || errorCode(t, rec) != "version_not_found" {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		for _, body := range []any{`{"operator":null}`, `{"operator":"   "}`, `{"reason":5}`, `[1]`, `not-json`, `{"operator":"` + strings.Repeat("a", 129) + `"}`} {
			rec := ts.do(http.MethodPost, "/api/admin/versions/1.0.0/revoke", authHeaders(), body)
			if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_admin_metadata" {
				t.Fatalf("body %v: status=%d body=%s", body, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("per-version lock returns version_busy", func(t *testing.T) {
		if !ts.handler.locks.tryLock("1.0.0") {
			t.Fatal("could not acquire test lock")
		}
		rec := ts.do(http.MethodPost, "/api/admin/versions/1.0.0/revoke", authHeaders(), nil)
		ts.handler.locks.unlock("1.0.0")
		if rec.Code != http.StatusConflict || errorCode(t, rec) != "version_busy" {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("revoke audit and restore", func(t *testing.T) {
		rec := ts.do(http.MethodPost, "/api/admin/versions/1.0.0/revoke", authHeaders(), map[string]any{
			"operator": "alice", "reason": "CVE-2026-1",
			"notice": map[string]any{
				"title": "Security revocation", "impact": "RCE", "remediation": "Upgrade now", "advisory_url": "https://security.example/1",
			},
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("revoke status=%d body=%s", rec.Code, rec.Body.String())
		}
		out := decodeJSON(t, rec)
		if out["status"] != "revoked" || out["version"] != "1.0.0" {
			t.Fatalf("revoke response = %v", out)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("revoke Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
		v, err := ts.store.GetVersion(t.Context(), "1.0.0")
		if err != nil {
			t.Fatal(err)
		}
		if v.Status != domain.StatusRevoked || v.RevokedAt == nil || v.RevokeReason == nil || *v.RevokeReason != "CVE-2026-1" {
			t.Fatalf("revoked version store state wrong: %+v", v)
		}
		if v.RevocationTitle == nil || *v.RevocationTitle != "Security revocation" || v.RevocationImpact == nil || *v.RevocationImpact != "RCE" || v.RevocationRemediation == nil || *v.RevocationRemediation != "Upgrade now" || v.RevocationAdvisoryURL == nil || *v.RevocationAdvisoryURL != "https://security.example/1" {
			t.Fatalf("revocation notice fields not stored: %+v", v)
		}
		rec = ts.do(http.MethodGet, "/api/admin/audit-logs", authHeaders(), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("audit status=%d", rec.Code)
		}
		logs := decodeJSON(t, rec)["logs"].([]any)
		if len(logs) == 0 {
			t.Fatal("expected audit logs")
		}
		first := logs[0].(map[string]any)
		if first["operator"] != "alice" || first["action"] != "revoke" || first["version"] != "1.0.0" || first["channel"] != "release" || first["reason"] != "CVE-2026-1" || first["request_id"] == "" || first["ip_address"] == "" || first["created_at"] == nil {
			t.Fatalf("audit log wrong: %v", first)
		}
		rec = ts.do(http.MethodGet, "/api/admin/audit-logs?limit=1", authHeaders(), nil)
		if len(decodeJSON(t, rec)["logs"].([]any)) != 1 {
			t.Fatalf("limit query not applied")
		}

		rec = ts.do(http.MethodPost, "/api/admin/versions/1.0.0/restore", authHeaders(), map[string]any{"operator": "bob", "reason": "fixed"})
		if rec.Code != http.StatusOK {
			t.Fatalf("restore status=%d body=%s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" || decodeJSON(t, rec)["status"] != "published" {
			t.Fatalf("restore response wrong: %s", rec.Body.String())
		}
		v, _ = ts.store.GetVersion(t.Context(), "1.0.0")
		if v.Status != domain.StatusPublished || v.RevokedAt != nil || v.RevokeReason != nil || v.RevocationTitle != nil {
			t.Fatalf("restore did not clear revocation: %+v", v)
		}
		rec = ts.do(http.MethodPost, "/api/admin/versions/1.1.0/restore", authHeaders(), nil)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "artifact_validation_failed" {
			t.Fatalf("bad restore status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("force-update", func(t *testing.T) {
		rec := ts.do(http.MethodPatch, "/api/admin/versions/1.0.0/force-update", authHeaders(), map[string]any{"force_update": true, "operator": "carol"})
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		out := decodeJSON(t, rec)
		if out["force_update"] != true || out["idempotent"] != false || out["status"] != "published" {
			t.Fatalf("force response = %v", out)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
		rec = ts.do(http.MethodPatch, "/api/admin/versions/1.0.0/force-update", authHeaders(), map[string]any{"force_update": true})
		if rec.Code != http.StatusOK || decodeJSON(t, rec)["idempotent"] != true {
			t.Fatalf("idempotent force status=%d body=%s", rec.Code, rec.Body.String())
		}
		for _, body := range []any{map[string]any{}, map[string]any{"force_update": nil}, map[string]any{"force_update": "yes"}, map[string]any{"force_update": 1}} {
			rec := ts.do(http.MethodPatch, "/api/admin/versions/1.0.0/force-update", authHeaders(), body)
			if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_force_update" {
				t.Fatalf("body %v: status=%d body=%s", body, rec.Code, rec.Body.String())
			}
		}
		rec = ts.do(http.MethodPatch, "/api/admin/versions/0.9.0/force-update", authHeaders(), map[string]any{"force_update": true})
		if rec.Code != http.StatusConflict || errorCode(t, rec) != "invalid_version_state" {
			t.Fatalf("draft force status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("delete and cleanup", func(t *testing.T) {
		rec := ts.do(http.MethodDelete, "/api/admin/versions/1.0.0", authHeaders(), map[string]any{"operator": "dave", "reason": "cleanup"})
		if rec.Code != http.StatusOK {
			t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
		}
		out := decodeJSON(t, rec)
		if out["status"] != "deleted" || out["version"] != "1.0.0" || out["idempotent"] != false || out["deleted_artifacts"].(float64) != 2 {
			t.Fatalf("delete response = %v", out)
		}
		if _, ok := out["channel_pointers"].(map[string]any); !ok {
			t.Fatalf("channel_pointers missing: %v", out)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
		rec = ts.do(http.MethodDelete, "/api/admin/versions/1.0.0", authHeaders(), nil)
		if rec.Code != http.StatusNotFound || errorCode(t, rec) != "version_not_found" {
			t.Fatalf("second delete status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodPost, "/api/admin/versions/1.0.0/cleanup", authHeaders(), nil)
		if rec.Code != http.StatusOK || decodeJSON(t, rec)["idempotent"] != true {
			t.Fatalf("cleanup status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodPost, "/api/admin/versions/0.9.0/cleanup", authHeaders(), nil)
		if rec.Code != http.StatusConflict || errorCode(t, rec) != "version_exists" {
			t.Fatalf("live cleanup status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("stats and webhook stubs", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/api/admin/stats/overview", authHeaders(), nil)
		if rec.Code != http.StatusNotImplemented || errorCode(t, rec) != "not_implemented" {
			t.Fatalf("stats stub status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodGet, "/api/admin/stats", nil, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("stats without auth status=%d", rec.Code)
		}
		for _, path := range []string{"/api/webhooks/github", "/api/webhook/release"} {
			rec := ts.do(http.MethodPost, path, nil, `{}`)
			if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != "webhook_unconfigured" {
				t.Fatalf("%s status=%d body=%s", path, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("legacy health", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/api/health", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d", rec.Code)
		}
		body := decodeJSON(t, rec)
		if body["status"] != "ok" || body["service"] != "axolotl-update-server" {
			t.Fatalf("health body = %v", body)
		}
		rec = ts.do(http.MethodHead, "/api/health", nil, nil)
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
			t.Fatalf("HEAD health wrong: %d %q", rec.Code, rec.Body.String())
		}
	})
}
