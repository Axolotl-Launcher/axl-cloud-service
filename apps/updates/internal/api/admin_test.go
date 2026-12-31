// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

func conflictRevision(t *testing.T, rec map[string]any) float64 {
	t.Helper()
	errObj := rec["error"].(map[string]any)
	if errObj["code"] != "revision_conflict" {
		t.Fatalf("expected revision_conflict, got %v", errObj)
	}
	details, ok := errObj["details"].(map[string]any)
	if !ok {
		t.Fatalf("missing details: %v", errObj)
	}
	cur, ok := details["current_revision"].(float64)
	if !ok {
		t.Fatalf("missing current_revision: %v", details)
	}
	return cur
}

func TestV1AdminAuth(t *testing.T) {
	ts := newTestServer(t)
	rec := ts.do(http.MethodGet, "/v1/admin/versions", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
	rec = ts.do(http.MethodGet, "/v1/admin/versions", map[string]string{"Authorization": "Bearer wrong"}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d", rec.Code)
	}
	rec = ts.do(http.MethodGet, "/v1/admin/versions", authHeaders(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorized status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeJSON(t, rec)
	if items, ok := body["items"].([]any); !ok || len(items) != 0 {
		t.Fatalf("items = %v", body["items"])
	}
	if v, present := body["next_cursor"]; !present || v != nil {
		t.Fatalf("next_cursor = %v", body["next_cursor"])
	}

	noAuth := newTestServerWithOptions(t, Options{}, "")
	rec = noAuth.do(http.MethodGet, "/v1/admin/versions", map[string]string{"Authorization": "Bearer x"}, nil)
	if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != "admin_auth_unconfigured" {
		t.Fatalf("unconfigured admin status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestV1AdminVersionLifecycle(t *testing.T) {
	ts := newTestServer(t)
	shaA := strings.Repeat("a", 64)
	shaB := strings.Repeat("b", 64)
	createBody := map[string]any{
		"version":  "1.2.3",
		"title":    "Release notes title",
		"notes":    "Notes",
		"channels": []string{"release"},
		"artifacts": []map[string]any{
			{
				"kind": "installer", "platform": "windows", "arch": "x86_64",
				"filename": "installer.exe", "size_bytes": 123, "sha256": shaA,
			},
			{
				"kind": "updater", "platform": "windows", "arch": "x86_64",
				"filename": "updater.exe", "size_bytes": 45, "sha256": shaB, "signature": "sig-1",
			},
		},
	}
	createHeaders := map[string]string{
		"Authorization":  "Bearer " + testAdminToken,
		"X-Axl-Operator": "alice",
	}

	t.Run("create draft", func(t *testing.T) {
		rec := ts.do(http.MethodPost, "/v1/admin/versions", createHeaders, createBody)
		if rec.Code != http.StatusCreated {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("ETag") != `"1"` || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("headers wrong: %v", rec.Header())
		}
		out := decodeJSON(t, rec)
		if out["version"] != "1.2.3" || out["title"] != "Release notes title" || out["notes"] != "Notes" || out["status"] != "draft" || out["revision"].(float64) != 1 {
			t.Fatalf("summary wrong: %v", out)
		}
		if out["published_at"] != nil || out["revoked_at"] != nil {
			t.Fatalf("published/revoked should be null: %v", out)
		}
		channels := out["channels"].([]any)
		if len(channels) != 1 || channels[0] != "release" {
			t.Fatalf("channels = %v", channels)
		}
		arts := out["artifacts"].([]any)
		if len(arts) != 2 {
			t.Fatalf("artifacts = %v", arts)
		}
		first := arts[0].(map[string]any)
		if first["id"] == "" || first["kind"] != "installer" || first["platform"] != "windows" || first["arch"] != "x86_64" || first["filename"] != "installer.exe" || first["size_bytes"].(float64) != 123 || first["sha256"] != shaA {
			t.Fatalf("first artifact wrong: %v", first)
		}
		if _, ok := first["signature"]; ok {
			t.Fatalf("signature must be omitted when absent: %v", first)
		}
		second := arts[1].(map[string]any)
		if second["signature"] != "sig-1" {
			t.Fatalf("updater signature missing: %v", second)
		}
		logs, err := ts.store.ListAuditLogs(t.Context(), 1)
		if err != nil || len(logs) != 1 {
			t.Fatalf("audit logs: %v err=%v", logs, err)
		}
		if logs[0].Action != "create_version" || logs[0].Operator != "alice" || logs[0].Version != "1.2.3" || logs[0].Channel != "release" {
			t.Fatalf("audit row wrong: %+v", logs[0])
		}
	})

	t.Run("get detail", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/v1/admin/versions/1.2.3", authHeaders(), nil)
		if rec.Code != http.StatusOK || rec.Header().Get("ETag") != `"1"` {
			t.Fatalf("status=%d etag=%q body=%s", rec.Code, rec.Header().Get("ETag"), rec.Body.String())
		}
		out := decodeJSON(t, rec)
		if out["force_update"] != false || out["minimum_version"] != nil {
			t.Fatalf("detail flags wrong: %v", out)
		}
		if plans, ok := out["plans"].([]any); !ok || len(plans) != 0 {
			t.Fatalf("plans = %v", out["plans"])
		}
		if out["created_at"] == nil || out["updated_at"] == nil {
			t.Fatalf("timestamps missing: %v", out)
		}
		// Not found / invalid path.
		rec = ts.do(http.MethodGet, "/v1/admin/versions/9.9.9", authHeaders(), nil)
		if rec.Code != http.StatusNotFound || errorCode(t, rec) != "version_not_found" {
			t.Fatalf("missing status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodGet, "/v1/admin/versions/1.2", authHeaders(), nil)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_version" {
			t.Fatalf("invalid version status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("create validation and conflicts", func(t *testing.T) {
		cases := []struct {
			name     string
			body     map[string]any
			wantCode int
			wantErr  string
		}{
			{"duplicate version", map[string]any{"version": "1.2.3", "title": "t", "notes": "", "channels": []string{"release"}}, 409, "version_exists"},
			{"duplicate core with build metadata", map[string]any{"version": "1.2.3+build.9", "title": "t", "notes": "", "channels": []string{"release"}}, 409, "version_exists"},
			{"invalid semver", map[string]any{"version": "1.2", "title": "t", "notes": "", "channels": []string{"release"}}, 400, "invalid_version"},
			{"missing title", map[string]any{"version": "2.0.0", "notes": "", "channels": []string{"release"}}, 400, "invalid_version_document"},
			{"empty title", map[string]any{"version": "2.0.0", "title": "  ", "notes": "", "channels": []string{"release"}}, 400, "invalid_version_document"},
			{"empty channels", map[string]any{"version": "2.0.0", "title": "t", "notes": "", "channels": []string{}}, 400, "invalid_version_document"},
			{"unknown channel", map[string]any{"version": "2.0.0", "title": "t", "notes": "", "channels": []string{"nightly"}}, 400, "invalid_channel"},
			{"bad artifact sha", map[string]any{"version": "2.0.0", "title": "t", "notes": "", "channels": []string{"release"}, "artifacts": []map[string]any{{"kind": "installer", "platform": "windows", "arch": "x86_64", "filename": "x.exe", "size_bytes": 1, "sha256": strings.Repeat("A", 64)}}}, 400, "invalid_artifact"},
			{"duplicate artifact filename", map[string]any{"version": "2.0.0", "title": "t", "notes": "", "channels": []string{"release"}, "artifacts": []map[string]any{
				{"kind": "installer", "platform": "windows", "arch": "x86_64", "filename": "x.exe", "size_bytes": 1, "sha256": shaA},
				{"kind": "portable", "platform": "windows", "arch": "x86_64", "filename": "x.exe", "size_bytes": 1, "sha256": shaB},
			}}, 400, "invalid_artifact"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rec := ts.do(http.MethodPost, "/v1/admin/versions", authHeaders(), tc.body)
				if rec.Code != tc.wantCode || errorCode(t, rec) != tc.wantErr {
					t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
				}
			})
		}
	})

	t.Run("patch optimistic concurrency", func(t *testing.T) {
		rec := ts.do(http.MethodPatch, "/v1/admin/versions/1.2.3", authHeaders(), map[string]any{"title": "x"})
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "if_match_required" {
			t.Fatalf("missing If-Match status=%d body=%s", rec.Code, rec.Body.String())
		}
		headers := authHeaders()
		headers["If-Match"] = `"9"`
		rec = ts.do(http.MethodPatch, "/v1/admin/versions/1.2.3", headers, map[string]any{"title": "x"})
		if rec.Code != http.StatusConflict {
			t.Fatalf("conflict status=%d", rec.Code)
		}
		if cur := conflictRevision(t, decodeJSON(t, rec)); cur != 1 {
			t.Fatalf("current_revision = %v, want 1", cur)
		}
		headers["If-Match"] = `"1"`
		rec = ts.do(http.MethodPatch, "/v1/admin/versions/1.2.3", headers, map[string]any{"title": "New title", "notes": "New notes"})
		if rec.Code != http.StatusOK {
			t.Fatalf("patch status=%d body=%s", rec.Code, rec.Body.String())
		}
		out := decodeJSON(t, rec)
		if out["title"] != "New title" || out["notes"] != "New notes" || out["revision"].(float64) != 2 {
			t.Fatalf("patched summary wrong: %v", out)
		}
		if len(out["artifacts"].([]any)) != 2 {
			t.Fatalf("artifacts changed by patch")
		}
		if rec.Header().Get("ETag") != `"2"` || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("patch headers wrong: %v", rec.Header())
		}
		headers["If-Match"] = `"2"`
		rec = ts.do(http.MethodPatch, "/v1/admin/versions/1.2.3", headers, map[string]any{"artifacts": []any{}})
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "artifacts_immutable" {
			t.Fatalf("artifacts patch status=%d body=%s", rec.Code, rec.Body.String())
		}
		headers["If-Match"] = `"1"`
		rec = ts.do(http.MethodPatch, "/v1/admin/versions/1.2.3", headers, map[string]any{"title": "Stale"})
		if rec.Code != http.StatusConflict || conflictRevision(t, decodeJSON(t, rec)) != 2 {
			t.Fatalf("stale patch status=%d body=%s", rec.Code, rec.Body.String())
		}
		headers["If-Match"] = `"2"`
		rec = ts.do(http.MethodPatch, "/v1/admin/versions/1.2.3", headers, map[string]any{})
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_version_update" {
			t.Fatalf("empty patch status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("list filters and pagination", func(t *testing.T) {
		seedVersion(t, ts.store, "1.0.0", domain.StatusPublished, []string{"release"},
			testArtifact("1.0.0", "l100", "installer", "windows", "x86_64", nil, true))
		seedVersion(t, ts.store, "2.0.0-beta.1", domain.StatusPublished, []string{"beta"},
			testArtifact("2.0.0-beta.1", "l200", "installer", "linux", "x86_64", nil, true))
		seedVersion(t, ts.store, "0.5.0", domain.StatusDraft, []string{"release"})

		rec := ts.do(http.MethodGet, "/v1/admin/versions?limit=2", authHeaders(), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
		}
		page := decodeJSON(t, rec)
		items := page["items"].([]any)
		if len(items) != 2 || items[0].(map[string]any)["version"] != "2.0.0-beta.1" || items[1].(map[string]any)["version"] != "1.2.3" {
			t.Fatalf("page 1 wrong: %v", page)
		}
		cursor, _ := page["next_cursor"].(string)
		if cursor == "" {
			t.Fatalf("expected next_cursor: %v", page)
		}
		rec = ts.do(http.MethodGet, "/v1/admin/versions?limit=2&cursor="+cursor, authHeaders(), nil)
		page = decodeJSON(t, rec)
		items = page["items"].([]any)
		if len(items) != 2 || items[0].(map[string]any)["version"] != "1.0.0" || items[1].(map[string]any)["version"] != "0.5.0" {
			t.Fatalf("page 2 wrong: %v", page)
		}
		if page["next_cursor"] != nil {
			t.Fatalf("final next_cursor = %v", page["next_cursor"])
		}

		filters := []struct {
			query string
			want  []string
		}{
			{"?channel=beta", []string{"2.0.0-beta.1"}},
			{"?platform=linux", []string{"2.0.0-beta.1"}},
			{"?status=draft", []string{"1.2.3", "0.5.0"}},
			{"?version=1.0.0", []string{"1.0.0"}},
		}
		for _, f := range filters {
			rec := ts.do(http.MethodGet, "/v1/admin/versions"+f.query, authHeaders(), nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status=%d body=%s", f.query, rec.Code, rec.Body.String())
			}
			got := []string{}
			for _, it := range decodeJSON(t, rec)["items"].([]any) {
				got = append(got, it.(map[string]any)["version"].(string))
			}
			if strings.Join(got, ",") != strings.Join(f.want, ",") {
				t.Fatalf("%s got %v want %v", f.query, got, f.want)
			}
		}
		for _, q := range []string{"?limit=0", "?limit=101", "?status=weird", "?channel=nightly", "?platform=bsd", "?cursor=%21%21"} {
			rec := ts.do(http.MethodGet, "/v1/admin/versions"+q, authHeaders(), nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s status=%d body=%s", q, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("plans", func(t *testing.T) {
		rec := ts.do(http.MethodGet, "/v1/admin/versions/1.2.3/plans", authHeaders(), nil)
		if rec.Code != http.StatusOK || len(decodeJSON(t, rec)["plans"].([]any)) != 0 {
			t.Fatalf("initial plans: %d %s", rec.Code, rec.Body.String())
		}
		planBody := map[string]any{"normal_rate_bp": 100, "priority_rate_bp": 500, "paused": false}

		rec = ts.do(http.MethodPut, "/v1/admin/versions/1.2.3/plans/release/windows/installer", authHeaders(), planBody)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "if_match_required" {
			t.Fatalf("missing If-Match status=%d body=%s", rec.Code, rec.Body.String())
		}
		headers := authHeaders()
		headers["If-Match"] = `"1"`
		rec = ts.do(http.MethodPut, "/v1/admin/versions/1.2.3/plans/release/windows/installer", headers, planBody)
		if rec.Code != http.StatusConflict || conflictRevision(t, decodeJSON(t, rec)) != 2 {
			t.Fatalf("stale plan status=%d body=%s", rec.Code, rec.Body.String())
		}
		headers["If-Match"] = `"2"`
		for name, body := range map[string]map[string]any{
			"priority below normal": {"normal_rate_bp": 100, "priority_rate_bp": 50, "paused": false},
			"out of range":          {"normal_rate_bp": 10001, "priority_rate_bp": 10001, "paused": false},
			"missing paused":        {"normal_rate_bp": 10, "priority_rate_bp": 20},
			"negative":              {"normal_rate_bp": -1, "priority_rate_bp": 20, "paused": false},
		} {
			rec := ts.do(http.MethodPut, "/v1/admin/versions/1.2.3/plans/release/windows/installer", headers, body)
			if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_plan" {
				t.Fatalf("%s: status=%d body=%s", name, rec.Code, rec.Body.String())
			}
		}
		rec = ts.do(http.MethodPut, "/v1/admin/versions/1.2.3/plans/nightly/windows/installer", headers, planBody)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_channel" {
			t.Fatalf("invalid channel status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodPut, "/v1/admin/versions/1.2.3/plans/release/bsd/installer", headers, planBody)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_plan" {
			t.Fatalf("invalid platform status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodPut, "/v1/admin/versions/9.9.9/plans/release/windows/installer", map[string]string{"Authorization": "Bearer " + testAdminToken, "If-Match": `"1"`}, planBody)
		if rec.Code != http.StatusNotFound || errorCode(t, rec) != "version_not_found" {
			t.Fatalf("unknown version plan status=%d body=%s", rec.Code, rec.Body.String())
		}

		rec = ts.do(http.MethodPut, "/v1/admin/versions/1.2.3/plans/release/windows/installer", headers, planBody)
		if rec.Code != http.StatusOK {
			t.Fatalf("put plan status=%d body=%s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("ETag") != `"3"` || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("plan headers wrong: %v", rec.Header())
		}
		out := decodeJSON(t, rec)
		if out["version"] != "1.2.3" || out["channel"] != "release" || out["platform"] != "windows" || out["package_kind"] != "installer" || out["normal_rate_bp"].(float64) != 100 || out["priority_rate_bp"].(float64) != 500 || out["paused"] != false {
			t.Fatalf("plan response wrong: %v", out)
		}
		if _, leaked := out["salt"]; leaked {
			t.Fatalf("salt must not be exposed: %v", out)
		}
		plans, _ := ts.store.ListAllPlans(t.Context())
		if len(plans) != 1 || len(plans[0].Salt) != 32 {
			t.Fatalf("stored plans wrong: %+v", plans)
		}
		salt := plans[0].Salt

		headers["If-Match"] = `"3"`
		rec = ts.do(http.MethodPut, "/v1/admin/versions/1.2.3/plans/release/windows/installer", headers, map[string]any{"normal_rate_bp": 200, "priority_rate_bp": 600, "paused": true})
		if rec.Code != http.StatusOK || rec.Header().Get("ETag") != `"4"` {
			t.Fatalf("update plan status=%d etag=%q body=%s", rec.Code, rec.Header().Get("ETag"), rec.Body.String())
		}
		plans, _ = ts.store.ListAllPlans(t.Context())
		if len(plans) != 1 || plans[0].Salt != salt || plans[0].NormalRateBP != 200 || plans[0].PriorityRateBP != 600 || !plans[0].Paused {
			t.Fatalf("updated plan store state wrong: %+v", plans)
		}
		rec = ts.do(http.MethodGet, "/v1/admin/versions/1.2.3/plans", authHeaders(), nil)
		if len(decodeJSON(t, rec)["plans"].([]any)) != 1 {
			t.Fatalf("plans list wrong: %s", rec.Body.String())
		}
		rec = ts.do(http.MethodGet, "/v1/admin/versions/1.2.3", authHeaders(), nil)
		detail := decodeJSON(t, rec)
		if detail["revision"].(float64) != 4 || len(detail["plans"].([]any)) != 1 {
			t.Fatalf("detail after plans wrong: %v", detail)
		}
	})

	t.Run("min-supported", func(t *testing.T) {
		rec := ts.do(http.MethodPut, "/v1/admin/min-supported/release/windows-x86_64", authHeaders(), map[string]any{"min_version": "1.0.0"})
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "if_match_required" {
			t.Fatalf("missing If-Match status=%d body=%s", rec.Code, rec.Body.String())
		}
		headers := authHeaders()
		headers["If-Match"] = `"1"`
		rec = ts.do(http.MethodPut, "/v1/admin/min-supported/release/windows-x86_64", headers, map[string]any{"min_version": "1.0.0"})
		if rec.Code != http.StatusConflict || conflictRevision(t, decodeJSON(t, rec)) != 0 {
			t.Fatalf("stale create rule status=%d body=%s", rec.Code, rec.Body.String())
		}
		headers["If-Match"] = `"0"`
		rec = ts.do(http.MethodPut, "/v1/admin/min-supported/release/windows-x86_64", headers, map[string]any{"min_version": "1.0.0"})
		if rec.Code != http.StatusOK {
			t.Fatalf("create rule status=%d body=%s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("ETag") != `"1"` || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("rule headers wrong: %v", rec.Header())
		}
		out := decodeJSON(t, rec)
		if out["channel"] != "release" || out["target"] != "windows-x86_64" || out["min_version"] != "1.0.0" || out["revision"].(float64) != 1 {
			t.Fatalf("rule response wrong: %v", out)
		}
		headers["If-Match"] = `"0"`
		rec = ts.do(http.MethodPut, "/v1/admin/min-supported/release/windows-x86_64", headers, map[string]any{"min_version": "1.1.0"})
		if rec.Code != http.StatusConflict || conflictRevision(t, decodeJSON(t, rec)) != 1 {
			t.Fatalf("stale update rule status=%d body=%s", rec.Code, rec.Body.String())
		}
		headers["If-Match"] = `"1"`
		rec = ts.do(http.MethodPut, "/v1/admin/min-supported/release/windows-x86_64", headers, map[string]any{"min_version": "1.1.0"})
		if rec.Code != http.StatusOK || decodeJSON(t, rec)["revision"].(float64) != 2 {
			t.Fatalf("update rule status=%d body=%s", rec.Code, rec.Body.String())
		}
		for name, tc := range map[string]struct {
			path string
			body map[string]any
			code string
		}{
			"invalid channel": {"/v1/admin/min-supported/nightly/windows-x86_64", map[string]any{"min_version": "1.0.0"}, "invalid_channel"},
			"invalid target":  {"/v1/admin/min-supported/release/solaris", map[string]any{"min_version": "1.0.0"}, "invalid_target"},
			"invalid version": {"/v1/admin/min-supported/release/windows-x86_64", map[string]any{"min_version": "1.0"}, "invalid_version"},
			"missing min":     {"/v1/admin/min-supported/release/windows-x86_64", map[string]any{}, "invalid_request"},
		} {
			rec := ts.do(http.MethodPut, tc.path, headers, tc.body)
			if rec.Code != http.StatusBadRequest || errorCode(t, rec) != tc.code {
				t.Fatalf("%s: status=%d body=%s", name, rec.Code, rec.Body.String())
			}
		}
		headers3 := authHeaders()
		headers3["If-Match"] = `"0"`
		rec = ts.do(http.MethodPut, "/v1/admin/min-supported/release/windows/installer", headers3, map[string]any{"min_version": "1.2.0"})
		if rec.Code != http.StatusOK {
			t.Fatalf("3-seg rule status=%d body=%s", rec.Code, rec.Body.String())
		}
		out = decodeJSON(t, rec)
		if out["target"] != "windows" || out["package_kind"] != "installer" || out["min_version"] != "1.2.0" {
			t.Fatalf("3-seg rule response wrong: %v", out)
		}
		rec = ts.do(http.MethodGet, "/v1/admin/min-supported", authHeaders(), nil)
		if rec.Code != http.StatusOK || len(decodeJSON(t, rec)["rules"].([]any)) != 2 {
			t.Fatalf("rules list wrong: %d %s", rec.Code, rec.Body.String())
		}
		logs, _ := ts.store.ListAuditLogs(t.Context(), 10)
		found := false
		for _, l := range logs {
			if l.Action == "min_supported_update" && l.Channel == "release" {
				found = true
			}
		}
		if !found {
			t.Fatalf("min_supported_update audit missing: %+v", logs)
		}
	})

	t.Run("revoke terminal and recommendation disabled", func(t *testing.T) {
		rec := ts.do(http.MethodPost, "/v1/admin/versions/1.2.3/revoke", authHeaders(), nil)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "if_match_required" {
			t.Fatalf("missing If-Match status=%d body=%s", rec.Code, rec.Body.String())
		}
		headers := authHeaders()
		headers["If-Match"] = `"1"`
		rec = ts.do(http.MethodPost, "/v1/admin/versions/1.2.3/revoke", headers, nil)
		if rec.Code != http.StatusConflict || conflictRevision(t, decodeJSON(t, rec)) != 4 {
			t.Fatalf("stale revoke status=%d body=%s", rec.Code, rec.Body.String())
		}
		headers["If-Match"] = `"4"`
		rec = ts.do(http.MethodPost, "/v1/admin/versions/1.2.3/revoke", headers, map[string]any{
			"reason": "bad release",
			"notice": map[string]any{"title": "Revoked title", "impact": "Impact", "remediation": "Fix", "advisory_url": "https://adv.example/1"},
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("revoke status=%d body=%s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("ETag") != `"5"` || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("revoke headers wrong: %v", rec.Header())
		}
		out := decodeJSON(t, rec)
		if out["status"] != "revoked" || out["revoked_at"] == nil || out["revision"].(float64) != 5 {
			t.Fatalf("revoke summary wrong: %v", out)
		}
		rec = ts.do(http.MethodGet, "/v1/admin/versions/1.2.3", authHeaders(), nil)
		detail := decodeJSON(t, rec)
		if detail["revoke_reason"] != "bad release" || detail["revocation_title"] != "Revoked title" || detail["revocation_impact"] != "Impact" || detail["revocation_remediation"] != "Fix" || detail["revocation_advisory_url"] != "https://adv.example/1" {
			t.Fatalf("revocation fields wrong: %v", detail)
		}
		headers["If-Match"] = `"5"`
		rec = ts.do(http.MethodPost, "/v1/admin/versions/1.2.3/revoke", headers, nil)
		if rec.Code != http.StatusConflict || errorCode(t, rec) != "version_revoked" {
			t.Fatalf("second revoke status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodPost, "/v1/admin/versions/1.2/revoke", authHeaders(), nil)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_version" {
			t.Fatalf("invalid version revoke status=%d body=%s", rec.Code, rec.Body.String())
		}
		headers["If-Match"] = `"0"`
		rec = ts.do(http.MethodPost, "/v1/admin/versions/9.9.9/revoke", headers, nil)
		if rec.Code != http.StatusNotFound || errorCode(t, rec) != "version_not_found" {
			t.Fatalf("missing revoke status=%d body=%s", rec.Code, rec.Body.String())
		}

		// Seed a published, planned version and revoke it through the v1 admin
		// API; /v1/updates/check must stop recommending it.
		seedVersion(t, ts.store, "3.0.0", domain.StatusPublished, []string{"release"},
			testArtifact("3.0.0", "rec3", "installer", "windows", "x86_64", nil, true))
		seedPlan(t, ts.store, "3.0.0", "release", "windows", "installer", 10000, 10000, false)
		check := ts.do(http.MethodGet, "/v1/updates/check", fullCheckHeaders("1.0.0"), nil)
		if decodeJSON(t, check)["recommended"].(map[string]any)["version"] != "3.0.0" {
			t.Fatalf("expected 3.0.0 recommendation: %s", check.Body.String())
		}
		v3, _ := ts.store.GetVersion(t.Context(), "3.0.0")
		revokeHeaders := authHeaders()
		revokeHeaders["If-Match"] = `"` + itoa(v3.Revision) + `"`
		rec = ts.do(http.MethodPost, "/v1/admin/versions/3.0.0/revoke", revokeHeaders, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("revoke 3.0.0 status=%d body=%s", rec.Code, rec.Body.String())
		}
		check = ts.do(http.MethodGet, "/v1/updates/check", fullCheckHeaders("1.0.0"), nil)
		if decodeJSON(t, check)["recommended"] != nil {
			t.Fatalf("revoked version still recommended: %s", check.Body.String())
		}
	})
}
