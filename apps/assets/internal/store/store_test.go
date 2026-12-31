// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMemoryStoreBlobLifecycle(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)

	tag := "v1.0.0"
	id := int64(42)
	rows, err := s.StageBlobs(ctx, StageInput{
		Version:    "1.0.0",
		ReleaseTag: &tag,
		ReleaseID:  &id,
		Channels:   []string{"release"},
		Blobs: []StageBlob{
			{Filename: "b.bin", SizeBytes: 4, SHA256: "bbbb", RelativePath: "1.0.0/b.bin", ContentType: "application/octet-stream"},
			{Filename: "a.bin", SizeBytes: 2, SHA256: "aaaa", RelativePath: "1.0.0/a.bin", ContentType: "application/octet-stream"},
		},
	}, now)
	if err != nil {
		t.Fatalf("StageBlobs: %v", err)
	}
	if len(rows) != 2 || rows[0].Filename != "b.bin" || rows[1].Filename != "a.bin" {
		t.Fatalf("rows order = %+v", rows)
	}
	if rows[0].State != StateStored || rows[0].Revoked || rows[0].CreatedAt != now || rows[0].UpdatedAt != now {
		t.Fatalf("row defaults wrong: %+v", rows[0])
	}
	if got := rows[0].Channels; len(got) != 1 || got[0] != "release" {
		t.Fatalf("channels = %v", got)
	}

	// Existing rows preserve created_at, union channels and release metadata.
	next := now.Add(time.Hour)
	rows, err = s.StageBlobs(ctx, StageInput{
		Version:  "1.0.0",
		Channels: []string{"beta", "release"},
		Blobs: []StageBlob{
			{Filename: "a.bin", SizeBytes: 2, SHA256: "aaaa", RelativePath: "1.0.0/a.bin", ContentType: "application/octet-stream"},
		},
	}, next)
	if err != nil {
		t.Fatalf("restage: %v", err)
	}
	got := rows[0]
	if got.ReleaseTag == nil || *got.ReleaseTag != tag || got.ReleaseID == nil || *got.ReleaseID != id {
		t.Fatalf("release metadata not preserved: %+v", got)
	}
	if got.CreatedAt != now || got.UpdatedAt != next {
		t.Fatalf("timestamps wrong: created=%v updated=%v", got.CreatedAt, got.UpdatedAt)
	}
	if len(got.Channels) != 2 || got.Channels[0] != "release" || got.Channels[1] != "beta" {
		t.Fatalf("channels union = %v", got.Channels)
	}

	byVersion, err := s.ListBlobsByVersion(ctx, "1.0.0")
	if err != nil || len(byVersion) != 2 || byVersion[0].Filename != "a.bin" || byVersion[1].Filename != "b.bin" {
		t.Fatalf("ListBlobsByVersion = %+v err=%v", byVersion, err)
	}

	// Returned values must be copies.
	if got.ReleaseTag != nil {
		*got.ReleaseTag = "mutated"
	}
	check, err := s.GetBlob(ctx, "1.0.0", "a.bin")
	if err != nil || *check.ReleaseTag != "v1.0.0" {
		t.Fatalf("store returned shared pointer: %+v err=%v", check, err)
	}

	n, err := s.MarkVersionRevoked(ctx, "1.0.0", next)
	if err != nil || n != 2 {
		t.Fatalf("revoke n=%d err=%v", n, err)
	}
	check, _ = s.GetBlob(ctx, "1.0.0", "a.bin")
	if !check.Revoked || check.RevokedAt == nil || !check.RevokedAt.Equal(next) {
		t.Fatalf("revoked row = %+v", check)
	}
	later := next.Add(time.Hour)
	n, err = s.MarkVersionRevoked(ctx, "1.0.0", later)
	if err != nil || n != 2 {
		t.Fatalf("second revoke n=%d err=%v", n, err)
	}
	check, _ = s.GetBlob(ctx, "1.0.0", "a.bin")
	if !check.RevokedAt.Equal(next) {
		t.Fatalf("revoked_at changed on idempotent revoke: %v", check.RevokedAt)
	}

	n, err = s.MarkVersionRestored(ctx, "1.0.0", later)
	if err != nil || n != 2 {
		t.Fatalf("restore n=%d err=%v", n, err)
	}
	check, _ = s.GetBlob(ctx, "1.0.0", "a.bin")
	if check.Revoked || check.RevokedAt != nil {
		t.Fatalf("restored row = %+v", check)
	}

	if err := s.MarkPruned(ctx, "1.0.0", "a.bin", later); err != nil {
		t.Fatalf("MarkPruned: %v", err)
	}
	check, _ = s.GetBlob(ctx, "1.0.0", "a.bin")
	if check.State != StatePruned || check.SizeBytes != 2 || check.SHA256 != "aaaa" {
		t.Fatalf("pruned row = %+v", check)
	}
	if err := s.MarkPruned(ctx, "1.0.0", "missing.bin", later); !errors.Is(err, ErrNotFound) {
		t.Fatalf("MarkPruned missing err = %v", err)
	}

	removed, err := s.DeleteVersion(ctx, "1.0.0")
	if err != nil || len(removed) != 2 || removed[0].Filename != "a.bin" || removed[1].Filename != "b.bin" {
		t.Fatalf("DeleteVersion = %+v err=%v", removed, err)
	}
	if _, err := s.GetBlob(ctx, "1.0.0", "a.bin"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetBlob after delete err = %v", err)
	}
	all, err := s.ListBlobs(ctx)
	if err != nil || len(all) != 0 {
		t.Fatalf("ListBlobs after delete = %+v err=%v", all, err)
	}
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	s.Close()
}
