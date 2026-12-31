// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package domain contains the mirror registry model shared by the store and
// HTTP API of the mirrors service.
package domain

import (
	"encoding/json"
	"time"
)

// Mirror kinds.
const (
	KindManaged = "managed"
	KindStatic  = "static"
)

// Per-artifact mirror states.
const (
	StateAvailable = "available"
	StatePending   = "pending"
	StateFailed    = "failed"
	StatePurged    = "purged"
)

// Mirror weight bounds. Higher weight means a more preferred mirror.
const (
	DefaultWeight = 100
	MaxWeight     = 10000
)

// Mirror is a registered download mirror, either managed by an agent or a
// static registry entry.
type Mirror struct {
	ID            string
	Name          string
	PublicBaseURL string
	Regions       []string
	ASNs          []int64
	ISPs          []string
	Weight        int
	Enabled       bool
	TokenHash     string
	Kind          string
	LastSeenAt    *time.Time
	AgentVersion  *string
	CapacityBytes *int64
	UsedBytes     *int64
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Revision      int
}

// MirrorPatch carries the optional editable fields of a mirror. A nil pointer
// leaves the field unchanged.
type MirrorPatch struct {
	Name          *string
	PublicBaseURL *string
	Regions       *[]string
	ASNs          *[]int64
	ISPs          *[]string
	Weight        *int
	Enabled       *bool
	Kind          *string
	TokenHash     *string
}

// ApplyMirrorPatch applies patch to a copy of m, bumps the revision and sets
// updated_at to now. The memory store and the API use this helper so that
// both agree on the resulting document before persisting it.
func ApplyMirrorPatch(m Mirror, patch MirrorPatch, now time.Time) Mirror {
	if patch.Name != nil {
		m.Name = *patch.Name
	}
	if patch.PublicBaseURL != nil {
		m.PublicBaseURL = *patch.PublicBaseURL
	}
	if patch.Regions != nil {
		m.Regions = append([]string{}, (*patch.Regions)...)
	}
	if patch.ASNs != nil {
		m.ASNs = append([]int64{}, (*patch.ASNs)...)
	}
	if patch.ISPs != nil {
		m.ISPs = append([]string{}, (*patch.ISPs)...)
	}
	if patch.Weight != nil {
		m.Weight = *patch.Weight
	}
	if patch.Enabled != nil {
		m.Enabled = *patch.Enabled
	}
	if patch.Kind != nil {
		m.Kind = *patch.Kind
	}
	if patch.TokenHash != nil {
		m.TokenHash = *patch.TokenHash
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
	m.Revision++
	m.UpdatedAt = now.UTC()
	return m
}

// MirrorArtifact records the reported state of one artifact on one mirror.
type MirrorArtifact struct {
	MirrorID         string
	ArtifactID       string
	Version          string
	Filename         string
	State            string
	ReportedAt       time.Time
	PurgeRequestedAt *time.Time
	PurgedAt         *time.Time
}

// ArtifactReport is a validated per-artifact state report from a mirror
// agent. ClearPurge is set by the API when the artifact is desired again and
// the report is not a purge, so stale purge flags are cleared.
type ArtifactReport struct {
	ArtifactID string
	State      string
	Version    string
	Filename   string
	ClearPurge bool
}

// ArtifactCounts aggregates mirror_artifacts rows for one mirror.
type ArtifactCounts struct {
	Total        int `json:"total"`
	Available    int `json:"available"`
	Pending      int `json:"pending"`
	Failed       int `json:"failed"`
	Purged       int `json:"purged"`
	PendingPurge int `json:"pending_purge"`
}

// PendingPurge is an artifact purge request that has not been acknowledged
// by the mirror agent yet.
type PendingPurge struct {
	MirrorID         string    `json:"mirror_id"`
	MirrorName       string    `json:"mirror_name"`
	ArtifactID       string    `json:"artifact_id"`
	Version          string    `json:"version"`
	Filename         string    `json:"filename"`
	State            string    `json:"state"`
	PurgeRequestedAt time.Time `json:"purge_requested_at"`
	ReportedAt       time.Time `json:"reported_at"`
}

// AuditEntry is one administrative mutation recorded in mirror_audit.
type AuditEntry struct {
	ID        int64           `json:"id"`
	Actor     string          `json:"actor"`
	Action    string          `json:"action"`
	MirrorID  string          `json:"mirror_id"`
	Before    json.RawMessage `json:"before,omitempty"`
	After     json.RawMessage `json:"after,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}
