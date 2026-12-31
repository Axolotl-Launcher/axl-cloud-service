// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/blob"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/store"
)

type manifestBody struct {
	Version string       `json:"version"`
	Blobs   []store.Blob `json:"blobs"`
}

func readManifest(t *testing.T, e *testEnv, version string) manifestBody {
	t.Helper()
	rec := e.manifest(version)
	if rec.Code != http.StatusOK {
		t.Fatalf("manifest %s status = %d body=%s", version, rec.Code, rec.Body.String())
	}
	var body manifestBody
	decodeJSON(t, rec, &body)
	return body
}

func TestStageHappyPathAndSignature(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	fake := newFakeArtifacts(t)
	mainContent := []byte("main-binary-content-v1")
	toolContent := []byte("tool-archive")
	sigContent := []byte("sig-via-url")
	extraContent := []byte("extra-data")
	fake.set("/artifacts/main", mainContent)
	fake.set("/artifacts/tool", toolContent)
	fake.set("/artifacts/tool.sig", sigContent)
	fake.set("/artifacts/extra", extraContent)

	const (
		mainName  = "Axolotl_1.9.4_x64-setup.exe"
		mainSig   = "Axolotl_1.9.4_x64-setup.exe.sig"
		toolName  = "tool.tar.gz"
		toolSig   = "tool.tar.gz.sig"
		extraName = "extra.bin"
	)
	req := map[string]any{
		"release_tag": "v1.9.4",
		"release_id":  4242,
		"channels":    []string{"release"},
		"artifacts": []map[string]any{
			{
				"filename": mainName,
				"url":      fake.url("/artifacts/main"),
				"signature": map[string]any{
					"filename": mainSig,
					"content":  "inline-signature-text",
				},
			},
			{
				"filename":   toolName,
				"url":        fake.url("/artifacts/tool"),
				"size_bytes": len(toolContent),
				"sha256":     sha256Hex(toolContent),
				"signature": map[string]any{
					"filename": toolSig,
					"url":      fake.url("/artifacts/tool.sig"),
				},
			},
			{
				"filename":  extraName,
				"url":       fake.url("/artifacts/extra"),
				"signature": map[string]any{"filename": "extra.bin.sig"},
			},
		},
	}
	rec := e.stage("1.9.4", req)
	if rec.Code != http.StatusOK {
		t.Fatalf("stage status = %d body=%s", rec.Code, rec.Body.String())
	}
	var result blob.StageResult
	decodeJSON(t, rec, &result)
	if result.Version != "1.9.4" {
		t.Fatalf("version = %q", result.Version)
	}
	if len(result.Stored) != 5 {
		t.Fatalf("stored len = %d, want 5: %+v", len(result.Stored), result.Stored)
	}
	byName := map[string]blob.StoredBlob{}
	for _, s := range result.Stored {
		byName[s.Filename] = s
	}
	main := byName[mainName]
	if main.SizeBytes != int64(len(mainContent)) || main.SHA256 != sha256Hex(mainContent) {
		t.Fatalf("main metadata = %+v", main)
	}
	if main.RelativePath != "1.9.4/"+mainName || main.ContentType == "" || main.IsSignature || main.SignatureOf != nil {
		t.Fatalf("main fields = %+v", main)
	}
	sig := byName[mainSig]
	if sig.IsSignature != true || sig.SignatureOf == nil || *sig.SignatureOf != mainName {
		t.Fatalf("inline signature fields = %+v", sig)
	}
	if sig.SizeBytes != int64(len("inline-signature-text")) || sig.SHA256 != sha256Hex([]byte("inline-signature-text")) || sig.ContentType != "application/octet-stream" {
		t.Fatalf("inline signature metadata = %+v", sig)
	}
	tool := byName[toolName]
	if tool.ContentType != "application/gzip" || tool.SHA256 != sha256Hex(toolContent) || tool.SizeBytes != int64(len(toolContent)) {
		t.Fatalf("tool metadata = %+v", tool)
	}
	urlSig := byName[toolSig]
	if !urlSig.IsSignature || urlSig.SignatureOf == nil || *urlSig.SignatureOf != toolName {
		t.Fatalf("url signature fields = %+v", urlSig)
	}
	if urlSig.SHA256 != sha256Hex(sigContent) || urlSig.SizeBytes != int64(len(sigContent)) || urlSig.ContentType != "application/octet-stream" {
		t.Fatalf("url signature metadata = %+v", urlSig)
	}
	if _, ok := byName["extra.bin.sig"]; ok {
		t.Fatalf("skipped signature should not be stored")
	}
	if extra, ok := byName[extraName]; !ok || extra.SizeBytes != int64(len(extraContent)) || extra.IsSignature {
		t.Fatalf("extra metadata = %+v", extra)
	}

	// Verify files on disk.
	diskChecks := map[string][]byte{
		mainName:  mainContent,
		mainSig:   []byte("inline-signature-text"),
		toolName:  toolContent,
		toolSig:   sigContent,
		extraName: extraContent,
	}
	for name, want := range diskChecks {
		got, err := os.ReadFile(e.filePath("1.9.4", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if string(got) != string(want) {
			t.Fatalf("file %s content = %q, want %q", name, got, want)
		}
	}
	if _, err := os.Stat(e.filePath("1.9.4", "extra.bin.sig")); !os.IsNotExist(err) {
		t.Fatalf("skipped signature file exists, err=%v", err)
	}
	if left := e.stagingEntries(); len(left) != 0 {
		t.Fatalf("staging dir not empty: %v", left)
	}

	// Manifest contents.
	manifest := readManifest(t, e, "1.9.4")
	if manifest.Version != "1.9.4" || len(manifest.Blobs) != 5 {
		t.Fatalf("manifest = %+v", manifest)
	}
	for _, row := range manifest.Blobs {
		if row.State != store.StateStored || row.Revoked || row.RevokedAt != nil {
			t.Fatalf("row state wrong: %+v", row)
		}
		if len(row.Channels) != 1 || row.Channels[0] != "release" {
			t.Fatalf("row channels = %v", row.Channels)
		}
		if row.ReleaseTag == nil || *row.ReleaseTag != "v1.9.4" || row.ReleaseID == nil || *row.ReleaseID != 4242 {
			t.Fatalf("row release metadata = %+v", row)
		}
		if !row.CreatedAt.Equal(fixedNow) || !row.UpdatedAt.Equal(fixedNow) {
			t.Fatalf("row timestamps = %v / %v", row.CreatedAt, row.UpdatedAt)
		}
	}
	if manifest.Blobs[0].Filename != mainName {
		t.Fatalf("manifest not sorted by filename: %v", manifest.Blobs[0].Filename)
	}

	// Re-stage identical content with a known sha256: must reuse the stored
	// file without downloading again, union channels and preserve metadata.
	hits := fake.hitCount("/artifacts/main")
	rec = e.stage("1.9.4", map[string]any{
		"channels": []string{"beta"},
		"artifacts": []map[string]any{
			{
				"filename": mainName,
				"url":      fake.url("/artifacts/main"),
				"sha256":   sha256Hex(mainContent),
			},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("restage status = %d body=%s", rec.Code, rec.Body.String())
	}
	if fake.hitCount("/artifacts/main") != hits {
		t.Fatalf("re-stage downloaded again: hits=%d want=%d", fake.hitCount("/artifacts/main"), hits)
	}
	var restaged blob.StageResult
	decodeJSON(t, rec, &restaged)
	if len(restaged.Stored) != 1 || restaged.Stored[0].SHA256 != sha256Hex(mainContent) {
		t.Fatalf("restaged = %+v", restaged)
	}
	manifest = readManifest(t, e, "1.9.4")
	rowByName := map[string]store.Blob{}
	for _, row := range manifest.Blobs {
		rowByName[row.Filename] = row
	}
	mainRow := rowByName[mainName]
	if len(mainRow.Channels) != 2 || mainRow.Channels[0] != "release" || mainRow.Channels[1] != "beta" {
		t.Fatalf("channels after union = %v", mainRow.Channels)
	}
	if mainRow.ReleaseTag == nil || *mainRow.ReleaseTag != "v1.9.4" || mainRow.ReleaseID == nil || *mainRow.ReleaseID != 4242 {
		t.Fatalf("release metadata not preserved: %+v", mainRow)
	}
	if sigRow := rowByName[mainSig]; len(sigRow.Channels) != 1 || sigRow.Channels[0] != "release" {
		t.Fatalf("untouched signature channels = %v", sigRow.Channels)
	}

	// Re-stage with sha256 omitted: existing stored file is still reused.
	rec = e.stage("1.9.4", map[string]any{
		"channels": []string{"canary"},
		"artifacts": []map[string]any{
			{"filename": mainName, "url": fake.url("/artifacts/main")},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("restage without sha status = %d body=%s", rec.Code, rec.Body.String())
	}
	if fake.hitCount("/artifacts/main") != hits {
		t.Fatalf("restage without sha downloaded again")
	}
	mainRow = readManifest(t, e, "1.9.4").Blobs[0]
	if len(mainRow.Channels) != 3 || mainRow.Channels[2] != "canary" {
		t.Fatalf("channels after second union = %v", mainRow.Channels)
	}

	// Update release metadata while reusing the file.
	rec = e.stage("1.9.4", map[string]any{
		"release_tag": "v1.9.5",
		"release_id":  5000,
		"channels":    []string{"stable"},
		"artifacts": []map[string]any{
			{"filename": mainName, "url": fake.url("/artifacts/main"), "sha256": sha256Hex(mainContent)},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("restage metadata status = %d body=%s", rec.Code, rec.Body.String())
	}
	mainRow = readManifest(t, e, "1.9.4").Blobs[0]
	if mainRow.ReleaseTag == nil || *mainRow.ReleaseTag != "v1.9.5" || mainRow.ReleaseID == nil || *mainRow.ReleaseID != 5000 {
		t.Fatalf("updated release metadata = %+v", mainRow)
	}
	if len(mainRow.Channels) != 4 {
		t.Fatalf("channels after third union = %v", mainRow.Channels)
	}
}

func TestStageReuseAndIdenticalDestination(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	fake := newFakeArtifacts(t)
	fake.set("/a", []byte("content-a"))

	rec := e.stage("1.0.0", map[string]any{
		"artifacts": []map[string]any{{"filename": "a.bin", "url": fake.url("/a")}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("stage status = %d body=%s", rec.Code, rec.Body.String())
	}
	if fake.hitCount("/a") != 1 {
		t.Fatalf("hits = %d", fake.hitCount("/a"))
	}
	rec = e.stage("1.0.0", map[string]any{
		"artifacts": []map[string]any{{"filename": "a.bin", "url": fake.url("/a")}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("restage status = %d body=%s", rec.Code, rec.Body.String())
	}
	if fake.hitCount("/a") != 1 {
		t.Fatalf("expected reuse without download, hits = %d", fake.hitCount("/a"))
	}

	// Unknown pre-existing destination file with identical content is kept
	// and registered.
	fake.set("/dup", []byte("pre-existing-identical"))
	if err := os.MkdirAll(filepath.Join(e.root, "2.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.filePath("2.0.0", "dup.bin"), []byte("pre-existing-identical"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = e.stage("2.0.0", map[string]any{
		"artifacts": []map[string]any{{"filename": "dup.bin", "url": fake.url("/dup")}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("stage identical destination status = %d body=%s", rec.Code, rec.Body.String())
	}
	got, err := os.ReadFile(e.filePath("2.0.0", "dup.bin"))
	if err != nil || string(got) != "pre-existing-identical" {
		t.Fatalf("destination content = %q err=%v", got, err)
	}
	manifest := readManifest(t, e, "2.0.0")
	if len(manifest.Blobs) != 1 || manifest.Blobs[0].SHA256 != sha256Hex([]byte("pre-existing-identical")) {
		t.Fatalf("manifest = %+v", manifest)
	}
	if left := e.stagingEntries(); len(left) != 0 {
		t.Fatalf("staging dir not empty: %v", left)
	}
}

func TestStageConflictRollback(t *testing.T) {
	t.Run("manifest sha conflict aborts before downloads", func(t *testing.T) {
		e := newTestEnv(t, testOptions{})
		fake := newFakeArtifacts(t)
		fake.set("/old", []byte("old-content"))
		fake.set("/new", []byte("new-content"))
		rec := e.stage("1.0.0", map[string]any{
			"artifacts": []map[string]any{{"filename": "existing.bin", "url": fake.url("/old")}},
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("initial stage status = %d body=%s", rec.Code, rec.Body.String())
		}
		oldSHA := sha256Hex([]byte("old-content"))
		rec = e.stage("1.0.0", map[string]any{
			"artifacts": []map[string]any{
				{"filename": "new.bin", "url": fake.url("/new")},
				{"filename": "existing.bin", "url": fake.url("/old"), "sha256": sha256Hex([]byte("new-content"))},
			},
		})
		assertErrorCode(t, rec, http.StatusConflict, "conflict")
		if fake.hitCount("/new") != 0 {
			t.Fatalf("conflicting stage should abort before downloading, hits=%d", fake.hitCount("/new"))
		}
		if _, err := os.Stat(e.filePath("1.0.0", "new.bin")); !os.IsNotExist(err) {
			t.Fatalf("new.bin should not exist")
		}
		manifest := readManifest(t, e, "1.0.0")
		if len(manifest.Blobs) != 1 || manifest.Blobs[0].Filename != "existing.bin" || manifest.Blobs[0].SHA256 != oldSHA {
			t.Fatalf("manifest changed on conflict: %+v", manifest)
		}
		got, err := os.ReadFile(e.filePath("1.0.0", "existing.bin"))
		if err != nil || string(got) != "old-content" {
			t.Fatalf("existing file changed: %q err=%v", got, err)
		}
		if left := e.stagingEntries(); len(left) != 0 {
			t.Fatalf("staging dir not empty: %v", left)
		}

		// Same sha but contradicting size metadata conflicts with the
		// existing manifest row.
		rec = e.stage("1.0.0", map[string]any{
			"artifacts": []map[string]any{
				{"filename": "existing.bin", "url": fake.url("/old"), "sha256": oldSHA, "size_bytes": 999},
			},
		})
		assertErrorCode(t, rec, http.StatusConflict, "conflict")
	})

	t.Run("unknown differing destination rolls back created files", func(t *testing.T) {
		e := newTestEnv(t, testOptions{})
		fake := newFakeArtifacts(t)
		fake.set("/a", []byte("aaa-content"))
		fake.set("/b", []byte("downloaded-b-content"))
		if err := os.MkdirAll(filepath.Join(e.root, "2.0.0"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(e.filePath("2.0.0", "b.bin"), []byte("pre-existing-different"), 0o644); err != nil {
			t.Fatal(err)
		}
		rec := e.stage("2.0.0", map[string]any{
			"artifacts": []map[string]any{
				{"filename": "a.bin", "url": fake.url("/a")},
				{"filename": "b.bin", "url": fake.url("/b")},
			},
		})
		assertErrorCode(t, rec, http.StatusConflict, "conflict")
		if _, err := os.Stat(e.filePath("2.0.0", "a.bin")); !os.IsNotExist(err) {
			t.Fatalf("a.bin should have been rolled back")
		}
		got, err := os.ReadFile(e.filePath("2.0.0", "b.bin"))
		if err != nil || string(got) != "pre-existing-different" {
			t.Fatalf("pre-existing file was modified: %q err=%v", got, err)
		}
		if rec := e.manifest("2.0.0"); rec.Code != http.StatusNotFound {
			t.Fatalf("manifest should not exist after rollback: %d %s", rec.Code, rec.Body.String())
		}
		if left := e.stagingEntries(); len(left) != 0 {
			t.Fatalf("staging dir not empty: %v", left)
		}
	})
}

func TestStageMismatchesAndFailuresRollback(t *testing.T) {
	newEnv := func(t *testing.T) (*testEnv, *fakeArtifacts) {
		e := newTestEnv(t, testOptions{MaxArtifactBytes: 16})
		fake := newFakeArtifacts(t)
		fake.set("/good", []byte("good"))
		fake.set("/bad", []byte("bad-content"))
		fake.set("/big", []byte("0123456789abcdefX"))
		return e, fake
	}
	assertClean := func(t *testing.T, e *testEnv, version string) {
		t.Helper()
		entries, err := os.ReadDir(filepath.Join(e.root, version))
		if err == nil && len(entries) != 0 {
			t.Fatalf("version dir %s not clean: %v", version, entries)
		}
		if left := e.stagingEntries(); len(left) != 0 {
			t.Fatalf("staging dir not empty: %v", left)
		}
		if rec := e.manifest(version); rec.Code != http.StatusNotFound {
			t.Fatalf("manifest should be absent: %d %s", rec.Code, rec.Body.String())
		}
	}

	t.Run("checksum mismatch", func(t *testing.T) {
		e, fake := newEnv(t)
		rec := e.stage("1.0.0", map[string]any{
			"artifacts": []map[string]any{
				{"filename": "good.bin", "url": fake.url("/good")},
				{"filename": "bad.bin", "url": fake.url("/bad"), "sha256": sha256Hex([]byte("other"))},
			},
		})
		assertErrorCode(t, rec, http.StatusUnprocessableEntity, "checksum_mismatch")
		assertClean(t, e, "1.0.0")
	})

	t.Run("expected size smaller than actual", func(t *testing.T) {
		e, fake := newEnv(t)
		rec := e.stage("1.0.0", map[string]any{
			"artifacts": []map[string]any{
				{"filename": "good.bin", "url": fake.url("/good")},
				{"filename": "bad.bin", "url": fake.url("/bad"), "size_bytes": 2},
			},
		})
		assertErrorCode(t, rec, http.StatusUnprocessableEntity, "size_mismatch")
		assertClean(t, e, "1.0.0")
	})

	t.Run("expected size larger than actual", func(t *testing.T) {
		e, fake := newEnv(t)
		rec := e.stage("1.0.0", map[string]any{
			"artifacts": []map[string]any{
				{"filename": "good.bin", "url": fake.url("/good")},
				{"filename": "bad.bin", "url": fake.url("/bad"), "size_bytes": 15},
			},
		})
		assertErrorCode(t, rec, http.StatusUnprocessableEntity, "size_mismatch")
		assertClean(t, e, "1.0.0")
	})

	t.Run("download status failure", func(t *testing.T) {
		e, fake := newEnv(t)
		rec := e.stage("1.0.0", map[string]any{
			"artifacts": []map[string]any{
				{"filename": "good.bin", "url": fake.url("/good")},
				{"filename": "missing.bin", "url": fake.url("/does-not-exist")},
			},
		})
		assertErrorCode(t, rec, http.StatusBadGateway, "download_failed")
		assertClean(t, e, "1.0.0")
	})

	t.Run("download connection failure", func(t *testing.T) {
		e, fake := newEnv(t)
		dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		deadURL := dead.URL + "/gone"
		dead.Close()
		rec := e.stage("1.0.0", map[string]any{
			"artifacts": []map[string]any{
				{"filename": "good.bin", "url": fake.url("/good")},
				{"filename": "dead.bin", "url": deadURL},
			},
		})
		assertErrorCode(t, rec, http.StatusBadGateway, "download_failed")
		assertClean(t, e, "1.0.0")
	})

	t.Run("actual size exceeds maximum", func(t *testing.T) {
		e, fake := newEnv(t)
		rec := e.stage("1.0.0", map[string]any{
			"artifacts": []map[string]any{
				{"filename": "good.bin", "url": fake.url("/good")},
				{"filename": "big.bin", "url": fake.url("/big")},
			},
		})
		assertErrorCode(t, rec, http.StatusRequestEntityTooLarge, "too_large")
		assertClean(t, e, "1.0.0")
	})

	t.Run("declared size exceeds maximum", func(t *testing.T) {
		e, fake := newEnv(t)
		rec := e.stage("1.0.0", map[string]any{
			"artifacts": []map[string]any{
				{"filename": "big.bin", "url": fake.url("/big"), "size_bytes": 17},
			},
		})
		assertErrorCode(t, rec, http.StatusRequestEntityTooLarge, "too_large")
		if fake.hitCount("/big") != 0 {
			t.Fatalf("oversized declared artifact should not be downloaded")
		}
		assertClean(t, e, "1.0.0")
	})

	t.Run("inline signature too large", func(t *testing.T) {
		e, fake := newEnv(t)
		rec := e.stage("1.0.0", map[string]any{
			"artifacts": []map[string]any{
				{
					"filename":  "good.bin",
					"url":       fake.url("/good"),
					"signature": map[string]any{"filename": "good.bin.sig", "content": strings.Repeat("s", 17)},
				},
			},
		})
		assertErrorCode(t, rec, http.StatusRequestEntityTooLarge, "too_large")
		assertClean(t, e, "1.0.0")
	})

	t.Run("inline signature checksum mismatch", func(t *testing.T) {
		e, fake := newEnv(t)
		rec := e.stage("1.0.0", map[string]any{
			"artifacts": []map[string]any{
				{
					"filename": "good.bin",
					"url":      fake.url("/good"),
					"signature": map[string]any{
						"filename": "good.bin.sig",
						"content":  "sig",
						"sha256":   sha256Hex([]byte("different")),
					},
				},
			},
		})
		assertErrorCode(t, rec, http.StatusUnprocessableEntity, "checksum_mismatch")
		assertClean(t, e, "1.0.0")
	})

	t.Run("inline signature size mismatch", func(t *testing.T) {
		e, fake := newEnv(t)
		rec := e.stage("1.0.0", map[string]any{
			"artifacts": []map[string]any{
				{
					"filename": "good.bin",
					"url":      fake.url("/good"),
					"signature": map[string]any{
						"filename":   "good.bin.sig",
						"content":    "sig",
						"size_bytes": 2,
					},
				},
			},
		})
		assertErrorCode(t, rec, http.StatusUnprocessableEntity, "size_mismatch")
		assertClean(t, e, "1.0.0")
	})
}

func TestStageStandaloneSignatureAndLegacyAlias(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	fake := newFakeArtifacts(t)
	fake.set("/main", []byte("main"))
	fake.set("/sig", []byte("downloaded-signature"))
	rec := e.stage("1.0.0", map[string]any{
		"artifacts": []map[string]any{
			{"filename": "main.bin", "url": fake.url("/main")},
			{
				"filename":     "standalone.sig",
				"is_signature": true,
				"signature_of": "main.bin",
				"content":      "inline-sig",
			},
			{
				"filename":     "remote.sig",
				"is_signature": true,
				"signature_of": "main.bin",
				"url":          fake.url("/sig"),
			},
			{
				"filename":           "legacy.bin",
				"url":                fake.url("/main"),
				"signature_filename": "legacy.bin.sig",
				"signature":          "legacy-inline-sig",
			},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("stage status = %d body=%s", rec.Code, rec.Body.String())
	}
	var result blob.StageResult
	decodeJSON(t, rec, &result)
	if len(result.Stored) != 5 {
		t.Fatalf("stored len = %d: %+v", len(result.Stored), result.Stored)
	}
	byName := map[string]blob.StoredBlob{}
	for _, s := range result.Stored {
		byName[s.Filename] = s
	}
	if s := byName["standalone.sig"]; !s.IsSignature || s.SignatureOf == nil || *s.SignatureOf != "main.bin" || s.SHA256 != sha256Hex([]byte("inline-sig")) {
		t.Fatalf("standalone sig = %+v", s)
	}
	if s := byName["remote.sig"]; !s.IsSignature || s.SignatureOf == nil || *s.SignatureOf != "main.bin" || s.SHA256 != sha256Hex([]byte("downloaded-signature")) {
		t.Fatalf("remote sig = %+v", s)
	}
	if s := byName["legacy.bin.sig"]; !s.IsSignature || s.SignatureOf == nil || *s.SignatureOf != "legacy.bin" || s.SHA256 != sha256Hex([]byte("legacy-inline-sig")) {
		t.Fatalf("legacy alias sig = %+v", s)
	}
	got, err := os.ReadFile(e.filePath("1.0.0", "standalone.sig"))
	if err != nil || string(got) != "inline-sig" {
		t.Fatalf("standalone sig file = %q err=%v", got, err)
	}
}

func TestStageValidationErrors(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	fake := newFakeArtifacts(t)
	fake.set("/a", []byte("a"))
	valid := map[string]any{"filename": "ok.bin", "url": fake.url("/a")}
	withArtifacts := func(artifacts ...any) map[string]any {
		return map[string]any{"artifacts": artifacts}
	}
	tooMany := make([]any, 0, 101)
	for i := 0; i < 101; i++ {
		tooMany = append(tooMany, map[string]any{
			"filename": fmt.Sprintf("file%d.bin", i),
			"url":      fake.url("/a"),
		})
	}

	cases := []struct {
		name    string
		version string
		body    any
	}{
		{"invalid version hidden", ".hidden", withArtifacts(valid)},
		{"invalid version dash", "-dash", withArtifacts(valid)},
		{"invalid version space", "bad version", withArtifacts(valid)},
		{"invalid version double dot", "a..b", withArtifacts(valid)},
		{"invalid version too long", strings.Repeat("a", 65), withArtifacts(valid)},
		{"empty artifacts", "1.0.0", withArtifacts()},
		{"missing artifacts", "1.0.0", map[string]any{"channels": []string{"release"}}},
		{"too many artifacts", "1.0.0", withArtifacts(tooMany...)},
		{"filename traversal", "1.0.0", withArtifacts(map[string]any{"filename": "../evil.bin", "url": fake.url("/a")})},
		{"filename slash", "1.0.0", withArtifacts(map[string]any{"filename": "sub/dir.bin", "url": fake.url("/a")})},
		{"filename backslash", "1.0.0", withArtifacts(map[string]any{"filename": `win\evil.bin`, "url": fake.url("/a")})},
		{"filename dotdot", "1.0.0", withArtifacts(map[string]any{"filename": "..", "url": fake.url("/a")})},
		{"filename embedded dotdot", "1.0.0", withArtifacts(map[string]any{"filename": "a..b.bin", "url": fake.url("/a")})},
		{"filename hidden", "1.0.0", withArtifacts(map[string]any{"filename": ".hidden", "url": fake.url("/a")})},
		{"filename dash", "1.0.0", withArtifacts(map[string]any{"filename": "-dash.bin", "url": fake.url("/a")})},
		{"filename too long", "1.0.0", withArtifacts(map[string]any{"filename": strings.Repeat("a", 256), "url": fake.url("/a")})},
		{"url ftp", "1.0.0", withArtifacts(map[string]any{"filename": "ok.bin", "url": "ftp://example.com/a"})},
		{"url file", "1.0.0", withArtifacts(map[string]any{"filename": "ok.bin", "url": "file:///etc/passwd"})},
		{"url relative", "1.0.0", withArtifacts(map[string]any{"filename": "ok.bin", "url": "not-a-url"})},
		{"url missing host", "1.0.0", withArtifacts(map[string]any{"filename": "ok.bin", "url": "http://"})},
		{"url missing", "1.0.0", withArtifacts(map[string]any{"filename": "ok.bin"})},
		{"bad sha", "1.0.0", withArtifacts(map[string]any{"filename": "ok.bin", "url": fake.url("/a"), "sha256": "zzzz"})},
		{"negative size", "1.0.0", withArtifacts(map[string]any{"filename": "ok.bin", "url": fake.url("/a"), "size_bytes": -1})},
		{"duplicate filenames", "1.0.0", withArtifacts(
			map[string]any{"filename": "dup.bin", "url": fake.url("/a")},
			map[string]any{"filename": "dup.bin", "url": fake.url("/a")},
		)},
		{"main with content", "1.0.0", withArtifacts(map[string]any{"filename": "ok.bin", "url": fake.url("/a"), "content": "x"})},
		{"nested signature both sources", "1.0.0", withArtifacts(map[string]any{
			"filename":  "ok.bin",
			"url":       fake.url("/a"),
			"signature": map[string]any{"filename": "ok.bin.sig", "content": "x", "url": fake.url("/a")},
		})},
		{"nested signature same filename", "1.0.0", withArtifacts(map[string]any{
			"filename":  "ok.bin",
			"url":       fake.url("/a"),
			"signature": map[string]any{"filename": "ok.bin", "content": "x"},
		})},
		{"standalone signature both sources", "1.0.0", withArtifacts(valid, map[string]any{
			"filename": "s.sig", "is_signature": true, "signature_of": "ok.bin",
			"content": "x", "url": fake.url("/a"),
		})},
		{"standalone signature no source", "1.0.0", withArtifacts(valid, map[string]any{
			"filename": "s.sig", "is_signature": true, "signature_of": "ok.bin",
		})},
		{"standalone signature unknown base", "1.0.0", withArtifacts(valid, map[string]any{
			"filename": "s.sig", "is_signature": true, "signature_of": "missing.bin", "content": "x",
		})},
		{"standalone signature nested signature", "1.0.0", withArtifacts(valid, map[string]any{
			"filename": "s.sig", "is_signature": true, "signature_of": "ok.bin", "content": "x",
			"signature": map[string]any{"filename": "s2.sig", "content": "y"},
		})},
		{"blank channel", "1.0.0", map[string]any{
			"channels":  []string{""},
			"artifacts": []any{valid},
		}},
		{"negative release id", "1.0.0", map[string]any{
			"release_id": -1,
			"artifacts":  []any{valid},
		}},
		{"malformed json", "1.0.0", `{`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := e.stage(tc.version, tc.body)
			assertErrorCode(t, rec, http.StatusBadRequest, "invalid_request")
			if left := e.stagingEntries(); len(left) != 0 {
				t.Fatalf("staging dir not empty: %v", left)
			}
		})
	}
	if rec := e.manifest("1.0.0"); rec.Code != http.StatusNotFound {
		t.Fatalf("validation failures should not create manifest rows: %d %s", rec.Code, rec.Body.String())
	}
	entries, _ := os.ReadDir(filepath.Join(e.root, "1.0.0"))
	if len(entries) != 0 {
		t.Fatalf("validation failures created files: %v", entries)
	}
}
