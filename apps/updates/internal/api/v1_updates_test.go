// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

func TestV1CheckClientContextValidation(t *testing.T) {
	ts := newTestServer(t)

	t.Run("all missing fields", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/v1/updates/check", nil, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
		}
		body := decodeJSON(t, rec)
		env := body["error"].(map[string]any)
		if env["code"] != "invalid_client_context" || env["message"] != "Client context is missing or invalid." {
			t.Fatalf("unexpected error envelope: %v", env)
		}
		if env["request_id"] == "" || env["request_id"] != rec.Header().Get("X-Request-ID") {
			t.Fatalf("request_id mismatch: %v vs %q", env["request_id"], rec.Header().Get("X-Request-ID"))
		}
		missing, _ := body["missing_fields"].([]any)
		want := []string{HeaderSource, HeaderVersion, HeaderChannel, HeaderPlatform, HeaderArch, HeaderPackageKind, HeaderInstallID}
		if len(missing) != len(want) {
			t.Fatalf("missing_fields = %v, want %v", missing, want)
		}
		for i, w := range want {
			if missing[i] != w {
				t.Fatalf("missing_fields[%d] = %v, want %s", i, missing[i], w)
			}
		}
		invalid, ok := body["invalid_fields"].([]any)
		if !ok || len(invalid) != 0 {
			t.Fatalf("invalid_fields = %v, want []", body["invalid_fields"])
		}
	})

	t.Run("all invalid fields", func(t *testing.T) {
		headers := map[string]string{
			HeaderSource:      strings.Repeat("s", 65),
			HeaderVersion:     "v1.2.3",
			HeaderChannel:     "nightly",
			HeaderPlatform:    "solaris",
			HeaderArch:        "riscv64",
			HeaderPackageKind: strings.Repeat("k", 65),
			HeaderInstallID:   "bad install id!",
			HeaderPriority:    "maybe",
		}
		rec := ts.do(http.MethodGet, "/v1/updates/check", headers, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
		body := decodeJSON(t, rec)
		if body["error"].(map[string]any)["code"] != "invalid_client_context" {
			t.Fatalf("wrong code: %v", body)
		}
		if missing, _ := body["missing_fields"].([]any); len(missing) != 0 {
			t.Fatalf("expected no missing fields, got %v", missing)
		}
		invalid, _ := body["invalid_fields"].([]any)
		fields := map[string]bool{}
		for _, item := range invalid {
			m := item.(map[string]any)
			field, _ := m["field"].(string)
			reason, _ := m["reason"].(string)
			if reason == "" {
				t.Fatalf("invalid field %s has empty reason", field)
			}
			fields[field] = true
		}
		for _, f := range []string{HeaderSource, HeaderVersion, HeaderChannel, HeaderPlatform, HeaderArch, HeaderPackageKind, HeaderInstallID, HeaderPriority} {
			if !fields[f] {
				t.Fatalf("expected %s in invalid_fields, got %v", f, fields)
			}
		}
	})

	t.Run("stable alias and priority accepted", func(t *testing.T) {
		headers := fullCheckHeaders("1.0.0")
		headers[HeaderChannel] = "stable"
		headers[HeaderPriority] = "true"
		rec := ts.do(http.MethodGet, "/v1/updates/check", headers, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		body := decodeJSON(t, rec)
		if body["channel"] != "release" {
			t.Fatalf("channel = %v, want release", body["channel"])
		}
		if body["recommended"] != nil {
			t.Fatalf("expected null recommendation, got %v", body["recommended"])
		}
		if body["force_update"] != false {
			t.Fatalf("force_update = %v", body["force_update"])
		}
		if body["repair"] != nil {
			t.Fatalf("repair = %v, want null", body["repair"])
		}
		if notices, ok := body["notices"].([]any); !ok || len(notices) != 0 {
			t.Fatalf("notices = %v, want []", body["notices"])
		}
		if body["revision"] == "" || body["checked_at"] != fixedNow.Format(time.RFC3339Nano) {
			t.Fatalf("revision/checked_at wrong: %v", body)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
	})
}

func TestV1CheckHappyAndForceRepair(t *testing.T) {
	ts := newTestServer(t)
	inst := testArtifact("2.0.0", "inst-200", "installer", "windows", "x86_64", nil, true)
	inst.InstructionsURL = strPtr("https://docs.example/install")
	inst.UpgradeHint = strPtr("Run the installer")
	upd := testArtifact("2.0.0", "upd-200", "updater", "windows", "x86_64", nil, true)
	seedVersion(t, ts.store, "2.0.0", domain.StatusPublished, []string{"release"}, inst, upd)
	seedPlan(t, ts.store, "2.0.0", "release", "windows", "installer", 10000, 10000, false)
	// A paused draft and an unreachable prerelease must not be recommended.
	seedVersion(t, ts.store, "3.0.0-beta.1", domain.StatusPublished, []string{"beta", "release"},
		testArtifact("3.0.0-beta.1", "pre", "installer", "windows", "x86_64", nil, true))

	rec := ts.do(http.MethodGet, "/v1/updates/check", fullCheckHeaders("1.0.0"), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	body := decodeJSON(t, rec)
	if body["current_version"] != "1.0.0" || body["channel"] != "release" {
		t.Fatalf("echo fields wrong: %v", body)
	}
	if body["recommended"] == nil {
		t.Fatalf("expected recommendation, got body=%s", rec.Body.String())
	}
	recMap := body["recommended"].(map[string]any)
	if recMap["version"] != "2.0.0" || recMap["title"] != "Axolotl 2.0.0" || recMap["notes"] != "Release notes for 2.0.0" {
		t.Fatalf("recommendation wrong: %v", recMap)
	}
	if recMap["upgrade_method"] != domain.InstallMethodExternal {
		t.Fatalf("upgrade_method = %v", recMap["upgrade_method"])
	}
	if recMap["instructions_url"] != "https://docs.example/install" || recMap["upgrade_hint"] != "Run the installer" {
		t.Fatalf("instructions/hint wrong: %v", recMap)
	}
	if recMap["size_bytes"].(float64) != 1000 {
		t.Fatalf("size_bytes = %v", recMap["size_bytes"])
	}
	arts := recMap["artifacts"].([]any)
	if len(arts) != 2 {
		t.Fatalf("artifacts = %v", arts)
	}
	first := arts[0].(map[string]any)
	if first["id"] != "inst-200" || first["kind"] != "installer" || first["platform"] != "windows" || first["arch"] != "x86_64" {
		t.Fatalf("first artifact wrong: %v", first)
	}
	if first["url"] != "https://dist.example/dist/2.0.0/inst-200.bin" {
		t.Fatalf("artifact url = %v", first["url"])
	}
	if _, ok := first["download_resolve_url"]; ok {
		t.Fatalf("download_resolve_url must be omitted without MIRRORS_PUBLIC_BASE_URL")
	}

	// Force update flow: current revoked below min supported, target has repair artifact.
	repair := testArtifact("4.0.0", "rep-400", "installer", "windows", "x86_64", []string{domain.RoleFull, domain.RoleRepair}, true)
	seedVersion(t, ts.store, "4.0.0", domain.StatusPublished, []string{"release"}, repair)
	seedPlan(t, ts.store, "4.0.0", "release", "windows", "installer", 10000, 10000, false)
	seedVersion(t, ts.store, "1.5.0", domain.StatusPublished, []string{"release"},
		testArtifact("1.5.0", "min", "installer", "windows", "x86_64", nil, true))
	seedMinSupported(t, ts.store, "release", "windows", "installer", "1.5.0")
	// Current version 1.0.0 is revoked with a notice attached through the legacy
	// revoke endpoint.
	seedVersion(t, ts.store, "1.0.0", domain.StatusRevoked, []string{"release"})
	rec = ts.do(http.MethodPost, "/api/admin/versions/1.0.0/revoke", authHeaders(), map[string]any{
		"operator": "alice", "reason": "CVE-2026-1",
		"notice": map[string]any{"title": "Security revocation", "impact": "RCE", "remediation": "Upgrade now", "advisory_url": "https://security.example/1"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke seed: %d %s", rec.Code, rec.Body.String())
	}

	rec = ts.do(http.MethodGet, "/v1/updates/check", fullCheckHeaders("1.0.0"), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("force check status = %d body=%s", rec.Code, rec.Body.String())
	}
	body = decodeJSON(t, rec)
	if body["force_update"] != true {
		t.Fatalf("force_update = %v, want true (body=%s)", body["force_update"], rec.Body.String())
	}
	if body["repair"] != nil {
		t.Fatalf("repair = %v, want null", body["repair"])
	}
	notices := body["notices"].([]any)
	if len(notices) != 1 {
		t.Fatalf("notices = %v", notices)
	}
	notice := notices[0].(map[string]any)
	if notice["version"] != "1.0.0" || notice["title"] != "Security revocation" || notice["impact"] != "RCE" || notice["remediation"] != "Upgrade now" || notice["advisory_url"] != "https://security.example/1" {
		t.Fatalf("notice wrong: %v", notice)
	}

	// Without a repair artifact force is false and repair guidance is returned.
	ts2 := newTestServer(t)
	seedVersion(t, ts2.store, "2.0.0", domain.StatusPublished, []string{"release"},
		testArtifact("2.0.0", "plain", "installer", "windows", "x86_64", nil, true))
	seedPlan(t, ts2.store, "2.0.0", "release", "windows", "installer", 10000, 10000, false)
	seedVersion(t, ts2.store, "1.5.0", domain.StatusPublished, []string{"release"},
		testArtifact("1.5.0", "min2", "installer", "windows", "x86_64", nil, true))
	seedMinSupported(t, ts2.store, "release", "windows", "installer", "1.5.0")
	rec = ts2.do(http.MethodGet, "/v1/updates/check", fullCheckHeaders("1.0.0"), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body = decodeJSON(t, rec)
	if body["force_update"] != false {
		t.Fatalf("force_update = %v, want false", body["force_update"])
	}
	repairMap := body["repair"].(map[string]any)
	if repairMap["available"] != false || repairMap["message"] == "" || repairMap["help_url"] != "https://help.example/repair" || repairMap["manual_download_url"] != "https://help.example/repair" {
		t.Fatalf("repair block wrong: %v", repairMap)
	}

	// MIRRORS_PUBLIC_BASE_URL adds download_resolve_url.
	ts3 := newTestServerWithOptions(t, Options{MirrorsPublicBaseURL: "https://api.example"}, testAdminToken)
	seedVersion(t, ts3.store, "2.0.0", domain.StatusPublished, []string{"release"},
		testArtifact("2.0.0", "mirror-art", "installer", "windows", "x86_64", nil, true))
	seedPlan(t, ts3.store, "2.0.0", "release", "windows", "installer", 10000, 10000, false)
	rec = ts3.do(http.MethodGet, "/v1/updates/check", fullCheckHeaders("1.0.0"), nil)
	body = decodeJSON(t, rec)
	art := body["recommended"].(map[string]any)["artifacts"].([]any)[0].(map[string]any)
	if art["download_resolve_url"] != "https://api.example/v1/downloads/resolve?artifact_id=mirror-art" {
		t.Fatalf("download_resolve_url = %v", art["download_resolve_url"])
	}
}

func strPtr(s string) *string { return &s }

func TestV1Recheck(t *testing.T) {
	ts := newTestServer(t)
	inst := testArtifact("2.0.0", "recheck-inst", "installer", "windows", "x86_64", nil, true)
	seedVersion(t, ts.store, "2.0.0", domain.StatusPublished, []string{"release"}, inst)
	seedPlan(t, ts.store, "2.0.0", "release", "windows", "installer", 10000, 10000, false)
	seedVersion(t, ts.store, "1.0.0", domain.StatusRevoked, []string{"release"})

	headers := fullCheckHeaders("1.0.0")
	body := map[string]any{"target_version": "2.0.0", "artifact_sha256": inst.SHA256}
	rec := ts.do(http.MethodPost, "/v1/updates/recheck", headers, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("recheck status = %d body=%s", rec.Code, rec.Body.String())
	}
	out := decodeJSON(t, rec)
	if out["installable"] != true {
		t.Fatalf("installable = %v body=%s", out["installable"], rec.Body.String())
	}
	if _, present := out["reason"]; present {
		t.Fatalf("reason must be omitted when installable: %v", out)
	}
	if out["recommendation"].(map[string]any)["version"] != "2.0.0" {
		t.Fatalf("recommendation = %v", out["recommendation"])
	}
	if notices, ok := out["notices"].([]any); !ok || len(notices) != 1 {
		t.Fatalf("notices = %v, want revoked current notice", out["notices"])
	}
	if out["checked_at"] == nil {
		t.Fatal("missing checked_at")
	}

	cases := []struct {
		name       string
		headers    map[string]string
		body       map[string]any
		wantCode   string
		wantReason string
	}{
		{"artifact unavailable", headers, map[string]any{"target_version": "2.0.0", "artifact_sha256": strings.Repeat("0", 64)}, "", "artifact_unavailable"},
		{"revoked target", headers, map[string]any{"target_version": "1.0.0", "artifact_sha256": inst.SHA256}, "", "revoked"},
		{"missing target", headers, map[string]any{"target_version": "9.9.9", "artifact_sha256": inst.SHA256}, "", "recommendation_changed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := ts.do(http.MethodPost, "/v1/updates/recheck", tc.headers, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			out := decodeJSON(t, rec)
			if out["installable"] != false || out["reason"] != tc.wantReason {
				t.Fatalf("got installable=%v reason=%v, want false/%s", out["installable"], out["reason"], tc.wantReason)
			}
		})
	}

	t.Run("body missing fields", func(t *testing.T) {
		rec := ts.do(http.MethodPost, "/v1/updates/recheck", headers, map[string]any{})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", rec.Code)
		}
		out := decodeJSON(t, rec)
		missing := out["missing_fields"].([]any)
		if len(missing) != 2 || missing[0] != "target_version" || missing[1] != "artifact_sha256" {
			t.Fatalf("missing = %v", missing)
		}
		if out["error"].(map[string]any)["code"] != "invalid_client_context" {
			t.Fatalf("wrong code: %v", out)
		}
	})

	t.Run("invalid body fields", func(t *testing.T) {
		rec := ts.do(http.MethodPost, "/v1/updates/recheck", headers, map[string]any{
			"target_version": "1.2", "artifact_sha256": strings.Repeat("A", 64),
		})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", rec.Code)
		}
		out := decodeJSON(t, rec)
		invalid := out["invalid_fields"].([]any)
		fields := map[string]bool{}
		for _, it := range invalid {
			fields[it.(map[string]any)["field"].(string)] = true
		}
		if !fields["target_version"] || !fields["artifact_sha256"] {
			t.Fatalf("invalid fields = %v", invalid)
		}
	})

	t.Run("invalid body json", func(t *testing.T) {
		rec := ts.do(http.MethodPost, "/v1/updates/recheck", headers, "[]")
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_client_context" {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
}

func TestV1Notices(t *testing.T) {
	ts := newTestServer(t)
	v := domain.Version{
		Version: "1.0.0", Title: "Bad release", Status: domain.StatusRevoked,
		RevocationImpact:      strPtr("Impact text"),
		RevocationRemediation: strPtr("Remediation text"),
		RevocationAdvisoryURL: strPtr("https://advisory.example/1"),
	}
	if _, err := ts.store.CreateVersion(t.Context(), v, []string{"release"}, nil); err != nil {
		t.Fatal(err)
	}
	rec := ts.do(http.MethodGet, "/v1/updates/notices", map[string]string{
		HeaderVersion: "1.0.0", HeaderChannel: "release",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	out := decodeJSON(t, rec)
	notices := out["notices"].([]any)
	if len(notices) != 1 {
		t.Fatalf("notices = %v", notices)
	}
	n := notices[0].(map[string]any)
	if n["version"] != "1.0.0" || n["title"] != "Bad release" || n["impact"] != "Impact text" || n["remediation"] != "Remediation text" || n["advisory_url"] != "https://advisory.example/1" {
		t.Fatalf("notice wrong: %v", n)
	}

	// Channel alias accepted.
	rec = ts.do(http.MethodGet, "/v1/updates/notices", map[string]string{
		HeaderVersion: "1.0.0", HeaderChannel: "stable",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("stable alias status = %d", rec.Code)
	}
	// No revoked version -> empty notices.
	rec = ts.do(http.MethodGet, "/v1/updates/notices", map[string]string{
		HeaderVersion: "2.0.0", HeaderChannel: "release",
	}, nil)
	if rec.Code != http.StatusOK || len(decodeJSON(t, rec)["notices"].([]any)) != 0 {
		t.Fatalf("expected empty notices: %d %s", rec.Code, rec.Body.String())
	}
	// Missing headers -> structured 400.
	rec = ts.do(http.MethodGet, "/v1/updates/notices", nil, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	out = decodeJSON(t, rec)
	if out["error"].(map[string]any)["code"] != "invalid_client_context" {
		t.Fatalf("code = %v", out)
	}
	missing := out["missing_fields"].([]any)
	if len(missing) != 2 || missing[0] != HeaderVersion || missing[1] != HeaderChannel {
		t.Fatalf("missing = %v", missing)
	}
	// Invalid version/channel -> invalid_fields.
	rec = ts.do(http.MethodGet, "/v1/updates/notices", map[string]string{
		HeaderVersion: "1.0", HeaderChannel: "nightly",
	}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
	if len(decodeJSON(t, rec)["invalid_fields"].([]any)) != 2 {
		t.Fatalf("expected 2 invalid fields: %s", rec.Body.String())
	}
}
