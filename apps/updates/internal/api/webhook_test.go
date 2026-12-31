// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/assetsclient"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

func githubSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func legacySignature(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func ghAsset(name string, size int64, url, contentType, digest string) map[string]any {
	return map[string]any{
		"name":                 name,
		"size":                 size,
		"browser_download_url": url,
		"content_type":         contentType,
		"digest":               digest,
	}
}

func ghPayload(action string, id int64, tag string, prerelease, draft bool, assets []map[string]any) []byte {
	body, _ := json.Marshal(map[string]any{
		"action":     action,
		"repository": map[string]any{"full_name": "Axolotl-Launcher/Axolotl"},
		"release": map[string]any{
			"id":               id,
			"tag_name":         tag,
			"prerelease":       prerelease,
			"draft":            draft,
			"name":             "Release " + tag,
			"body":             "Notes for " + tag,
			"html_url":         "https://github.com/Axolotl-Launcher/Axolotl/releases/tag/" + tag,
			"target_commitish": "main",
			"published_at":     fixedNow.Format(time.RFC3339Nano),
			"assets":           assets,
		},
	})
	return body
}

func (ts *testServer) sendGitHub(secret string, event string, body []byte) *httpResult {
	headers := map[string]string{
		"X-GitHub-Event":      event,
		"X-Hub-Signature-256": githubSignature(secret, body),
	}
	return doRaw(ts, http.MethodPost, "/api/webhooks/github", headers, body)
}

type httpResult struct {
	code   int
	header http.Header
	body   []byte
}

func (r *httpResult) json(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(r.body, &out); err != nil {
		t.Fatalf("decode json %q: %v", string(r.body), err)
	}
	return out
}

func doRaw(ts *testServer, method, path string, headers map[string]string, body []byte) *httpResult {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	ts.http.ServeHTTP(rec, req)
	return &httpResult{code: rec.Code, header: rec.Header(), body: rec.Body.Bytes()}
}

func ghAssetsWithSig(fake *fakeAssets) []map[string]any {
	sigName := "Axolotl_x64-setup.nsis.zip.sig"
	return []map[string]any{
		ghAsset("Axolotl_x64-setup.exe", 1000, fake.server.URL+"/dl/Axolotl_x64-setup.exe", "application/vnd.microsoft.portable-executable", "sha256:"+strings.Repeat("a", 64)),
		ghAsset("Axolotl_x64-setup.nsis.zip", 500, fake.server.URL+"/dl/Axolotl_x64-setup.nsis.zip", "application/zip", ""),
		ghAsset(sigName, 12, fake.server.URL+"/dl/"+sigName, "application/octet-stream", ""),
		ghAsset("README.txt", 10, fake.server.URL+"/dl/README.txt", "text/plain", ""),
	}
}

func ghSimpleAssets(fake *fakeAssets, sig bool) []map[string]any {
	assets := []map[string]any{
		ghAsset("Axolotl_x64-setup.exe", 1000, fake.server.URL+"/dl/Axolotl_x64-setup.exe", "application/octet-stream", "sha256:"+strings.Repeat("a", 64)),
		ghAsset("Axolotl_x64-setup.nsis.zip", 500, fake.server.URL+"/dl/Axolotl_x64-setup.nsis.zip", "application/zip", ""),
	}
	if sig {
		sigName := "Axolotl_x64-setup.nsis.zip.sig"
		assets = append(assets, ghAsset(sigName, 12, fake.server.URL+"/dl/"+sigName, "application/octet-stream", ""))
	}
	return assets
}

func TestGitHubWebhookSignatureAndIngestion(t *testing.T) {
	fake := newFakeAssets(t)
	ts := testPipelineServer(t, fake, func(o *Options) { o.WebhookSecret = "gh-secret" })

	t.Run("unconfigured secret", func(t *testing.T) {
		unconfigured := newTestServer(t)
		body := ghPayload("published", 1, "v1.0.0", false, false, ghSimpleAssets(fake, true))
		res := doRaw(unconfigured, http.MethodPost, "/api/webhooks/github", map[string]string{
			"X-GitHub-Event": "release", "X-Hub-Signature-256": githubSignature("", body),
		}, body)
		if res.code != http.StatusServiceUnavailable || res.json(t)["error"].(map[string]any)["code"] != "webhook_unconfigured" {
			t.Fatalf("status=%d body=%s", res.code, string(res.body))
		}
	})

	t.Run("invalid signature", func(t *testing.T) {
		body := ghPayload("published", 2, "v1.0.1", false, false, ghSimpleAssets(fake, true))
		res := doRaw(ts, http.MethodPost, "/api/webhooks/github", map[string]string{
			"X-GitHub-Event": "release", "X-Hub-Signature-256": githubSignature("wrong", body),
		}, body)
		if res.code != http.StatusUnauthorized || res.json(t)["error"].(map[string]any)["code"] != "invalid_signature" {
			t.Fatalf("status=%d body=%s", res.code, string(res.body))
		}
	})

	var acceptedBody []byte
	t.Run("accepted stable release and publish", func(t *testing.T) {
		acceptedBody = ghPayload("published", 101, "v1.2.3", false, false, ghAssetsWithSig(fake))
		res := ts.sendGitHub("gh-secret", "release", acceptedBody)
		if res.code != http.StatusAccepted {
			t.Fatalf("status=%d body=%s", res.code, string(res.body))
		}
		out := res.json(t)
		if out["status"] != "accepted" || out["version"] != "1.2.3" || out["release_id"].(float64) != 101 {
			t.Fatalf("response = %v", out)
		}
		v, err := ts.store.GetVersion(t.Context(), "1.2.3")
		if err != nil {
			t.Fatal(err)
		}
		if v.Status != domain.StatusPending || v.Title != "Release v1.2.3" || v.Notes != "Notes for v1.2.3" || v.PublishedAt != nil {
			t.Fatalf("version state wrong: %+v", v)
		}
		if len(v.Channels) != 1 || v.Channels[0] != "release" {
			t.Fatalf("channels = %v", v.Channels)
		}
		if v.ReleaseTag == nil || *v.ReleaseTag != "v1.2.3" || v.ReleaseID == nil || *v.ReleaseID != 101 {
			t.Fatalf("release refs wrong: tag=%v id=%v", v.ReleaseTag, v.ReleaseID)
		}
		if len(v.Artifacts) != 2 {
			t.Fatalf("expected 2 artifacts, got %+v", v.Artifacts)
		}
		var installer, updater *domain.Artifact
		for i := range v.Artifacts {
			switch v.Artifacts[i].Kind {
			case "installer":
				installer = &v.Artifacts[i]
			case "updater":
				updater = &v.Artifacts[i]
			}
		}
		if installer == nil || updater == nil {
			t.Fatalf("classification wrong: %+v", v.Artifacts)
		}
		if installer.Platform != "windows" || installer.Architecture != "x86_64" || installer.SizeBytes != 1000 || installer.SHA256 != strings.Repeat("a", 64) || !installer.IsPublic || installer.Ready {
			t.Fatalf("installer fields wrong: %+v", installer)
		}
		if installer.InstallMethod != domain.InstallMethodExternal || len(installer.Roles) != 2 || !installer.HasRole(domain.RoleRepair) {
			t.Fatalf("installer roles/method wrong: %+v", installer)
		}
		if updater.Platform != "windows" || updater.Architecture != "x86_64" || updater.SizeBytes != 500 || updater.SHA256 != "" {
			t.Fatalf("updater fields wrong: %+v", updater)
		}
		if len(updater.TargetPlatforms) != 1 || updater.TargetPlatforms[0] != "windows-x86_64" {
			t.Fatalf("updater targets = %v", updater.TargetPlatforms)
		}
		sigName := "Axolotl_x64-setup.nsis.zip.sig"
		if updater.Signature == nil || *updater.Signature != fake.sigContent(sigName) || updater.SignatureFilename == nil || *updater.SignatureFilename != sigName {
			t.Fatalf("updater signature not fetched: %+v", updater)
		}
		if updater.InstallMethod != domain.InstallMethodInApp || !updater.HasRole(domain.RoleUpdater) {
			t.Fatalf("updater roles/method wrong: %+v", updater)
		}
		if installer.SourceURL == "" || !strings.Contains(installer.SourceURL, "/dl/Axolotl_x64-setup.exe") {
			t.Fatalf("installer source url = %q", installer.SourceURL)
		}

		tasks, err := ts.store.ListReleaseTasks(t.Context(), "1.2.3")
		if err != nil {
			t.Fatal(err)
		}
		if len(tasks) != 3 {
			t.Fatalf("tasks = %+v", tasks)
		}
		wantPlugins := []string{domain.PluginAssetsStage, domain.PluginArtifactVerify, domain.PluginAssetsPrune}
		wantRequired := []bool{true, true, false}
		for i, task := range tasks {
			if task.Plugin != wantPlugins[i] || task.Required != wantRequired[i] || task.State != domain.TaskPending || task.Attempts != 0 {
				t.Fatalf("task %d wrong: %+v", i, task)
			}
		}
		if err := ts.handler.ProcessTasks(t.Context()); err != nil {
			t.Fatalf("process tasks: %v", err)
		}
		v, _ = ts.store.GetVersion(t.Context(), "1.2.3")
		if v.Status != domain.StatusPublished || v.PublishedAt == nil || !v.PublishedAt.Equal(fixedNow) {
			t.Fatalf("version not auto-published: %+v", v)
		}
		for _, a := range v.Artifacts {
			if !a.Ready || !domain.LowerHashValid(a.SHA256) {
				t.Fatalf("artifact not ready/sha missing: %+v", a)
			}
		}
		stageReq, ok := fake.getStageRequest("1.2.3")
		if !ok {
			t.Fatal("stage request not received")
		}
		if stageReq.ReleaseTag != "v1.2.3" || stageReq.ReleaseID != 101 || len(stageReq.Channels) != 1 || stageReq.Channels[0] != "release" || len(stageReq.Artifacts) != 2 {
			t.Fatalf("stage request wrong: %+v", stageReq)
		}
		foundSig := false
		for _, a := range stageReq.Artifacts {
			if a.Filename == "Axolotl_x64-setup.nsis.zip" {
				if a.Signature == "" || a.SignatureFilename != sigName {
					t.Fatalf("stage request signature missing: %+v", a)
				}
				foundSig = true
			}
			if !strings.Contains(a.URL, "/dl/") {
				t.Fatalf("stage artifact url = %q", a.URL)
			}
		}
		if !foundSig {
			t.Fatal("updater artifact missing from stage request")
		}
		tasks, _ = ts.store.ListReleaseTasks(t.Context(), "1.2.3")
		for _, task := range tasks {
			if task.State != domain.TaskSucceeded || task.Attempts != 1 || task.LastError != "" || task.Log == "" {
				t.Fatalf("task not succeeded: %+v", task)
			}
		}
	})

	t.Run("duplicate and conflict", func(t *testing.T) {
		res := ts.sendGitHub("gh-secret", "release", acceptedBody)
		if res.code != http.StatusAccepted {
			t.Fatalf("duplicate status=%d body=%s", res.code, string(res.body))
		}
		out := res.json(t)
		if out["status"] != "duplicate" || out["version"] != "1.2.3" {
			t.Fatalf("duplicate response = %v", out)
		}
		tasks, _ := ts.store.ListReleaseTasks(t.Context(), "1.2.3")
		if len(tasks) != 3 {
			t.Fatalf("duplicate created tasks: %d", len(tasks))
		}
		conflict := ghPayload("published", 102, "v1.2.3", false, false, ghSimpleAssets(fake, true))
		res = ts.sendGitHub("gh-secret", "release", conflict)
		if res.code != http.StatusConflict || res.json(t)["error"].(map[string]any)["code"] != "release_conflict" {
			t.Fatalf("conflict status=%d body=%s", res.code, string(res.body))
		}
		sameReleaseOtherVersion := ghPayload("published", 101, "v1.3.0", false, false, ghSimpleAssets(fake, true))
		res = ts.sendGitHub("gh-secret", "release", sameReleaseOtherVersion)
		if res.code != http.StatusConflict || res.json(t)["error"].(map[string]any)["code"] != "release_conflict" {
			t.Fatalf("release id conflict status=%d body=%s", res.code, string(res.body))
		}
	})

	t.Run("prerelease recognition and ignored cases", func(t *testing.T) {
		cases := []struct {
			name       string
			body       []byte
			event      string
			wantCode   int
			wantStatus string
			reason     string
			channels   []string
		}{
			{"beta prerelease", ghPayload("published", 201, "v2.0.0-beta.1", true, false, ghSimpleAssets(fake, false)), "release", 202, "accepted", "", []string{"beta"}},
			{"canary alpha", ghPayload("published", 202, "v2.0.0-alpha.1", true, false, ghSimpleAssets(fake, false)), "release", 202, "accepted", "", []string{"canary"}},
			{"canary rc", ghPayload("published", 203, "v2.0.0-rc.1", true, false, ghSimpleAssets(fake, false)), "release", 202, "accepted", "", []string{"canary"}},
			{"unrecognized prerelease", ghPayload("published", 204, "v2.0.0-nightly.1", true, false, ghSimpleAssets(fake, false)), "release", 202, "ignored", "unrecognized_tag", nil},
			{"non semver tag", ghPayload("published", 205, "release-2026", false, false, ghSimpleAssets(fake, false)), "release", 202, "ignored", "unrecognized_tag", nil},
			{"draft ignored", ghPayload("published", 206, "v3.0.0", false, true, ghSimpleAssets(fake, false)), "release", 202, "ignored", "draft", nil},
			{"other action ignored", ghPayload("edited", 207, "v3.0.1", false, false, ghSimpleAssets(fake, false)), "release", 202, "ignored", "unsupported_action", nil},
			{"other event ignored", ghPayload("published", 208, "v3.0.2", false, false, ghSimpleAssets(fake, false)), "push", 202, "ignored", "unsupported_event", nil},
			{"no launcher artifacts", ghPayload("published", 209, "v3.0.3", false, false, []map[string]any{ghAsset("README.txt", 5, fake.server.URL+"/dl/README.txt", "text/plain", "")}), "release", 202, "ignored", "no_artifacts", nil},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res := ts.sendGitHub("gh-secret", tc.event, tc.body)
				if res.code != tc.wantCode {
					t.Fatalf("status=%d want=%d body=%s", res.code, tc.wantCode, string(res.body))
				}
				out := res.json(t)
				if out["status"] != tc.wantStatus {
					t.Fatalf("status field=%v want=%s body=%v", out["status"], tc.wantStatus, out)
				}
				if tc.reason != "" && out["reason"] != tc.reason {
					t.Fatalf("reason=%v want=%s", out["reason"], tc.reason)
				}
				if tc.channels != nil {
					v, err := ts.store.GetVersion(t.Context(), strings.TrimPrefix(out["version"].(string), "v"))
					if err != nil {
						t.Fatal(err)
					}
					if len(v.Channels) != len(tc.channels) || v.Channels[0] != tc.channels[0] {
						t.Fatalf("channels=%v want=%v", v.Channels, tc.channels)
					}
				}
			})
		}
		// Repository restriction.
		body, _ := json.Marshal(map[string]any{
			"action":     "published",
			"repository": map[string]any{"full_name": "Other/Repo"},
			"release": map[string]any{
				"id": 210, "tag_name": "v3.0.4", "prerelease": false, "draft": false, "name": "x", "body": "x",
				"assets": ghSimpleAssets(fake, false),
			},
		})
		res := ts.sendGitHub("gh-secret", "release", body)
		if res.code != 202 || res.json(t)["reason"] != "repository_not_allowed" {
			t.Fatalf("repo filter status=%d body=%s", res.code, string(res.body))
		}
	})

	t.Run("custom patterns and approved prerelease", func(t *testing.T) {
		custom := testPipelineServer(t, fake, func(o *Options) {
			o.WebhookSecret = "gh-secret"
			o.BetaTagPattern = `(?i)-preview`
			o.CanaryTagPattern = `(?i)-exp`
			o.ApprovedPrereleases = []string{"v4.0.0-odd"}
		})
		id := int64(301)
		for tag, want := range map[string]string{
			"v4.0.0-preview.1": "beta",
			"v4.0.0-exp.1":     "canary",
			"v4.0.0-odd":       "beta",
		} {
			id++
			body := ghPayload("published", id, tag, true, false, ghSimpleAssets(fake, false))
			res := custom.sendGitHub("gh-secret", "release", body)
			if res.code != 202 || res.json(t)["status"] != "accepted" {
				t.Fatalf("%s status=%d body=%s", tag, res.code, string(res.body))
			}
			v, err := custom.store.GetVersion(t.Context(), strings.TrimPrefix(tag, "v"))
			if err != nil {
				t.Fatal(err)
			}
			if len(v.Channels) != 1 || v.Channels[0] != want {
				t.Fatalf("%s channels=%v want=%s", tag, v.Channels, want)
			}
		}
	})
}

func TestLegacyWebhookSignatureAndPayload(t *testing.T) {
	fake := newFakeAssets(t)
	ts := testPipelineServer(t, fake, func(o *Options) {
		o.LegacyWebhookSecret = "legacy-secret"
		o.WebhookMaxAge = 300 * time.Second
	})

	shaInstaller := strings.Repeat("c", 64)
	shaUpdater := strings.Repeat("b", 64)
	shaSigFile := strings.Repeat("d", 64)
	payload := map[string]any{
		"event_id": "evt-1",
		"version":  "1.5.0",
		"tag":      "v1.5.0",
		"channel":  "release",
		"release": map[string]any{
			"id":           5001,
			"tag_name":     "v1.5.0",
			"body":         "Legacy notes",
			"published_at": fixedNow.Format(time.RFC3339Nano),
			"draft":        false,
			"assets": []map[string]any{
				{"name": "installer.exe", "size": 100, "browser_download_url": fake.server.URL + "/dl/installer.exe", "digest": "sha256:" + shaInstaller},
				{"name": "updater.tar.gz", "size": 200, "browser_download_url": fake.server.URL + "/dl/updater.tar.gz", "digest": "sha256:" + shaUpdater},
				{"name": "updater.tar.gz.sig", "size": 20, "browser_download_url": fake.server.URL + "/dl/updater.tar.gz.sig", "digest": "sha256:" + shaSigFile},
			},
		},
		"catalog": map[string]any{
			"version": "1.5.0",
			"files": []map[string]any{
				{"filename": "installer.exe", "size": 100, "sha256": shaInstaller, "downloadUrl": fake.server.URL + "/dl/installer.exe"},
				{"filename": "updater.tar.gz", "size": 200, "sha256": shaUpdater, "downloadUrl": fake.server.URL + "/dl/updater.tar.gz"},
				{"filename": "updater.tar.gz.sig", "size": 20, "sha256": shaSigFile, "downloadUrl": fake.server.URL + "/dl/updater.tar.gz.sig"},
			},
			"artifacts": []map[string]any{
				{"filename": "installer.exe", "kind": "installer", "platform": "windows", "architecture": "x86_64", "variant": "modern", "display_name": "Windows installer", "sort_order": 1, "is_public": true},
				{"filename": "updater.tar.gz", "kind": "updater", "platform": "linux-x86_64", "architecture": "x86_64", "signatureFilename": "updater.tar.gz.sig", "targetPlatforms": []string{"linux-x86_64"}},
			},
		},
	}
	body, _ := json.Marshal(payload)
	tsHeader := strconv.FormatInt(fixedNow.Unix(), 10)

	t.Run("unconfigured secret", func(t *testing.T) {
		unconfigured := newTestServer(t)
		res := doRaw(unconfigured, http.MethodPost, "/api/webhook/release", map[string]string{
			"X-Webhook-Timestamp": tsHeader,
			"X-Webhook-Signature": legacySignature("", tsHeader, body),
		}, body)
		if res.code != http.StatusServiceUnavailable || res.json(t)["error"].(map[string]any)["code"] != "webhook_unconfigured" {
			t.Fatalf("status=%d body=%s", res.code, string(res.body))
		}
	})

	t.Run("valid signature and payload mapping", func(t *testing.T) {
		res := doRaw(ts, http.MethodPost, "/api/webhook/release", map[string]string{
			"X-Webhook-Timestamp": tsHeader,
			"X-Webhook-Signature": legacySignature("legacy-secret", tsHeader, body),
		}, body)
		if res.code != http.StatusAccepted {
			t.Fatalf("status=%d body=%s", res.code, string(res.body))
		}
		out := res.json(t)
		if out["status"] != "accepted" || out["version"] != "1.5.0" || out["release_id"].(float64) != 5001 {
			t.Fatalf("response = %v", out)
		}
		v, err := ts.store.GetVersion(t.Context(), "1.5.0")
		if err != nil {
			t.Fatal(err)
		}
		if v.Status != domain.StatusPending || v.Title != "Axolotl 1.5.0" || v.Notes != "Legacy notes" {
			t.Fatalf("version wrong: %+v", v)
		}
		if len(v.Channels) != 1 || v.Channels[0] != "release" {
			t.Fatalf("channels = %v", v.Channels)
		}
		if v.ReleaseTag == nil || *v.ReleaseTag != "v1.5.0" || v.ReleaseID == nil || *v.ReleaseID != 5001 {
			t.Fatalf("release refs wrong")
		}
		if len(v.Artifacts) != 2 {
			t.Fatalf("expected 2 artifacts (signature is an attribute): %+v", v.Artifacts)
		}
		var installer, updater *domain.Artifact
		for i := range v.Artifacts {
			switch v.Artifacts[i].Kind {
			case "installer":
				installer = &v.Artifacts[i]
			case "updater":
				updater = &v.Artifacts[i]
			}
		}
		if installer == nil || installer.Platform != "windows" || installer.Architecture != "x86_64" || installer.SizeBytes != 100 || installer.SHA256 != shaInstaller || installer.DisplayName != "Windows installer" || installer.Variant != "modern" || installer.SortOrder != 1 {
			t.Fatalf("installer mapping wrong: %+v", installer)
		}
		if updater == nil || updater.Platform != "linux" || updater.Architecture != "x86_64" || updater.SizeBytes != 200 || updater.SHA256 != shaUpdater {
			t.Fatalf("updater mapping wrong: %+v", updater)
		}
		if updater.Signature == nil || *updater.Signature != fake.sigContent("updater.tar.gz.sig") || updater.SignatureFilename == nil || *updater.SignatureFilename != "updater.tar.gz.sig" {
			t.Fatalf("updater signature wrong: %+v", updater)
		}
		if len(updater.TargetPlatforms) != 1 || updater.TargetPlatforms[0] != "linux-x86_64" {
			t.Fatalf("updater targets = %v", updater.TargetPlatforms)
		}
		tasks, _ := ts.store.ListReleaseTasks(t.Context(), "1.5.0")
		if len(tasks) != 3 {
			t.Fatalf("tasks = %+v", tasks)
		}
	})

	t.Run("signature and timestamp failures", func(t *testing.T) {
		validHeaders := func(tsVal, sig string) map[string]string {
			return map[string]string{"X-Webhook-Timestamp": tsVal, "X-Webhook-Signature": sig}
		}
		res := doRaw(ts, http.MethodPost, "/api/webhook/release", map[string]string{
			"X-Webhook-Signature": legacySignature("legacy-secret", tsHeader, body),
		}, body)
		if res.code != http.StatusBadRequest || res.json(t)["error"].(map[string]any)["code"] != "invalid_webhook_timestamp" {
			t.Fatalf("missing timestamp status=%d body=%s", res.code, string(res.body))
		}
		res = doRaw(ts, http.MethodPost, "/api/webhook/release", validHeaders("not-a-number", "sha256="+strings.Repeat("0", 64)), body)
		if res.code != http.StatusBadRequest || res.json(t)["error"].(map[string]any)["code"] != "invalid_webhook_timestamp" {
			t.Fatalf("bad timestamp status=%d body=%s", res.code, string(res.body))
		}
		stale := strconv.FormatInt(fixedNow.Add(-301*time.Second).Unix(), 10)
		res = doRaw(ts, http.MethodPost, "/api/webhook/release", validHeaders(stale, legacySignature("legacy-secret", stale, body)), body)
		if res.code != http.StatusUnauthorized || res.json(t)["error"].(map[string]any)["code"] != "invalid_signature" {
			t.Fatalf("stale status=%d body=%s", res.code, string(res.body))
		}
		future := strconv.FormatInt(fixedNow.Add(301*time.Second).Unix(), 10)
		res = doRaw(ts, http.MethodPost, "/api/webhook/release", validHeaders(future, legacySignature("legacy-secret", future, body)), body)
		if res.code != http.StatusUnauthorized || res.json(t)["error"].(map[string]any)["code"] != "invalid_signature" {
			t.Fatalf("future status=%d body=%s", res.code, string(res.body))
		}
		res = doRaw(ts, http.MethodPost, "/api/webhook/release", validHeaders(tsHeader, legacySignature("wrong", tsHeader, body)), body)
		if res.code != http.StatusUnauthorized || res.json(t)["error"].(map[string]any)["code"] != "invalid_signature" {
			t.Fatalf("wrong signature status=%d body=%s", res.code, string(res.body))
		}
	})

	t.Run("duplicate legacy webhook and channel validation", func(t *testing.T) {
		headers := map[string]string{
			"X-Webhook-Timestamp": tsHeader,
			"X-Webhook-Signature": legacySignature("legacy-secret", tsHeader, body),
		}
		res := doRaw(ts, http.MethodPost, "/api/webhook/release", headers, body)
		if res.code != http.StatusAccepted || res.json(t)["status"] != "duplicate" {
			t.Fatalf("duplicate status=%d body=%s", res.code, string(res.body))
		}
		// Release channel rejects prerelease versions.
		prePayload := map[string]any{
			"event_id": "evt-pre", "version": "2.0.0-beta.1", "tag": "v2.0.0-beta.1", "channel": "release",
			"release": map[string]any{"id": 5002, "tag_name": "v2.0.0-beta.1", "draft": false, "assets": ghSimpleAssets(fake, false)},
		}
		preBody, _ := json.Marshal(prePayload)
		res = doRaw(ts, http.MethodPost, "/api/webhook/release", map[string]string{
			"X-Webhook-Timestamp": tsHeader,
			"X-Webhook-Signature": legacySignature("legacy-secret", tsHeader, preBody),
		}, preBody)
		if res.code != http.StatusBadRequest || res.json(t)["error"].(map[string]any)["code"] != "prerelease_release" {
			t.Fatalf("prerelease_release status=%d body=%s", res.code, string(res.body))
		}
		stableBeta := map[string]any{
			"event_id": "evt-sb", "version": "2.0.1", "tag": "v2.0.1", "channel": "beta",
			"release": map[string]any{"id": 5003, "tag_name": "v2.0.1", "draft": false, "assets": ghSimpleAssets(fake, false)},
		}
		sbBody, _ := json.Marshal(stableBeta)
		res = doRaw(ts, http.MethodPost, "/api/webhook/release", map[string]string{
			"X-Webhook-Timestamp": tsHeader,
			"X-Webhook-Signature": legacySignature("legacy-secret", tsHeader, sbBody),
		}, sbBody)
		if res.code != http.StatusBadRequest || res.json(t)["error"].(map[string]any)["code"] != "stable_beta" {
			t.Fatalf("stable_beta status=%d body=%s", res.code, string(res.body))
		}
		draftPayload := map[string]any{
			"event_id": "evt-draft", "version": "2.0.2", "tag": "v2.0.2", "channel": "release",
			"release": map[string]any{"id": 5004, "tag_name": "v2.0.2", "draft": true, "assets": ghSimpleAssets(fake, false)},
		}
		draftBody, _ := json.Marshal(draftPayload)
		res = doRaw(ts, http.MethodPost, "/api/webhook/release", map[string]string{
			"X-Webhook-Timestamp": tsHeader,
			"X-Webhook-Signature": legacySignature("legacy-secret", tsHeader, draftBody),
		}, draftBody)
		if res.code != http.StatusAccepted || res.json(t)["status"] != "ignored" || res.json(t)["reason"] != "draft" {
			t.Fatalf("draft status=%d body=%s", res.code, string(res.body))
		}
	})
}

func TestWebhookRevokedResurrectionGuard(t *testing.T) {
	fake := newFakeAssets(t)
	ts := testPipelineServer(t, fake, func(o *Options) { o.WebhookSecret = "gh-secret" })

	body := ghPayload("published", 601, "v6.0.0", false, false, ghSimpleAssets(fake, true))
	res := ts.sendGitHub("gh-secret", "release", body)
	if res.code != http.StatusAccepted {
		t.Fatalf("accept status=%d body=%s", res.code, string(res.body))
	}
	revokeRec := ts.do(http.MethodPost, "/api/admin/versions/6.0.0/revoke", authHeaders(), map[string]any{"reason": "bad"})
	if revokeRec.Code != http.StatusOK {
		t.Fatalf("revoke status=%d body=%s", revokeRec.Code, revokeRec.Body.String())
	}
	if err := ts.handler.ProcessTasks(t.Context()); err != nil {
		t.Fatal(err)
	}
	v, _ := ts.store.GetVersion(t.Context(), "6.0.0")
	if v.Status != domain.StatusRevoked || v.PublishedAt != nil {
		t.Fatalf("revoked version resurrected: %+v", v)
	}
	tasks, _ := ts.store.ListReleaseTasks(t.Context(), "6.0.0")
	for _, task := range tasks {
		if task.State == domain.TaskSucceeded {
			t.Fatalf("tasks should not run for revoked version: %+v", task)
		}
	}
	// Duplicate resend recognized as duplicate and does not resurrect.
	res = ts.sendGitHub("gh-secret", "release", body)
	if res.code != http.StatusAccepted || res.json(t)["status"] != "duplicate" {
		t.Fatalf("duplicate status=%d body=%s", res.code, string(res.body))
	}
	v, _ = ts.store.GetVersion(t.Context(), "6.0.0")
	if v.Status != domain.StatusRevoked {
		t.Fatalf("duplicate resurrected revoked version: %+v", v)
	}
	tasks2, _ := ts.store.ListReleaseTasks(t.Context(), "6.0.0")
	if len(tasks2) != 3 {
		t.Fatalf("duplicate added tasks: %+v", tasks2)
	}
	// Same version, different release id conflicts.
	conflict := ghPayload("published", 602, "v6.0.0", false, false, ghSimpleAssets(fake, true))
	res = ts.sendGitHub("gh-secret", "release", conflict)
	if res.code != http.StatusConflict || res.json(t)["error"].(map[string]any)["code"] != "release_conflict" {
		t.Fatalf("conflict status=%d body=%s", res.code, string(res.body))
	}

	// Revocation during staging: the stage call completes after the version
	// has been revoked; the task must not publish or resurrect the version.
	midBody := ghPayload("published", 611, "v6.1.0", false, false, ghSimpleAssets(fake, true))
	res = ts.sendGitHub("gh-secret", "release", midBody)
	if res.code != http.StatusAccepted {
		t.Fatalf("accept mid status=%d body=%s", res.code, string(res.body))
	}
	fake.setStageHook(func(version string, _ assetsclient.StageRequest) {
		if version == "6.1.0" {
			_, _ = ts.store.RevokeVersion(t.Context(), version, nil, domain.RevocationData{Reason: "mid-flight"}, fixedNow)
		}
	})
	if err := ts.handler.ProcessTasks(t.Context()); err != nil {
		t.Fatal(err)
	}
	v, _ = ts.store.GetVersion(t.Context(), "6.1.0")
	if v.Status != domain.StatusRevoked || v.PublishedAt != nil {
		t.Fatalf("mid-flight revocation still published: %+v", v)
	}
}

func TestPublisherTaskRetryOptionalFailureAndReadiness(t *testing.T) {
	t.Run("required failure, retry and auto-publish", func(t *testing.T) {
		fake := newFakeAssets(t)
		ts := testPipelineServer(t, fake, func(o *Options) { o.WebhookSecret = "gh-secret" })
		body := ghPayload("published", 701, "v7.0.0", false, false, ghSimpleAssets(fake, true))
		res := ts.sendGitHub("gh-secret", "release", body)
		if res.code != http.StatusAccepted {
			t.Fatalf("accept status=%d body=%s", res.code, string(res.body))
		}
		fake.setStageStatus(http.StatusInternalServerError)
		if err := ts.handler.ProcessTasks(t.Context()); err != nil {
			t.Fatal(err)
		}
		v, _ := ts.store.GetVersion(t.Context(), "7.0.0")
		if v.Status != domain.StatusPending {
			t.Fatalf("version published despite stage failure: %+v", v)
		}
		tasks, _ := ts.store.ListReleaseTasks(t.Context(), "7.0.0")
		if len(tasks) != 3 {
			t.Fatalf("tasks = %+v", tasks)
		}
		stageTask, verifyTask, pruneTask := tasks[0], tasks[1], tasks[2]
		if stageTask.State != domain.TaskFailed || stageTask.Attempts != 1 || stageTask.LastError == "" || stageTask.Log == "" || stageTask.FinishedAt == nil {
			t.Fatalf("stage task state wrong: %+v", stageTask)
		}
		if verifyTask.State != domain.TaskPending || verifyTask.Attempts != 0 {
			t.Fatalf("verify should wait for stage: %+v", verifyTask)
		}
		if pruneTask.State != domain.TaskPending || pruneTask.Attempts != 0 {
			t.Fatalf("prune should wait for stage: %+v", pruneTask)
		}

		// Admin task views.
		rec := ts.do(http.MethodGet, "/v1/admin/versions/7.0.0/tasks", authHeaders(), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("tasks admin status=%d body=%s", rec.Code, rec.Body.String())
		}
		if len(decodeJSON(t, rec)["tasks"].([]any)) != 3 {
			t.Fatalf("tasks admin body=%s", rec.Body.String())
		}
		rec = ts.do(http.MethodGet, "/v1/admin/versions/7.0.0/readiness", authHeaders(), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("readiness status=%d body=%s", rec.Code, rec.Body.String())
		}
		ready := decodeJSON(t, rec)
		if ready["ready"] != false || ready["required_tasks"].(float64) != 2 || ready["required_succeeded"].(float64) != 0 {
			t.Fatalf("readiness wrong: %v", ready)
		}
		platforms := ready["platforms"].(map[string]any)
		win := platforms["windows"].(map[string]any)
		if win["artifacts"].(float64) != 2 || win["ready_artifacts"].(float64) != 0 || win["ready"] != false {
			t.Fatalf("windows readiness wrong: %v", win)
		}
		// Detail includes tasks and readiness additively.
		rec = ts.do(http.MethodGet, "/v1/admin/versions/7.0.0", authHeaders(), nil)
		detail := decodeJSON(t, rec)
		if detail["tasks"] == nil || detail["readiness"] == nil {
			t.Fatalf("detail missing tasks/readiness: %s", rec.Body.String())
		}

		// Retry validation.
		rec = ts.do(http.MethodPost, "/v1/admin/tasks/"+verifyTask.ID+"/retry", authHeaders(), nil)
		if rec.Code != http.StatusConflict || errorCode(t, rec) != "task_not_retryable" {
			t.Fatalf("retry non-failed status=%d body=%s", rec.Code, rec.Body.String())
		}
		rec = ts.do(http.MethodPost, "/v1/admin/tasks/task_missing/retry", authHeaders(), nil)
		if rec.Code != http.StatusNotFound || errorCode(t, rec) != "task_not_found" {
			t.Fatalf("retry missing status=%d body=%s", rec.Code, rec.Body.String())
		}
		retryHeaders := map[string]string{"Authorization": "Bearer " + testAdminToken, "X-Axl-Operator": "ops"}
		rec = ts.do(http.MethodPost, "/v1/admin/tasks/"+stageTask.ID+"/retry", retryHeaders, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("retry status=%d body=%s", rec.Code, rec.Body.String())
		}
		retried := decodeJSON(t, rec)
		if retried["state"] != "pending" || retried["attempts"].(float64) != 1 || retried["last_error"] != "" {
			t.Fatalf("retried task wrong: %v", retried)
		}
		logs, _ := ts.store.ListAuditLogs(t.Context(), 10)
		foundAudit := false
		for _, l := range logs {
			if l.Action == "task_retry" && l.Operator == "ops" && l.Version == "7.0.0" {
				foundAudit = true
			}
		}
		if !foundAudit {
			t.Fatalf("task_retry audit missing: %+v", logs)
		}

		fake.setStageStatus(0)
		if err := ts.handler.ProcessTasks(t.Context()); err != nil {
			t.Fatal(err)
		}
		v, _ = ts.store.GetVersion(t.Context(), "7.0.0")
		if v.Status != domain.StatusPublished {
			t.Fatalf("version not published after retry: %+v", v)
		}
		tasks, _ = ts.store.ListReleaseTasks(t.Context(), "7.0.0")
		if tasks[0].State != domain.TaskSucceeded || tasks[0].Attempts != 2 {
			t.Fatalf("stage task after retry: %+v", tasks[0])
		}
		if tasks[1].State != domain.TaskSucceeded || tasks[1].Attempts != 1 {
			t.Fatalf("verify task: %+v", tasks[1])
		}
		if tasks[2].State != domain.TaskSucceeded || tasks[2].Attempts != 1 {
			t.Fatalf("prune task: %+v", tasks[2])
		}
		if fake.getStageCalls("7.0.0") != 2 {
			t.Fatalf("stage calls = %d, want 2", fake.getStageCalls("7.0.0"))
		}
		rec = ts.do(http.MethodPost, "/v1/admin/tasks/"+tasks[1].ID+"/retry", authHeaders(), nil)
		if rec.Code != http.StatusConflict || errorCode(t, rec) != "task_not_retryable" {
			t.Fatalf("retry succeeded task status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("optional prune failure does not block publish", func(t *testing.T) {
		fake := newFakeAssets(t)
		fake.setPruneStatus(http.StatusInternalServerError)
		ts := testPipelineServer(t, fake, func(o *Options) { o.WebhookSecret = "gh-secret" })
		body := ghPayload("published", 801, "v8.0.0", false, false, ghSimpleAssets(fake, true))
		if res := ts.sendGitHub("gh-secret", "release", body); res.code != http.StatusAccepted {
			t.Fatalf("accept status=%d body=%s", res.code, string(res.body))
		}
		if err := ts.handler.ProcessTasks(t.Context()); err != nil {
			t.Fatal(err)
		}
		v, _ := ts.store.GetVersion(t.Context(), "8.0.0")
		if v.Status != domain.StatusPublished {
			t.Fatalf("optional prune failure blocked publish: %+v", v)
		}
		tasks, _ := ts.store.ListReleaseTasks(t.Context(), "8.0.0")
		if tasks[0].State != domain.TaskSucceeded || tasks[1].State != domain.TaskSucceeded {
			t.Fatalf("required tasks failed: %+v", tasks)
		}
		if tasks[2].Plugin != domain.PluginAssetsPrune || tasks[2].Required || tasks[2].State != domain.TaskFailed || tasks[2].LastError == "" || tasks[2].Log == "" {
			t.Fatalf("optional prune task wrong: %+v", tasks[2])
		}
	})

	t.Run("required verify failure keeps version pending", func(t *testing.T) {
		fake := newFakeAssets(t)
		ts := testPipelineServer(t, fake, func(o *Options) { o.WebhookSecret = "gh-secret" })
		// Updater without a .sig companion must fail artifact.verify.
		body := ghPayload("published", 901, "v9.0.0", false, false, ghSimpleAssets(fake, false))
		if res := ts.sendGitHub("gh-secret", "release", body); res.code != http.StatusAccepted {
			t.Fatalf("accept status=%d body=%s", res.code, string(res.body))
		}
		if err := ts.handler.ProcessTasks(t.Context()); err != nil {
			t.Fatal(err)
		}
		v, _ := ts.store.GetVersion(t.Context(), "9.0.0")
		if v.Status != domain.StatusPending {
			t.Fatalf("version published despite verify failure: %+v", v)
		}
		tasks, _ := ts.store.ListReleaseTasks(t.Context(), "9.0.0")
		if tasks[0].State != domain.TaskSucceeded {
			t.Fatalf("stage should succeed: %+v", tasks[0])
		}
		if tasks[1].State != domain.TaskFailed || tasks[1].LastError == "" || tasks[1].Log == "" || !strings.Contains(tasks[1].LastError, "signature") {
			t.Fatalf("verify task wrong: %+v", tasks[1])
		}
		if tasks[2].State != domain.TaskPending {
			t.Fatalf("prune should wait after required verify failure: %+v", tasks[2])
		}
		for _, a := range v.Artifacts {
			if a.Kind == "updater" && a.Ready {
				t.Fatalf("invalid updater marked ready: %+v", a)
			}
			if a.Kind == "installer" && !a.Ready {
				t.Fatalf("valid installer should be ready: %+v", a)
			}
		}
		rec := ts.do(http.MethodGet, "/v1/admin/versions/9.0.0/readiness", authHeaders(), nil)
		ready := decodeJSON(t, rec)
		if ready["ready"] != false || ready["required_succeeded"].(float64) != 1 {
			t.Fatalf("readiness wrong: %v", ready)
		}
		// Retry the failed verify task: it fails again but increments attempts.
		rec = ts.do(http.MethodPost, "/v1/admin/tasks/"+tasks[1].ID+"/retry", authHeaders(), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("retry verify status=%d body=%s", rec.Code, rec.Body.String())
		}
		if err := ts.handler.ProcessTasks(t.Context()); err != nil {
			t.Fatal(err)
		}
		tasks, _ = ts.store.ListReleaseTasks(t.Context(), "9.0.0")
		if tasks[1].State != domain.TaskFailed || tasks[1].Attempts != 2 {
			t.Fatalf("verify retry wrong: %+v", tasks[1])
		}
		v, _ = ts.store.GetVersion(t.Context(), "9.0.0")
		if v.Status != domain.StatusPending {
			t.Fatalf("version published after failed verify retry: %+v", v)
		}
	})

	t.Run("prune keep set", func(t *testing.T) {
		fake := newFakeAssets(t)
		ts := testPipelineServer(t, fake, func(o *Options) { o.WebhookSecret = "gh-secret" })
		for _, ver := range []string{"1.0.0", "1.1.0", "1.2.0", "1.3.0", "1.4.0"} {
			seedVersion(t, ts.store, ver, domain.StatusPublished, []string{"release"},
				testArtifact(ver, "rel-"+ver, "installer", "windows", "x86_64", nil, true))
		}
		for _, ver := range []string{"2.0.0-beta.1", "2.0.0-beta.2", "2.0.0-beta.3", "2.0.0-beta.4"} {
			seedVersion(t, ts.store, ver, domain.StatusPublished, []string{"beta"},
				testArtifact(ver, "beta-"+ver, "installer", "windows", "x86_64", nil, true))
		}
		for _, ver := range []string{"2.0.0-alpha.1", "2.0.0-alpha.2"} {
			seedVersion(t, ts.store, ver, domain.StatusPublished, []string{"canary"},
				testArtifact(ver, "canary-"+ver, "installer", "windows", "x86_64", nil, true))
		}
		seedVersion(t, ts.store, "1.9.0", domain.StatusRevoked, []string{"release"},
			testArtifact("1.9.0", "rev", "installer", "windows", "x86_64", nil, true))
		seedVersion(t, ts.store, "1.8.0", domain.StatusDraft, []string{"release"},
			testArtifact("1.8.0", "draft", "installer", "windows", "x86_64", nil, true))
		body := ghPayload("published", 1001, "v9.5.0", false, false, ghSimpleAssets(fake, true))
		if res := ts.sendGitHub("gh-secret", "release", body); res.code != http.StatusAccepted {
			t.Fatalf("accept status=%d body=%s", res.code, string(res.body))
		}
		if err := ts.handler.ProcessTasks(t.Context()); err != nil {
			t.Fatal(err)
		}
		got := fake.lastPruneKeep()
		want := []string{"1.2.0", "1.3.0", "1.4.0", "2.0.0-alpha.1", "2.0.0-alpha.2", "2.0.0-beta.2", "2.0.0-beta.3", "2.0.0-beta.4", "9.5.0"}
		sort.Strings(want)
		if len(got) != len(want) {
			t.Fatalf("keep set = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("keep set = %v, want %v", got, want)
			}
		}
	})
}
