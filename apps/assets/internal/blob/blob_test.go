// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package blob

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/store"
)

func TestValidVersion(t *testing.T) {
	valid := []string{"1.9.4", "2.0.0-beta.1", "v1", "1.0.0+build.5", "A_b-c.d+e"}
	for _, v := range valid {
		if !ValidVersion(v) {
			t.Fatalf("ValidVersion(%q) = false, want true", v)
		}
	}
	invalid := []string{
		"", ".", "..", ".hidden", "-dash", "_under", "a/b", `a\b`, "a b", "a..b",
		"1.0.0\n", "1.0.0\x00", strings.Repeat("a", 65), "é1.0.0",
	}
	for _, v := range invalid {
		if ValidVersion(v) {
			t.Fatalf("ValidVersion(%q) = true, want false", v)
		}
	}
}

func TestValidFilename(t *testing.T) {
	valid := []string{"Axolotl_1.9.4_x64-setup.exe", "file+1.bin", "tool.tar.gz.sig", "a", strings.Repeat("a", 255)}
	for _, name := range valid {
		if !ValidFilename(name) {
			t.Fatalf("ValidFilename(%q) = false, want true", name)
		}
	}
	invalid := []string{
		"", ".", "..", ".hidden", "-dash", "_under", "sub/dir.bin", `win\evil.bin`,
		"a..b.bin", "has space.bin", "bad\x01.bin", "a:b", strings.Repeat("a", 256),
		"%2e%2e", "café.bin",
	}
	for _, name := range invalid {
		if ValidFilename(name) {
			t.Fatalf("ValidFilename(%q) = true, want false", name)
		}
	}
}

func TestBlobPathStaysInsideRoot(t *testing.T) {
	root := t.TempDir()
	svc, err := New(store.NewMemoryStore(), Options{
		DistRoot:         root,
		MaxArtifactBytes: 1024,
		DownloadTimeout:  time.Second,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	p, err := svc.BlobPath("1.0.0", "file.bin")
	if err != nil {
		t.Fatalf("BlobPath valid: %v", err)
	}
	want := filepath.Join(root, "1.0.0", "file.bin")
	if p != want {
		t.Fatalf("BlobPath = %q, want %q", p, want)
	}
	for _, tc := range []struct{ version, filename string }{
		{"..", "file.bin"},
		{"1.0.0", ".."},
		{"1.0.0", "../escape.bin"},
		{"1.0.0", `..\escape.bin`},
		{"../1.0.0", "file.bin"},
		{".staging", "file.bin"},
	} {
		if _, err := svc.BlobPath(tc.version, tc.filename); err == nil {
			t.Fatalf("BlobPath(%q, %q) should fail", tc.version, tc.filename)
		}
	}
	if _, err := os.Stat(filepath.Join(root, StagingDirName)); err != nil {
		t.Fatalf("staging dir not created: %v", err)
	}
	if err := svc.CheckWritable(context.Background()); err != nil {
		t.Fatalf("CheckWritable: %v", err)
	}
}

func TestBlobServiceOptionValidation(t *testing.T) {
	mem := store.NewMemoryStore()
	if _, err := New(nil, Options{DistRoot: t.TempDir(), MaxArtifactBytes: 1, DownloadTimeout: time.Second}); err == nil {
		t.Fatalf("expected error for nil store")
	}
	if _, err := New(mem, Options{DistRoot: " ", MaxArtifactBytes: 1, DownloadTimeout: time.Second}); err == nil {
		t.Fatalf("expected error for empty DistRoot")
	}
	if _, err := New(mem, Options{DistRoot: t.TempDir(), MaxArtifactBytes: 0, DownloadTimeout: time.Second}); err == nil {
		t.Fatalf("expected error for zero MaxArtifactBytes")
	}
	if _, err := New(mem, Options{DistRoot: t.TempDir(), MaxArtifactBytes: 1, DownloadTimeout: 0}); err == nil {
		t.Fatalf("expected error for zero DownloadTimeout")
	}
}

func TestContentTypeFor(t *testing.T) {
	cases := map[string]string{
		"setup.exe":     "application/octet-stream",
		"tool.tar.gz":   "application/gzip",
		"tool.tgz":      "application/gzip",
		"bundle.zip":    "application/zip",
		"manifest.json": "application/json",
		"notes.txt":     "text/plain; charset=utf-8",
		"installer.msi": "application/x-msi",
		"app.dmg":       "application/x-apple-diskimage",
		"app.deb":       "application/vnd.debian.binary-package",
		"app.rpm":       "application/x-rpm",
		"app.AppImage":  "application/vnd.appimage",
		"archive.tar":   "application/x-tar",
	}
	for name, want := range cases {
		if got := ContentTypeFor(name); got != want {
			t.Fatalf("ContentTypeFor(%q) = %q, want %q", name, got, want)
		}
	}
}
