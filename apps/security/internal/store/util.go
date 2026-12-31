// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"encoding/json"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/domain"
)

func normalizeNow(t time.Time) time.Time {
	if t.IsZero() {
		t = time.Now()
	}
	return t.UTC().Truncate(time.Second)
}

func normalizeMeta(meta MutationMeta) MutationMeta {
	meta.Now = normalizeNow(meta.Now)
	if meta.Actor == "" {
		meta.Actor = "admin"
	}
	return meta
}

func normalizeTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	n := t.UTC().Truncate(time.Second)
	return &n
}

func cloneAdvisory(a domain.Advisory) domain.Advisory {
	out := a
	refs := make([]string, len(a.References))
	copy(refs, a.References)
	out.References = refs
	out.RevisedAt = normalizeTimePtr(a.RevisedAt)
	out.RevokedAt = normalizeTimePtr(a.RevokedAt)
	return out
}

func cloneRemediation(r domain.Remediation) domain.Remediation {
	out := r
	if r.FixedVersions != nil {
		out.FixedVersions = make([]domain.FixedVersion, len(r.FixedVersions))
		copy(out.FixedVersions, r.FixedVersions)
	}
	if r.DisableComponent != nil {
		dc := *r.DisableComponent
		out.DisableComponent = &dc
	}
	return out
}

func cloneRule(r domain.Rule) domain.Rule {
	out := r
	out.Remediation = cloneRemediation(r.Remediation)
	out.RevokedAt = normalizeTimePtr(r.RevokedAt)
	return out
}

func cloneAudit(a domain.AuditLog) domain.AuditLog {
	out := a
	if a.Before != nil {
		out.Before = append(json.RawMessage(nil), a.Before...)
	}
	if a.After != nil {
		out.After = append(json.RawMessage(nil), a.After...)
	}
	return out
}

func marshalAuditValue(v any) (json.RawMessage, error) {
	if v == nil {
		return nil, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

func newAuditEntry(meta MutationMeta, action, entityType, entityID string, before, after any) (domain.AuditLog, error) {
	beforeRaw, err := marshalAuditValue(before)
	if err != nil {
		return domain.AuditLog{}, err
	}
	afterRaw, err := marshalAuditValue(after)
	if err != nil {
		return domain.AuditLog{}, err
	}
	return domain.AuditLog{
		Actor:      meta.Actor,
		Action:     action,
		EntityType: entityType,
		EntityID:   entityID,
		Before:     beforeRaw,
		After:      afterRaw,
		RequestID:  meta.RequestID,
		CreatedAt:  meta.Now,
	}, nil
}
