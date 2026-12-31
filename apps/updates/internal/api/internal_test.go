// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

func serviceAuthHeaders() map[string]string {
	return map[string]string{"Authorization": "Bearer svc-token"}
}

func TestInternalAuth(t *testing.T) {
	ts := newTestServerWithOptions(t, Options{
		InternalServiceToken: "svc-token",
	}, testAdminToken)
	validBody := map[string]any{
		"version": "1.0.0", "channel": "release", "platform": "windows",
		"package_kind": "installer", "install_id": "install-1",
	}

	res := doRaw(ts, http.MethodPost, "/internal/resolve", nil, mustJSONBytes(t, validBody))
	if res.code != http.StatusUnauthorized {
		t.Fatalf("missing auth status=%d body=%s", res.code, string(res.body))
	}
	wrong := map[string]string{"Authorization": "Bearer wrong"}
	res = doRaw(ts, http.MethodPost, "/internal/resolve", wrong, mustJSONBytes(t, validBody))
	if res.code != http.StatusUnauthorized {
		t.Fatalf("wrong auth status=%d body=%s", res.code, string(res.body))
	}
	res = doRaw(ts, http.MethodPost, "/internal/resolve", serviceAuthHeaders(), mustJSONBytes(t, validBody))
	if res.code != http.StatusOK {
		t.Fatalf("valid auth status=%d body=%s", res.code, string(res.body))
	}
	res = doRaw(ts, http.MethodGet, "/internal/artifacts", nil, nil)
	if res.code != http.StatusUnauthorized {
		t.Fatalf("artifacts missing auth status=%d", res.code)
	}
	res = doRaw(ts, http.MethodGet, "/internal/artifacts", serviceAuthHeaders(), nil)
	if res.code != http.StatusOK {
		t.Fatalf("artifacts auth status=%d body=%s", res.code, string(res.body))
	}

	unconfigured := newTestServer(t)
	res = doRaw(unconfigured, http.MethodPost, "/internal/resolve", map[string]string{"Authorization": "Bearer anything"}, mustJSONBytes(t, validBody))
	if res.code != http.StatusServiceUnavailable || res.json(t)["error"].(map[string]any)["code"] != "service_auth_unconfigured" {
		t.Fatalf("unconfigured status=%d body=%s", res.code, string(res.body))
	}
	res = doRaw(unconfigured, http.MethodGet, "/internal/artifacts", nil, nil)
	if res.code != http.StatusServiceUnavailable || res.json(t)["error"].(map[string]any)["code"] != "service_auth_unconfigured" {
		t.Fatalf("unconfigured artifacts status=%d body=%s", res.code, string(res.body))
	}
}

func mustJSONBytes(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestInternalResolve(t *testing.T) {
	ts := newTestServerWithOptions(t, Options{InternalServiceToken: "svc-token"}, testAdminToken)
	seedVersion(t, ts.store, "2.0.0", domain.StatusPublished, []string{"release"},
		testArtifact("2.0.0", "i200", "installer", "windows", "x86_64", nil, true))
	seedPlan(t, ts.store, "2.0.0", "release", "windows", "installer", 10000, 10000, false)

	body := map[string]any{
		"version": "1.0.0", "channel": "release", "platform": "windows", "arch": "x86_64",
		"package_kind": "installer", "install_id": "install-123", "priority": false, "source": "auto",
	}
	res := doRaw(ts, http.MethodPost, "/internal/resolve", serviceAuthHeaders(), mustJSONBytes(t, body))
	if res.code != http.StatusOK {
		t.Fatalf("status=%d body=%s", res.code, string(res.body))
	}
	out := res.json(t)
	rec := out["recommended"].(map[string]any)
	if rec["version"] != "2.0.0" {
		t.Fatalf("recommended = %v", rec)
	}
	if out["revision"] == "" {
		t.Fatalf("missing revision: %v", out)
	}
	// Matches /v1/updates/check for the same context.
	check := ts.do(http.MethodGet, "/v1/updates/check", fullCheckHeaders("1.0.0"), nil)
	if check.Code != http.StatusOK {
		t.Fatalf("check status=%d body=%s", check.Code, check.Body.String())
	}
	checkBody := decodeJSON(t, check)
	if checkBody["revision"] != out["revision"] {
		t.Fatalf("revision mismatch: internal=%v check=%v", out["revision"], checkBody["revision"])
	}
	if checkBody["recommended"].(map[string]any)["version"] != rec["version"] {
		t.Fatalf("recommendation mismatch")
	}

	t.Run("arch omitted matches any architecture", func(t *testing.T) {
		ts2 := newTestServerWithOptions(t, Options{InternalServiceToken: "svc-token"}, testAdminToken)
		seedVersion(t, ts2.store, "3.0.0", domain.StatusPublished, []string{"release"},
			testArtifact("3.0.0", "arm300", "installer", "windows", "aarch64", nil, true))
		seedPlan(t, ts2.store, "3.0.0", "release", "windows", "installer", 10000, 10000, false)
		anyArch := map[string]any{
			"version": "1.0.0", "channel": "release", "platform": "windows",
			"package_kind": "installer", "install_id": "install-1",
		}
		res := doRaw(ts2, http.MethodPost, "/internal/resolve", serviceAuthHeaders(), mustJSONBytes(t, anyArch))
		if res.code != http.StatusOK {
			t.Fatalf("status=%d body=%s", res.code, string(res.body))
		}
		if res.json(t)["recommended"].(map[string]any)["version"] != "3.0.0" {
			t.Fatalf("arch omitted did not recommend: %s", string(res.body))
		}
		withArch := map[string]any{
			"version": "1.0.0", "channel": "release", "platform": "windows", "arch": "x86_64",
			"package_kind": "installer", "install_id": "install-1",
		}
		res = doRaw(ts2, http.MethodPost, "/internal/resolve", serviceAuthHeaders(), mustJSONBytes(t, withArch))
		if res.code != http.StatusOK {
			t.Fatalf("status=%d body=%s", res.code, string(res.body))
		}
		if res.json(t)["recommended"] != nil {
			t.Fatalf("expected nil recommendation for x86_64: %s", string(res.body))
		}
	})

	t.Run("validation errors", func(t *testing.T) {
		res := doRaw(ts, http.MethodPost, "/internal/resolve", serviceAuthHeaders(), []byte(`{}`))
		if res.code != http.StatusBadRequest {
			t.Fatalf("empty body status=%d", res.code)
		}
		out := res.json(t)
		if out["error"].(map[string]any)["code"] != "invalid_client_context" {
			t.Fatalf("empty body error=%v", out)
		}
		missing := out["missing_fields"].([]any)
		if len(missing) != 5 {
			t.Fatalf("missing_fields=%v", missing)
		}
		invalidBody := map[string]any{
			"version": "1.0", "channel": "nightly", "platform": "solaris", "arch": "riscv",
			"package_kind": "", "install_id": "bad id!",
		}
		res = doRaw(ts, http.MethodPost, "/internal/resolve", serviceAuthHeaders(), mustJSONBytes(t, invalidBody))
		if res.code != http.StatusBadRequest {
			t.Fatalf("invalid body status=%d", res.code)
		}
		out = res.json(t)
		if out["error"].(map[string]any)["code"] != "invalid_client_context" {
			t.Fatalf("invalid body error=%v", out)
		}
		invalid := out["invalid_fields"].([]any)
		fields := map[string]bool{}
		for _, it := range invalid {
			fields[it.(map[string]any)["field"].(string)] = true
		}
		for _, f := range []string{"version", "channel", "platform", "arch", "install_id"} {
			if !fields[f] {
				t.Fatalf("expected invalid field %s, got %v", f, fields)
			}
		}
		res = doRaw(ts, http.MethodPost, "/internal/resolve", serviceAuthHeaders(), []byte(`not-json`))
		if res.code != http.StatusBadRequest || res.json(t)["error"].(map[string]any)["code"] != "invalid_request" {
			t.Fatalf("bad json status=%d body=%s", res.code, string(res.body))
		}
	})
}

func TestInternalArtifacts(t *testing.T) {
	ts := newTestServerWithOptions(t, Options{
		InternalServiceToken: "svc-token",
		PublicDistBaseURL:    "https://cdn.example",
		GitHubRepo:           "Org/Repo",
	}, testAdminToken)

	// Draft artifacts must not be exposed.
	draft := testArtifact("0.9.0", "a-draft", "installer", "windows", "x86_64", nil, true)
	seedVersion(t, ts.store, "0.9.0", domain.StatusDraft, []string{"release"}, draft)

	// Pending version with public installer, private portable and signed updater.
	inst := testArtifact("2.0.0", "a-inst", "installer", "windows", "x86_64", []string{domain.RoleFull, domain.RoleRepair}, true)
	priv := testArtifact("2.0.0", "a-priv", "portable", "windows", "x86_64", nil, true)
	priv.IsPublic = false
	upd := testArtifact("2.0.0", "a-upd", "updater", "windows", "x86_64", nil, true)
	upd.TargetPlatforms = []string{"windows-x86_64"}
	tag := "v2.0.0"
	var relID int64 = 42
	if _, err := ts.store.CreateVersion(t.Context(), domain.Version{
		Version: "2.0.0", Title: "Pending", Status: domain.StatusPending,
		ReleaseTag: &tag, ReleaseID: &relID,
	}, []string{"release"}, []domain.Artifact{inst, priv, upd}); err != nil {
		t.Fatal(err)
	}

	// Published version without release tag.
	pub := testArtifact("1.5.0", "a-pub", "portable", "linux", "x86_64", nil, true)
	seedVersion(t, ts.store, "1.5.0", domain.StatusPublished, []string{"release"}, pub)

	// Revoked version with release tag.
	rev := testArtifact("1.2.0", "a-rev", "installer", "windows", "x86_64", nil, false)
	revTag := "v1.2.0"
	var revID int64 = 41
	if _, err := ts.store.CreateVersion(t.Context(), domain.Version{
		Version: "1.2.0", Title: "Revoked", Status: domain.StatusRevoked,
		ReleaseTag: &revTag, ReleaseID: &revID, PublishedAt: timePtrTest(fixedNow.Add(-time.Hour)),
	}, []string{"release"}, []domain.Artifact{rev}); err != nil {
		t.Fatal(err)
	}

	res := doRaw(ts, http.MethodGet, "/internal/artifacts", serviceAuthHeaders(), nil)
	if res.code != http.StatusOK {
		t.Fatalf("status=%d body=%s", res.code, string(res.body))
	}
	out := res.json(t)
	items := out["artifacts"].([]any)
	byID := map[string]map[string]any{}
	for _, it := range items {
		m := it.(map[string]any)
		byID[m["id"].(string)] = m
	}
	if len(byID) != 4 {
		t.Fatalf("expected 4 public non-draft artifacts, got %d: %v", len(byID), byID)
	}
	for _, hidden := range []string{"a-draft", "a-priv"} {
		if _, ok := byID[hidden]; ok {
			t.Fatalf("artifact %s should not be listed", hidden)
		}
	}
	instOut := byID["a-inst"]
	if instOut == nil {
		t.Fatal("missing pending installer artifact")
	}
	if instOut["version"] != "2.0.0" || instOut["filename"] != inst.Filename || instOut["size_bytes"].(float64) != float64(inst.SizeBytes) || instOut["sha256"] != inst.SHA256 {
		t.Fatalf("artifact identity fields wrong: %v", instOut)
	}
	if instOut["platform"] != "windows" || instOut["arch"] != "x86_64" || instOut["package_kind"] != "installer" || instOut["kind"] != "installer" || instOut["ready"] != true || instOut["revoked"] != false {
		t.Fatalf("artifact metadata wrong: %v", instOut)
	}
	if instOut["url_origin"] != "https://cdn.example/dist/2.0.0/"+inst.Filename {
		t.Fatalf("url_origin = %v", instOut["url_origin"])
	}
	wantGH := "https://github.com/Org/Repo/releases/download/v2.0.0/" + inst.Filename
	if instOut["url_github"] != wantGH {
		t.Fatalf("url_github = %v, want %s", instOut["url_github"], wantGH)
	}
	if _, ok := instOut["published_at"]; ok {
		t.Fatalf("pending artifact should omit published_at: %v", instOut)
	}
	roles := instOut["roles"].([]any)
	if len(roles) != 2 || roles[0] != "full" || roles[1] != "repair" {
		t.Fatalf("roles = %v", roles)
	}
	if _, ok := instOut["signature"]; ok {
		t.Fatalf("unsigned artifact should omit signature: %v", instOut)
	}
	updOut := byID["a-upd"]
	if updOut["signature"] != "signature-a-upd" {
		t.Fatalf("updater signature = %v", updOut["signature"])
	}
	targets, _ := updOut["target_platforms"].([]any)
	if len(targets) != 1 || targets[0] != "windows-x86_64" {
		t.Fatalf("updater target_platforms = %v", updOut["target_platforms"])
	}
	pubOut := byID["a-pub"]
	if pubOut["url_github"] != nil {
		t.Fatalf("published artifact without release_tag should have null url_github: %v", pubOut["url_github"])
	}
	if pubOut["url_origin"] != "https://cdn.example/dist/1.5.0/"+pub.Filename {
		t.Fatalf("published url_origin = %v", pubOut["url_origin"])
	}
	if _, ok := pubOut["published_at"]; !ok {
		t.Fatalf("published artifact should include published_at: %v", pubOut)
	}
	revOut := byID["a-rev"]
	if revOut["revoked"] != true {
		t.Fatalf("revoked flag missing: %v", revOut)
	}

	t.Run("single artifact", func(t *testing.T) {
		res := doRaw(ts, http.MethodGet, "/internal/artifacts/a-inst", serviceAuthHeaders(), nil)
		if res.code != http.StatusOK {
			t.Fatalf("status=%d body=%s", res.code, string(res.body))
		}
		art := res.json(t)["artifact"].(map[string]any)
		if art["id"] != "a-inst" || art["url_origin"] != instOut["url_origin"] {
			t.Fatalf("single artifact wrong: %v", art)
		}
		for _, id := range []string{"a-priv", "a-draft", "missing"} {
			res := doRaw(ts, http.MethodGet, "/internal/artifacts/"+id, serviceAuthHeaders(), nil)
			if res.code != http.StatusNotFound || res.json(t)["error"].(map[string]any)["code"] != "artifact_not_found" {
				t.Fatalf("%s status=%d body=%s", id, res.code, string(res.body))
			}
		}
		res = doRaw(ts, http.MethodGet, "/internal/artifacts/a-inst", nil, nil)
		if res.code != http.StatusUnauthorized {
			t.Fatalf("single artifact missing auth status=%d", res.code)
		}
	})

	// Default base normalization: a base ending in /dist is not doubled.
	if got := artifactURLFromBase("https://dist.example/dist", "1.0.0", "a.exe"); got != "https://dist.example/dist/1.0.0/a.exe" {
		t.Fatalf("artifactURLFromBase with /dist = %q", got)
	}
	if got := artifactURLFromBase("", "1.0.0", "a.exe"); got != "https://dist.axlmc.org/dist/1.0.0/a.exe" {
		t.Fatalf("artifactURLFromBase default = %q", got)
	}
	if !strings.HasPrefix(artifactURLFromBase("https://x.example/", "1.0.0", "a.exe"), "https://x.example/dist/") {
		t.Fatalf("artifactURLFromBase root normalization failed")
	}
}

func timePtrTest(t time.Time) *time.Time { return &t }
