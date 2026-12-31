// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package store contains the persistence interfaces and implementations for
// the mirrors service: an in-memory store for tests and development and a
// PostgreSQL store using pgx with embedded goose migrations.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
)

// Store sentinel errors.
var (
	// ErrNotFound reports that a mirror or row does not exist.
	ErrNotFound = errors.New("not found")
	// ErrAlreadyExists reports a duplicate mirror identifier.
	ErrAlreadyExists = errors.New("already exists")
)

// RevisionConflict reports an optimistic concurrency conflict on a mirror.
type RevisionConflict struct {
	Current int
}

// Error implements the error interface.
func (e *RevisionConflict) Error() string {
	return fmt.Sprintf("revision conflict: current revision is %d", e.Current)
}

// Store is the persistence interface implemented by MemoryStore and
// PostgresStore. Both implementations expose identical semantics.
type Store interface {
	Ping(ctx context.Context) error
	Close()

	CreateMirror(ctx context.Context, mirror domain.Mirror, audit domain.AuditEntry) (domain.Mirror, error)
	GetMirror(ctx context.Context, id string) (domain.Mirror, error)
	GetMirrorByTokenHash(ctx context.Context, tokenHash string) (domain.Mirror, error)
	ListMirrors(ctx context.Context) ([]domain.Mirror, error)
	UpdateMirror(ctx context.Context, id string, expectedRevision *int, patch domain.MirrorPatch, audit domain.AuditEntry, now time.Time) (domain.Mirror, error)
	DeleteMirror(ctx context.Context, id string, audit domain.AuditEntry) error

	RecordHeartbeat(ctx context.Context, id string, now time.Time, agentVersion string, capacityBytes, usedBytes *int64) (domain.Mirror, error)
	TouchMirrorSeen(ctx context.Context, id string, now time.Time) error

	ListMirrorArtifacts(ctx context.Context, mirrorID string) ([]domain.MirrorArtifact, error)
	ListAvailableArtifactsForArtifact(ctx context.Context, artifactID string) (map[string]domain.MirrorArtifact, error)
	ListArtifactCounts(ctx context.Context) (map[string]domain.ArtifactCounts, error)
	UpsertMirrorArtifacts(ctx context.Context, mirrorID string, reports []domain.ArtifactReport, now time.Time) error
	RequestPurge(ctx context.Context, mirrorID string, artifactIDs []string, now time.Time) error
	PurgeAck(ctx context.Context, mirrorID string, artifactIDs []string, completedAt time.Time) error
	ListPendingPurges(ctx context.Context) ([]domain.PendingPurge, error)

	ListAudit(ctx context.Context, mirrorID string, limit int) ([]domain.AuditEntry, error)
}
