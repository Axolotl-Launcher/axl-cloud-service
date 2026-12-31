// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

type planKey struct {
	Version     string
	Channel     string
	Platform    string
	PackageKind string
}

type minKey struct {
	Channel     string
	Platform    string
	PackageKind string
}

// MemoryStore is a concurrency-safe in-memory Store used for tests and local
// development when DATABASE_URL is not configured.
type MemoryStore struct {
	mu          sync.Mutex
	channels    map[string]domain.Channel
	versions    map[string]domain.Version
	plans       map[planKey]domain.Plan
	mins        map[minKey]domain.MinSupported
	audits      []domain.AuditLog
	tasks       map[string]domain.ReleaseTask
	nextAuditID int64
}

// NewMemoryStore creates a MemoryStore pre-seeded with the release, beta and
// canary channels.
func NewMemoryStore() *MemoryStore {
	s := &MemoryStore{
		channels:    map[string]domain.Channel{},
		versions:    map[string]domain.Version{},
		plans:       map[planKey]domain.Plan{},
		mins:        map[minKey]domain.MinSupported{},
		tasks:       map[string]domain.ReleaseTask{},
		nextAuditID: 1,
	}
	for _, c := range []domain.Channel{
		{Key: domain.ChannelRelease, DisplayName: "Release", AllowsPrerelease: false, SortOrder: 0},
		{Key: domain.ChannelBeta, DisplayName: "Beta", AllowsPrerelease: true, SortOrder: 1},
		{Key: domain.ChannelCanary, DisplayName: "Canary", AllowsPrerelease: true, SortOrder: 2},
	} {
		s.channels[c.Key] = c
	}
	return s
}

func (s *MemoryStore) Ping(context.Context) error { return nil }
func (s *MemoryStore) Close()                     {}

func (s *MemoryStore) channelOrderLocked() map[string]int {
	order := make(map[string]int, len(s.channels))
	for k, c := range s.channels {
		order[k] = c.SortOrder
	}
	return order
}

func (s *MemoryStore) ListChannels(context.Context) ([]domain.Channel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.Channel, 0, len(s.channels))
	for _, c := range s.channels {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].Key < out[j].Key
	})
	return out, nil
}

func (s *MemoryStore) ListVersions(context.Context) ([]domain.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.Version, 0, len(s.versions))
	for _, v := range s.versions {
		out = append(out, cloneVersion(v))
	}
	return out, nil
}

func (s *MemoryStore) GetVersion(_ context.Context, version string) (domain.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.versions[version]
	if !ok {
		return domain.Version{}, ErrNotFound
	}
	return cloneVersion(v), nil
}

func (s *MemoryStore) CreateVersion(_ context.Context, v domain.Version, channels []string, artifacts []domain.Artifact) (domain.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.versions[v.Version]; ok {
		return domain.Version{}, ErrVersionExists
	}
	v.VersionCore = domain.CoreVersion(v.Version)
	for existingVersion, existing := range s.versions {
		if existing.VersionCore == v.VersionCore {
			return domain.Version{}, ErrVersionExists
		}
		_ = existingVersion
	}
	order := s.channelOrderLocked()
	normalized := normalizeChannelList(channels)
	for _, c := range normalized {
		if _, ok := s.channels[c]; !ok {
			return domain.Version{}, fmt.Errorf("unknown channel %q", c)
		}
	}
	sort.SliceStable(normalized, func(i, j int) bool {
		if order[normalized[i]] != order[normalized[j]] {
			return order[normalized[i]] < order[normalized[j]]
		}
		return normalized[i] < normalized[j]
	})
	v.Channels = normalized
	v.Artifacts = append([]domain.Artifact(nil), artifacts...)
	v = prepareVersion(v, time.Now().UTC())
	seenFiles := map[string]bool{}
	seenIDs := map[string]bool{}
	for i := range v.Artifacts {
		if seenFiles[v.Artifacts[i].Filename] {
			return domain.Version{}, fmt.Errorf("duplicate artifact filename %q", v.Artifacts[i].Filename)
		}
		if seenIDs[v.Artifacts[i].ID] {
			return domain.Version{}, fmt.Errorf("duplicate artifact id %q", v.Artifacts[i].ID)
		}
		seenFiles[v.Artifacts[i].Filename] = true
		seenIDs[v.Artifacts[i].ID] = true
	}
	s.versions[v.Version] = cloneVersion(v)
	return cloneVersion(v), nil
}

func (s *MemoryStore) PatchVersion(_ context.Context, version string, expectedRevision int, patch domain.VersionPatch, now time.Time) (domain.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.versions[version]
	if !ok {
		return domain.Version{}, ErrNotFound
	}
	if v.Revision != expectedRevision {
		return domain.Version{}, &RevisionConflict{Current: v.Revision}
	}
	if patch.Title != nil {
		v.Title = *patch.Title
	}
	if patch.Notes != nil {
		v.Notes = *patch.Notes
	}
	if patch.Channels != nil {
		normalized := normalizeChannelList(*patch.Channels)
		for _, c := range normalized {
			if _, ok := s.channels[c]; !ok {
				return domain.Version{}, fmt.Errorf("unknown channel %q", c)
			}
		}
		order := s.channelOrderLocked()
		sort.SliceStable(normalized, func(i, j int) bool {
			if order[normalized[i]] != order[normalized[j]] {
				return order[normalized[i]] < order[normalized[j]]
			}
			return normalized[i] < normalized[j]
		})
		v.Channels = normalized
	}
	now = nowUTC(now)
	v.Revision++
	v.UpdatedAt = now
	s.versions[version] = v
	return cloneVersion(v), nil
}

func (s *MemoryStore) RevokeVersion(_ context.Context, version string, expectedRevision *int, data domain.RevocationData, now time.Time) (domain.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.versions[version]
	if !ok {
		return domain.Version{}, ErrNotFound
	}
	if expectedRevision != nil && v.Revision != *expectedRevision {
		return domain.Version{}, &RevisionConflict{Current: v.Revision}
	}
	now = nowUTC(now)
	v.Status = domain.StatusRevoked
	v.RevokedAt = &now
	v.RevokeReason = optionalString(data.Reason)
	v.RevocationTitle = optionalString(data.Title)
	v.RevocationImpact = optionalString(data.Impact)
	v.RevocationRemediation = optionalString(data.Remediation)
	v.RevocationAdvisoryURL = optionalString(data.AdvisoryURL)
	v.Revision++
	v.UpdatedAt = now
	s.versions[version] = v
	return cloneVersion(v), nil
}

func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	c := s
	return &c
}

func (s *MemoryStore) RestoreVersion(_ context.Context, version string, now time.Time) (domain.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.versions[version]
	if !ok {
		return domain.Version{}, ErrNotFound
	}
	now = nowUTC(now)
	v.Status = domain.StatusPublished
	if v.PublishedAt == nil {
		v.PublishedAt = &now
	}
	v.RevokedAt = nil
	v.RevokeReason = nil
	v.RevocationTitle = nil
	v.RevocationImpact = nil
	v.RevocationRemediation = nil
	v.RevocationAdvisoryURL = nil
	v.Revision++
	v.UpdatedAt = now
	s.versions[version] = v
	return cloneVersion(v), nil
}

func (s *MemoryStore) SetForceUpdate(_ context.Context, version string, enabled bool, now time.Time) (domain.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.versions[version]
	if !ok {
		return domain.Version{}, ErrNotFound
	}
	if v.Status != domain.StatusPublished && v.Status != domain.StatusRevoked {
		return domain.Version{}, ErrInvalidState
	}
	now = nowUTC(now)
	v.ForceUpdate = enabled
	v.Revision++
	v.UpdatedAt = now
	s.versions[version] = v
	return cloneVersion(v), nil
}

func (s *MemoryStore) DeleteVersion(_ context.Context, version string) (domain.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.versions[version]
	if !ok {
		return domain.Version{}, ErrNotFound
	}
	delete(s.versions, version)
	for key := range s.plans {
		if key.Version == version {
			delete(s.plans, key)
		}
	}
	for id, t := range s.tasks {
		if t.Version == version {
			delete(s.tasks, id)
		}
	}
	return cloneVersion(v), nil
}

func (s *MemoryStore) sortedPlansLocked(filter func(domain.Plan) bool) []domain.Plan {
	out := make([]domain.Plan, 0, len(s.plans))
	for _, p := range s.plans {
		if filter == nil || filter(p) {
			out = append(out, clonePlan(p))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Version != b.Version {
			return a.Version < b.Version
		}
		if a.Channel != b.Channel {
			return a.Channel < b.Channel
		}
		if a.Platform != b.Platform {
			return a.Platform < b.Platform
		}
		return a.PackageKind < b.PackageKind
	})
	return out
}

func (s *MemoryStore) ListAllPlans(context.Context) ([]domain.Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sortedPlansLocked(nil), nil
}

func (s *MemoryStore) ListPlans(_ context.Context, version string) ([]domain.Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sortedPlansLocked(func(p domain.Plan) bool { return p.Version == version }), nil
}

func (s *MemoryStore) PutPlan(_ context.Context, plan domain.Plan, expectedRevision int, now time.Time) (domain.Plan, domain.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.versions[plan.Version]
	if !ok {
		return domain.Plan{}, domain.Version{}, ErrNotFound
	}
	if v.Revision != expectedRevision {
		return domain.Plan{}, domain.Version{}, &RevisionConflict{Current: v.Revision}
	}
	if _, ok := s.channels[plan.Channel]; !ok {
		return domain.Plan{}, domain.Version{}, fmt.Errorf("unknown channel %q", plan.Channel)
	}
	if err := validatePlanRates(plan); err != nil {
		return domain.Plan{}, domain.Version{}, err
	}
	now = nowUTC(now)
	key := planKey{Version: plan.Version, Channel: plan.Channel, Platform: plan.Platform, PackageKind: plan.PackageKind}
	existing, exists := s.plans[key]
	stored := domain.Plan{
		Version:        plan.Version,
		Channel:        plan.Channel,
		Platform:       plan.Platform,
		PackageKind:    plan.PackageKind,
		NormalRateBP:   plan.NormalRateBP,
		PriorityRateBP: plan.PriorityRateBP,
		Paused:         plan.Paused,
		UpdatedAt:      now,
	}
	if exists {
		stored.Salt = existing.Salt
		stored.CreatedAt = existing.CreatedAt
	} else {
		stored.Salt = plan.Salt
		if stored.Salt == "" {
			stored.Salt = NewSalt()
		}
		stored.CreatedAt = now
	}
	s.plans[key] = stored
	if !containsString(v.Channels, plan.Channel) {
		v.Channels = append(v.Channels, plan.Channel)
		order := s.channelOrderLocked()
		sort.SliceStable(v.Channels, func(i, j int) bool {
			if order[v.Channels[i]] != order[v.Channels[j]] {
				return order[v.Channels[i]] < order[v.Channels[j]]
			}
			return v.Channels[i] < v.Channels[j]
		})
	}
	v.Revision++
	v.UpdatedAt = now
	s.versions[plan.Version] = v
	return clonePlan(stored), cloneVersion(v), nil
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func (s *MemoryStore) sortedMinLocked() []domain.MinSupported {
	out := make([]domain.MinSupported, 0, len(s.mins))
	for _, r := range s.mins {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Channel != b.Channel {
			return a.Channel < b.Channel
		}
		if a.Platform != b.Platform {
			return a.Platform < b.Platform
		}
		return a.PackageKind < b.PackageKind
	})
	return out
}

func (s *MemoryStore) ListMinSupported(context.Context) ([]domain.MinSupported, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sortedMinLocked(), nil
}

func (s *MemoryStore) PutMinSupported(_ context.Context, rule domain.MinSupported, expectedRevision int, now time.Time) (domain.MinSupported, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.channels[rule.Channel]; !ok {
		return domain.MinSupported{}, fmt.Errorf("unknown channel %q", rule.Channel)
	}
	key := minKey{Channel: rule.Channel, Platform: rule.Platform, PackageKind: rule.PackageKind}
	existing, exists := s.mins[key]
	current := 0
	if exists {
		current = existing.Revision
	}
	if current != expectedRevision {
		return domain.MinSupported{}, &RevisionConflict{Current: current}
	}
	now = nowUTC(now)
	stored := domain.MinSupported{
		Channel:     rule.Channel,
		Platform:    rule.Platform,
		PackageKind: rule.PackageKind,
		MinVersion:  rule.MinVersion,
		Revision:    current + 1,
		UpdatedAt:   now,
	}
	s.mins[key] = stored
	return stored, nil
}

func (s *MemoryStore) AppendAudit(_ context.Context, entry domain.AuditLog) (domain.AuditLog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	entry.CreatedAt = entry.CreatedAt.UTC()
	entry.ID = s.nextAuditID
	s.nextAuditID++
	entry = cloneAudit(entry)
	s.audits = append(s.audits, entry)
	return cloneAudit(entry), nil
}

func (s *MemoryStore) ListAuditLogs(_ context.Context, limit int) ([]domain.AuditLog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.AuditLog, len(s.audits))
	for i, e := range s.audits {
		out[i] = cloneAudit(e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// --- release tasks & publisher transitions ---

func (s *MemoryStore) CreateReleaseTasks(_ context.Context, tasks []domain.ReleaseTask) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	seenID := map[string]bool{}
	seenPlugin := map[string]bool{}
	for _, t := range tasks {
		if _, exists := s.tasks[t.ID]; exists || seenID[t.ID] {
			return fmt.Errorf("duplicate task id %q", t.ID)
		}
		seenID[t.ID] = true
		if _, ok := s.versions[t.Version]; !ok {
			return ErrNotFound
		}
	}
	for _, existing := range s.tasks {
		seenPlugin[existing.Version+"\x00"+existing.Plugin] = true
	}
	for _, t := range tasks {
		key := t.Version + "\x00" + t.Plugin
		if seenPlugin[key] {
			return fmt.Errorf("duplicate task plugin %q for version %s", t.Plugin, t.Version)
		}
		seenPlugin[key] = true
	}
	for _, t := range tasks {
		if t.State == "" {
			t.State = domain.TaskPending
		}
		if t.CreatedAt.IsZero() {
			t.CreatedAt = time.Now().UTC()
		}
		if t.UpdatedAt.IsZero() {
			t.UpdatedAt = t.CreatedAt
		}
		t = cloneTask(t)
		s.tasks[t.ID] = t
	}
	return nil
}

func (s *MemoryStore) sortedTasksLocked(filter func(domain.ReleaseTask) bool) []domain.ReleaseTask {
	out := make([]domain.ReleaseTask, 0, len(s.tasks))
	for _, t := range s.tasks {
		if filter == nil || filter(t) {
			out = append(out, cloneTask(t))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Version != b.Version {
			return a.Version < b.Version
		}
		if a.Position != b.Position {
			return a.Position < b.Position
		}
		return a.ID < b.ID
	})
	return out
}

func (s *MemoryStore) ListReleaseTasks(_ context.Context, version string) ([]domain.ReleaseTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sortedTasksLocked(func(t domain.ReleaseTask) bool { return t.Version == version }), nil
}

func (s *MemoryStore) ListAllReleaseTasks(context.Context) ([]domain.ReleaseTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sortedTasksLocked(nil), nil
}

func (s *MemoryStore) GetReleaseTask(_ context.Context, id string) (domain.ReleaseTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return domain.ReleaseTask{}, ErrNotFound
	}
	return cloneTask(t), nil
}

func (s *MemoryStore) ClaimReleaseTask(_ context.Context, id string, now time.Time) (domain.ReleaseTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return domain.ReleaseTask{}, ErrNotFound
	}
	if t.State != domain.TaskPending {
		return domain.ReleaseTask{}, ErrTaskNotPending
	}
	now = nowUTC(now)
	t.State = domain.TaskRunning
	t.Attempts++
	t.UpdatedAt = now
	t.FinishedAt = nil
	s.tasks[id] = t
	return cloneTask(t), nil
}

func (s *MemoryStore) FinishReleaseTask(_ context.Context, id, state, lastError, log string, now time.Time) (domain.ReleaseTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return domain.ReleaseTask{}, ErrNotFound
	}
	if t.State != domain.TaskRunning {
		return domain.ReleaseTask{}, ErrInvalidState
	}
	if state != domain.TaskSucceeded && state != domain.TaskFailed {
		return domain.ReleaseTask{}, fmt.Errorf("invalid terminal task state %q", state)
	}
	now = nowUTC(now)
	t.State = state
	if state == domain.TaskSucceeded {
		t.LastError = ""
	} else {
		t.LastError = lastError
	}
	t.Log = log
	t.UpdatedAt = now
	t.FinishedAt = &now
	s.tasks[id] = t
	return cloneTask(t), nil
}

func (s *MemoryStore) RetryReleaseTask(_ context.Context, id string, now time.Time) (domain.ReleaseTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return domain.ReleaseTask{}, ErrNotFound
	}
	if t.State != domain.TaskFailed {
		return domain.ReleaseTask{}, ErrTaskNotRetryable
	}
	now = nowUTC(now)
	t.State = domain.TaskPending
	t.LastError = ""
	t.FinishedAt = nil
	t.UpdatedAt = now
	s.tasks[id] = t
	return cloneTask(t), nil
}

func (s *MemoryStore) PublishPendingVersion(_ context.Context, version string, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.versions[version]
	if !ok {
		return false, nil
	}
	if v.Status != domain.StatusPending {
		return false, nil
	}
	now = nowUTC(now)
	v.Status = domain.StatusPublished
	if v.PublishedAt == nil {
		v.PublishedAt = &now
	}
	v.Revision++
	v.UpdatedAt = now
	s.versions[version] = v
	return true, nil
}

func (s *MemoryStore) UpdateArtifactsAfterStage(_ context.Context, version string, updates []domain.StageArtifactUpdate, now time.Time) (domain.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.versions[version]
	if !ok {
		return domain.Version{}, ErrNotFound
	}
	if v.Status == domain.StatusRevoked {
		return domain.Version{}, ErrInvalidState
	}
	byName := make(map[string]domain.StageArtifactUpdate, len(updates))
	for _, u := range updates {
		byName[u.Filename] = u
	}
	now = nowUTC(now)
	for i := range v.Artifacts {
		a := &v.Artifacts[i]
		u, ok := byName[a.Filename]
		if !ok || !u.Stored {
			a.Ready = false
			continue
		}
		if u.SizeBytes > 0 {
			a.SizeBytes = u.SizeBytes
		}
		if u.SHA256 != "" {
			a.SHA256 = u.SHA256
		}
		if u.RelativePath != "" {
			a.RelativePath = u.RelativePath
		}
		if u.ContentType != "" {
			a.ContentType = u.ContentType
		}
		a.Ready = true
	}
	v.UpdatedAt = now
	s.versions[version] = v
	return cloneVersion(v), nil
}

func (s *MemoryStore) UpdateArtifactsReadiness(_ context.Context, version string, ready map[string]bool, now time.Time) (domain.Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.versions[version]
	if !ok {
		return domain.Version{}, ErrNotFound
	}
	if v.Status == domain.StatusRevoked {
		return domain.Version{}, ErrInvalidState
	}
	now = nowUTC(now)
	for i := range v.Artifacts {
		if flag, ok := ready[v.Artifacts[i].Filename]; ok {
			v.Artifacts[i].Ready = flag
		}
	}
	v.UpdatedAt = now
	s.versions[version] = v
	return cloneVersion(v), nil
}
