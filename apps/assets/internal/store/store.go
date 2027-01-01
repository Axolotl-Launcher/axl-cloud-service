// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package store contains the persistence interfaces and implementations for
// the assets service: an in-memory store for tests and development and a
// PostgreSQL store using pgx with embedded goose migrations.
package store

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned when a blob manifest row does not exist.
var ErrNotFound = errors.New("blob not found")

// Blob states describing whether the registered file is still present on
// local disk.
const (
	StateStored = "stored"
	StatePruned = "pruned"
)

// Blob is a manifest row for a single launcher artifact or signature file.
type Blob struct {
	Version      string     `json:"version"`
	Filename     string     `json:"filename"`
	SizeBytes    int64      `json:"size_bytes"`
	SHA256       string     `json:"sha256"`
	RelativePath string     `json:"relative_path"`
	ContentType  string     `json:"content_type"`
	ReleaseTag   *string    `json:"release_tag,omitempty"`
	ReleaseID    *int64     `json:"release_id,omitempty"`
	Channels     []string   `json:"channels"`
	SignatureOf  *string    `json:"signature_of,omitempty"`
	IsSignature  bool       `json:"is_signature"`
	State        string     `json:"state"`
	Revoked      bool       `json:"revoked"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// StageBlob describes one blob to persist as part of a stage request.
type StageBlob struct {
	Filename     string
	SizeBytes    int64
	SHA256       string
	RelativePath string
	ContentType  string
	SignatureOf  *string
	IsSignature  bool
}

// StageInput is the atomic batch persisted by StageBlobs.
type StageInput struct {
	Version    string
	ReleaseTag *string
	ReleaseID  *int64
	Channels   []string
	Blobs      []StageBlob
}

// Store is the persistence interface implemented by MemoryStore and
// PostgresStore. Both implementations must expose identical semantics.
type Store interface {
	Ping(ctx context.Context) error
	Close()

	// GetBlob returns the manifest row for (version, filename) or
	// ErrNotFound.
	GetBlob(ctx context.Context, version, filename string) (Blob, error)
	// ListBlobsByVersion returns all manifest rows of a version ordered by
	// filename.
	ListBlobsByVersion(ctx context.Context, version string) ([]Blob, error)
	// ListBlobs returns every manifest row ordered by version, filename.
	ListBlobs(ctx context.Context) ([]Blob, error)

	// StageBlobs atomically upserts the staged blobs. Existing rows keep
	// their channels unioned with in.Channels, preserve release metadata
	// when the input omits it, and transition to state=stored and
	// revoked=false.
	StageBlobs(ctx context.Context, in StageInput, now time.Time) ([]Blob, error)

	// RegisterPrunedBlobs inserts manifest rows in state=pruned for the given
	// version without writing local files. Existing rows are left untouched
	// (returned in existing count), so re-registration is idempotent and stored
	// blobs are never downgraded. returns (registered, existing, error).
	RegisterPrunedBlobs(ctx context.Context, in StageInput, revoked bool, now time.Time) (int, int, error)

	// MarkVersionRevoked marks every manifest row of version revoked. It is
	// idempotent and returns the number of rows belonging to the version.
	MarkVersionRevoked(ctx context.Context, version string, now time.Time) (int64, error)
	// MarkVersionRestored clears the revoked flag for every manifest row of
	// version. It is idempotent and returns the number of rows belonging to
	// the version.
	MarkVersionRestored(ctx context.Context, version string, now time.Time) (int64, error)

	// MarkPruned transitions one manifest row to state=pruned.
	MarkPruned(ctx context.Context, version, filename string, now time.Time) error
	// DeleteVersion removes and returns every manifest row of version.
	DeleteVersion(ctx context.Context, version string) ([]Blob, error)
}

func cloneBlob(b Blob) Blob {
	if b.ReleaseTag != nil {
		v := *b.ReleaseTag
		b.ReleaseTag = &v
	}
	if b.ReleaseID != nil {
		v := *b.ReleaseID
		b.ReleaseID = &v
	}
	if b.SignatureOf != nil {
		v := *b.SignatureOf
		b.SignatureOf = &v
	}
	if b.RevokedAt != nil {
		t := *b.RevokedAt
		b.RevokedAt = &t
	}
	b.Channels = append([]string{}, b.Channels...)
	return b
}

func mergeChannels(existing, added []string) []string {
	out := make([]string, 0, len(existing)+len(added))
	seen := make(map[string]struct{}, len(existing)+len(added))
	for _, list := range [][]string{existing, added} {
		for _, ch := range list {
			if _, ok := seen[ch]; ok {
				continue
			}
			seen[ch] = struct{}{}
			out = append(out, ch)
		}
	}
	return out
}
