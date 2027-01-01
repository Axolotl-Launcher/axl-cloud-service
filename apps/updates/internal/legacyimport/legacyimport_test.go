// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package legacyimport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/assetsclient"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
)

type fakeLegacy struct {
	server   *httptest.Server
	requests atomic.Int32
}

func newFakeLegacy(t *testing.T, status int, body string) *fakeLegacy {
	t.Helper()
	fl := &fakeLegacy{}
	fl.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fl.requests.Add(1)
		if r.URL.Path != "/api/versions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(fl.server.Close)
	return fl
}

type recordedStage struct {
	Version string
	Auth    string
	Body    assetsclient.StageRequest
}

type recordedRegister struct {
	Version string
	Auth    string
	Body    assetsclient.RegisterRequest
}

type fakeAssets struct {
	server      *httptest.Server
	token       string
	mu          sync.Mutex
	requests    []recordedStage
	registers   []recordedRegister
	failVersion string
}

func newFakeAssets(t *testing.T, token string) *fakeAssets {
	t.Helper()
	fa := &fakeAssets{token: token}
	fa.server = httptest.NewServer(http.HandlerFunc(fa.handle))
	t.Cleanup(fa.server.Close)
	return fa
}

func (fa *fakeAssets) setFailVersion(version string) {
	fa.mu.Lock()
	defer fa.mu.Unlock()
	fa.failVersion = version
}

func (fa *fakeAssets) recorded() []recordedStage {
	fa.mu.Lock()
	defer fa.mu.Unlock()
	out := make([]recordedStage, len(fa.requests))
	copy(out, fa.requests)
	return out
}

func (fa *fakeAssets) registered() []recordedRegister {
	fa.mu.Lock()
	defer fa.mu.Unlock()
	out := make([]recordedRegister, len(fa.registers))
	copy(out, fa.registers)
	return out
}

func (fa *fakeAssets) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, "/internal/releases/") {
		http.NotFound(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/manifest") {
		version := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/internal/releases/"), "/manifest")
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read body", http.StatusBadRequest)
			return
		}
		var req assetsclient.RegisterRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			http.Error(w, "decode body", http.StatusBadRequest)
			return
		}
		auth := r.Header.Get("Authorization")
		fa.mu.Lock()
		fa.registers = append(fa.registers, recordedRegister{Version: version, Auth: auth, Body: req})
		fa.mu.Unlock()
		if auth != "Bearer "+fa.token {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"unauthorized","message":"bad token"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"version":    version,
			"registered": len(req.Artifacts),
			"existing":   0,
		})
		return
	}
	if !strings.HasSuffix(r.URL.Path, "/stage") {
		http.NotFound(w, r)
		return
	}
	version := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/internal/releases/"), "/stage")
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}
	var req assetsclient.StageRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		http.Error(w, "decode body", http.StatusBadRequest)
		return
	}
	auth := r.Header.Get("Authorization")
	fa.mu.Lock()
	fa.requests = append(fa.requests, recordedStage{Version: version, Auth: auth, Body: req})
	fail := fa.failVersion == version
	fa.mu.Unlock()
	if auth != "Bearer "+fa.token {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"code":"unauthorized","message":"bad token"}}`)
		return
	}
	if fail {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"code":"stage_failed","message":"injected stage failure"}}`)
		return
	}
	type storedArtifact struct {
		Filename     string `json:"filename"`
		SizeBytes    int64  `json:"size_bytes"`
		SHA256       string `json:"sha256"`
		RelativePath string `json:"relative_path"`
		ContentType  string `json:"content_type"`
	}
	resp := struct {
		Version string           `json:"version"`
		Stored  []storedArtifact `json:"stored"`
	}{Version: version}
	for _, a := range req.Artifacts {
		sha := a.SHA256
		if sha == "" {
			sum := sha256.Sum256([]byte(a.Filename))
			sha = hex.EncodeToString(sum[:])
		}
		size := a.SizeBytes
		if size == 0 {
			size = 555
		}
		resp.Stored = append(resp.Stored, storedArtifact{
			Filename:     a.Filename,
			SizeBytes:    size,
			SHA256:       sha,
			RelativePath: version + "/" + a.Filename,
			ContentType:  "application/octet-stream",
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func happyLegacyPayload(t *testing.T) string {
	t.Helper()
	shaA := strings.Repeat("a", 64)
	shaD := strings.Repeat("d", 64)
	shaE := strings.Repeat("e", 64)
	shaF := strings.Repeat("f", 64)
	payload := map[string]any{
		"versions": []any{
			map[string]any{
				"version":         "1.2.3",
				"title":           "Axolotl 1.2.3",
				"channel":         "stable",
				"status":          "published",
				"notes":           "Release notes",
				"release_tag":     "v1.2.3",
				"release_id":      "4242",
				"published_at":    "2026-12-30T12:00:00Z",
				"minimum_version": "1.0.0",
				"force_update":    true,
				"artifacts": []any{
					map[string]any{
						"platform":           "windows",
						"architecture":       "x86_64",
						"kind":               "installer",
						"display_name":       "Windows Installer",
						"sort_order":         1,
						"is_public":          true,
						"filename":           "Axolotl_1.2.3_x64-setup.exe",
						"size":               123456,
						"sha256":             shaA,
						"signature":          "sig-content",
						"signature_filename": "Axolotl_1.2.3_x64-setup.exe.sig",
						"content_type":       "application/vnd.microsoft.portable-executable",
					},
					map[string]any{
						"platform":     "windows",
						"architecture": "x86_64",
						"kind":         "portable",
						"label":        "Portable ZIP",
						"is_public":    true,
						"filename":     "Axolotl_1.2.3_x64-portable.zip",
						"size_bytes":   2222,
					},
					map[string]any{
						"platform":     "windows-x86_64",
						"architecture": "x86_64",
						"kind":         "updater",
						"is_public":    true,
						"filename":     "Axolotl_1.2.3_x64-updater.tar.gz",
						"size":         3333,
						"sha256":       shaD,
					},
					map[string]any{
						"platform":     "linux",
						"architecture": "x86_64",
						"kind":         "installer",
						"is_public":    false,
						"filename":     "private.deb",
						"size":         10,
						"sha256":       shaE,
					},
				},
			},
			map[string]any{
				"version":         "2.0.0-beta.1",
				"channel":         "beta",
				"status":          "revoked",
				"notes":           "beta",
				"release_tag":     "v2.0.0-beta.1",
				"release_id":      99,
				"revoke_reason":   "broken beta",
				"minimum_version": "not-semver",
				"artifacts": []any{
					map[string]any{
						"platform":     "linux",
						"architecture": "aarch64",
						"kind":         "portable",
						"label":        "Beta Port",
						"is_public":    true,
						"filename":     "beta-portable.tar.gz",
						"size":         50,
						"sha256":       shaF,
					},
				},
			},
			map[string]any{"version": "3.0.0-alpha.1", "channel": "canary", "status": "draft", "artifacts": []any{}},
			map[string]any{"version": "3.0.1", "channel": "release", "status": "deleted", "artifacts": []any{}},
			map[string]any{"version": "3.0.2", "status": "", "artifacts": []any{}},
		},
	}
	return mustJSON(t, payload)
}

func findArtifact(t *testing.T, v domain.Version, filename string) domain.Artifact {
	t.Helper()
	for _, a := range v.Artifacts {
		if a.Filename == filename {
			return a
		}
	}
	t.Fatalf("artifact %q not found in %+v", filename, v.Artifacts)
	return domain.Artifact{}
}

func planKeySet(plans []domain.Plan) map[string]bool {
	out := map[string]bool{}
	for _, p := range plans {
		out[p.Channel+"/"+p.Platform+"/"+p.PackageKind] = true
	}
	return out
}

func TestRunHappyPathAndIdempotent(t *testing.T) {
	fixedNow := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	legacy := newFakeLegacy(t, http.StatusOK, happyLegacyPayload(t))
	assets := newFakeAssets(t, "test-token")
	st := store.NewMemoryStore()
	opts := Options{
		LegacyOrigin:         legacy.server.URL,
		AssetsInternalURL:    assets.server.URL,
		InternalServiceToken: "test-token",
		Timeout:              2 * time.Second,
	}
	deps := Deps{Store: st, Now: func() time.Time { return fixedNow }}

	summary, err := Run(context.Background(), opts, deps)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if summary.LegacyOrigin != legacy.server.URL || summary.DryRun || summary.Fetched != 5 ||
		summary.Imported != 2 || summary.Skipped != 3 || summary.Failed != 0 || summary.HasFailures() {
		t.Fatalf("summary = %+v", summary)
	}
	actions := map[string]VersionResult{}
	for _, r := range summary.Versions {
		actions[r.Version] = r
	}
	if actions["1.2.3"].Action != ResultImported || actions["2.0.0-beta.1"].Action != ResultImported ||
		actions["3.0.0-alpha.1"].Action != ResultSkipped || actions["3.0.0-alpha.1"].Reason != "status_draft" ||
		actions["3.0.1"].Action != ResultSkipped || actions["3.0.1"].Reason != "status_deleted" ||
		actions["3.0.2"].Action != ResultSkipped || actions["3.0.2"].Reason != "status_empty" {
		t.Fatalf("actions = %+v", actions)
	}

	v1, err := st.GetVersion(context.Background(), "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	publishedAt := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	if v1.Status != domain.StatusPublished || v1.Title != "Axolotl 1.2.3" || v1.Notes != "Release notes" ||
		!v1.ForceUpdate || v1.ReleaseTag == nil || *v1.ReleaseTag != "v1.2.3" ||
		v1.ReleaseID == nil || *v1.ReleaseID != 4242 || v1.PublishedAt == nil || !v1.PublishedAt.Equal(publishedAt) ||
		v1.MinimumVersion == nil || *v1.MinimumVersion != "1.0.0" || len(v1.Channels) != 1 || v1.Channels[0] != "release" {
		t.Fatalf("v1 = %+v", v1)
	}
	if len(v1.Artifacts) != 4 {
		t.Fatalf("v1 artifacts = %+v", v1.Artifacts)
	}
	installer := findArtifact(t, v1, "Axolotl_1.2.3_x64-setup.exe")
	if installer.Platform != domain.PlatformWindows || installer.Architecture != domain.ArchX8664 ||
		installer.Kind != "installer" || installer.DisplayName != "Windows Installer" || installer.SortOrder != 1 ||
		!installer.IsPublic || installer.SizeBytes != 123456 || installer.SHA256 != strings.Repeat("a", 64) ||
		installer.Signature == nil || *installer.Signature != "sig-content" ||
		installer.SignatureFilename == nil || *installer.SignatureFilename != "Axolotl_1.2.3_x64-setup.exe.sig" ||
		installer.ContentType != "application/vnd.microsoft.portable-executable" ||
		installer.RelativePath != "1.2.3/Axolotl_1.2.3_x64-setup.exe" ||
		len(installer.Roles) != 2 || !installer.HasRole(domain.RoleFull) || !installer.HasRole(domain.RoleRepair) ||
		installer.InstallMethod != domain.InstallMethodExternal || !installer.Ready ||
		installer.SourceURL != legacy.server.URL+"/dist/1.2.3/Axolotl_1.2.3_x64-setup.exe" {
		t.Fatalf("installer = %+v", installer)
	}
	portable := findArtifact(t, v1, "Axolotl_1.2.3_x64-portable.zip")
	sum := sha256.Sum256([]byte("Axolotl_1.2.3_x64-portable.zip"))
	if portable.DisplayName != "Portable ZIP" || portable.SizeBytes != 2222 ||
		portable.SHA256 != hex.EncodeToString(sum[:]) || portable.ContentType != "application/octet-stream" ||
		portable.RelativePath != "1.2.3/Axolotl_1.2.3_x64-portable.zip" || !portable.Ready ||
		len(portable.Roles) != 1 || portable.Roles[0] != domain.RoleFull ||
		portable.InstallMethod != domain.InstallMethodExternal {
		t.Fatalf("portable = %+v", portable)
	}
	updater := findArtifact(t, v1, "Axolotl_1.2.3_x64-updater.tar.gz")
	if updater.Platform != domain.PlatformWindows || updater.Architecture != domain.ArchX8664 ||
		len(updater.Roles) != 1 || updater.Roles[0] != domain.RoleUpdater ||
		updater.InstallMethod != domain.InstallMethodInApp || !updater.Ready ||
		updater.SourceURL != legacy.server.URL+"/dist/1.2.3/Axolotl_1.2.3_x64-updater.tar.gz" {
		t.Fatalf("updater = %+v", updater)
	}
	private := findArtifact(t, v1, "private.deb")
	if private.IsPublic || private.Ready {
		t.Fatalf("private artifact must stay not ready: %+v", private)
	}

	v2, err := st.GetVersion(context.Background(), "2.0.0-beta.1")
	if err != nil {
		t.Fatal(err)
	}
	if v2.Status != domain.StatusRevoked || v2.RevokedAt == nil || !v2.RevokedAt.Equal(fixedNow) ||
		v2.RevokeReason == nil || *v2.RevokeReason != "broken beta" ||
		v2.RevocationTitle == nil || *v2.RevocationTitle != "Axolotl 2.0.0-beta.1" ||
		v2.RevocationImpact == nil || *v2.RevocationImpact != "broken beta" ||
		v2.RevocationRemediation == nil || *v2.RevocationRemediation == "" ||
		v2.MinimumVersion != nil || v2.PublishedAt != nil || len(v2.Channels) != 1 || v2.Channels[0] != "beta" {
		t.Fatalf("v2 = %+v", v2)
	}
	betaArtifact := findArtifact(t, v2, "beta-portable.tar.gz")
	if betaArtifact.Platform != domain.PlatformLinux || betaArtifact.Architecture != domain.ArchAarch64 ||
		!betaArtifact.Ready || betaArtifact.InstallMethod != domain.InstallMethodExternal {
		t.Fatalf("beta artifact = %+v", betaArtifact)
	}

	plans1, _ := st.ListPlans(context.Background(), "1.2.3")
	if len(plans1) != 2 {
		t.Fatalf("plans1 = %+v", plans1)
	}
	keys1 := planKeySet(plans1)
	if !keys1["release/windows/installer"] || !keys1["release/windows/portable"] {
		t.Fatalf("plans1 keys = %+v", keys1)
	}
	for _, p := range plans1 {
		if p.NormalRateBP != 10000 || p.PriorityRateBP != 10000 || p.Paused || len(p.Salt) != 32 {
			t.Fatalf("plan = %+v", p)
		}
	}
	plans2, _ := st.ListPlans(context.Background(), "2.0.0-beta.1")
	if len(plans2) != 1 || plans2[0].Channel != "beta" || plans2[0].Platform != "linux" || plans2[0].PackageKind != "portable" {
		t.Fatalf("plans2 = %+v", plans2)
	}

	logs, _ := st.ListAuditLogs(context.Background(), 0)
	if len(logs) != 2 {
		t.Fatalf("audit logs = %+v", logs)
	}
	for _, entry := range logs {
		if entry.Operator != "legacy-import" || entry.Action != "import_legacy" ||
			!strings.HasPrefix(entry.RequestID, "import-legacy:") || !strings.Contains(entry.Reason, legacy.server.URL) {
			t.Fatalf("audit entry = %+v", entry)
		}
	}

	staged := assets.recorded()
	if len(staged) != 2 {
		t.Fatalf("stage requests = %+v", staged)
	}
	byVersion := map[string]recordedStage{}
	for _, s := range staged {
		byVersion[s.Version] = s
	}
	req1 := byVersion["1.2.3"]
	if req1.Auth != "Bearer test-token" || req1.Body.ReleaseTag != "v1.2.3" || req1.Body.ReleaseID != 4242 ||
		len(req1.Body.Channels) != 1 || req1.Body.Channels[0] != "release" ||
		len(req1.Body.Artifacts) != 3 {
		t.Fatalf("stage v1 = %+v", req1)
	}
	stagedFiles := map[string]assetsclient.StageArtifact{}
	for _, a := range req1.Body.Artifacts {
		stagedFiles[a.Filename] = a
	}
	if _, ok := stagedFiles["private.deb"]; ok {
		t.Fatal("private artifact must not be staged")
	}
	setup := stagedFiles["Axolotl_1.2.3_x64-setup.exe"]
	if setup.URL != legacy.server.URL+"/dist/1.2.3/Axolotl_1.2.3_x64-setup.exe" ||
		setup.SHA256 != strings.Repeat("a", 64) || setup.SizeBytes != 123456 ||
		setup.Signature != "sig-content" || setup.SignatureFilename != "Axolotl_1.2.3_x64-setup.exe.sig" {
		t.Fatalf("staged setup = %+v", setup)
	}
	if _, ok := stagedFiles["Axolotl_1.2.3_x64-portable.zip"]; !ok {
		t.Fatal("portable artifact not staged")
	}
	if _, ok := stagedFiles["Axolotl_1.2.3_x64-updater.tar.gz"]; !ok {
		t.Fatal("updater artifact not staged")
	}
	req2 := byVersion["2.0.0-beta.1"]
	if req2.Body.ReleaseTag != "v2.0.0-beta.1" || req2.Body.ReleaseID != 99 ||
		len(req2.Body.Channels) != 1 || req2.Body.Channels[0] != "beta" || len(req2.Body.Artifacts) != 1 {
		t.Fatalf("stage v2 = %+v", req2)
	}

	// Second run: both versions exist, no new staging calls, audits or plans.
	summary2, err := Run(context.Background(), opts, deps)
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if summary2.Fetched != 5 || summary2.Imported != 0 || summary2.Skipped != 5 || summary2.Failed != 0 {
		t.Fatalf("summary2 = %+v", summary2)
	}
	for _, r := range summary2.Versions {
		if r.Version == "1.2.3" || r.Version == "2.0.0-beta.1" {
			if r.Action != ResultExists || r.Reason != "" {
				t.Fatalf("second run result = %+v", r)
			}
		}
	}
	if len(assets.recorded()) != 2 {
		t.Fatalf("second run staged again: %+v", assets.recorded())
	}
	logsAfter, _ := st.ListAuditLogs(context.Background(), 0)
	if len(logsAfter) != 2 {
		t.Fatalf("second run wrote audit logs: %+v", logsAfter)
	}
	plansAfter, _ := st.ListPlans(context.Background(), "1.2.3")
	if len(plansAfter) != 2 {
		t.Fatalf("second run changed plans: %+v", plansAfter)
	}
}

func TestRunConflictDoesNotStageOrMutate(t *testing.T) {
	legacy := newFakeLegacy(t, http.StatusOK, mustJSON(t, map[string]any{
		"versions": []any{
			map[string]any{
				"version": "1.2.3", "channel": "release", "status": "published",
				"title": "Axolotl 1.2.3", "notes": "Release notes",
				"release_tag": "v1.2.3", "release_id": "4242",
				"published_at": "2026-12-30T12:00:00Z", "minimum_version": "1.0.0", "force_update": true,
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"display_name": "New", "filename": "new.exe", "is_public": true,
						"size": 5, "sha256": strings.Repeat("a", 64),
					},
				},
			},
		},
	}))
	assets := newFakeAssets(t, "token")
	st := store.NewMemoryStore()
	publishedAt := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	_, err := st.CreateVersion(context.Background(), domain.Version{
		Version: "1.2.3", Title: "Axolotl 1.2.3", Notes: "Release notes",
		Status: domain.StatusPublished, ForceUpdate: true,
		ReleaseTag: strPtrLocal("v1.2.3"), ReleaseID: int64PtrLocal(4242),
		MinimumVersion: strPtrLocal("1.0.0"), PublishedAt: &publishedAt,
	}, []string{"release"}, []domain.Artifact{
		{
			ID: "art_old", Platform: "windows", Architecture: "x86_64", Kind: "installer",
			DisplayName: "Old", Filename: "old.exe", IsPublic: true, SizeBytes: 5,
			SHA256: strings.Repeat("a", 64), RelativePath: "1.2.3/old.exe",
			ContentType: "application/octet-stream", Roles: []string{"full", "repair"},
			InstallMethod: domain.InstallMethodExternal,
			SourceURL:     legacy.server.URL + "/dist/1.2.3/old.exe",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	summary, err := Run(context.Background(), Options{
		LegacyOrigin: legacy.server.URL, AssetsInternalURL: assets.server.URL, InternalServiceToken: "token",
	}, Deps{Store: st, Now: func() time.Time { return publishedAt }})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if summary.Imported != 0 || summary.Failed != 1 || !summary.HasFailures() || len(summary.Versions) != 1 ||
		summary.Versions[0].Action != ResultConflict || !strings.Contains(summary.Versions[0].Reason, "artifacts") {
		t.Fatalf("summary = %+v", summary)
	}
	if len(assets.recorded()) != 0 {
		t.Fatalf("conflict must not stage assets: %+v", assets.recorded())
	}
	v, _ := st.GetVersion(context.Background(), "1.2.3")
	if len(v.Artifacts) != 1 || v.Artifacts[0].Filename != "old.exe" {
		t.Fatalf("existing version mutated: %+v", v)
	}
	logs, _ := st.ListAuditLogs(context.Background(), 0)
	if len(logs) != 0 {
		t.Fatalf("conflict wrote audit logs: %+v", logs)
	}
}

func TestRunRevokedExistingNotResurrected(t *testing.T) {
	legacy := newFakeLegacy(t, http.StatusOK, mustJSON(t, map[string]any{
		"versions": []any{
			map[string]any{
				"version": "4.0.0", "channel": "release", "status": "published",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "a.exe", "size": 1, "sha256": strings.Repeat("a", 64), "is_public": true,
					},
				},
			},
		},
	}))
	assets := newFakeAssets(t, "token")
	st := store.NewMemoryStore()
	revokedAt := time.Now().UTC()
	if _, err := st.CreateVersion(context.Background(), domain.Version{
		Version: "4.0.0", Title: "Axolotl 4.0.0", Status: domain.StatusRevoked, RevokedAt: &revokedAt,
	}, []string{"release"}, nil); err != nil {
		t.Fatal(err)
	}
	summary, err := Run(context.Background(), Options{
		LegacyOrigin: legacy.server.URL, AssetsInternalURL: assets.server.URL, InternalServiceToken: "token",
	}, Deps{Store: st})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if summary.Imported != 0 || summary.Skipped != 1 || summary.Failed != 0 || len(summary.Versions) != 1 ||
		summary.Versions[0].Action != ResultExists || summary.Versions[0].Reason != "revoked_exists" {
		t.Fatalf("summary = %+v", summary)
	}
	if len(assets.recorded()) != 0 {
		t.Fatalf("revoked-existing skip must not stage: %+v", assets.recorded())
	}
	v, _ := st.GetVersion(context.Background(), "4.0.0")
	if v.Status != domain.StatusRevoked || v.RevokedAt == nil {
		t.Fatalf("revoked version resurrected: %+v", v)
	}
}

func TestRunDryRunNoWritesOrCalls(t *testing.T) {
	legacy := newFakeLegacy(t, http.StatusOK, happyLegacyPayload(t))
	assets := newFakeAssets(t, "token")
	st := store.NewMemoryStore()
	summary, err := Run(context.Background(), Options{
		LegacyOrigin: legacy.server.URL, AssetsInternalURL: assets.server.URL, DryRun: true,
	}, Deps{Store: st})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if !summary.DryRun || summary.Fetched != 5 || summary.Imported != 2 || summary.Skipped != 3 || summary.Failed != 0 {
		t.Fatalf("summary = %+v", summary)
	}
	if len(assets.recorded()) != 0 || legacy.requests.Load() != 1 {
		t.Fatalf("dry run calls: assets=%d legacy=%d", len(assets.recorded()), legacy.requests.Load())
	}
	versions, _ := st.ListVersions(context.Background())
	plans, _ := st.ListAllPlans(context.Background())
	logs, _ := st.ListAuditLogs(context.Background(), 0)
	if len(versions) != 0 || len(plans) != 0 || len(logs) != 0 {
		t.Fatalf("dry run wrote data: versions=%d plans=%d logs=%d", len(versions), len(plans), len(logs))
	}

	// Dry run without a store also works.
	summary2, err := Run(context.Background(), Options{LegacyOrigin: legacy.server.URL, DryRun: true}, Deps{})
	if err != nil || summary2.Imported != 2 {
		t.Fatalf("storeless dry run summary=%+v err=%v", summary2, err)
	}
}

func TestRunOnlyFilter(t *testing.T) {
	payload := map[string]any{
		"versions": []any{
			map[string]any{
				"version": "1.2.3", "channel": "release", "status": "published",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "a.exe", "size": 1, "sha256": strings.Repeat("a", 64), "is_public": true,
					},
				},
			},
			map[string]any{
				"version": "2.0.0", "channel": "release", "status": "published",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "b.exe", "size": 1, "sha256": strings.Repeat("b", 64), "is_public": true,
					},
				},
			},
		},
	}
	legacy := newFakeLegacy(t, http.StatusOK, mustJSON(t, payload))
	assets := newFakeAssets(t, "token")
	st := store.NewMemoryStore()
	summary, err := Run(context.Background(), Options{
		LegacyOrigin: legacy.server.URL, AssetsInternalURL: assets.server.URL,
		InternalServiceToken: "token", Only: []string{"1.2.3"},
	}, Deps{Store: st})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if summary.Fetched != 2 || summary.Imported != 1 || summary.Skipped != 1 || summary.Failed != 0 {
		t.Fatalf("summary = %+v", summary)
	}
	versions, _ := st.ListVersions(context.Background())
	if len(versions) != 1 || versions[0].Version != "1.2.3" {
		t.Fatalf("versions = %+v", versions)
	}
	if len(assets.recorded()) != 1 || assets.recorded()[0].Version != "1.2.3" {
		t.Fatalf("staged = %+v", assets.recorded())
	}
	foundSkipped := false
	for _, r := range summary.Versions {
		if r.Version == "2.0.0" && r.Action == ResultSkipped && r.Reason == "not_selected" {
			foundSkipped = true
		}
	}
	if !foundSkipped {
		t.Fatalf("filtered version not marked skipped: %+v", summary.Versions)
	}

	// A requested version absent from the legacy catalog fails the run.
	st2 := store.NewMemoryStore()
	summary2, err := Run(context.Background(), Options{
		LegacyOrigin: legacy.server.URL, AssetsInternalURL: assets.server.URL,
		InternalServiceToken: "token", Only: []string{"9.9.9"},
	}, Deps{Store: st2})
	if err != nil {
		t.Fatalf("run missing only: %v", err)
	}
	if summary2.Failed != 1 || !summary2.HasFailures() || len(summary2.Versions) != 3 {
		t.Fatalf("summary2 = %+v", summary2)
	}
	last := summary2.Versions[len(summary2.Versions)-1]
	if last.Version != "9.9.9" || last.Action != ResultFailed || last.Reason != "not_found_in_legacy" {
		t.Fatalf("missing only result = %+v", last)
	}
	versions2, _ := st2.ListVersions(context.Background())
	if len(versions2) != 0 {
		t.Fatalf("unexpected imported versions = %+v", versions2)
	}
}

func TestRunStageFailureNoPartialWriteAndRetry(t *testing.T) {
	payload := map[string]any{
		"versions": []any{
			map[string]any{
				"version": "1.0.0", "channel": "release", "status": "published",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "a.exe", "size": 1, "sha256": strings.Repeat("a", 64), "is_public": true,
					},
				},
			},
			map[string]any{
				"version": "2.0.0", "channel": "release", "status": "published",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "b.exe", "size": 1, "sha256": strings.Repeat("b", 64), "is_public": true,
					},
				},
			},
		},
	}
	legacy := newFakeLegacy(t, http.StatusOK, mustJSON(t, payload))
	assets := newFakeAssets(t, "token")
	assets.setFailVersion("2.0.0")
	st := store.NewMemoryStore()
	opts := Options{
		LegacyOrigin: legacy.server.URL, AssetsInternalURL: assets.server.URL, InternalServiceToken: "token",
	}
	summary, err := Run(context.Background(), opts, Deps{Store: st})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if summary.Imported != 1 || summary.Failed != 1 || !summary.HasFailures() || len(summary.Versions) != 2 {
		t.Fatalf("summary = %+v", summary)
	}
	byVersion := map[string]VersionResult{}
	for _, r := range summary.Versions {
		byVersion[r.Version] = r
	}
	if byVersion["1.0.0"].Action != ResultImported || byVersion["2.0.0"].Action != ResultFailed ||
		!strings.Contains(byVersion["2.0.0"].Reason, "500") {
		t.Fatalf("results = %+v", byVersion)
	}
	if _, err := st.GetVersion(context.Background(), "2.0.0"); err == nil {
		t.Fatal("failed staging version must not be written to the store")
	}
	if plans, _ := st.ListPlans(context.Background(), "2.0.0"); len(plans) != 0 {
		t.Fatalf("failed staging version wrote plans: %+v", plans)
	}
	logs, _ := st.ListAuditLogs(context.Background(), 0)
	if len(logs) != 1 || logs[0].Version != "1.0.0" {
		t.Fatalf("audit logs = %+v", logs)
	}
	if len(assets.recorded()) != 2 {
		t.Fatalf("stage attempts = %+v", assets.recorded())
	}

	// Retry after the assets service recovers: only the failed version is staged.
	assets.setFailVersion("")
	summary2, err := Run(context.Background(), opts, Deps{Store: st})
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if summary2.Imported != 1 || summary2.Skipped != 1 || summary2.Failed != 0 {
		t.Fatalf("retry summary = %+v", summary2)
	}
	if v, err := st.GetVersion(context.Background(), "2.0.0"); err != nil || !v.Artifacts[0].Ready {
		t.Fatalf("retried version = %+v err=%v", v, err)
	}
	recorded := assets.recorded()
	if len(recorded) != 3 || recorded[2].Version != "2.0.0" {
		t.Fatalf("retry stage calls = %+v", recorded)
	}
}

func TestRunSkipAssets(t *testing.T) {
	legacy := newFakeLegacy(t, http.StatusOK, mustJSON(t, map[string]any{
		"versions": []any{
			map[string]any{
				"version": "1.0.0", "channel": "release", "status": "published",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "a.exe", "size": 1, "sha256": strings.Repeat("a", 64), "is_public": true,
					},
				},
			},
		},
	}))
	assets := newFakeAssets(t, "token")
	st := store.NewMemoryStore()
	summary, err := Run(context.Background(), Options{
		LegacyOrigin: legacy.server.URL, AssetsInternalURL: assets.server.URL, SkipAssets: true,
	}, Deps{Store: st})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if summary.Imported != 1 || summary.Failed != 0 {
		t.Fatalf("summary = %+v", summary)
	}
	if len(assets.recorded()) != 0 {
		t.Fatalf("skip-assets staged artifacts: %+v", assets.recorded())
	}
	v, err := st.GetVersion(context.Background(), "1.0.0")
	if err != nil || len(v.Artifacts) != 1 || v.Artifacts[0].Ready {
		t.Fatalf("version = %+v err=%v", v, err)
	}
}

func TestRunLegacyFetchErrorsAbort(t *testing.T) {
	assets := newFakeAssets(t, "token")
	st := store.NewMemoryStore()
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{name: "http error", status: http.StatusBadGateway, body: "upstream down"},
		{name: "invalid json", status: http.StatusOK, body: "{not-json"},
		{name: "wrong envelope shape", status: http.StatusOK, body: `{"versions":"oops"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			legacy := newFakeLegacy(t, tc.status, tc.body)
			summary, err := Run(context.Background(), Options{
				LegacyOrigin: legacy.server.URL, AssetsInternalURL: assets.server.URL, InternalServiceToken: "token",
			}, Deps{Store: st})
			if err == nil {
				t.Fatalf("expected error, summary=%+v", summary)
			}
			if summary.Fetched != 0 || len(assets.recorded()) != 0 {
				t.Fatalf("unexpected work before abort: summary=%+v stages=%d", summary, len(assets.recorded()))
			}
			versions, _ := st.ListVersions(context.Background())
			if len(versions) != 0 {
				t.Fatalf("fetch error wrote versions: %+v", versions)
			}
		})
	}
}

func TestRunMalformedArtifactFailsVersionOnly(t *testing.T) {
	payload := map[string]any{
		"versions": []any{
			map[string]any{
				"version": "1.0.0", "channel": "release", "status": "published",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "bad.exe", "size": "not-a-number", "sha256": strings.Repeat("a", 64), "is_public": true,
					},
				},
			},
			map[string]any{
				"version": "1.0.1", "channel": "release", "status": "published",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "good.exe", "size": 1, "sha256": strings.Repeat("b", 64), "is_public": true,
					},
				},
			},
			map[string]any{
				"version": "not-semver", "channel": "release", "status": "published", "artifacts": []any{},
			},
			map[string]any{
				"version": "1.0.2", "channel": "release", "status": "mystery", "artifacts": []any{},
			},
		},
	}
	legacy := newFakeLegacy(t, http.StatusOK, mustJSON(t, payload))
	assets := newFakeAssets(t, "token")
	st := store.NewMemoryStore()
	summary, err := Run(context.Background(), Options{
		LegacyOrigin: legacy.server.URL, AssetsInternalURL: assets.server.URL, InternalServiceToken: "token",
	}, Deps{Store: st})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if summary.Fetched != 4 || summary.Imported != 1 || summary.Failed != 3 || !summary.HasFailures() {
		t.Fatalf("summary = %+v", summary)
	}
	results := map[string]VersionResult{}
	for _, r := range summary.Versions {
		results[r.Version] = r
	}
	if results["1.0.0"].Action != ResultFailed || !strings.Contains(results["1.0.0"].Reason, "size") {
		t.Fatalf("1.0.0 result = %+v", results["1.0.0"])
	}
	if results["1.0.1"].Action != ResultImported {
		t.Fatalf("1.0.1 result = %+v", results["1.0.1"])
	}
	if results["not-semver"].Action != ResultFailed || results["1.0.2"].Action != ResultFailed {
		t.Fatalf("results = %+v", results)
	}
	if _, err := st.GetVersion(context.Background(), "1.0.0"); err == nil {
		t.Fatal("malformed version must not be written")
	}
	if _, err := st.GetVersion(context.Background(), "1.0.1"); err != nil {
		t.Fatalf("valid version missing: %v", err)
	}
	if len(assets.recorded()) != 1 || assets.recorded()[0].Version != "1.0.1" {
		t.Fatalf("stage calls = %+v", assets.recorded())
	}
}

func strPtrLocal(s string) *string { return &s }
func int64PtrLocal(v int64) *int64 { return &v }

func TestRunAssociatesDetachedSignatureArtifacts(t *testing.T) {
	sigContent := "untrusted comment: detached signature\nRWQtestSignature==\n"
	sigSumBytes := sha256.Sum256([]byte(sigContent))
	sigSum := hex.EncodeToString(sigSumBytes[:])
	mainSum := strings.Repeat("c", 64)
	payload := map[string]any{
		"versions": []any{
			map[string]any{
				"version": "1.4.0", "channel": "release", "status": "published",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "Axolotl_1.4.0_x64-setup.exe", "size": 2048, "sha256": mainSum,
						"is_public": true, "signature": nil,
						"signature_filename": "Axolotl_1.4.0_x64-setup.exe.sig",
					},
					map[string]any{
						"platform": "", "architecture": "", "kind": "signature",
						"filename": "Axolotl_1.4.0_x64-setup.exe.sig", "size": len(sigContent),
						"sha256": sigSum, "is_public": false, "signature": nil,
						"signature_filename": nil,
					},
				},
			},
		},
	}
	var sigRequests atomic.Int32
	legacy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/versions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, mustJSON(t, payload))
		case "/dist/1.4.0/Axolotl_1.4.0_x64-setup.exe.sig":
			sigRequests.Add(1)
			_, _ = io.WriteString(w, sigContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(legacy.Close)
	assets := newFakeAssets(t, "test-token")
	st := store.NewMemoryStore()
	opts := Options{
		LegacyOrigin:         legacy.URL,
		AssetsInternalURL:    assets.server.URL,
		InternalServiceToken: "test-token",
		Timeout:              2 * time.Second,
	}

	summary, err := Run(context.Background(), opts, Deps{Store: st})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if summary.Imported != 1 || summary.Failed != 0 || summary.HasFailures() {
		t.Fatalf("summary = %+v", summary)
	}
	v, err := st.GetVersion(context.Background(), "1.4.0")
	if err != nil {
		t.Fatalf("get version: %v", err)
	}
	if len(v.Artifacts) != 1 {
		t.Fatalf("artifacts = %d, want 1 (signature attachment must not be a standalone artifact): %+v", len(v.Artifacts), v.Artifacts)
	}
	a := v.Artifacts[0]
	if a.Filename != "Axolotl_1.4.0_x64-setup.exe" ||
		a.SignatureFilename == nil || *a.SignatureFilename != "Axolotl_1.4.0_x64-setup.exe.sig" ||
		a.Signature == nil || *a.Signature != sigContent {
		t.Fatalf("artifact signature association = %+v (signature=%v)", a, a.Signature)
	}
	if sigRequests.Load() != 1 {
		t.Fatalf("signature requests = %d, want 1", sigRequests.Load())
	}
	recorded := assets.recorded()
	if len(recorded) != 1 || len(recorded[0].Body.Artifacts) != 1 {
		t.Fatalf("stage requests = %+v", recorded)
	}
	staged := recorded[0].Body.Artifacts[0]
	if staged.Filename != a.Filename || staged.SignatureFilename != *a.SignatureFilename || staged.Signature != sigContent {
		t.Fatalf("staged artifact = %+v", staged)
	}

	// Idempotent rerun: existing version short-circuits before fetching the
	// signature or staging assets again.
	summary2, err := Run(context.Background(), opts, Deps{Store: st})
	if err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if summary2.Failed != 0 || len(summary2.Versions) != 1 || summary2.Versions[0].Action != ResultExists {
		t.Fatalf("rerun summary = %+v", summary2)
	}
	if sigRequests.Load() != 1 || len(assets.recorded()) != 1 {
		t.Fatalf("rerun repeated side effects: signatures=%d stages=%d", sigRequests.Load(), len(assets.recorded()))
	}

	// Dry run maps the version without fetching signature files or writing.
	assetCountBefore := len(assets.recorded())
	dry, err := Run(context.Background(), Options{
		LegacyOrigin: legacy.URL, AssetsInternalURL: assets.server.URL, DryRun: true,
	}, Deps{Store: st})
	if err != nil || dry.Failed != 0 || dry.Imported != 1 {
		t.Fatalf("dry run summary=%+v err=%v", dry, err)
	}
	if sigRequests.Load() != 1 || len(assets.recorded()) != assetCountBefore {
		t.Fatalf("dry run fetched signature or staged assets")
	}

	// Metadata-only import (--skip-assets) skips both signature downloads and
	// staging for the same version in a fresh store.
	metaStore := store.NewMemoryStore()
	meta, err := Run(context.Background(), Options{
		LegacyOrigin: legacy.URL, AssetsInternalURL: assets.server.URL, SkipAssets: true,
	}, Deps{Store: metaStore})
	if err != nil || meta.Failed != 0 || meta.Imported != 1 {
		t.Fatalf("skip-assets summary=%+v err=%v", meta, err)
	}
	if sigRequests.Load() != 1 || len(assets.recorded()) != assetCountBefore {
		t.Fatalf("skip-assets fetched signature or staged assets")
	}
	metaVersion, err := metaStore.GetVersion(context.Background(), "1.4.0")
	if err != nil || len(metaVersion.Artifacts) != 1 {
		t.Fatalf("skip-assets version=%+v err=%v", metaVersion, err)
	}
	metaArtifact := metaVersion.Artifacts[0]
	if metaArtifact.Ready || metaArtifact.Signature != nil ||
		metaArtifact.SignatureFilename == nil || *metaArtifact.SignatureFilename != "Axolotl_1.4.0_x64-setup.exe.sig" {
		t.Fatalf("skip-assets artifact=%+v", metaArtifact)
	}
}

func TestRunDetachedSignatureFailureFailsVersion(t *testing.T) {
	sigContent := "untrusted comment: detached signature\nRWQtestSignature==\n"
	payload := map[string]any{
		"versions": []any{
			map[string]any{
				"version": "1.5.0", "channel": "release", "status": "published",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "setup-1.5.0.exe", "size": 10, "sha256": strings.Repeat("d", 64),
						"is_public": true, "signature": nil, "signature_filename": "setup-1.5.0.exe.sig",
					},
					map[string]any{
						"platform": "", "architecture": "", "kind": "signature",
						"filename": "setup-1.5.0.exe.sig", "size": len(sigContent),
						"sha256": strings.Repeat("0", 64), "is_public": false,
					},
				},
			},
		},
	}
	legacy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/versions":
			_, _ = io.WriteString(w, mustJSON(t, payload))
		case "/dist/1.5.0/setup-1.5.0.exe.sig":
			_, _ = io.WriteString(w, sigContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(legacy.Close)
	assets := newFakeAssets(t, "token")
	st := store.NewMemoryStore()
	summary, err := Run(context.Background(), Options{
		LegacyOrigin: legacy.URL, AssetsInternalURL: assets.server.URL, InternalServiceToken: "token",
	}, Deps{Store: st})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if summary.Failed != 1 || summary.Imported != 0 || len(summary.Versions) != 1 ||
		summary.Versions[0].Action != ResultFailed || !strings.Contains(summary.Versions[0].Reason, "signature fetch failed") {
		t.Fatalf("summary = %+v", summary)
	}
	if len(assets.recorded()) != 0 {
		t.Fatalf("assets staged despite signature failure: %+v", assets.recorded())
	}
	if versions, err := st.ListVersions(context.Background()); err != nil || len(versions) != 0 {
		t.Fatalf("version persisted despite signature failure: %+v err=%v", versions, err)
	}
}

func TestRunStageCallNotBoundByPerCallTimeout(t *testing.T) {
	payload := map[string]any{
		"versions": []any{
			map[string]any{
				"version": "1.6.0", "channel": "release", "status": "published",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "slow.exe", "size": 10, "sha256": strings.Repeat("e", 64),
						"is_public": true,
					},
				},
			},
		},
	}
	legacy := newFakeLegacy(t, http.StatusOK, mustJSON(t, payload))
	var stageCalls atomic.Int32
	delayedAssets := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stageCalls.Add(1)
		time.Sleep(150 * time.Millisecond)
		var req assetsclient.StageRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		type storedArtifact struct {
			Filename     string `json:"filename"`
			SizeBytes    int64  `json:"size_bytes"`
			SHA256       string `json:"sha256"`
			RelativePath string `json:"relative_path"`
			ContentType  string `json:"content_type"`
		}
		resp := struct {
			Version string           `json:"version"`
			Stored  []storedArtifact `json:"stored"`
		}{Version: "1.6.0"}
		for _, a := range req.Artifacts {
			resp.Stored = append(resp.Stored, storedArtifact{
				Filename: a.Filename, SizeBytes: a.SizeBytes, SHA256: a.SHA256,
				RelativePath: "1.6.0/" + a.Filename, ContentType: "application/octet-stream",
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(delayedAssets.Close)

	st := store.NewMemoryStore()
	summary, err := Run(context.Background(), Options{
		LegacyOrigin:         legacy.server.URL,
		AssetsInternalURL:    delayedAssets.URL,
		InternalServiceToken: "token",
		Timeout:              40 * time.Millisecond,
	}, Deps{Store: st})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if summary.Imported != 1 || summary.Failed != 0 || stageCalls.Load() != 1 {
		t.Fatalf("summary=%+v stageCalls=%d", summary, stageCalls.Load())
	}
	v, err := st.GetVersion(context.Background(), "1.6.0")
	if err != nil || len(v.Artifacts) != 1 || !v.Artifacts[0].Ready {
		t.Fatalf("version=%+v err=%v", v, err)
	}
}

func TestRunFetchBaseSeparatesSourceURLFromDownloadURL(t *testing.T) {
	payload := map[string]any{
		"versions": []any{
			map[string]any{
				"version": "1.7.0", "channel": "release", "status": "published",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "fetch.exe", "size": 10, "sha256": strings.Repeat("f", 64),
						"is_public": true,
					},
				},
			},
		},
	}
	legacy := newFakeLegacy(t, http.StatusOK, mustJSON(t, payload))
	assets := newFakeAssets(t, "token")
	st := store.NewMemoryStore()
	summary, err := Run(context.Background(), Options{
		LegacyOrigin:         legacy.server.URL,
		LegacyDistBase:       "https://cdn.axlmc.org/dist",
		LegacyFetchBase:      "http://mirror.internal:18099/dist",
		AssetsInternalURL:    assets.server.URL,
		InternalServiceToken: "token",
	}, Deps{Store: st})
	if err != nil || summary.Imported != 1 || summary.Failed != 0 {
		t.Fatalf("summary=%+v err=%v", summary, err)
	}
	v, err := st.GetVersion(context.Background(), "1.7.0")
	if err != nil || len(v.Artifacts) != 1 {
		t.Fatalf("version=%+v err=%v", v, err)
	}
	if got, want := v.Artifacts[0].SourceURL, "https://cdn.axlmc.org/dist/1.7.0/fetch.exe"; got != want {
		t.Fatalf("stored SourceURL = %q, want %q", got, want)
	}
	recorded := assets.recorded()
	if len(recorded) != 1 || len(recorded[0].Body.Artifacts) != 1 {
		t.Fatalf("stage requests = %+v", recorded)
	}
	if got, want := recorded[0].Body.Artifacts[0].URL, "http://mirror.internal:18099/dist/1.7.0/fetch.exe"; got != want {
		t.Fatalf("staged download URL = %q, want %q", got, want)
	}
}

func TestRunPrunedAssetsRegistersManifestFallback(t *testing.T) {
	sigContent := "untrusted comment: sig\nRWQ==\n"
	sigSum := sha256.Sum256([]byte(sigContent))
	mainSum := strings.Repeat("9", 64)
	mainSize := int64(4096)
	payload := map[string]any{
		"versions": []any{
			map[string]any{
				"version": "1.8.0", "channel": "release", "status": "published",
				"release_tag": "v1.8.0", "release_id": "123456",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "setup-1.8.0.exe", "size": mainSize, "sha256": mainSum,
						"is_public": true, "signature_filename": "setup-1.8.0.exe.sig",
					},
					map[string]any{
						"platform": "", "architecture": "", "kind": "signature",
						"filename": "setup-1.8.0.exe.sig", "size": len(sigContent),
						"sha256": hex.EncodeToString(sigSum[:]), "is_public": false,
					},
				},
			},
			map[string]any{
				"version": "1.7.0", "channel": "release", "status": "revoked",
				"release_tag": "v1.7.0", "release_id": "120000",
				"revoked_at": "2026-06-01T00:00:00Z", "revoke_reason": "broken",
				"artifacts": []any{
					map[string]any{
						"platform": "windows", "architecture": "x86_64", "kind": "installer",
						"filename": "setup-1.7.0.exe", "size": 10, "sha256": strings.Repeat("8", 64),
						"is_public": true,
					},
				},
			},
		},
	}
	legacy := newFakeLegacy(t, http.StatusOK, mustJSON(t, payload))
	assets := newFakeAssets(t, "token")
	st := store.NewMemoryStore()
	opts := Options{
		LegacyOrigin:         legacy.server.URL,
		LegacyDistBase:       "https://dist.axlmc.org/dist",
		AssetsInternalURL:    assets.server.URL,
		InternalServiceToken: "token",
		PrunedAssets:         true,
	}
	summary, err := Run(context.Background(), opts, Deps{Store: st})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if summary.Imported != 2 || summary.Failed != 0 || len(assets.recorded()) != 0 {
		t.Fatalf("summary=%+v stageCalls=%d", summary, len(assets.recorded()))
	}
	regs := assets.registered()
	if len(regs) != 2 {
		t.Fatalf("register calls = %+v", regs)
	}
	byVersion := map[string]recordedRegister{}
	for _, reg := range regs {
		byVersion[reg.Version] = reg
	}
	reg := byVersion["1.8.0"]
	if reg.Auth != "Bearer token" || reg.Body.ReleaseTag != "v1.8.0" || reg.Body.ReleaseID == nil ||
		*reg.Body.ReleaseID != 123456 || reg.Body.Revoked || len(reg.Body.Artifacts) != 2 {
		t.Fatalf("1.8.0 register = %+v", reg)
	}
	parent := reg.Body.Artifacts[0]
	sig := reg.Body.Artifacts[1]
	if parent.Filename != "setup-1.8.0.exe" || parent.SizeBytes != mainSize || parent.SHA256 != mainSum || parent.SignatureOf != "" {
		t.Fatalf("parent artifact = %+v", parent)
	}
	if sig.Filename != "setup-1.8.0.exe.sig" || sig.SignatureOf != "setup-1.8.0.exe" ||
		sig.SizeBytes != int64(len(sigContent)) || sig.SHA256 != hex.EncodeToString(sigSum[:]) {
		t.Fatalf("signature artifact = %+v", sig)
	}
	revokedReg := byVersion["1.7.0"]
	if !revokedReg.Body.Revoked || len(revokedReg.Body.Artifacts) != 1 {
		t.Fatalf("revoked register = %+v", revokedReg)
	}
	v, err := st.GetVersion(context.Background(), "1.8.0")
	if err != nil || len(v.Artifacts) != 1 || v.Artifacts[0].Ready || v.Artifacts[0].Signature != nil ||
		v.Artifacts[0].SignatureFilename == nil || *v.Artifacts[0].SignatureFilename != "setup-1.8.0.exe.sig" ||
		v.Artifacts[0].SourceURL != "https://dist.axlmc.org/dist/1.8.0/setup-1.8.0.exe" {
		t.Fatalf("stored artifact = %+v err=%v", v, err)
	}

	// Re-running for existing versions registers the same manifests again
	// (idempotent backfill) and reports exists.
	summary2, err := Run(context.Background(), opts, Deps{Store: st})
	if err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if summary2.Skipped != 2 || summary2.Failed != 0 || len(assets.registered()) != 4 {
		t.Fatalf("rerun summary=%+v registers=%d", summary2, len(assets.registered()))
	}
	for _, r := range summary2.Versions {
		if r.Action != ResultExists {
			t.Fatalf("rerun action = %+v", r)
		}
	}
}
