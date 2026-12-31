// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/store"
)

func TestAdminAuth(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(http.MethodGet, "/v1/admin/security/advisories", nil, nil)
	expectError(t, rec, http.StatusUnauthorized, "unauthorized")
	if rec.Header().Get("WWW-Authenticate") == "" {
		t.Fatal("401 missing WWW-Authenticate")
	}
	rec = env.do(http.MethodGet, "/v1/admin/security/advisories", map[string]string{"Authorization": "Bearer wrong"}, nil)
	expectError(t, rec, http.StatusUnauthorized, "unauthorized")
	rec = env.do(http.MethodGet, "/v1/admin/security/advisories", env.adminHeaders(nil), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorized list status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("admin Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	body := decodeJSON(t, rec)
	if items := asSlice(t, body["items"]); len(items) != 0 {
		t.Fatalf("items = %v", items)
	}
	if v, ok := body["next_cursor"]; !ok || v != nil {
		t.Fatalf("next_cursor = %v present=%v", v, ok)
	}

	// Every admin route requires auth.
	routes := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, "/v1/admin/security/advisories", validAdvisoryBody()},
		{http.MethodPatch, "/v1/admin/security/advisories/x", validAdvisoryBody()},
		{http.MethodPost, "/v1/admin/security/advisories/x/revoke", nil},
		{http.MethodGet, "/v1/admin/security/rules", nil},
		{http.MethodPost, "/v1/admin/security/rules", validRuleBody("x")},
		{http.MethodPatch, "/v1/admin/security/rules/x", validRuleBody("x")},
		{http.MethodPost, "/v1/admin/security/rules/x/revoke", nil},
		{http.MethodPost, "/v1/admin/security/evaluate", map[string]any{"inventory": map[string]any{"minecraft": map[string]any{"version": "1.20.1"}}}},
	}
	for _, route := range routes {
		rec := env.do(route.method, route.path, nil, route.body)
		expectError(t, rec, http.StatusUnauthorized, "unauthorized")
	}

	// Unconfigured ADMIN_TOKEN yields 503 admin_auth_unconfigured.
	unconfigured := newTestEnvWith(t, "", nil)
	rec = unconfigured.do(http.MethodGet, "/v1/admin/security/advisories", map[string]string{"Authorization": "Bearer anything"}, nil)
	expectError(t, rec, http.StatusServiceUnavailable, "admin_auth_unconfigured")
	rec = unconfigured.do(http.MethodPost, "/v1/admin/security/advisories", map[string]string{"Authorization": "Bearer anything"}, validAdvisoryBody())
	expectError(t, rec, http.StatusServiceUnavailable, "admin_auth_unconfigured")

	// Invalid operator header.
	rec = env.do(http.MethodPost, "/v1/admin/security/advisories", env.adminHeaders(map[string]string{HeaderOperator: strings.Repeat("x", 129)}), validAdvisoryBody())
	expectError(t, rec, http.StatusBadRequest, "invalid_operator")
}

func TestAdminAdvisoryValidation(t *testing.T) {
	env := newTestEnv(t)
	long := func(n int) string { return strings.Repeat("a", n) }
	tooManyRefs := make([]string, 21)
	for i := range tooManyRefs {
		tooManyRefs[i] = fmt.Sprintf("https://example.com/%d", i)
	}
	cases := []struct {
		name   string
		body   any
		reason string
	}{
		{"missing title", map[string]any{"summary": "s", "severity": "low", "impact": "i", "remediation": "r", "references": []string{}}, "required"},
		{"empty title", map[string]any{"title": "", "summary": "s", "severity": "low", "impact": "i", "remediation": "r", "references": []string{}}, "required"},
		{"title too long", map[string]any{"title": long(201), "summary": "s", "severity": "low", "impact": "i", "remediation": "r", "references": []string{}}, "too_long"},
		{"summary too long", map[string]any{"title": "t", "summary": long(2001), "severity": "low", "impact": "i", "remediation": "r", "references": []string{}}, "too_long"},
		{"bad severity", map[string]any{"title": "t", "summary": "s", "severity": "urgent", "impact": "i", "remediation": "r", "references": []string{}}, "invalid_severity"},
		{"impact too long", map[string]any{"title": "t", "summary": "s", "severity": "low", "impact": long(10001), "remediation": "r", "references": []string{}}, "too_long"},
		{"remediation too long", map[string]any{"title": "t", "summary": "s", "severity": "low", "impact": "i", "remediation": long(10001), "references": []string{}}, "too_long"},
		{"references not array", map[string]any{"title": "t", "summary": "s", "severity": "low", "impact": "i", "remediation": "r", "references": "https://example.com"}, "invalid_type"},
		{"references null", map[string]any{"title": "t", "summary": "s", "severity": "low", "impact": "i", "remediation": "r", "references": nil}, "invalid_type"},
		{"too many references", map[string]any{"title": "t", "summary": "s", "severity": "low", "impact": "i", "remediation": "r", "references": tooManyRefs}, "too_many"},
		{"ftp reference", map[string]any{"title": "t", "summary": "s", "severity": "low", "impact": "i", "remediation": "r", "references": []string{"ftp://example.com/x"}}, "invalid_url"},
		{"javascript reference", map[string]any{"title": "t", "summary": "s", "severity": "low", "impact": "i", "remediation": "r", "references": []string{"javascript:alert(1)"}}, "invalid_url"},
		{"relative reference", map[string]any{"title": "t", "summary": "s", "severity": "low", "impact": "i", "remediation": "r", "references": []string{"/advisory"}}, "invalid_url"},
		{"userinfo reference", map[string]any{"title": "t", "summary": "s", "severity": "low", "impact": "i", "remediation": "r", "references": []string{"https://user@example.com/x"}}, "invalid_url"},
		{"reference not string", map[string]any{"title": "t", "summary": "s", "severity": "low", "impact": "i", "remediation": "r", "references": []any{42}}, "invalid_type"},
		{"unknown field", map[string]any{"title": "t", "summary": "s", "severity": "low", "impact": "i", "remediation": "r", "references": []string{}, "extra": true}, "unknown_field"},
		{"malformed json", `{"title":`, "invalid_json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.do(http.MethodPost, "/v1/admin/security/advisories", env.adminHeaders(nil), tc.body)
			expectValidationError(t, rec, tc.reason)
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("validation error Cache-Control = %q", rec.Header().Get("Cache-Control"))
			}
		})
	}
	audits, err := env.store.ListAuditLogs(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(audits) != 0 {
		t.Fatalf("validation failures must not create audit rows: %+v", audits)
	}
	// Exactly at the reference limit is accepted, and empty references are valid.
	body := validAdvisoryBody()
	refs := make([]string, 20)
	for i := range refs {
		refs[i] = fmt.Sprintf("https://example.com/ref/%d", i)
	}
	body["references"] = refs
	rec := env.do(http.MethodPost, "/v1/admin/security/advisories", env.adminHeaders(nil), body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("20 references should be accepted: %d %s", rec.Code, rec.Body.String())
	}
	empty := validAdvisoryBody()
	empty["references"] = []string{}
	rec = env.do(http.MethodPost, "/v1/admin/security/advisories", env.adminHeaders(nil), empty)
	if rec.Code != http.StatusCreated {
		t.Fatalf("empty references should be accepted: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAdminAdvisoryLifecycle(t *testing.T) {
	env := newTestEnv(t)

	headers := env.adminHeaders(map[string]string{
		HeaderOperator: "alice",
		"X-Request-ID": "req-create-advisory",
	})
	body := validAdvisoryBody()
	rec := env.do(http.MethodPost, "/v1/admin/security/advisories", headers, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("ETag") != `"1"` || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("create headers ETag=%q Cache-Control=%q", rec.Header().Get("ETag"), rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("X-Request-ID") != "req-create-advisory" {
		t.Fatalf("X-Request-ID = %q", rec.Header().Get("X-Request-ID"))
	}
	created := decodeJSON(t, rec)
	advID, _ := created["id"].(string)
	if !strings.HasPrefix(advID, "adv_") {
		t.Fatalf("advisory id = %q", advID)
	}
	if created["status"] != "active" || created["severity"] != "high" || created["published_at"] != "2027-01-01T12:00:00Z" {
		t.Fatalf("created advisory = %v", created)
	}
	if _, present := created["revised_at"]; present {
		t.Fatal("active advisory must omit revised_at")
	}
	if _, present := created["revoked_at"]; present {
		t.Fatal("active advisory must omit revoked_at")
	}
	if refs := asSlice(t, created["references"]); len(refs) != 1 || refs[0] != "https://example.com/advisory/1" {
		t.Fatalf("references = %v", created["references"])
	}
	for key := range created {
		switch key {
		case "id", "title", "summary", "severity", "impact", "remediation", "references", "published_at", "revised_at", "revoked_at", "status":
		default:
			t.Fatalf("unexpected advisory response field %q", key)
		}
	}

	// Audit row.
	audits, err := env.store.ListAuditLogs(context.Background(), store.EntityTypeAdvisory, advID)
	if err != nil || len(audits) != 1 {
		t.Fatalf("audits = %+v err=%v", audits, err)
	}
	if audits[0].Actor != "alice" || audits[0].Action != store.AuditActionCreateAdvisory || audits[0].RequestID != "req-create-advisory" || audits[0].Before != nil || len(audits[0].After) == 0 {
		t.Fatalf("create audit = %+v", audits[0])
	}

	// List, filters, pagination errors.
	list := env.do(http.MethodGet, "/v1/admin/security/advisories", env.adminHeaders(nil), nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d", list.Code)
	}
	listBody := decodeJSON(t, list)
	if items := asSlice(t, listBody["items"]); len(items) != 1 {
		t.Fatalf("list items = %v", items)
	}
	if v, ok := listBody["next_cursor"]; !ok || v != nil {
		t.Fatalf("next_cursor = %v", v)
	}
	filtered := env.do(http.MethodGet, "/v1/admin/security/advisories?status=revoked", env.adminHeaders(nil), nil)
	filteredBody := decodeJSON(t, filtered)
	if items := asSlice(t, filteredBody["items"]); len(items) != 0 {
		t.Fatalf("revoked filter items = %v", items)
	}
	sev := env.do(http.MethodGet, "/v1/admin/security/advisories?severity=high", env.adminHeaders(nil), nil)
	if items := asSlice(t, decodeJSON(t, sev)["items"]); len(items) != 1 {
		t.Fatalf("severity filter items = %v", items)
	}
	for _, query := range []string{"?status=bogus", "?severity=urgent", "?limit=0", "?limit=101", "?limit=abc"} {
		rec := env.do(http.MethodGet, "/v1/admin/security/advisories"+query, env.adminHeaders(nil), nil)
		expectError(t, rec, http.StatusBadRequest, "invalid_query")
	}
	badCursor := env.do(http.MethodGet, "/v1/admin/security/advisories?cursor=not-base64!", env.adminHeaders(nil), nil)
	expectError(t, badCursor, http.StatusBadRequest, "invalid_cursor")

	// PATCH If-Match handling.
	rec = env.do(http.MethodPatch, "/v1/admin/security/advisories/"+advID, env.adminHeaders(nil), body)
	expectError(t, rec, http.StatusBadRequest, "if_match_required")
	rec = env.do(http.MethodPatch, "/v1/admin/security/advisories/"+advID, env.adminHeaders(map[string]string{"If-Match": `"abc"`}), body)
	expectError(t, rec, http.StatusBadRequest, "if_match_invalid")
	rec = env.do(http.MethodPatch, "/v1/admin/security/advisories/"+advID, env.adminHeaders(map[string]string{"If-Match": `"9"`}), body)
	errObj := expectError(t, rec, http.StatusConflict, "revision_conflict")
	details := errObj["details"].(map[string]any)
	if details["current_revision"] != float64(1) {
		t.Fatalf("current_revision = %v", details)
	}
	if snap, _ := env.store.Snapshot(context.Background()); snap.RulesRevision != 1 {
		t.Fatalf("conflict must not bump feed revision: %d", snap.RulesRevision)
	}

	// Successful PATCH.
	env.advance(time.Minute)
	updatedBody := validAdvisoryBody()
	updatedBody["title"] = "Updated title"
	updatedBody["severity"] = "critical"
	updatedBody["references"] = []string{"https://example.com/a", "https://example.com/b"}
	rec = env.do(http.MethodPatch, "/v1/admin/security/advisories/"+advID, env.adminHeaders(map[string]string{"If-Match": `"1"`, HeaderOperator: "bob"}), updatedBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("ETag") != `"2"` || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("patch headers ETag=%q Cache-Control=%q", rec.Header().Get("ETag"), rec.Header().Get("Cache-Control"))
	}
	updated := decodeJSON(t, rec)
	if updated["status"] != "revised" || updated["title"] != "Updated title" || updated["severity"] != "critical" {
		t.Fatalf("updated advisory = %v", updated)
	}
	if updated["revised_at"] != "2027-01-01T12:01:00Z" {
		t.Fatalf("revised_at = %v", updated["revised_at"])
	}
	if _, present := updated["revoked_at"]; present {
		t.Fatal("revised advisory must omit revoked_at")
	}
	audits, _ = env.store.ListAuditLogs(context.Background(), store.EntityTypeAdvisory, advID)
	if len(audits) != 2 || audits[1].Action != store.AuditActionUpdateAdvisory || audits[1].Actor != "bob" {
		t.Fatalf("update audit = %+v", audits)
	}
	var beforeSnap, afterSnap map[string]any
	if err := json.Unmarshal(audits[1].Before, &beforeSnap); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(audits[1].After, &afterSnap); err != nil {
		t.Fatal(err)
	}
	if beforeSnap["title"] != "Critical example vulnerability" || afterSnap["title"] != "Updated title" {
		t.Fatalf("audit before/after mismatch: %v -> %v", beforeSnap["title"], afterSnap["title"])
	}

	// Revoke with If-Match.
	rec = env.do(http.MethodPost, "/v1/admin/security/advisories/"+advID+"/revoke", env.adminHeaders(nil), nil)
	expectError(t, rec, http.StatusBadRequest, "if_match_required")
	rec = env.do(http.MethodPost, "/v1/admin/security/advisories/"+advID+"/revoke", env.adminHeaders(map[string]string{"If-Match": `"1"`}), nil)
	errObj = expectError(t, rec, http.StatusConflict, "revision_conflict")
	if errObj["details"].(map[string]any)["current_revision"] != float64(2) {
		t.Fatalf("revoke conflict details = %v", errObj["details"])
	}
	env.advance(time.Minute)
	rec = env.do(http.MethodPost, "/v1/admin/security/advisories/"+advID+"/revoke", env.adminHeaders(map[string]string{"If-Match": `"2"`, HeaderOperator: "dave"}), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("ETag") != `"3"` || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("revoke headers ETag=%q Cache-Control=%q", rec.Header().Get("ETag"), rec.Header().Get("Cache-Control"))
	}
	revoked := decodeJSON(t, rec)
	if revoked["status"] != "revoked" || revoked["revoked_at"] != "2027-01-01T12:02:00Z" || revoked["revised_at"] != "2027-01-01T12:01:00Z" {
		t.Fatalf("revoked advisory = %v", revoked)
	}
	audits, _ = env.store.ListAuditLogs(context.Background(), store.EntityTypeAdvisory, advID)
	if len(audits) != 3 || audits[2].Action != store.AuditActionRevokeAdvisory || audits[2].Actor != "dave" {
		t.Fatalf("revoke audit = %+v", audits)
	}

	// Revoked advisories cannot be edited or revoked again.
	rec = env.do(http.MethodPatch, "/v1/admin/security/advisories/"+advID, env.adminHeaders(map[string]string{"If-Match": `"3"`}), body)
	errObj = expectError(t, rec, http.StatusConflict, "revision_conflict")
	if errObj["details"].(map[string]any)["current_revision"] != float64(3) {
		t.Fatalf("revoked edit details = %v", errObj["details"])
	}
	rec = env.do(http.MethodPost, "/v1/admin/security/advisories/"+advID+"/revoke", env.adminHeaders(map[string]string{"If-Match": `"3"`}), nil)
	expectError(t, rec, http.StatusConflict, "revision_conflict")
	// Missing advisory 404.
	rec = env.do(http.MethodPatch, "/v1/admin/security/advisories/adv_missing", env.adminHeaders(map[string]string{"If-Match": `"1"`}), body)
	expectError(t, rec, http.StatusNotFound, "advisory_not_found")
	rec = env.do(http.MethodPost, "/v1/admin/security/advisories/adv_missing/revoke", env.adminHeaders(map[string]string{"If-Match": `"1"`}), nil)
	expectError(t, rec, http.StatusNotFound, "advisory_not_found")

	// Feed revision: create + patch + revoke = 3.
	if snap, _ := env.store.Snapshot(context.Background()); snap.RulesRevision != 3 {
		t.Fatalf("feed revision = %d, want 3", snap.RulesRevision)
	}
	// Rule creation on a revoked advisory is a conflict.
	rec = env.do(http.MethodPost, "/v1/admin/security/rules", env.adminHeaders(nil), validRuleBody(advID))
	expectError(t, rec, http.StatusConflict, "advisory_revoked")
}

func TestAdminAdvisoryPagination(t *testing.T) {
	env := newTestEnv(t)
	ids := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		env.advance(time.Second)
		id, _, _ := env.createAdvisory(validAdvisoryBody())
		ids = append(ids, id)
	}
	rec := env.do(http.MethodGet, "/v1/admin/security/advisories?limit=2", env.adminHeaders(nil), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("page1 status = %d body=%s", rec.Code, rec.Body.String())
	}
	page1 := decodeJSON(t, rec)
	items1 := asSlice(t, page1["items"])
	if len(items1) != 2 {
		t.Fatalf("page1 items = %d", len(items1))
	}
	cursor, _ := page1["next_cursor"].(string)
	if cursor == "" {
		t.Fatalf("page1 next_cursor = %v", page1["next_cursor"])
	}
	if items1[0].(map[string]any)["id"] != ids[0] || items1[1].(map[string]any)["id"] != ids[1] {
		t.Fatalf("page1 order mismatch: %v vs %v", items1, ids)
	}
	rec = env.do(http.MethodGet, "/v1/admin/security/advisories?limit=2&cursor="+cursor, env.adminHeaders(nil), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("page2 status = %d body=%s", rec.Code, rec.Body.String())
	}
	page2 := decodeJSON(t, rec)
	items2 := asSlice(t, page2["items"])
	if len(items2) != 1 || items2[0].(map[string]any)["id"] != ids[2] {
		t.Fatalf("page2 items = %v", items2)
	}
	if v, ok := page2["next_cursor"]; !ok || v != nil {
		t.Fatalf("page2 next_cursor = %v", page2["next_cursor"])
	}
}

func TestAdminRuleValidation(t *testing.T) {
	env := newTestEnv(t)
	advID, _, _ := env.createAdvisory(validAdvisoryBody())
	long := func(n int) string { return strings.Repeat("a", n) }
	base := func() map[string]any { return validRuleBody(advID) }
	withMatch := func(match any) map[string]any {
		b := base()
		b["match"] = match
		return b
	}
	withRemediation := func(remediation any) map[string]any {
		b := base()
		b["remediation"] = remediation
		return b
	}
	manyFixed := make([]any, 51)
	for i := range manyFixed {
		manyFixed[i] = map[string]any{"component": "minecraft", "version": "1.21.1"}
	}
	nestedNot := strings.Repeat(`{"not":`, 33) + `{"predicate":{"component":"minecraft","version_range":"1.0.0"}}` + strings.Repeat(`}`, 33)
	leaf := `{"predicate":{"component":"minecraft","version_range":"1.0.0"}}`
	tooManyNodes := `{"any":[` + strings.TrimSuffix(strings.Repeat(leaf+",", 256), ",") + `]}`

	cases := []struct {
		name   string
		body   any
		reason string
	}{
		{"missing advisory_id", func() map[string]any { b := base(); delete(b, "advisory_id"); return b }(), "required"},
		{"missing action", func() map[string]any { b := base(); delete(b, "action"); return b }(), "required"},
		{"bad action", func() map[string]any { b := base(); b["action"] = "delete"; return b }(), "invalid_action"},
		{"missing match", func() map[string]any { b := base(); delete(b, "match"); return b }(), "required"},
		{"missing remediation", func() map[string]any { b := base(); delete(b, "remediation"); return b }(), "required"},
		{"unknown top-level field", func() map[string]any { b := base(); b["status"] = "active"; return b }(), "unknown_field"},
		{"bad version range", withMatch(map[string]any{"predicate": map[string]any{"component": "minecraft", "version_range": ">=1.20.1 <"}}), "invalid_version_range"},
		{"loose version range", withMatch(map[string]any{"predicate": map[string]any{"component": "minecraft", "version_range": "v1.20.1"}}), "invalid_version_range"},
		{"unknown predicate field", withMatch(map[string]any{"predicate": map[string]any{"component": "minecraft", "version_range": "1.0.0", "extra": 1}}), "unknown_field"},
		{"empty all", withMatch(map[string]any{"all": []any{}}), "empty_expression"},
		{"empty any", withMatch(map[string]any{"any": []any{}}), "empty_expression"},
		{"mod missing mod_id", withMatch(map[string]any{"predicate": map[string]any{"component": "mod", "version_range": "1.0.0"}}), "missing_field"},
		{"loader missing loader_type", withMatch(map[string]any{"predicate": map[string]any{"component": "loader", "version_range": "1.0.0"}}), "missing_field"},
		{"mod with loader_type", withMatch(map[string]any{"predicate": map[string]any{"component": "mod", "mod_id": "a", "loader_type": "fabric", "version_range": "1.0.0"}}), "unexpected_field"},
		{"bad mod id", withMatch(map[string]any{"predicate": map[string]any{"component": "mod", "mod_id": "bad mod!", "version_range": "1.0.0"}}), "invalid_mod_id"},
		{"depth exceeded", func() map[string]any { b := base(); b["match"] = json.RawMessage(nestedNot); return b }(), "depth_exceeded"},
		{"too many nodes", func() map[string]any { b := base(); b["match"] = json.RawMessage(tooManyNodes); return b }(), "too_many_nodes"},
		{"remediation missing message", withRemediation(map[string]any{"restore_hint": "x"}), "required"},
		{"message too long", withRemediation(map[string]any{"message": long(2001)}), "too_long"},
		{"remediation unknown field", withRemediation(map[string]any{"message": "m", "extra": true}), "unknown_field"},
		{"too many fixed versions", withRemediation(map[string]any{"message": "m", "fixed_versions": manyFixed}), "too_many"},
		{"bad fixed version component", withRemediation(map[string]any{"message": "m", "fixed_versions": []any{map[string]any{"component": "java", "version": "1.2.3"}}}), "invalid_component"},
		{"bad fixed version semver", withRemediation(map[string]any{"message": "m", "fixed_versions": []any{map[string]any{"component": "minecraft", "version": "1.2"}}}), "invalid_version"},
		{"fixed version unknown field", withRemediation(map[string]any{"message": "m", "fixed_versions": []any{map[string]any{"component": "minecraft", "version": "1.2.3", "extra": 1}}}), "unknown_field"},
		{"disable component missing mod_id", withRemediation(map[string]any{"message": "m", "disable_component": map[string]any{"component": "mod"}}), "invalid_mod_id"},
		{"disable component unexpected loader_type", withRemediation(map[string]any{"message": "m", "disable_component": map[string]any{"component": "mod", "mod_id": "a", "loader_type": "fabric"}}), "unexpected_field"},
		{"disable component loader missing loader_type", withRemediation(map[string]any{"message": "m", "disable_component": map[string]any{"component": "loader"}}), "invalid_loader_type"},
		{"disable component unknown field", withRemediation(map[string]any{"message": "m", "disable_component": map[string]any{"component": "minecraft", "extra": 1}}), "unknown_field"},
		{"hint too long", withRemediation(map[string]any{"message": "m", "disable_component": map[string]any{"component": "minecraft", "hint": long(501)}}), "too_long"},
		{"restore hint too long", withRemediation(map[string]any{"message": "m", "restore_hint": long(501)}), "too_long"},
		{"modpack locked hint too long", withRemediation(map[string]any{"message": "m", "modpack_locked_hint": long(501)}), "too_long"},
		{"malformed json", `{"advisory_id":`, "invalid_json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.do(http.MethodPost, "/v1/admin/security/rules", env.adminHeaders(nil), tc.body)
			expectValidationError(t, rec, tc.reason)
		})
	}
	// Missing or revoked advisory yields 409 per contract.
	rec := env.do(http.MethodPost, "/v1/admin/security/rules", env.adminHeaders(nil), validRuleBody("adv_missing"))
	expectError(t, rec, http.StatusConflict, "advisory_not_found")
	// No rules or audits were created by failed validation.
	if snap, _ := env.store.Snapshot(context.Background()); len(snap.Rules) != 0 {
		t.Fatalf("failed validation created rules: %+v", snap.Rules)
	}
}

func TestAdminRuleLifecycleAndCascade(t *testing.T) {
	env := newTestEnv(t)
	advID, advETag, _ := env.createAdvisory(validAdvisoryBody())
	if advETag != `"1"` {
		t.Fatalf("adv etag = %q", advETag)
	}
	env.advance(time.Minute)
	rec := env.do(http.MethodPost, "/v1/admin/security/rules", env.adminHeaders(map[string]string{HeaderOperator: "carol", "X-Request-ID": "req-create-rule"}), validRuleBody(advID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create rule status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("ETag") != `"1"` || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("rule create headers ETag=%q Cache-Control=%q", rec.Header().Get("ETag"), rec.Header().Get("Cache-Control"))
	}
	ruleResp := decodeJSON(t, rec)
	ruleID, _ := ruleResp["id"].(string)
	if !strings.HasPrefix(ruleID, "rule_") {
		t.Fatalf("rule id = %q", ruleID)
	}
	for key := range ruleResp {
		switch key {
		case "id", "advisory_id", "action", "match", "remediation":
		default:
			t.Fatalf("unexpected rule response field %q", key)
		}
	}
	if ruleResp["advisory_id"] != advID || ruleResp["action"] != "block_launch" {
		t.Fatalf("created rule = %v", ruleResp)
	}
	remediation := ruleResp["remediation"].(map[string]any)
	if remediation["message"] != "Upgrade or disable the affected mod." {
		t.Fatalf("remediation = %v", remediation)
	}
	fixed := asSlice(t, remediation["fixed_versions"])
	if len(fixed) != 1 || fixed[0].(map[string]any)["version"] != "1.21.1" {
		t.Fatalf("fixed_versions = %v", fixed)
	}
	dc := remediation["disable_component"].(map[string]any)
	if dc["component"] != "mod" || dc["mod_id"] != "example-mod" || dc["hint"] == "" {
		t.Fatalf("disable_component = %v", dc)
	}

	// Audit.
	audits, _ := env.store.ListAuditLogs(context.Background(), store.EntityTypeRule, ruleID)
	if len(audits) != 1 || audits[0].Action != store.AuditActionCreateRule || audits[0].Actor != "carol" || audits[0].RequestID != "req-create-rule" || audits[0].Before != nil {
		t.Fatalf("rule create audits = %+v", audits)
	}

	// List rules and filters.
	list := env.do(http.MethodGet, "/v1/admin/security/rules?advisory_id="+advID, env.adminHeaders(nil), nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list rules status = %d", list.Code)
	}
	listBody := decodeJSON(t, list)
	items := asSlice(t, listBody["items"])
	if len(items) != 1 || items[0].(map[string]any)["id"] != ruleID {
		t.Fatalf("list rules items = %v", items)
	}
	if v, ok := listBody["next_cursor"]; !ok || v != nil {
		t.Fatalf("next_cursor = %v", listBody["next_cursor"])
	}
	none := decodeJSON(t, env.do(http.MethodGet, "/v1/admin/security/rules?advisory_id=adv_other", env.adminHeaders(nil), nil))
	if got := asSlice(t, none["items"]); len(got) != 0 {
		t.Fatalf("filtered rules = %v", got)
	}
	expectError(t, env.do(http.MethodGet, "/v1/admin/security/rules?advisory_id="+strings.Repeat("a", 101), env.adminHeaders(nil), nil), http.StatusBadRequest, "invalid_query")
	expectError(t, env.do(http.MethodGet, "/v1/admin/security/rules?limit=0", env.adminHeaders(nil), nil), http.StatusBadRequest, "invalid_query")

	// PATCH rule If-Match and validation.
	updatedBody := validRuleBody(advID)
	updatedBody["action"] = "warn"
	updatedBody["match"] = map[string]any{"predicate": map[string]any{"component": "mod", "mod_id": "example-mod", "version_range": ">=1.0.0 <2.0.0"}}
	updatedBody["remediation"] = map[string]any{"message": "Disable the mod."}
	rec = env.do(http.MethodPatch, "/v1/admin/security/rules/"+ruleID, env.adminHeaders(nil), updatedBody)
	expectError(t, rec, http.StatusBadRequest, "if_match_required")
	rec = env.do(http.MethodPatch, "/v1/admin/security/rules/"+ruleID, env.adminHeaders(map[string]string{"If-Match": `"5"`}), updatedBody)
	errObj := expectError(t, rec, http.StatusConflict, "revision_conflict")
	if errObj["details"].(map[string]any)["current_revision"] != float64(1) {
		t.Fatalf("rule conflict details = %v", errObj["details"])
	}
	badBody := validRuleBody(advID)
	badBody["action"] = "bogus"
	rec = env.do(http.MethodPatch, "/v1/admin/security/rules/"+ruleID, env.adminHeaders(map[string]string{"If-Match": `"1"`}), badBody)
	expectValidationError(t, rec, "invalid_action")
	if snap, _ := env.store.Snapshot(context.Background()); snap.RulesRevision != 2 {
		t.Fatalf("conflict/failed validation bumped feed revision: %d", snap.RulesRevision)
	}
	env.advance(time.Minute)
	rec = env.do(http.MethodPatch, "/v1/admin/security/rules/"+ruleID, env.adminHeaders(map[string]string{"If-Match": `"1"`, HeaderOperator: "dave"}), updatedBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch rule status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("ETag") != `"2"` || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("rule patch headers ETag=%q Cache-Control=%q", rec.Header().Get("ETag"), rec.Header().Get("Cache-Control"))
	}
	ruleUpdated := decodeJSON(t, rec)
	if ruleUpdated["action"] != "warn" {
		t.Fatalf("updated rule = %v", ruleUpdated)
	}
	pred := ruleUpdated["match"].(map[string]any)["predicate"].(map[string]any)
	if pred["component"] != "mod" || pred["mod_id"] != "example-mod" {
		t.Fatalf("updated match = %v", ruleUpdated["match"])
	}
	if got := ruleUpdated["remediation"].(map[string]any); got["message"] != "Disable the mod." {
		t.Fatalf("updated remediation = %v", got)
	}
	audits, _ = env.store.ListAuditLogs(context.Background(), store.EntityTypeRule, ruleID)
	if len(audits) != 2 || audits[1].Action != store.AuditActionUpdateRule || audits[1].Actor != "dave" || audits[1].Before == nil || audits[1].After == nil {
		t.Fatalf("rule update audits = %+v", audits)
	}

	// PATCH to missing/revoked advisory conflicts.
	rec = env.do(http.MethodPatch, "/v1/admin/security/rules/"+ruleID, env.adminHeaders(map[string]string{"If-Match": `"2"`}), validRuleBody("adv_missing"))
	expectError(t, rec, http.StatusConflict, "advisory_not_found")
	adv2ID, _, _ := env.createAdvisory(validAdvisoryBody())
	revokeAdv2 := env.do(http.MethodPost, "/v1/admin/security/advisories/"+adv2ID+"/revoke", env.adminHeaders(map[string]string{"If-Match": `"1"`}), nil)
	if revokeAdv2.Code != http.StatusOK {
		t.Fatalf("revoke adv2 status = %d", revokeAdv2.Code)
	}
	rec = env.do(http.MethodPatch, "/v1/admin/security/rules/"+ruleID, env.adminHeaders(map[string]string{"If-Match": `"2"`}), validRuleBody(adv2ID))
	expectError(t, rec, http.StatusConflict, "advisory_revoked")

	// Additive rule revoke.
	rec = env.do(http.MethodPost, "/v1/admin/security/rules/"+ruleID+"/revoke", env.adminHeaders(nil), nil)
	expectError(t, rec, http.StatusBadRequest, "if_match_required")
	rec = env.do(http.MethodPost, "/v1/admin/security/rules/"+ruleID+"/revoke", env.adminHeaders(map[string]string{"If-Match": `"1"`}), nil)
	errObj = expectError(t, rec, http.StatusConflict, "revision_conflict")
	if errObj["details"].(map[string]any)["current_revision"] != float64(2) {
		t.Fatalf("rule revoke conflict = %v", errObj["details"])
	}
	env.advance(time.Minute)
	rec = env.do(http.MethodPost, "/v1/admin/security/rules/"+ruleID+"/revoke", env.adminHeaders(map[string]string{"If-Match": `"2"`, HeaderOperator: "erin"}), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke rule status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("ETag") != `"3"` || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("rule revoke headers ETag=%q Cache-Control=%q", rec.Header().Get("ETag"), rec.Header().Get("Cache-Control"))
	}
	revokedRule := decodeJSON(t, rec)
	if revokedRule["status"] != "revoked" || revokedRule["revision"] != float64(3) || revokedRule["revoked_at"] != "2027-01-01T12:03:00Z" {
		t.Fatalf("revoked rule response = %v", revokedRule)
	}
	if revokedRule["match"] == nil || revokedRule["remediation"] == nil {
		t.Fatalf("revoked rule response missing fields: %v", revokedRule)
	}
	audits, _ = env.store.ListAuditLogs(context.Background(), store.EntityTypeRule, ruleID)
	if len(audits) != 3 || audits[2].Action != store.AuditActionRevokeRule || audits[2].Actor != "erin" {
		t.Fatalf("rule revoke audits = %+v", audits)
	}
	// Second revoke and PATCH of a revoked rule conflict.
	rec = env.do(http.MethodPost, "/v1/admin/security/rules/"+ruleID+"/revoke", env.adminHeaders(map[string]string{"If-Match": `"3"`}), nil)
	errObj = expectError(t, rec, http.StatusConflict, "revision_conflict")
	if errObj["details"].(map[string]any)["current_revision"] != float64(3) {
		t.Fatalf("double rule revoke details = %v", errObj["details"])
	}
	rec = env.do(http.MethodPatch, "/v1/admin/security/rules/"+ruleID, env.adminHeaders(map[string]string{"If-Match": `"3"`}), updatedBody)
	errObj = expectError(t, rec, http.StatusConflict, "revision_conflict")
	if errObj["details"].(map[string]any)["current_revision"] != float64(3) {
		t.Fatalf("revoked rule patch details = %v", errObj["details"])
	}

	// Feed omits the revoked rule but keeps the active advisory.
	feed, _ := feedObject(t, env)
	if got := asSlice(t, feed["rules"]); len(got) != 0 {
		t.Fatalf("feed should omit revoked rule, got %v", got)
	}
	if got := asSlice(t, feed["advisories"]); len(got) != 2 {
		t.Fatalf("feed advisories = %v", got)
	}

	// Cascade: revoke an advisory with two active rules.
	adv3ID, _, _ := env.createAdvisory(validAdvisoryBody())
	rule3a, _, _ := env.createRule(adv3ID, validRuleBody(adv3ID))
	rule3b, _, _ := env.createRule(adv3ID, validRuleBody(adv3ID))
	beforeRevoke, _ := env.store.Snapshot(context.Background())
	rec = env.do(http.MethodPost, "/v1/admin/security/advisories/"+adv3ID+"/revoke", env.adminHeaders(map[string]string{"If-Match": `"1"`}), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cascade revoke status = %d body=%s", rec.Code, rec.Body.String())
	}
	afterRevoke, _ := env.store.Snapshot(context.Background())
	if afterRevoke.RulesRevision != beforeRevoke.RulesRevision+1 {
		t.Fatalf("cascade should bump feed revision once: %d -> %d", beforeRevoke.RulesRevision, afterRevoke.RulesRevision)
	}
	for _, id := range []string{rule3a, rule3b} {
		r, err := env.store.GetRule(context.Background(), id)
		if err != nil || r.Status != domain.RuleStatusRevoked || r.RevokedAt == nil {
			t.Fatalf("cascaded rule %s = %+v err=%v", id, r, err)
		}
	}
	advAudits, _ := env.store.ListAuditLogs(context.Background(), store.EntityTypeAdvisory, adv3ID)
	if len(advAudits) != 2 || advAudits[1].Action != store.AuditActionRevokeAdvisory {
		t.Fatalf("advisory cascade audits = %+v", advAudits)
	}
	cascadeAudits := 0
	for _, entityID := range []string{rule3a, rule3b} {
		rows, _ := env.store.ListAuditLogs(context.Background(), store.EntityTypeRule, entityID)
		for _, row := range rows {
			if row.Action == store.AuditActionRevokeRuleCascade {
				cascadeAudits++
			}
		}
	}
	if cascadeAudits != 2 {
		t.Fatalf("cascade audit rows = %d, want 2", cascadeAudits)
	}
	rec = env.do(http.MethodPost, "/v1/admin/security/rules", env.adminHeaders(nil), validRuleBody(adv3ID))
	expectError(t, rec, http.StatusConflict, "advisory_revoked")
}

func TestAdminRuleLimitMapping(t *testing.T) {
	env := newTestEnv(t)
	advID, _, _ := env.createAdvisory(validAdvisoryBody())
	for i := 0; i < domain.MaxRulesPerAdvisory; i++ {
		env.createRule(advID, validRuleBody(advID))
	}
	rec := env.do(http.MethodPost, "/v1/admin/security/rules", env.adminHeaders(nil), validRuleBody(advID))
	errObj := expectValidationError(t, rec, "rules_limit_exceeded")
	details := errObj["details"].(map[string]any)
	if details["field"] != "advisory_id" {
		t.Fatalf("rules limit details = %v", details)
	}
}

func TestAdminEvaluate(t *testing.T) {
	env := newTestEnv(t)
	adv1, _, _ := env.createAdvisory(validAdvisoryBody())
	ruleMatch, _, _ := env.createRule(adv1, map[string]any{
		"advisory_id": adv1,
		"action":      "warn",
		"match":       map[string]any{"predicate": map[string]any{"component": "minecraft", "version_range": ">=1.20.0"}},
		"remediation": map[string]any{"message": "warn message"},
	})
	ruleInstall, _, _ := env.createRule(adv1, map[string]any{
		"advisory_id": adv1,
		"action":      "block_install",
		"match":       map[string]any{"predicate": map[string]any{"component": "mod", "mod_id": "example-mod", "version_range": ">=1.0.0 <2.0.0"}},
		"remediation": map[string]any{"message": "install message"},
	})
	_, _, _ = env.createRule(adv1, map[string]any{
		"advisory_id": adv1,
		"action":      "block_launch",
		"match":       map[string]any{"predicate": map[string]any{"component": "loader", "loader_type": "forge", "version_range": ">=47.0.0"}},
		"remediation": map[string]any{"message": "forge message"},
	})
	adv2Body := validAdvisoryBody()
	adv2Body["severity"] = "critical"
	adv2, _, _ := env.createAdvisory(adv2Body)
	ruleLaunch, _, _ := env.createRule(adv2, map[string]any{
		"advisory_id": adv2,
		"action":      "block_launch",
		"match":       map[string]any{"predicate": map[string]any{"component": "minecraft", "version_range": "1.20.1"}},
		"remediation": map[string]any{"message": "launch message"},
	})
	ruleRevoked, ruleRevokedETag, _ := env.createRule(adv1, map[string]any{
		"advisory_id": adv1,
		"action":      "block_launch",
		"match":       map[string]any{"predicate": map[string]any{"component": "minecraft", "version_range": ">=1.0.0"}},
		"remediation": map[string]any{"message": "revoked message"},
	})
	rec := env.do(http.MethodPost, "/v1/admin/security/rules/"+ruleRevoked+"/revoke", env.adminHeaders(map[string]string{"If-Match": ruleRevokedETag}), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke rule for evaluate setup: %d %s", rec.Code, rec.Body.String())
	}

	evalBody := func(inventory map[string]any, ruleIDs any) map[string]any {
		body := map[string]any{"inventory": inventory}
		if ruleIDs != nil {
			body["rule_ids"] = ruleIDs
		}
		return body
	}
	invAll := map[string]any{
		"minecraft": map[string]any{"version": "1.20.1"},
		"loader":    map[string]any{"type": "fabric", "version": "0.15.0"},
		"mods":      []any{map[string]any{"id": "example-mod", "version": "1.5.0"}},
	}
	rec = env.do(http.MethodPost, "/v1/admin/security/evaluate", env.adminHeaders(nil), evalBody(invAll, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("evaluate status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("evaluate Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	result := decodeJSON(t, rec)
	if result["action"] != "block_launch" {
		t.Fatalf("evaluate action = %v", result["action"])
	}
	matches := asSlice(t, result["matches"])
	if len(matches) != 3 {
		t.Fatalf("matches = %d: %v", len(matches), matches)
	}
	// Matches are sorted by rule id.
	wantIDs := []string{ruleInstall, ruleLaunch, ruleMatch}
	// Sort the expectation the same way the endpoint sorts matches.
	for i := 1; i < len(wantIDs); i++ {
		for j := i; j > 0 && wantIDs[j-1] > wantIDs[j]; j-- {
			wantIDs[j-1], wantIDs[j] = wantIDs[j], wantIDs[j-1]
		}
	}
	for i, raw := range matches {
		m := raw.(map[string]any)
		if m["rule_id"] != wantIDs[i] {
			t.Fatalf("match[%d].rule_id = %v, want %v", i, m["rule_id"], wantIDs[i])
		}
		if m["advisory_id"] == nil || m["action"] == nil || m["remediation"] == nil || m["advisory"] == nil {
			t.Fatalf("match missing fields: %v", m)
		}
		adv := m["advisory"].(map[string]any)
		if adv["title"] == "" || adv["severity"] == "" || adv["remediation"] == "" {
			t.Fatalf("match advisory = %v", adv)
		}
	}
	// Launch match belongs to the critical advisory.
	for _, raw := range matches {
		m := raw.(map[string]any)
		if m["rule_id"] == ruleLaunch {
			if m["advisory_id"] != adv2 || m["advisory"].(map[string]any)["severity"] != "critical" {
				t.Fatalf("launch match = %v", m)
			}
			if m["remediation"].(map[string]any)["message"] != "launch message" {
				t.Fatalf("launch remediation = %v", m["remediation"])
			}
		}
	}

	// No matching rules -> matches [] and action null.
	noMatch := env.do(http.MethodPost, "/v1/admin/security/evaluate", env.adminHeaders(nil), evalBody(map[string]any{
		"minecraft": map[string]any{"version": "1.19.0"},
	}, nil))
	if noMatch.Code != http.StatusOK {
		t.Fatalf("no-match evaluate status = %d", noMatch.Code)
	}
	noMatchBody := decodeJSON(t, noMatch)
	if got := asSlice(t, noMatchBody["matches"]); len(got) != 0 {
		t.Fatalf("no-match matches = %v", got)
	}
	if v, present := noMatchBody["action"]; !present || v != nil {
		t.Fatalf("no-match action = %v present=%v", v, present)
	}

	// rule_ids subset, empty subset and unknown id.
	subset := decodeJSON(t, env.do(http.MethodPost, "/v1/admin/security/evaluate", env.adminHeaders(nil), evalBody(invAll, []string{ruleMatch})))
	if subset["action"] != "warn" || len(asSlice(t, subset["matches"])) != 1 {
		t.Fatalf("subset evaluate = %v", subset)
	}
	emptySubset := decodeJSON(t, env.do(http.MethodPost, "/v1/admin/security/evaluate", env.adminHeaders(nil), evalBody(invAll, []string{})))
	if emptySubset["action"] != nil || len(asSlice(t, emptySubset["matches"])) != 0 {
		t.Fatalf("empty rule_ids evaluate = %v", emptySubset)
	}
	revokedOnly := decodeJSON(t, env.do(http.MethodPost, "/v1/admin/security/evaluate", env.adminHeaders(nil), evalBody(invAll, []string{ruleRevoked})))
	if revokedOnly["action"] != nil || len(asSlice(t, revokedOnly["matches"])) != 0 {
		t.Fatalf("revoked rule ids evaluate = %v", revokedOnly)
	}
	unknown := env.do(http.MethodPost, "/v1/admin/security/evaluate", env.adminHeaders(nil), evalBody(invAll, []string{"rule_missing"}))
	expectError(t, unknown, http.StatusNotFound, "rule_not_found")

	// Validation errors.
	badCases := []struct {
		name   string
		body   any
		reason string
	}{
		{"missing inventory", map[string]any{}, "required"},
		{"missing minecraft", map[string]any{"inventory": map[string]any{}}, "required"},
		{"missing minecraft version", map[string]any{"inventory": map[string]any{"minecraft": map[string]any{}}}, "required"},
		{"loader missing type", map[string]any{"inventory": map[string]any{"minecraft": map[string]any{"version": "1.20.1"}, "loader": map[string]any{"version": "0.15.0"}}}, "required"},
		{"loader missing version", map[string]any{"inventory": map[string]any{"minecraft": map[string]any{"version": "1.20.1"}, "loader": map[string]any{"type": "fabric"}}}, "required"},
		{"mod missing id", map[string]any{"inventory": map[string]any{"minecraft": map[string]any{"version": "1.20.1"}, "mods": []any{map[string]any{"version": "1.0.0"}}}}, "required"},
		{"mod missing version", map[string]any{"inventory": map[string]any{"minecraft": map[string]any{"version": "1.20.1"}, "mods": []any{map[string]any{"id": "a"}}}}, "required"},
		{"unknown top-level field", map[string]any{"inventory": map[string]any{"minecraft": map[string]any{"version": "1.20.1"}}, "extra": true}, "unknown_field"},
		{"empty rule_ids entry", map[string]any{"inventory": map[string]any{"minecraft": map[string]any{"version": "1.20.1"}}, "rule_ids": []string{""}}, "required"},
		{"malformed json", `{"inventory":`, "invalid_json"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.do(http.MethodPost, "/v1/admin/security/evaluate", env.adminHeaders(nil), tc.body)
			expectValidationError(t, rec, tc.reason)
		})
	}
}
