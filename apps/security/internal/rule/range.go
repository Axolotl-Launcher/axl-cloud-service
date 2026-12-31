// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package rule

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Masterminds/semver/v3"
)

const (
	// MaxVersionRangeLen is the maximum length of a version_range expression
	// in Unicode code points (matches the contract maxLength of 256).
	MaxVersionRangeLen = 256
	maxOrGroups        = 16
	maxTermsPerGroup   = 32
)

var strictNumeric = func(s string) bool {
	if s == "" {
		return false
	}
	if s == "0" {
		return true
	}
	if s[0] == '0' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// IsStrictSemVer reports whether s is a full, strict SemVer 2.0.0 version
// without surrounding whitespace or a leading "v".
func IsStrictSemVer(s string) bool {
	if s == "" || strings.TrimSpace(s) != s {
		return false
	}
	_, err := semver.StrictNewVersion(s)
	return err == nil
}

// ParseVersionRange validates a version range expression and returns the
// compiled constraints.
//
// Grammar (ASCII only):
//   - OR alternatives separated by "||"
//   - AND terms separated by whitespace
//   - comparators: "=", ">", ">=", "<", "<=", "^", "~", or a bare version
//   - exact versions: full strict SemVer 2.0.0 ("1.2.3", "1.2.3-beta.1")
//   - partial / wildcard shorthands: "1", "1.2", "1.2.x", "1.x", "*"
//   - hyphen ranges: "<full-semver> - <full-semver>" (expanded to >= / <=)
//
// Loose forms accepted by the underlying library such as a leading "v",
// "!=", "=>", "=<", "~>" and comma-separated AND lists are rejected.
func ParseVersionRange(expr string) (*semver.Constraints, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, fmt.Errorf("version range must not be empty")
	}
	if utf8.RuneCountInString(trimmed) > MaxVersionRangeLen {
		return nil, fmt.Errorf("version range exceeds %d characters", MaxVersionRangeLen)
	}
	for _, r := range trimmed {
		if r < 0x20 || r > 0x7e {
			return nil, fmt.Errorf("version range contains unsupported character %q", r)
		}
	}
	rawGroups := strings.Split(trimmed, "||")
	if len(rawGroups) > maxOrGroups {
		return nil, fmt.Errorf("version range has too many OR alternatives (max %d)", maxOrGroups)
	}
	normalized := make([]string, 0, len(rawGroups))
	for _, rawGroup := range rawGroups {
		group := strings.TrimSpace(rawGroup)
		if group == "" {
			return nil, fmt.Errorf("version range contains an empty OR alternative")
		}
		norm, err := normalizeRangeGroup(group)
		if err != nil {
			return nil, err
		}
		normalized = append(normalized, norm)
	}
	constraint, err := semver.NewConstraint(strings.Join(normalized, " || "))
	if err != nil {
		return nil, fmt.Errorf("invalid version range: %v", err)
	}
	return constraint, nil
}

func normalizeRangeGroup(group string) (string, error) {
	fields := strings.Fields(group)
	if len(fields) == 3 && fields[1] == "-" {
		start, end := fields[0], fields[2]
		if _, err := semver.StrictNewVersion(start); err != nil {
			return "", fmt.Errorf("invalid hyphen range start %q: not a strict SemVer version", start)
		}
		if _, err := semver.StrictNewVersion(end); err != nil {
			return "", fmt.Errorf("invalid hyphen range end %q: not a strict SemVer version", end)
		}
		return ">= " + start + " <= " + end, nil
	}
	for _, field := range fields {
		if field == "-" {
			return "", fmt.Errorf("hyphen range must have the form <version> - <version>")
		}
	}
	return normalizeComparatorGroup(group)
}

func normalizeComparatorGroup(group string) (string, error) {
	terms := make([]string, 0, 4)
	i := 0
	for i < len(group) {
		for i < len(group) && group[i] == ' ' {
			i++
		}
		if i >= len(group) {
			break
		}
		op := ""
		switch group[i] {
		case '>', '<', '=', '^', '~':
			c := group[i]
			if i+1 < len(group) {
				next := group[i+1]
				if (c == '>' || c == '<') && next == '=' {
					op = group[i : i+2]
					i += 2
				} else if next == '=' || next == '>' || next == '<' || next == '~' {
					return "", fmt.Errorf("invalid comparator near %q", group[i:min(len(group), i+2)])
				} else {
					op = string(c)
					i++
				}
			} else {
				op = string(c)
				i++
			}
			for i < len(group) && group[i] == ' ' {
				i++
			}
		case '!':
			return "", fmt.Errorf("operator '!=' is not supported")
		}
		start := i
		for i < len(group) && group[i] != ' ' {
			i++
		}
		token := group[start:i]
		if token == "" {
			return "", fmt.Errorf("comparator %q is missing a version", op)
		}
		if err := validateRangeToken(op, token); err != nil {
			return "", err
		}
		terms = append(terms, op+token)
		if len(terms) > maxTermsPerGroup {
			return "", fmt.Errorf("version range group has too many comparators (max %d)", maxTermsPerGroup)
		}
	}
	if len(terms) == 0 {
		return "", fmt.Errorf("version range group is empty")
	}
	return strings.Join(terms, " "), nil
}

func validateRangeToken(op, token string) error {
	if token == "" {
		return fmt.Errorf("version token must not be empty")
	}
	if token == "*" || token == "x" || token == "X" {
		if op != "" {
			return fmt.Errorf("bare wildcard %q cannot be combined with operator %q", token, op)
		}
		return nil
	}
	core := token
	suffix := ""
	if idx := strings.IndexAny(token, "-+"); idx >= 0 {
		core = token[:idx]
		suffix = token[idx:]
	}
	if suffix != "" {
		if _, err := semver.StrictNewVersion(token); err != nil {
			return fmt.Errorf("invalid SemVer version %q", token)
		}
		return nil
	}
	parts := strings.Split(core, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return fmt.Errorf("invalid version %q", token)
	}
	wildcardSeen := false
	allNumeric := true
	for _, part := range parts {
		if part == "x" || part == "X" || part == "*" {
			wildcardSeen = true
			allNumeric = false
			continue
		}
		if wildcardSeen {
			return fmt.Errorf("invalid version %q: wildcard must be trailing", token)
		}
		if !strictNumeric(part) {
			return fmt.Errorf("invalid version %q", token)
		}
	}
	if len(parts) == 3 && allNumeric && !wildcardSeen {
		if _, err := semver.StrictNewVersion(core); err != nil {
			return fmt.Errorf("invalid SemVer version %q", token)
		}
	}
	return nil
}
