// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"crypto/rand"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

func validatePlanRates(plan domain.Plan) error {
	if plan.NormalRateBP < 0 || plan.NormalRateBP > 10000 ||
		plan.PriorityRateBP < 0 || plan.PriorityRateBP > 10000 ||
		plan.PriorityRateBP < plan.NormalRateBP {
		return ErrInvalidPlan
	}
	return nil
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// NewSalt returns a fresh 32-character hexadecimal rollout salt.
func NewSalt() string { return randomHex(16) }

// NewArtifactID returns a fresh stable random artifact identifier.
func NewArtifactID() string { return "art_" + randomHex(12) }

// NewTaskID returns a fresh random release task identifier.
func NewTaskID() string { return "task_" + randomHex(12) }

func defaultArtifactID() string { return NewArtifactID() }

// prepareVersion normalizes derived fields on a version and its artifacts
// before persistence.
func prepareVersion(v domain.Version, now time.Time) domain.Version {
	if v.VersionCore == "" {
		v.VersionCore = domain.CoreVersion(v.Version)
	}
	if v.Revision <= 0 {
		v.Revision = 1
	}
	if v.CreatedAt.IsZero() {
		v.CreatedAt = now
	}
	if v.UpdatedAt.IsZero() {
		v.UpdatedAt = now
	}
	v.CreatedAt = v.CreatedAt.UTC()
	v.UpdatedAt = v.UpdatedAt.UTC()
	if v.Status == "" {
		v.Status = domain.StatusDraft
	}
	if v.Artifacts == nil {
		v.Artifacts = []domain.Artifact{}
	}
	for i := range v.Artifacts {
		a := &v.Artifacts[i]
		if a.ID == "" {
			a.ID = defaultArtifactID()
		}
		a.Version = v.Version
		if a.RelativePath == "" {
			a.RelativePath = "dist/" + v.Version + "/" + a.Filename
		}
		if a.TargetPlatforms == nil {
			a.TargetPlatforms = []string{}
		}
		if a.Roles == nil {
			a.Roles = []string{}
		}
	}
	if v.Channels == nil {
		v.Channels = []string{}
	}
	return v
}

func cloneArtifact(a domain.Artifact) domain.Artifact {
	a.TargetPlatforms = append([]string(nil), a.TargetPlatforms...)
	if a.TargetPlatforms == nil {
		a.TargetPlatforms = []string{}
	}
	a.Roles = append([]string(nil), a.Roles...)
	if a.Roles == nil {
		a.Roles = []string{}
	}
	if a.Signature != nil {
		s := *a.Signature
		a.Signature = &s
	}
	if a.SignatureFilename != nil {
		s := *a.SignatureFilename
		a.SignatureFilename = &s
	}
	if a.InstructionsURL != nil {
		s := *a.InstructionsURL
		a.InstructionsURL = &s
	}
	if a.UpgradeHint != nil {
		s := *a.UpgradeHint
		a.UpgradeHint = &s
	}
	return a
}

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	s := *p
	return &s
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneTimePtr(p *time.Time) *time.Time {
	if p == nil {
		return nil
	}
	t := p.UTC()
	return &t
}

func cloneVersion(v domain.Version) domain.Version {
	v.Channels = append([]string(nil), v.Channels...)
	if v.Channels == nil {
		v.Channels = []string{}
	}
	v.MinimumVersion = cloneStringPtr(v.MinimumVersion)
	v.ReleaseTag = cloneStringPtr(v.ReleaseTag)
	v.ReleaseID = cloneInt64Ptr(v.ReleaseID)
	v.PublishedAt = cloneTimePtr(v.PublishedAt)
	v.RevokedAt = cloneTimePtr(v.RevokedAt)
	v.RevokeReason = cloneStringPtr(v.RevokeReason)
	v.RevocationTitle = cloneStringPtr(v.RevocationTitle)
	v.RevocationImpact = cloneStringPtr(v.RevocationImpact)
	v.RevocationRemediation = cloneStringPtr(v.RevocationRemediation)
	v.RevocationAdvisoryURL = cloneStringPtr(v.RevocationAdvisoryURL)
	arts := make([]domain.Artifact, len(v.Artifacts))
	for i, a := range v.Artifacts {
		arts[i] = cloneArtifact(a)
	}
	v.Artifacts = arts
	return v
}

func clonePlan(p domain.Plan) domain.Plan { return p }

func cloneTask(t domain.ReleaseTask) domain.ReleaseTask {
	if t.FinishedAt != nil {
		f := t.FinishedAt.UTC()
		t.FinishedAt = &f
	}
	t.CreatedAt = t.CreatedAt.UTC()
	t.UpdatedAt = t.UpdatedAt.UTC()
	return t
}

func cloneVersionPatch(patch domain.VersionPatch) domain.VersionPatch {
	out := domain.VersionPatch{}
	if patch.Title != nil {
		out.Title = cloneStringPtr(patch.Title)
	}
	if patch.Notes != nil {
		out.Notes = cloneStringPtr(patch.Notes)
	}
	if patch.Channels != nil {
		c := append([]string(nil), (*patch.Channels)...)
		out.Channels = &c
	}
	return out
}

func sortedChannelsFromSet(set map[string]bool, order map[string]int) []string {
	out := make([]string, 0, len(set))
	for c := range set {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		oi, oj := order[out[i]], order[out[j]]
		if oi != oj {
			return oi < oj
		}
		return out[i] < out[j]
	})
	return out
}

func normalizeChannelList(channels []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(channels))
	for _, c := range channels {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if c == "stable" {
			c = domain.ChannelRelease
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

func nowUTC(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now().UTC()
	}
	return t.UTC()
}

func cloneAudit(e domain.AuditLog) domain.AuditLog {
	e.Before = append([]byte(nil), e.Before...)
	e.After = append([]byte(nil), e.After...)
	e.CreatedAt = e.CreatedAt.UTC()
	return e
}
