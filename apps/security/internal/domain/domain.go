// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package domain defines the security service entities, enums, action
// priority and validation rules.
package domain

import (
	"encoding/json"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/rule"
)

// AdvisorySeverity is the severity of an advisory.
type AdvisorySeverity string

// Advisory severity values.
const (
	SeverityLow      AdvisorySeverity = "low"
	SeverityMedium   AdvisorySeverity = "medium"
	SeverityHigh     AdvisorySeverity = "high"
	SeverityCritical AdvisorySeverity = "critical"
)

// AdvisoryStatus is the lifecycle status of an advisory.
type AdvisoryStatus string

// Advisory status values.
const (
	AdvisoryStatusActive  AdvisoryStatus = "active"
	AdvisoryStatusRevised AdvisoryStatus = "revised"
	AdvisoryStatusRevoked AdvisoryStatus = "revoked"
)

// RuleStatus is the lifecycle status of a rule.
type RuleStatus string

// Rule status values.
const (
	RuleStatusActive  RuleStatus = "active"
	RuleStatusRevoked RuleStatus = "revoked"
)

// Action is the action a launcher should take when a rule matches.
type Action string

// Rule action values.
const (
	ActionWarn         Action = "warn"
	ActionBlockInstall Action = "block_install"
	ActionBlockLaunch  Action = "block_launch"
)

// Advisory is a published security advisory.
type Advisory struct {
	ID          string           `json:"id"`
	Title       string           `json:"title"`
	Summary     string           `json:"summary"`
	Severity    AdvisorySeverity `json:"severity"`
	Impact      string           `json:"impact"`
	Remediation string           `json:"remediation"`
	References  []string         `json:"references"`
	Status      AdvisoryStatus   `json:"status"`
	PublishedAt time.Time        `json:"published_at"`
	RevisedAt   *time.Time       `json:"revised_at,omitempty"`
	RevokedAt   *time.Time       `json:"revoked_at,omitempty"`
	Revision    int              `json:"revision"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
}

// AdvisoryInput is the editable advisory document supplied on create and
// replace updates.
type AdvisoryInput struct {
	Title       string
	Summary     string
	Severity    AdvisorySeverity
	Impact      string
	Remediation string
	References  []string
}

// Rule is a local-evaluation security rule attached to an advisory.
type Rule struct {
	ID          string      `json:"id"`
	AdvisoryID  string      `json:"advisory_id"`
	Action      Action      `json:"action"`
	Match       rule.Expr   `json:"match"`
	Remediation Remediation `json:"remediation"`
	Status      RuleStatus  `json:"status"`
	Revision    int         `json:"revision"`
	CreatedAt   time.Time   `json:"created_at"`
	UpdatedAt   time.Time   `json:"updated_at"`
	RevokedAt   *time.Time  `json:"revoked_at,omitempty"`
}

// RuleInput is the editable rule document supplied on create and replace
// updates.
type RuleInput struct {
	AdvisoryID  string
	Action      Action
	Match       rule.Expr
	Remediation Remediation
}

// FixedVersion is a component version that resolves an issue.
type FixedVersion struct {
	Component string `json:"component"`
	Version   string `json:"version"`
}

// DisableComponent describes which local component the user can disable with
// consent.
type DisableComponent struct {
	Component  string `json:"component"`
	ModID      string `json:"mod_id,omitempty"`
	LoaderType string `json:"loader_type,omitempty"`
	Hint       string `json:"hint,omitempty"`
}

// Remediation is the structured remediation guidance attached to a rule.
type Remediation struct {
	Message           string            `json:"message"`
	FixedVersions     []FixedVersion    `json:"fixed_versions,omitempty"`
	DisableComponent  *DisableComponent `json:"disable_component,omitempty"`
	RestoreHint       string            `json:"restore_hint,omitempty"`
	ModpackLockedHint string            `json:"modpack_locked_hint,omitempty"`
}

// AuditLog is one audit trail entry written for a mutation.
type AuditLog struct {
	ID         int64           `json:"id"`
	Actor      string          `json:"actor"`
	Action     string          `json:"action"`
	EntityType string          `json:"entity_type"`
	EntityID   string          `json:"entity_id"`
	Before     json.RawMessage `json:"before,omitempty"`
	After      json.RawMessage `json:"after,omitempty"`
	RequestID  string          `json:"request_id"`
	CreatedAt  time.Time       `json:"created_at"`
}

// ValidSeverity reports whether s is a known advisory severity.
func ValidSeverity(s string) bool {
	switch AdvisorySeverity(s) {
	case SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical:
		return true
	default:
		return false
	}
}

// ValidAdvisoryStatus reports whether s is a known advisory status.
func ValidAdvisoryStatus(s string) bool {
	switch AdvisoryStatus(s) {
	case AdvisoryStatusActive, AdvisoryStatusRevised, AdvisoryStatusRevoked:
		return true
	default:
		return false
	}
}

// ValidAction reports whether a is a known rule action.
func ValidAction(a Action) bool {
	switch a {
	case ActionWarn, ActionBlockInstall, ActionBlockLaunch:
		return true
	default:
		return false
	}
}

// ActionPriority returns the severity rank of an action: warn < block_install
// < block_launch. Unknown actions rank 0.
func ActionPriority(a Action) int {
	switch a {
	case ActionWarn:
		return 1
	case ActionBlockInstall:
		return 2
	case ActionBlockLaunch:
		return 3
	default:
		return 0
	}
}

// HighestAction returns the highest-priority action among actions, or false
// when actions is empty or contains no known action.
func HighestAction(actions []Action) (Action, bool) {
	best := Action("")
	bestRank := 0
	for _, a := range actions {
		rank := ActionPriority(a)
		if rank > bestRank {
			best = a
			bestRank = rank
		}
	}
	if bestRank == 0 {
		return "", false
	}
	return best, true
}
