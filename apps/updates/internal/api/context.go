// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/rollout"
	"github.com/labstack/echo/v5"

	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
)

// Client context header names.
const (
	HeaderSource      = "X-Axl-Source"
	HeaderVersion     = "X-Axl-Version"
	HeaderChannel     = "X-Axl-Channel"
	HeaderPlatform    = "X-Axl-Platform"
	HeaderArch        = "X-Axl-Arch"
	HeaderPackageKind = "X-Axl-Package-Kind"
	HeaderInstallID   = "X-Axl-Install-Id"
	HeaderPriority    = "X-Axl-Priority"
	HeaderLanguage    = "Accept-Language"
	HeaderOperator    = "X-Axl-Operator"
)

// InvalidField is a single invalid client context field.
type InvalidField struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

type clientContextErrorBody struct {
	Error         servicekit.ErrorDetail `json:"error"`
	MissingFields []string               `json:"missing_fields"`
	InvalidFields []InvalidField         `json:"invalid_fields"`
}

type contextValidation struct {
	ctx     rollout.ClientContext
	missing []string
	invalid []InvalidField
}

func (v *contextValidation) addMissing(field string) {
	v.missing = append(v.missing, field)
}

func (v *contextValidation) addInvalid(field, reason string) {
	v.invalid = append(v.invalid, InvalidField{Field: field, Reason: reason})
}

func (v *contextValidation) ok() bool { return len(v.missing) == 0 && len(v.invalid) == 0 }

func nonEmptyTrimmed(h http.Header, name string) (string, bool) {
	raw := h.Get(name)
	trimmed := strings.TrimSpace(raw)
	return trimmed, trimmed != ""
}

func validInstallID(s string) bool {
	if s == "" || utf8.RuneCountInString(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '.' || c == '_' || c == ':' || c == '-':
		default:
			return false
		}
	}
	return true
}

// validateFullContext validates the headers required by /v1/updates/check and
// /v1/updates/recheck.
func validateFullContext(h http.Header, knownChannels map[string]domain.Channel) contextValidation {
	v := contextValidation{missing: []string{}, invalid: []InvalidField{}}

	if val, ok := nonEmptyTrimmed(h, HeaderSource); !ok {
		v.addMissing(HeaderSource)
	} else if utf8.RuneCountInString(val) > 64 {
		v.addInvalid(HeaderSource, "must be at most 64 characters")
	} else {
		v.ctx.Source = val
	}

	if val, ok := nonEmptyTrimmed(h, HeaderVersion); !ok {
		v.addMissing(HeaderVersion)
	} else if utf8.RuneCountInString(val) > 64 || !domain.ValidVersion(val) {
		v.addInvalid(HeaderVersion, "must be a strict SemVer 2.0.0 version")
	} else {
		v.ctx.CurrentVersion = val
	}

	if val, ok := nonEmptyTrimmed(h, HeaderChannel); !ok {
		v.addMissing(HeaderChannel)
	} else {
		canonical := domain.NormalizeChannel(val)
		if _, exists := knownChannels[canonical]; !exists {
			v.addInvalid(HeaderChannel, "must be one of release, beta, canary (or alias stable)")
		} else {
			v.ctx.Channel = canonical
		}
	}

	if val, ok := nonEmptyTrimmed(h, HeaderPlatform); !ok {
		v.addMissing(HeaderPlatform)
	} else if !domain.ValidPlatform(val) {
		v.addInvalid(HeaderPlatform, "must be one of windows, linux, darwin")
	} else {
		v.ctx.Platform = val
	}

	if val, ok := nonEmptyTrimmed(h, HeaderArch); !ok {
		v.addMissing(HeaderArch)
	} else if !domain.ValidArch(val) {
		v.addInvalid(HeaderArch, "must be one of x86_64, aarch64")
	} else {
		v.ctx.Arch = val
	}

	if val, ok := nonEmptyTrimmed(h, HeaderPackageKind); !ok {
		v.addMissing(HeaderPackageKind)
	} else if utf8.RuneCountInString(val) > 64 {
		v.addInvalid(HeaderPackageKind, "must be at most 64 characters")
	} else {
		v.ctx.PackageKind = val
	}

	if val, ok := nonEmptyTrimmed(h, HeaderInstallID); !ok {
		v.addMissing(HeaderInstallID)
	} else if !validInstallID(val) {
		v.addInvalid(HeaderInstallID, "must be 1-128 characters drawn from letters, digits, '.', '_', ':' or '-'")
	} else {
		v.ctx.InstallID = val
	}

	if raw := h.Get(HeaderPriority); strings.TrimSpace(raw) != "" {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "true":
			v.ctx.Priority = true
		case "false":
			v.ctx.Priority = false
		default:
			v.addInvalid(HeaderPriority, "must be true or false")
		}
	}
	v.ctx.Language = strings.TrimSpace(h.Get(HeaderLanguage))
	return v
}

// validateNoticesContext validates the two context headers accepted by
// /v1/updates/notices (X-Axl-Version and X-Axl-Channel).
func validateNoticesContext(h http.Header, knownChannels map[string]domain.Channel) contextValidation {
	v := contextValidation{missing: []string{}, invalid: []InvalidField{}}
	if val, ok := nonEmptyTrimmed(h, HeaderVersion); !ok {
		v.addMissing(HeaderVersion)
	} else if utf8.RuneCountInString(val) > 64 || !domain.ValidVersion(val) {
		v.addInvalid(HeaderVersion, "must be a strict SemVer 2.0.0 version")
	} else {
		v.ctx.CurrentVersion = val
	}
	if val, ok := nonEmptyTrimmed(h, HeaderChannel); !ok {
		v.addMissing(HeaderChannel)
	} else {
		canonical := domain.NormalizeChannel(val)
		if _, exists := knownChannels[canonical]; !exists {
			v.addInvalid(HeaderChannel, "must be one of release, beta, canary (or alias stable)")
		} else {
			v.ctx.Channel = canonical
		}
	}
	return v
}

func writeClientContextError(c *echo.Context, missing []string, invalid []InvalidField) error {
	if missing == nil {
		missing = []string{}
	}
	if invalid == nil {
		invalid = []InvalidField{}
	}
	body := clientContextErrorBody{
		Error: servicekit.ErrorDetail{
			Code:      "invalid_client_context",
			Message:   "Client context is missing or invalid.",
			RequestID: servicekit.RequestID(c),
		},
		MissingFields: missing,
		InvalidFields: invalid,
	}
	return writeJSON(c, http.StatusBadRequest, body)
}
