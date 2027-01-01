// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/legacyimport"
)

func captureImportStdout(t *testing.T, fn func() int) (int, string) {
	t.Helper()
	old := os.Stdout
	f, err := os.CreateTemp(t.TempDir(), "stdout-*")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	os.Stdout = f
	code := fn()
	os.Stdout = old
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return code, string(data)
}

func fakeLegacyHTTP(t *testing.T, body string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/versions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestRunImportLegacyDryRunAndFailures(t *testing.T) {
	validBody := `{"versions":[{"version":"1.2.3","channel":"release","status":"published","artifacts":[]}]}`
	valid := fakeLegacyHTTP(t, validBody)
	t.Setenv("LEGACY_UPDATE_ORIGIN", valid.URL)
	code, stdout := captureImportStdout(t, func() int {
		return runImportLegacy([]string{"--dry-run"})
	})
	if code != 0 {
		t.Fatalf("exit code = %d stdout=%s", code, stdout)
	}
	var summary legacyimport.Summary
	if err := json.Unmarshal([]byte(stdout), &summary); err != nil {
		t.Fatalf("decode summary %q: %v", stdout, err)
	}
	if !summary.DryRun || summary.Fetched != 1 || summary.Imported != 1 || summary.Failed != 0 {
		t.Fatalf("summary = %+v", summary)
	}

	badBody := `{"versions":[{"version":"1.2.3","channel":"release","status":"published","artifacts":[{"platform":"windows","architecture":"x86_64","kind":"installer","filename":"a.exe","size":"bad","sha256":"` + strings.Repeat("a", 64) + `"}]}]}`
	bad := fakeLegacyHTTP(t, badBody)
	code, stdout = captureImportStdout(t, func() int {
		return runImportLegacy([]string{"--legacy-origin", bad.URL, "--dry-run"})
	})
	if code != 1 {
		t.Fatalf("failed version exit code = %d stdout=%s", code, stdout)
	}
	if err := json.Unmarshal([]byte(stdout), &summary); err != nil {
		t.Fatalf("decode failure summary %q: %v", stdout, err)
	}
	if summary.Failed != 1 || !summary.HasFailures() || len(summary.Versions) != 1 ||
		summary.Versions[0].Action != legacyimport.ResultFailed {
		t.Fatalf("failure summary = %+v", summary)
	}

	t.Setenv("LEGACY_UPDATE_ORIGIN", "")
	code, stdout = captureImportStdout(t, func() int {
		return runImportLegacy([]string{"--dry-run"})
	})
	if code != 1 || stdout != "" {
		t.Fatalf("missing origin exit code=%d stdout=%q", code, stdout)
	}

	code, stdout = captureImportStdout(t, func() int {
		return runImportLegacy([]string{"--legacy-origin", valid.URL, "--dry-run", "unexpected"})
	})
	if code != 1 || stdout != "" {
		t.Fatalf("unexpected args exit code=%d stdout=%q", code, stdout)
	}
}
