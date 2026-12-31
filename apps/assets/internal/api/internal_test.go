// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/blob"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/store"
)

func TestInternalAuth(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	endpoints := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/internal/releases/1.0.0/stage"},
		{http.MethodPost, "/internal/releases/1.0.0/revoke"},
		{http.MethodPost, "/internal/releases/1.0.0/restore"},
		{http.MethodDelete, "/internal/releases/1.0.0"},
		{http.MethodGet, "/internal/releases/1.0.0"},
		{http.MethodPost, "/internal/prune"},
	}
	for _, ep := range endpoints {
		t.Run(ep.method+" "+ep.path, func(t *testing.T) {
			rec := e.requestRaw(ep.method, ep.path, nil, []byte(`{}`))
			assertErrorCode(t, rec, http.StatusUnauthorized, "unauthorized")

			rec = e.requestRaw(ep.method, ep.path, map[string]string{"Authorization": "Bearer wrong"}, []byte(`{}`))
			assertErrorCode(t, rec, http.StatusUnauthorized, "unauthorized")

			rec = e.requestRaw(ep.method, ep.path, map[string]string{"X-Service-Token": "wrong"}, []byte(`{}`))
			assertErrorCode(t, rec, http.StatusUnauthorized, "unauthorized")
		})
	}

	// Both accepted header forms pass authentication.
	rec := e.requestRaw(http.MethodPost, "/internal/prune",
		map[string]string{"Authorization": "Bearer " + testServiceToken}, []byte(`{"keep_versions":["1.0.0"]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("bearer prune status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = e.requestRaw(http.MethodGet, "/internal/releases/9.9.9",
		map[string]string{"X-Service-Token": testServiceToken}, nil)
	assertErrorCode(t, rec, http.StatusNotFound, "not_found")

	// Unconfigured token yields 503 service_auth_unconfigured.
	unconfigured := newTestEnv(t, testOptions{UnconfiguredToken: true})
	rec = unconfigured.requestRaw(http.MethodPost, "/internal/prune",
		map[string]string{"Authorization": "Bearer anything"}, []byte(`{"keep_versions":["1.0.0"]}`))
	assertErrorCode(t, rec, http.StatusServiceUnavailable, "service_auth_unconfigured")
	rec = unconfigured.stage("1.0.0", map[string]any{})
	assertErrorCode(t, rec, http.StatusServiceUnavailable, "service_auth_unconfigured")

	// The Cloudflare-only gate applies to /dist only; internal routes stay
	// reachable from non-Cloudflare service callers.
	gated := newTestEnv(t, testOptions{CloudflareOnly: true})
	rec = gated.requestRaw(http.MethodPost, "/internal/prune",
		map[string]string{"Authorization": "Bearer " + testServiceToken}, []byte(`{"keep_versions":["1.0.0"]}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("gated prune status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPrune(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	fake := newFakeArtifacts(t)
	contents := map[string][]byte{
		"a.bin":     []byte("aaaaa"),
		"b.bin":     []byte("bbbb"),
		"keep1.bin": []byte("kkkkkk"),
		"keep2.bin": []byte("kkk"),
		"old3.bin":  []byte("zzzzzzz"),
		"rev4.bin":  []byte("rrrr"),
	}
	for name, data := range contents {
		fake.set("/files/"+name, data)
	}
	stageVersion := func(version string, names ...string) {
		t.Helper()
		artifacts := make([]map[string]any, 0, len(names))
		for _, name := range names {
			artifacts = append(artifacts, map[string]any{
				"filename": name,
				"url":      fake.url("/files/" + name),
			})
		}
		rec := e.stage(version, map[string]any{
			"channels":  []string{"release"},
			"artifacts": artifacts,
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("stage %s status = %d body=%s", version, rec.Code, rec.Body.String())
		}
	}
	stageVersion("1.0.0", "a.bin", "b.bin")
	stageVersion("2.0.0", "keep1.bin", "keep2.bin")
	stageVersion("3.0.0", "old3.bin")
	stageVersion("4.0.0", "rev4.bin")
	if rec := e.revoke("4.0.0", map[string]any{"reason": "keep revoked"}); rec.Code != http.StatusOK {
		t.Fatalf("revoke status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Unknown files, directories and staging files must survive pruning.
	unknownPaths := []string{
		e.filePath("1.0.0", "unknown.txt"),
		e.filePath("2.0.0", "subdir"),
		e.filepathRoot("notes.txt"),
		e.filepathRoot(blob.StagingDirName),
	}
	if err := os.WriteFile(unknownPaths[0], []byte("stay"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(unknownPaths[1], 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unknownPaths[1], "nested.txt"), []byte("stay-nested"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unknownPaths[2], []byte("stay-root"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unknownPaths[3], "in-flight.part"), []byte("stay-staging"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Empty or invalid keep_versions must be rejected without pruning.
	for name, body := range map[string]any{
		"empty":   map[string]any{"keep_versions": []string{}},
		"missing": map[string]any{},
		"invalid": map[string]any{"keep_versions": []string{"..bad"}},
	} {
		rec := e.internal(http.MethodPost, "/internal/prune", body)
		assertErrorCode(t, rec, http.StatusBadRequest, "invalid_request")
		if _, err := os.Stat(e.filePath("1.0.0", "a.bin")); err != nil {
			t.Fatalf("%s prune removed files: %v", name, err)
		}
	}
	for _, name := range []string{"a.bin", "b.bin", "old3.bin", "rev4.bin"} {
		if _, err := os.Stat(e.filePath(versionFor(name), name)); err != nil {
			t.Fatalf("rejected prune removed %s: %v", name, err)
		}
	}

	rec := e.internal(http.MethodPost, "/internal/prune", map[string]any{"keep_versions": []string{"2.0.0"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("prune status = %d body=%s", rec.Code, rec.Body.String())
	}
	var result blob.PruneResult
	decodeJSON(t, rec, &result)
	if len(result.KeptVersions) != 1 || result.KeptVersions[0] != "2.0.0" {
		t.Fatalf("kept_versions = %v", result.KeptVersions)
	}
	if len(result.Pruned) != 2 {
		t.Fatalf("pruned = %+v", result.Pruned)
	}
	if result.Pruned[0].Version != "1.0.0" || result.Pruned[0].Files != 2 || result.Pruned[0].Bytes != int64(len(contents["a.bin"])+len(contents["b.bin"])) {
		t.Fatalf("pruned[0] = %+v", result.Pruned[0])
	}
	if result.Pruned[1].Version != "3.0.0" || result.Pruned[1].Files != 1 || result.Pruned[1].Bytes != int64(len(contents["old3.bin"])) {
		t.Fatalf("pruned[1] = %+v", result.Pruned[1])
	}

	for _, gone := range []struct{ version, name string }{
		{"1.0.0", "a.bin"}, {"1.0.0", "b.bin"}, {"3.0.0", "old3.bin"},
	} {
		if _, err := os.Stat(e.filePath(gone.version, gone.name)); !os.IsNotExist(err) {
			t.Fatalf("%s/%s should be removed, err=%v", gone.version, gone.name, err)
		}
	}
	// Kept and revoked versions remain on disk.
	for _, kept := range []struct{ version, name string }{
		{"2.0.0", "keep1.bin"}, {"2.0.0", "keep2.bin"}, {"4.0.0", "rev4.bin"},
	} {
		if _, err := os.Stat(e.filePath(kept.version, kept.name)); err != nil {
			t.Fatalf("%s/%s should remain: %v", kept.version, kept.name, err)
		}
	}
	// Unknown files, directories and staging files stay untouched.
	if got, err := os.ReadFile(unknownPaths[0]); err != nil || string(got) != "stay" {
		t.Fatalf("unknown file touched: %q err=%v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(unknownPaths[1], "nested.txt")); err != nil || string(got) != "stay-nested" {
		t.Fatalf("unknown dir touched: %q err=%v", got, err)
	}
	if got, err := os.ReadFile(unknownPaths[2]); err != nil || string(got) != "stay-root" {
		t.Fatalf("root unknown file touched: %q err=%v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(unknownPaths[3], "in-flight.part")); err != nil || string(got) != "stay-staging" {
		t.Fatalf("staging file touched: %q err=%v", got, err)
	}

	// Pruned rows keep metadata with state=pruned.
	prunedManifest := readManifest(t, e, "1.0.0")
	if len(prunedManifest.Blobs) != 2 {
		t.Fatalf("pruned manifest rows = %+v", prunedManifest.Blobs)
	}
	for _, row := range prunedManifest.Blobs {
		if row.State != store.StatePruned {
			t.Fatalf("row state = %q, want pruned", row.State)
		}
		if row.SHA256 != sha256Hex(contents[row.Filename]) || row.SizeBytes != int64(len(contents[row.Filename])) {
			t.Fatalf("pruned row lost metadata: %+v", row)
		}
		if len(row.Channels) != 1 || row.Channels[0] != "release" || row.ReleaseTag != nil {
			t.Fatalf("pruned row metadata changed: %+v", row)
		}
	}
	keptManifest := readManifest(t, e, "2.0.0")
	for _, row := range keptManifest.Blobs {
		if row.State != store.StateStored {
			t.Fatalf("kept row state = %q", row.State)
		}
	}
	revokedManifest := readManifest(t, e, "4.0.0")
	if len(revokedManifest.Blobs) != 1 || !revokedManifest.Blobs[0].Revoked || revokedManifest.Blobs[0].State != store.StateStored {
		t.Fatalf("revoked row changed: %+v", revokedManifest.Blobs)
	}

	// Pruned files without release metadata return 404.
	rec = e.getDist("1.0.0", "a.bin", nil)
	assertErrorCode(t, rec, http.StatusNotFound, "not_found")

	// Second prune is a no-op and returns an empty JSON array.
	rec = e.internal(http.MethodPost, "/internal/prune", map[string]any{"keep_versions": []string{"2.0.0"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("second prune status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"pruned":[]`) {
		t.Fatalf("expected empty pruned array, body=%s", rec.Body.String())
	}
	if _, err := os.Stat(e.filePath("4.0.0", "rev4.bin")); err != nil {
		t.Fatalf("revoked file removed by second prune: %v", err)
	}
}

func (e *testEnv) filepathRoot(name string) string {
	return filepath.Join(e.root, name)
}

func versionFor(name string) string {
	switch name {
	case "a.bin", "b.bin":
		return "1.0.0"
	case "old3.bin":
		return "3.0.0"
	default:
		return "4.0.0"
	}
}

func TestRevokeRestoreAndCompatFlag(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	fake := newFakeArtifacts(t)
	fake.set("/file", []byte("revocable-content"))
	fake.set("/sig", []byte("sig"))
	rec := e.stage("1.0.0", map[string]any{
		"release_tag": "v1.0.0",
		"release_id":  11,
		"channels":    []string{"release"},
		"artifacts": []map[string]any{
			{
				"filename":  "file.bin",
				"url":       fake.url("/file"),
				"signature": map[string]any{"filename": "file.bin.sig", "url": fake.url("/sig")},
			},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("stage status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := e.getDist("1.0.0", "file.bin", nil); rec.Code != http.StatusOK {
		t.Fatalf("pre-revoke dist status = %d", rec.Code)
	}

	rec = e.revoke("1.0.0", map[string]any{"reason": "security advisory"})
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke status = %d body=%s", rec.Code, rec.Body.String())
	}
	var revokeResp struct {
		Version string `json:"version"`
		Revoked int64  `json:"revoked"`
	}
	decodeJSON(t, rec, &revokeResp)
	if revokeResp.Version != "1.0.0" || revokeResp.Revoked != 2 {
		t.Fatalf("revoke response = %+v", revokeResp)
	}
	for _, row := range readManifest(t, e, "1.0.0").Blobs {
		if !row.Revoked || row.RevokedAt == nil || !row.RevokedAt.Equal(fixedNow) {
			t.Fatalf("revoked row = %+v", row)
		}
	}
	for _, name := range []string{"file.bin", "file.bin.sig"} {
		if _, err := os.Stat(e.filePath("1.0.0", name)); err != nil {
			t.Fatalf("revoke should keep file %s: %v", name, err)
		}
		rec = e.getDist("1.0.0", name, nil)
		assertErrorCode(t, rec, http.StatusNotFound, "not_found")
	}
	head := e.headDist("1.0.0", "file.bin", nil)
	if head.Code != http.StatusNotFound || head.Body.Len() != 0 {
		t.Fatalf("revoked HEAD status=%d bodylen=%d", head.Code, head.Body.Len())
	}

	// Repeated revoke is idempotent.
	rec = e.revoke("1.0.0", nil)
	var revokeResp2 struct {
		Version string `json:"version"`
		Revoked int64  `json:"revoked"`
	}
	decodeJSON(t, rec, &revokeResp2)
	if rec.Code != http.StatusOK || revokeResp2.Revoked != 2 {
		t.Fatalf("second revoke = %d %+v", rec.Code, revokeResp2)
	}

	rec = e.restore("1.0.0")
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status = %d body=%s", rec.Code, rec.Body.String())
	}
	var restoreResp struct {
		Version  string `json:"version"`
		Restored int64  `json:"restored"`
	}
	decodeJSON(t, rec, &restoreResp)
	if restoreResp.Version != "1.0.0" || restoreResp.Restored != 2 {
		t.Fatalf("restore response = %+v", restoreResp)
	}
	for _, row := range readManifest(t, e, "1.0.0").Blobs {
		if row.Revoked || row.RevokedAt != nil {
			t.Fatalf("restored row = %+v", row)
		}
	}
	if rec := e.getDist("1.0.0", "file.bin", nil); rec.Code != http.StatusOK {
		t.Fatalf("post-restore dist status = %d", rec.Code)
	}
	if rec := e.restore("1.0.0"); rec.Code != http.StatusOK {
		t.Fatalf("second restore status = %d", rec.Code)
	}
	if rec := e.revoke("9.9.9", nil); rec.Code != http.StatusOK {
		t.Fatalf("revoke unknown version status = %d", rec.Code)
	}
	if rec := e.restore("9.9.9"); rec.Code != http.StatusOK {
		t.Fatalf("restore unknown version status = %d", rec.Code)
	}

	// Revoked versions are still served when the legacy compatibility flag is
	// enabled, but missing files on a revoked version never fall back to
	// GitHub.
	compat := newTestEnv(t, testOptions{AllowRevokedDownloads: true})
	cfake := newFakeArtifacts(t)
	cfake.set("/f", []byte("compat-content"))
	if rec := compat.stage("1.0.0", map[string]any{
		"release_tag": "v1.0.0",
		"release_id":  12,
		"artifacts":   []map[string]any{{"filename": "file.bin", "url": cfake.url("/f")}},
	}); rec.Code != http.StatusOK {
		t.Fatalf("compat stage status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := compat.revoke("1.0.0", nil); rec.Code != http.StatusOK {
		t.Fatalf("compat revoke status = %d", rec.Code)
	}
	got := compat.getDist("1.0.0", "file.bin", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("compat dist status = %d body=%s", got.Code, got.Body.String())
	}
	if got.Body.String() != "compat-content" {
		t.Fatalf("compat body = %q", got.Body.String())
	}
	head = compat.headDist("1.0.0", "file.bin", nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") == "" {
		t.Fatalf("compat HEAD status=%d bodylen=%d headers=%v", head.Code, head.Body.Len(), head.Header())
	}
	if err := os.Remove(compat.filePath("1.0.0", "file.bin")); err != nil {
		t.Fatal(err)
	}
	rec = compat.getDist("1.0.0", "file.bin", nil)
	assertErrorCode(t, rec, http.StatusNotFound, "not_found")
}

func TestDeleteVersion(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	fake := newFakeArtifacts(t)
	fake.set("/a", []byte("aaa"))
	fake.set("/b", []byte("bbbb"))
	fake.set("/sig", []byte("sig"))
	rec := e.stage("1.0.0", map[string]any{
		"artifacts": []map[string]any{
			{
				"filename":  "a.bin",
				"url":       fake.url("/a"),
				"signature": map[string]any{"filename": "a.bin.sig", "url": fake.url("/sig")},
			},
			{"filename": "b.bin", "url": fake.url("/b")},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("stage status = %d body=%s", rec.Code, rec.Body.String())
	}
	unknown := e.filePath("1.0.0", "unknown.txt")
	if err := os.WriteFile(unknown, []byte("keep-me"), 0o644); err != nil {
		t.Fatal(err)
	}
	stagingFile := filepath.Join(e.root, blob.StagingDirName, "other-op.part")
	if err := os.WriteFile(stagingFile, []byte("staging"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec = e.deleteVersion("1.0.0")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	var delResp struct {
		Version string `json:"version"`
		Deleted int64  `json:"deleted"`
	}
	decodeJSON(t, rec, &delResp)
	if delResp.Version != "1.0.0" || delResp.Deleted != 3 {
		t.Fatalf("delete response = %+v", delResp)
	}
	for _, name := range []string{"a.bin", "a.bin.sig", "b.bin"} {
		if _, err := os.Stat(e.filePath("1.0.0", name)); !os.IsNotExist(err) {
			t.Fatalf("%s should be removed, err=%v", name, err)
		}
	}
	if got, err := os.ReadFile(unknown); err != nil || string(got) != "keep-me" {
		t.Fatalf("unknown file touched: %q err=%v", got, err)
	}
	if got, err := os.ReadFile(stagingFile); err != nil || string(got) != "staging" {
		t.Fatalf("staging file touched: %q err=%v", got, err)
	}
	if rec := e.manifest("1.0.0"); rec.Code != http.StatusNotFound {
		t.Fatalf("manifest should be gone: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.getDist("1.0.0", "a.bin", nil)
	assertErrorCode(t, rec, http.StatusNotFound, "not_found")

	rec = e.deleteVersion("1.0.0")
	if rec.Code != http.StatusOK {
		t.Fatalf("second delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	decodeJSON(t, rec, &delResp)
	if delResp.Deleted != 0 {
		t.Fatalf("second delete deleted = %d", delResp.Deleted)
	}
	if rec := e.deleteVersion("2.0.0"); rec.Code != http.StatusOK {
		t.Fatalf("delete unknown version status = %d", rec.Code)
	}
	rec = e.deleteVersion("..bad")
	assertErrorCode(t, rec, http.StatusBadRequest, "invalid_request")
	if rec := e.revoke("..bad", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("revoke invalid version status = %d", rec.Code)
	}
	if rec := e.restore("..bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("restore invalid version status = %d", rec.Code)
	}

	// JSON shape sanity for revoke error body.
	var raw map[string]any
	rec = e.deleteVersion("..bad")
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("invalid error json: %v", err)
	}
}
