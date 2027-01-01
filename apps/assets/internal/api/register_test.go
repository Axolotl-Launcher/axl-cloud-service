// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/store"
)

func TestRegisterManifestPrunedFallback(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	shaA := strings.Repeat("a", 64)
	shaB := strings.Repeat("b", 64)
	body := map[string]any{
		"release_tag": "v1.9.4",
		"release_id":  12345,
		"channels":    []string{"release"},
		"artifacts": []any{
			map[string]any{"filename": "a.bin", "size_bytes": 2, "sha256": shaA},
			map[string]any{"filename": "a.bin.sig", "size_bytes": 1, "sha256": shaB, "signature_of": "a.bin"},
		},
	}
	rec := e.internal(http.MethodPost, "/internal/releases/1.9.4/manifest", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("register status = %d body=%s", rec.Code, rec.Body.String())
	}
	var result struct {
		Version    string `json:"version"`
		Registered int    `json:"registered"`
		Existing   int    `json:"existing"`
	}
	decodeJSON(t, rec, &result)
	if result.Version != "1.9.4" || result.Registered != 2 || result.Existing != 0 {
		t.Fatalf("register result = %+v", result)
	}

	for _, filename := range []string{"a.bin", "a.bin.sig"} {
		rec = e.headDist("1.9.4", filename, nil)
		if rec.Code != http.StatusFound {
			t.Fatalf("HEAD %s status = %d body=%s", filename, rec.Code, rec.Body.String())
		}
		want := "https://github.com/Axolotl-Launcher/Axolotl/releases/download/v1.9.4/" + filename
		if got := rec.Header().Get("Location"); got != want {
			t.Fatalf("HEAD %s Location = %q, want %q", filename, got, want)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("HEAD %s Cache-Control = %q", filename, got)
		}
	}
	rec = e.getDist("1.9.4", "a.bin", nil)
	if rec.Code != http.StatusFound {
		t.Fatalf("GET pruned status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got, want := rec.Header().Get("Location"), "https://github.com/Axolotl-Launcher/Axolotl/releases/download/v1.9.4/a.bin"; got != want {
		t.Fatalf("GET Location = %q, want %q", got, want)
	}
	if rec := e.headDist("1.9.4", "unknown.bin", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown file status = %d, want 404", rec.Code)
	}

	// Idempotent re-registration reports existing rows and leaves them unchanged.
	rec = e.internal(http.MethodPost, "/internal/releases/1.9.4/manifest", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-register status = %d body=%s", rec.Code, rec.Body.String())
	}
	decodeJSON(t, rec, &result)
	if result.Registered != 0 || result.Existing != 2 {
		t.Fatalf("re-register result = %+v", result)
	}

	// Revoked versions registered as pruned still return 404.
	revokedBody := map[string]any{
		"release_tag": "v1.11.3",
		"release_id":  466446878,
		"revoked":     true,
		"artifacts": []any{
			map[string]any{"filename": "r.bin", "size_bytes": 1, "sha256": shaA},
		},
	}
	if rec := e.internal(http.MethodPost, "/internal/releases/1.11.3/manifest", revokedBody); rec.Code != http.StatusOK {
		t.Fatalf("revoked register status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := e.headDist("1.11.3", "r.bin", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("revoked pruned status = %d, want 404", rec.Code)
	}
}

func TestRegisterManifestValidationAndPreservesStoredRows(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	sha := strings.Repeat("c", 64)
	base := func(artifacts ...map[string]any) map[string]any {
		return map[string]any{"release_tag": "v1.0.0", "release_id": 1, "artifacts": artifacts}
	}
	cases := []struct {
		name string
		body map[string]any
	}{
		{name: "empty artifacts", body: base()},
		{name: "bad sha", body: base(map[string]any{"filename": "a.bin", "size_bytes": 1, "sha256": "nope"})},
		{name: "bad filename", body: base(map[string]any{"filename": "../a.bin", "size_bytes": 1, "sha256": sha})},
		{name: "negative size", body: base(map[string]any{"filename": "a.bin", "size_bytes": -1, "sha256": sha})},
		{name: "duplicate filename", body: base(
			map[string]any{"filename": "a.bin", "size_bytes": 1, "sha256": sha},
			map[string]any{"filename": "a.bin", "size_bytes": 1, "sha256": sha},
		)},
		{name: "unknown signature parent", body: base(
			map[string]any{"filename": "a.bin.sig", "size_bytes": 1, "sha256": sha, "signature_of": "missing.bin"},
		)},
	}
	for _, tc := range cases {
		rec := e.internal(http.MethodPost, "/internal/releases/1.0.0/manifest", tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d body=%s, want 400", tc.name, rec.Code, rec.Body.String())
		}
	}

	// Registration must not downgrade a stored row or remove its file.
	if _, err := e.mem.StageBlobs(context.Background(), store.StageInput{
		Version:    "1.10.0",
		ReleaseTag: strPtr("v1.10.0"),
		ReleaseID:  int64Ptr(77),
		Channels:   []string{"release"},
		Blobs: []store.StageBlob{{
			Filename: "stored.bin", SizeBytes: 1, SHA256: sha,
			RelativePath: "1.10.0/stored.bin", ContentType: "application/octet-stream",
		}},
	}, fixedNow); err != nil {
		t.Fatalf("seed stored blob: %v", err)
	}
	rec := e.internal(http.MethodPost, "/internal/releases/1.10.0/manifest", map[string]any{
		"release_tag": "v1.10.0", "release_id": 77,
		"artifacts": []any{map[string]any{"filename": "stored.bin", "size_bytes": 1, "sha256": sha}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("register stored status = %d body=%s", rec.Code, rec.Body.String())
	}
	var result struct {
		Registered int `json:"registered"`
		Existing   int `json:"existing"`
	}
	decodeJSON(t, rec, &result)
	if result.Registered != 0 || result.Existing != 1 {
		t.Fatalf("register stored result = %+v", result)
	}
	blob, err := e.mem.GetBlob(context.Background(), "1.10.0", "stored.bin")
	if err != nil || blob.State != store.StateStored {
		t.Fatalf("stored row changed: %+v err=%v", blob, err)
	}
}

func strPtr(v string) *string { return &v }
func int64Ptr(v int64) *int64 { return &v }
