// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// TestPostgresStoreIntegration exercises the PostgreSQL store when
// TEST_DATABASE_URL is set. It is skipped otherwise so unit test runs never
// require a database.
func TestPostgresStoreIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	if err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer s.Close()
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}

	version := "99.0.0-pgtest-" + time.Now().UTC().Format("20060102150405")
	t.Cleanup(func() {
		_, _ = s.DeleteVersion(context.Background(), version)
	})
	if removed, err := s.DeleteVersion(ctx, version); err != nil || len(removed) != 0 {
		t.Fatalf("pre-clean delete = %v err=%v", removed, err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	tag := "v" + version
	id := int64(9001)
	rows, err := s.StageBlobs(ctx, StageInput{
		Version:    version,
		ReleaseTag: &tag,
		ReleaseID:  &id,
		Channels:   []string{"release"},
		Blobs: []StageBlob{
			{Filename: "main.bin", SizeBytes: 10, SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", RelativePath: version + "/main.bin", ContentType: "application/octet-stream"},
			{Filename: "main.bin.sig", SizeBytes: 3, SHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", RelativePath: version + "/main.bin.sig", ContentType: "application/octet-stream", IsSignature: true, SignatureOf: strPtr("main.bin")},
		},
	}, now)
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if len(rows) != 2 || rows[0].State != StateStored || !rows[1].IsSignature || rows[1].SignatureOf == nil || *rows[1].SignatureOf != "main.bin" {
		t.Fatalf("staged rows = %+v", rows)
	}

	// Re-stage unions channels and preserves release metadata.
	rows, err = s.StageBlobs(ctx, StageInput{
		Version:  version,
		Channels: []string{"beta"},
		Blobs: []StageBlob{
			{Filename: "main.bin", SizeBytes: 10, SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", RelativePath: version + "/main.bin", ContentType: "application/octet-stream"},
		},
	}, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("restage: %v", err)
	}
	if rows[0].ReleaseTag == nil || *rows[0].ReleaseTag != tag || rows[0].ReleaseID == nil || *rows[0].ReleaseID != id {
		t.Fatalf("release metadata = %+v", rows[0])
	}
	if len(rows[0].Channels) != 2 || rows[0].Channels[0] != "release" || rows[0].Channels[1] != "beta" {
		t.Fatalf("channels = %v", rows[0].Channels)
	}

	n, err := s.MarkVersionRevoked(ctx, version, now)
	if err != nil || n != 2 {
		t.Fatalf("revoke n=%d err=%v", n, err)
	}
	got, err := s.GetBlob(ctx, version, "main.bin")
	if err != nil || !got.Revoked || got.RevokedAt == nil {
		t.Fatalf("revoked blob = %+v err=%v", got, err)
	}
	n, err = s.MarkVersionRestored(ctx, version, now)
	if err != nil || n != 2 {
		t.Fatalf("restore n=%d err=%v", n, err)
	}
	if err := s.MarkPruned(ctx, version, "main.bin", now); err != nil {
		t.Fatalf("mark pruned: %v", err)
	}
	got, err = s.GetBlob(ctx, version, "main.bin")
	if err != nil || got.State != StatePruned {
		t.Fatalf("pruned blob = %+v err=%v", got, err)
	}
	if err := s.MarkPruned(ctx, version, "nope.bin", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("mark pruned missing err = %v", err)
	}

	removed, err := s.DeleteVersion(ctx, version)
	if err != nil || len(removed) != 2 {
		t.Fatalf("delete = %+v err=%v", removed, err)
	}
	if _, err := s.GetBlob(ctx, version, "main.bin"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete err = %v", err)
	}
}

func strPtr(s string) *string { return &s }

func TestPostgresRegisterPrunedIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	if err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer s.Close()
	version := "98.0.0-pgprune-" + time.Now().UTC().Format("20060102150405.000000000")
	t.Cleanup(func() { _, _ = s.DeleteVersion(context.Background(), version) })
	now := time.Now().UTC().Truncate(time.Microsecond)
	tag := "v" + version
	id := int64(9002)
	in := StageInput{
		Version:    version,
		ReleaseTag: &tag,
		ReleaseID:  &id,
		Channels:   []string{"release"},
		Blobs: []StageBlob{
			{Filename: "a.bin", SizeBytes: 4, SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", RelativePath: version + "/a.bin", ContentType: "application/octet-stream"},
			{Filename: "a.bin.sig", SizeBytes: 2, SHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", RelativePath: version + "/a.bin.sig", ContentType: "application/octet-stream", IsSignature: true, SignatureOf: strPtr("a.bin")},
		},
	}
	registered, existing, err := s.RegisterPrunedBlobs(ctx, in, false, now)
	if err != nil || registered != 2 || existing != 0 {
		t.Fatalf("register = %d/%d err=%v", registered, existing, err)
	}
	got, err := s.GetBlob(ctx, version, "a.bin")
	if err != nil || got.State != StatePruned || got.Revoked || got.ReleaseTag == nil || *got.ReleaseTag != tag || got.ReleaseID == nil || *got.ReleaseID != id {
		t.Fatalf("pruned blob = %+v err=%v", got, err)
	}
	sig, err := s.GetBlob(ctx, version, "a.bin.sig")
	if err != nil || !sig.IsSignature || sig.SignatureOf == nil || *sig.SignatureOf != "a.bin" {
		t.Fatalf("signature blob = %+v err=%v", sig, err)
	}
	// Idempotent re-register leaves rows untouched.
	registered, existing, err = s.RegisterPrunedBlobs(ctx, in, true, now.Add(time.Minute))
	if err != nil || registered != 0 || existing != 2 {
		t.Fatalf("re-register = %d/%d err=%v", registered, existing, err)
	}
	got, _ = s.GetBlob(ctx, version, "a.bin")
	if got.Revoked || got.State != StatePruned {
		t.Fatalf("existing row changed: %+v", got)
	}
}
