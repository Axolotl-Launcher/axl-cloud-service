// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package domain

import (
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/security/internal/rule"
)

// Field limits enforced by the service. Lengths are counted in Unicode code
// points, matching JSON Schema maxLength semantics.
const (
	MaxAdvisoryIDLen         = 100
	MaxRuleIDLen             = 100
	MaxTitleLen              = 200
	MaxSummaryLen            = 2000
	MaxImpactLen             = 10000
	MaxAdvisoryRemediation   = 10000
	MaxReferences            = 20
	MaxReferenceURLLen       = 2048
	MaxRemediationMessageLen = 2000
	MaxFixedVersions         = 50
	MaxFixedVersionLen       = 256
	MaxHintLen               = 500
	MaxRulesPerAdvisory      = 50
)

// FieldError is a validation error tied to a document field path.
type FieldError struct {
	Field   string
	Reason  string
	Message string
}

// Error implements the error interface.
func (e *FieldError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return e.Field + ": " + e.Message
}

func fieldError(field, reason, format string, args ...any) *FieldError {
	return &FieldError{Field: field, Reason: reason, Message: fmt.Sprintf(format, args...)}
}

func joinField(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

// Validate checks the editable advisory document against the contract limits.
// Presence of required fields is enforced by the request decoder.
func (in AdvisoryInput) Validate() *FieldError {
	if utf8.RuneCountInString(in.Title) < 1 {
		return fieldError("title", "required", "title must not be empty")
	}
	if utf8.RuneCountInString(in.Title) > MaxTitleLen {
		return fieldError("title", "too_long", "title must be at most %d characters", MaxTitleLen)
	}
	if utf8.RuneCountInString(in.Summary) > MaxSummaryLen {
		return fieldError("summary", "too_long", "summary must be at most %d characters", MaxSummaryLen)
	}
	if !ValidSeverity(string(in.Severity)) {
		return fieldError("severity", "invalid_severity", "severity must be one of low, medium, high or critical")
	}
	if utf8.RuneCountInString(in.Impact) > MaxImpactLen {
		return fieldError("impact", "too_long", "impact must be at most %d characters", MaxImpactLen)
	}
	if utf8.RuneCountInString(in.Remediation) > MaxAdvisoryRemediation {
		return fieldError("remediation", "too_long", "remediation must be at most %d characters", MaxAdvisoryRemediation)
	}
	if len(in.References) > MaxReferences {
		return fieldError("references", "too_many", "references must contain at most %d URLs", MaxReferences)
	}
	for i, ref := range in.References {
		field := fmt.Sprintf("references[%d]", i)
		if !validReferenceURL(ref) {
			return fieldError(field, "invalid_url", "reference must be an absolute http or https URL without credentials")
		}
	}
	return nil
}

// Validate checks the editable rule document. The match expression is
// validated when it is parsed.
func (in RuleInput) Validate() *FieldError {
	if strings.TrimSpace(in.AdvisoryID) == "" {
		return fieldError("advisory_id", "required", "advisory_id is required")
	}
	if utf8.RuneCountInString(in.AdvisoryID) > MaxAdvisoryIDLen {
		return fieldError("advisory_id", "too_long", "advisory_id must be at most %d characters", MaxAdvisoryIDLen)
	}
	if !ValidAction(in.Action) {
		return fieldError("action", "invalid_action", "action must be one of warn, block_install or block_launch")
	}
	if err := in.Remediation.Validate("remediation"); err != nil {
		return err
	}
	return nil
}

// Validate checks rule remediation fields.
func (r Remediation) Validate(prefix string) *FieldError {
	messageField := joinField(prefix, "message")
	if utf8.RuneCountInString(r.Message) > MaxRemediationMessageLen {
		return fieldError(messageField, "too_long", "message must be at most %d characters", MaxRemediationMessageLen)
	}
	fixedPrefix := joinField(prefix, "fixed_versions")
	if len(r.FixedVersions) > MaxFixedVersions {
		return fieldError(fixedPrefix, "too_many", "fixed_versions must contain at most %d entries", MaxFixedVersions)
	}
	for i, fv := range r.FixedVersions {
		itemPrefix := fmt.Sprintf("%s[%d]", fixedPrefix, i)
		if !rule.IsValidComponent(fv.Component) {
			return fieldError(joinField(itemPrefix, "component"), "invalid_component", "component must be one of minecraft, loader or mod")
		}
		if !rule.IsStrictSemVer(fv.Version) {
			return fieldError(joinField(itemPrefix, "version"), "invalid_version", "version must be a strict SemVer 2.0.0 version")
		}
		if utf8.RuneCountInString(fv.Version) > MaxFixedVersionLen {
			return fieldError(joinField(itemPrefix, "version"), "too_long", "version must be at most %d characters", MaxFixedVersionLen)
		}
	}
	if r.DisableComponent != nil {
		dc := r.DisableComponent
		dcPrefix := joinField(prefix, "disable_component")
		if !rule.IsValidComponent(dc.Component) {
			return fieldError(joinField(dcPrefix, "component"), "invalid_component", "component must be one of minecraft, loader or mod")
		}
		switch dc.Component {
		case rule.ComponentMod:
			if !rule.IsValidModID(dc.ModID) {
				return fieldError(joinField(dcPrefix, "mod_id"), "invalid_mod_id", "mod_id must match ^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$ and is required when component is mod")
			}
			if dc.LoaderType != "" {
				return fieldError(joinField(dcPrefix, "loader_type"), "unexpected_field", "loader_type is only allowed when component is loader")
			}
		case rule.ComponentLoader:
			if dc.LoaderType == "" || utf8.RuneCountInString(dc.LoaderType) > rule.MaxLoaderType || !rule.IsAllowedLoaderType(dc.LoaderType) {
				return fieldError(joinField(dcPrefix, "loader_type"), "invalid_loader_type", "loader_type must be one of fabric, forge, neoforge, quilt, liteloader or rift and is required when component is loader")
			}
			if dc.ModID != "" {
				return fieldError(joinField(dcPrefix, "mod_id"), "unexpected_field", "mod_id is only allowed when component is mod")
			}
		default:
			if dc.ModID != "" {
				return fieldError(joinField(dcPrefix, "mod_id"), "unexpected_field", "mod_id is only allowed when component is mod")
			}
			if dc.LoaderType != "" {
				return fieldError(joinField(dcPrefix, "loader_type"), "unexpected_field", "loader_type is only allowed when component is loader")
			}
		}
		if utf8.RuneCountInString(dc.Hint) > MaxHintLen {
			return fieldError(joinField(dcPrefix, "hint"), "too_long", "hint must be at most %d characters", MaxHintLen)
		}
	}
	if utf8.RuneCountInString(r.RestoreHint) > MaxHintLen {
		return fieldError(joinField(prefix, "restore_hint"), "too_long", "restore_hint must be at most %d characters", MaxHintLen)
	}
	if utf8.RuneCountInString(r.ModpackLockedHint) > MaxHintLen {
		return fieldError(joinField(prefix, "modpack_locked_hint"), "too_long", "modpack_locked_hint must be at most %d characters", MaxHintLen)
	}
	return nil
}

func validReferenceURL(raw string) bool {
	if raw == "" || len(raw) > MaxReferenceURLLen {
		return false
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f || r == '\\' {
			return false
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if !parsed.IsAbs() {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return false
	}
	if parsed.User != nil {
		return false
	}
	return true
}
