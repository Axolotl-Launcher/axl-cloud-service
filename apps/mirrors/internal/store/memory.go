// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
)

// MemoryStore is a concurrency-safe in-memory Store used for tests and local
// development when DATABASE_URL is not configured.
type MemoryStore struct {
	mu          sync.Mutex
	mirrors     map[string]domain.Mirror
	artifacts   map[string]map[string]domain.MirrorArtifact
	audits      []domain.AuditEntry
	nextAuditID int64
}

// NewMemoryStore creates an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		mirrors:     map[string]domain.Mirror{},
		artifacts:   map[string]map[string]domain.MirrorArtifact{},
		nextAuditID: 1,
	}
}

var _ Store = (*MemoryStore)(nil)

// Ping always succeeds for the in-memory store.
func (s *MemoryStore) Ping(ctx context.Context) error { return nil }

// Close is a no-op for the in-memory store.
func (s *MemoryStore) Close() {}

func cloneMirror(m domain.Mirror) domain.Mirror {
	m.Regions = append([]string{}, m.Regions...)
	m.ASNs = append([]int64{}, m.ASNs...)
	m.ISPs = append([]string{}, m.ISPs...)
	if m.Regions == nil {
		m.Regions = []string{}
	}
	if m.ASNs == nil {
		m.ASNs = []int64{}
	}
	if m.ISPs == nil {
		m.ISPs = []string{}
	}
	if m.LastSeenAt != nil {
		t := m.LastSeenAt.UTC()
		m.LastSeenAt = &t
	}
	if m.AgentVersion != nil {
		v := *m.AgentVersion
		m.AgentVersion = &v
	}
	if m.CapacityBytes != nil {
		v := *m.CapacityBytes
		m.CapacityBytes = &v
	}
	if m.UsedBytes != nil {
		v := *m.UsedBytes
		m.UsedBytes = &v
	}
	m.CreatedAt = m.CreatedAt.UTC()
	m.UpdatedAt = m.UpdatedAt.UTC()
	return m
}

func cloneArtifact(a domain.MirrorArtifact) domain.MirrorArtifact {
	a.ReportedAt = a.ReportedAt.UTC()
	if a.PurgeRequestedAt != nil {
		t := a.PurgeRequestedAt.UTC()
		a.PurgeRequestedAt = &t
	}
	if a.PurgedAt != nil {
		t := a.PurgedAt.UTC()
		a.PurgedAt = &t
	}
	return a
}

func cloneAudit(a domain.AuditEntry) domain.AuditEntry {
	if a.Before != nil {
		a.Before = append(json.RawMessage{}, a.Before...)
	}
	if a.After != nil {
		a.After = append(json.RawMessage{}, a.After...)
	}
	a.CreatedAt = a.CreatedAt.UTC()
	return a
}

func (s *MemoryStore) appendAuditLocked(entry domain.AuditEntry) {
	entry.ID = s.nextAuditID
	s.nextAuditID++
	if entry.Before != nil {
		entry.Before = append(json.RawMessage{}, entry.Before...)
	}
	if entry.After != nil {
		entry.After = append(json.RawMessage{}, entry.After...)
	}
	s.audits = append(s.audits, entry)
}

// CreateMirror stores a new mirror and its audit entry.
func (s *MemoryStore) CreateMirror(ctx context.Context, mirror domain.Mirror, audit domain.AuditEntry) (domain.Mirror, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.mirrors[mirror.ID]; exists {
		return domain.Mirror{}, ErrAlreadyExists
	}
	m := cloneMirror(mirror)
	if m.Revision <= 0 {
		m.Revision = 1
	}
	if m.Regions == nil {
		m.Regions = []string{}
	}
	if m.ASNs == nil {
		m.ASNs = []int64{}
	}
	if m.ISPs == nil {
		m.ISPs = []string{}
	}
	s.mirrors[m.ID] = m
	s.artifacts[m.ID] = map[string]domain.MirrorArtifact{}
	if audit.Action != "" {
		audit.MirrorID = m.ID
		s.appendAuditLocked(audit)
	}
	return cloneMirror(m), nil
}

// GetMirror returns a mirror by id.
func (s *MemoryStore) GetMirror(ctx context.Context, id string) (domain.Mirror, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.mirrors[id]
	if !ok {
		return domain.Mirror{}, ErrNotFound
	}
	return cloneMirror(m), nil
}

// GetMirrorByTokenHash returns a mirror by the SHA-256 hex digest of its agent
// token.
func (s *MemoryStore) GetMirrorByTokenHash(ctx context.Context, tokenHash string) (domain.Mirror, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.mirrors {
		if m.TokenHash == tokenHash {
			return cloneMirror(m), nil
		}
	}
	return domain.Mirror{}, ErrNotFound
}

// ListMirrors returns all mirrors ordered by id.
func (s *MemoryStore) ListMirrors(ctx context.Context) ([]domain.Mirror, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.Mirror, 0, len(s.mirrors))
	for _, m := range s.mirrors {
		out = append(out, cloneMirror(m))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// UpdateMirror applies patch to an existing mirror with an optional optimistic
// revision check.
func (s *MemoryStore) UpdateMirror(ctx context.Context, id string, expectedRevision *int, patch domain.MirrorPatch, audit domain.AuditEntry, now time.Time) (domain.Mirror, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.mirrors[id]
	if !ok {
		return domain.Mirror{}, ErrNotFound
	}
	if expectedRevision != nil && *expectedRevision != m.Revision {
		return domain.Mirror{}, &RevisionConflict{Current: m.Revision}
	}
	updated := cloneMirror(domain.ApplyMirrorPatch(cloneMirror(m), patch, now))
	s.mirrors[id] = updated
	if audit.Action != "" {
		audit.MirrorID = id
		s.appendAuditLocked(audit)
	}
	return cloneMirror(updated), nil
}

// DeleteMirror removes a mirror and cascades its mirror_artifacts rows.
func (s *MemoryStore) DeleteMirror(ctx context.Context, id string, audit domain.AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.mirrors[id]; !ok {
		return ErrNotFound
	}
	delete(s.mirrors, id)
	delete(s.artifacts, id)
	if audit.Action != "" {
		audit.MirrorID = id
		s.appendAuditLocked(audit)
	}
	return nil
}

// RecordHeartbeat updates mirror liveness, agent version and optional
// capacity fields.
func (s *MemoryStore) RecordHeartbeat(ctx context.Context, id string, now time.Time, agentVersion string, capacityBytes, usedBytes *int64) (domain.Mirror, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.mirrors[id]
	if !ok {
		return domain.Mirror{}, ErrNotFound
	}
	seen := now.UTC()
	m.LastSeenAt = &seen
	version := agentVersion
	m.AgentVersion = &version
	if capacityBytes != nil {
		v := *capacityBytes
		m.CapacityBytes = &v
	}
	if usedBytes != nil {
		v := *usedBytes
		m.UsedBytes = &v
	}
	s.mirrors[id] = m
	return cloneMirror(m), nil
}

// TouchMirrorSeen updates only last_seen_at for a mirror.
func (s *MemoryStore) TouchMirrorSeen(ctx context.Context, id string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.mirrors[id]
	if !ok {
		return ErrNotFound
	}
	seen := now.UTC()
	m.LastSeenAt = &seen
	s.mirrors[id] = m
	return nil
}

// ListMirrorArtifacts returns the tracked artifact rows of a mirror ordered
// by artifact id.
func (s *MemoryStore) ListMirrorArtifacts(ctx context.Context, mirrorID string) ([]domain.MirrorArtifact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := s.artifacts[mirrorID]
	out := make([]domain.MirrorArtifact, 0, len(rows))
	for _, row := range rows {
		out = append(out, cloneArtifact(row))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ArtifactID < out[j].ArtifactID })
	return out, nil
}

// ListAvailableArtifactsForArtifact returns eligible mirror copies of one
// artifact keyed by mirror id. A copy is eligible when its state is
// "available" and neither purge_requested_at nor purged_at is set.
func (s *MemoryStore) ListAvailableArtifactsForArtifact(ctx context.Context, artifactID string) (map[string]domain.MirrorArtifact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]domain.MirrorArtifact{}
	for mirrorID, rows := range s.artifacts {
		row, ok := rows[artifactID]
		if !ok {
			continue
		}
		if row.State != domain.StateAvailable || row.PurgeRequestedAt != nil || row.PurgedAt != nil {
			continue
		}
		out[mirrorID] = cloneArtifact(row)
	}
	return out, nil
}

// ListArtifactCounts aggregates artifact states per mirror.
func (s *MemoryStore) ListArtifactCounts(ctx context.Context) (map[string]domain.ArtifactCounts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]domain.ArtifactCounts{}
	for mirrorID, rows := range s.artifacts {
		var c domain.ArtifactCounts
		for _, row := range rows {
			c.Total++
			switch row.State {
			case domain.StateAvailable:
				c.Available++
			case domain.StatePending:
				c.Pending++
			case domain.StateFailed:
				c.Failed++
			case domain.StatePurged:
				c.Purged++
			}
			if row.PurgeRequestedAt != nil && row.PurgedAt == nil {
				c.PendingPurge++
			}
		}
		out[mirrorID] = c
	}
	return out, nil
}

// UpsertMirrorArtifacts records per-artifact reports for a mirror.
func (s *MemoryStore) UpsertMirrorArtifacts(ctx context.Context, mirrorID string, reports []domain.ArtifactReport, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.mirrors[mirrorID]; !ok {
		return ErrNotFound
	}
	rows := s.artifacts[mirrorID]
	if rows == nil {
		rows = map[string]domain.MirrorArtifact{}
		s.artifacts[mirrorID] = rows
	}
	reportedAt := now.UTC()
	for _, rep := range reports {
		row, exists := rows[rep.ArtifactID]
		if !exists {
			row = domain.MirrorArtifact{MirrorID: mirrorID, ArtifactID: rep.ArtifactID}
		}
		row.Version = rep.Version
		row.Filename = rep.Filename
		row.State = rep.State
		row.ReportedAt = reportedAt
		if rep.State == domain.StatePurged {
			if row.PurgedAt == nil {
				t := reportedAt
				row.PurgedAt = &t
			}
		} else if rep.ClearPurge {
			row.PurgeRequestedAt = nil
			row.PurgedAt = nil
		}
		rows[rep.ArtifactID] = row
	}
	return nil
}

// RequestPurge marks purge_requested_at once for each listed artifact row.
func (s *MemoryStore) RequestPurge(ctx context.Context, mirrorID string, artifactIDs []string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := s.artifacts[mirrorID]
	requestedAt := now.UTC()
	for _, id := range artifactIDs {
		row, ok := rows[id]
		if !ok {
			continue
		}
		if row.PurgeRequestedAt == nil {
			t := requestedAt
			row.PurgeRequestedAt = &t
			rows[id] = row
		}
	}
	return nil
}

// PurgeAck records a completed purge for each listed artifact row. It is
// idempotent and keeps the first purged_at timestamp.
func (s *MemoryStore) PurgeAck(ctx context.Context, mirrorID string, artifactIDs []string, completedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := s.artifacts[mirrorID]
	completed := completedAt.UTC()
	for _, id := range artifactIDs {
		row, ok := rows[id]
		if !ok {
			continue
		}
		row.State = domain.StatePurged
		if row.PurgedAt == nil {
			t := completed
			row.PurgedAt = &t
		}
		rows[id] = row
	}
	return nil
}

// ListPendingPurges returns unacknowledged purge requests across mirrors.
func (s *MemoryStore) ListPendingPurges(ctx context.Context) ([]domain.PendingPurge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.PendingPurge{}
	for mirrorID, rows := range s.artifacts {
		m := s.mirrors[mirrorID]
		for _, row := range rows {
			if row.PurgeRequestedAt == nil || row.PurgedAt != nil {
				continue
			}
			out = append(out, domain.PendingPurge{
				MirrorID:         mirrorID,
				MirrorName:       m.Name,
				ArtifactID:       row.ArtifactID,
				Version:          row.Version,
				Filename:         row.Filename,
				State:            row.State,
				PurgeRequestedAt: row.PurgeRequestedAt.UTC(),
				ReportedAt:       row.ReportedAt.UTC(),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].MirrorID != out[j].MirrorID {
			return out[i].MirrorID < out[j].MirrorID
		}
		return out[i].ArtifactID < out[j].ArtifactID
	})
	return out, nil
}

// ListAudit returns audit entries newest first, optionally filtered by mirror
// id.
func (s *MemoryStore) ListAudit(ctx context.Context, mirrorID string, limit int) ([]domain.AuditEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 {
		limit = 100
	}
	out := make([]domain.AuditEntry, 0, limit)
	for i := len(s.audits) - 1; i >= 0 && len(out) < limit; i-- {
		entry := s.audits[i]
		if mirrorID != "" && entry.MirrorID != mirrorID {
			continue
		}
		out = append(out, cloneAudit(entry))
	}
	return out, nil
}
