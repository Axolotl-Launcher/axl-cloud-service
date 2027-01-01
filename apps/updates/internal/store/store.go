// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package store contains the persistence interfaces and implementations for
// the updates service: an in-memory store for tests and development and a
// PostgreSQL store using pgx with embedded goose migrations.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

// Store sentinel errors.
var (
	ErrNotFound         = errors.New("not found")
	ErrVersionExists    = errors.New("version exists")
	ErrAlreadyRevoked   = errors.New("version already revoked")
	ErrInvalidState     = errors.New("invalid state")
	ErrInvalidPlan      = errors.New("invalid plan")
	ErrTaskNotPending   = errors.New("task is not pending")
	ErrTaskNotRetryable = errors.New("task is not retryable")
)

// RevisionConflict reports an optimistic concurrency conflict.
type RevisionConflict struct {
	Current int
}

func (e *RevisionConflict) Error() string {
	return fmt.Sprintf("revision conflict: current revision is %d", e.Current)
}

// Store is the persistence interface implemented by MemoryStore and
// PostgresStore. Both implementations must expose identical semantics.
type Store interface {
	Ping(ctx context.Context) error
	Close()

	ListChannels(ctx context.Context) ([]domain.Channel, error)

	ListVersions(ctx context.Context) ([]domain.Version, error)
	GetVersion(ctx context.Context, version string) (domain.Version, error)
	CreateVersion(ctx context.Context, v domain.Version, channels []string, artifacts []domain.Artifact) (domain.Version, error)
	PatchVersion(ctx context.Context, version string, expectedRevision int, patch domain.VersionPatch, now time.Time) (domain.Version, error)
	RevokeVersion(ctx context.Context, version string, expectedRevision *int, data domain.RevocationData, now time.Time) (domain.Version, error)
	RestoreVersion(ctx context.Context, version string, now time.Time) (domain.Version, error)
	SetForceUpdate(ctx context.Context, version string, enabled bool, now time.Time) (domain.Version, error)
	DeleteVersion(ctx context.Context, version string) (domain.Version, error)
	ImportLegacyVersion(ctx context.Context, input LegacyImportInput) (ImportOutcome, error)

	ListAllPlans(ctx context.Context) ([]domain.Plan, error)
	ListPlans(ctx context.Context, version string) ([]domain.Plan, error)
	PutPlan(ctx context.Context, plan domain.Plan, expectedRevision int, now time.Time) (domain.Plan, domain.Version, error)

	ListMinSupported(ctx context.Context) ([]domain.MinSupported, error)
	PutMinSupported(ctx context.Context, rule domain.MinSupported, expectedRevision int, now time.Time) (domain.MinSupported, error)

	AppendAudit(ctx context.Context, entry domain.AuditLog) (domain.AuditLog, error)
	ListAuditLogs(ctx context.Context, limit int) ([]domain.AuditLog, error)

	CreateReleaseTasks(ctx context.Context, tasks []domain.ReleaseTask) error
	ListReleaseTasks(ctx context.Context, version string) ([]domain.ReleaseTask, error)
	ListAllReleaseTasks(ctx context.Context) ([]domain.ReleaseTask, error)
	GetReleaseTask(ctx context.Context, id string) (domain.ReleaseTask, error)
	ClaimReleaseTask(ctx context.Context, id string, now time.Time) (domain.ReleaseTask, error)
	FinishReleaseTask(ctx context.Context, id, state, lastError, log string, now time.Time) (domain.ReleaseTask, error)
	RetryReleaseTask(ctx context.Context, id string, now time.Time) (domain.ReleaseTask, error)
	PublishPendingVersion(ctx context.Context, version string, now time.Time) (bool, error)
	UpdateArtifactsAfterStage(ctx context.Context, version string, updates []domain.StageArtifactUpdate, now time.Time) (domain.Version, error)
	UpdateArtifactsReadiness(ctx context.Context, version string, ready map[string]bool, now time.Time) (domain.Version, error)
}
