// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package geo resolves client geographic hints for mirror selection from a
// static longest-prefix CIDR rule table. A real GeoIP/ASN database can replace
// this package behind the same hints contract in a future iteration.
package geo

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"unicode/utf8"
)

// MaxRules bounds the configured rule table.
const MaxRules = 4096

// Hints are the network attributes used to score mirrors for a client.
type Hints struct {
	Region string
	ASN    int64
	ISP    string
}

// Rule is one validated longest-prefix geo rule.
type Rule struct {
	CIDR   string
	Region string
	ASN    int64
	ISP    string

	network net.IPNet
	prefix  int
	order   int
}

type rawRule struct {
	CIDR   string `json:"cidr"`
	Region string `json:"region"`
	ASN    *int64 `json:"asn"`
	ISP    string `json:"isp"`
}

// RuleSet is an immutable, parsed list of geo rules sorted by longest prefix
// first.
type RuleSet struct {
	rules []Rule
}

// ParseRules parses a JSON array of geo rules. An empty or whitespace-only
// document yields an empty rule set. Invalid JSON, unknown fields, invalid
// CIDRs or invalid values return an error suitable for startup validation.
func ParseRules(raw string) (*RuleSet, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return &RuleSet{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(trimmed)))
	dec.DisallowUnknownFields()
	var parsed []rawRule
	if err := dec.Decode(&parsed); err != nil {
		return nil, fmt.Errorf("MIRRORS_CLIENT_GEO_RULES: invalid JSON: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("MIRRORS_CLIENT_GEO_RULES: unexpected trailing data")
	}
	if len(parsed) > MaxRules {
		return nil, fmt.Errorf("MIRRORS_CLIENT_GEO_RULES: at most %d rules are allowed", MaxRules)
	}
	rules := make([]Rule, 0, len(parsed))
	for i, raw := range parsed {
		cidr := strings.TrimSpace(raw.CIDR)
		if cidr == "" {
			return nil, fmt.Errorf("MIRRORS_CLIENT_GEO_RULES: rule %d: cidr is required", i)
		}
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			return nil, fmt.Errorf("MIRRORS_CLIENT_GEO_RULES: rule %d: invalid cidr %q", i, raw.CIDR)
		}
		ones, bits := network.Mask.Size()
		if bits == 0 {
			return nil, fmt.Errorf("MIRRORS_CLIENT_GEO_RULES: rule %d: invalid cidr %q", i, raw.CIDR)
		}
		region := strings.ToUpper(strings.TrimSpace(raw.Region))
		if region != "" {
			if len(region) != 2 || region[0] < 'A' || region[0] > 'Z' || region[1] < 'A' || region[1] > 'Z' {
				return nil, fmt.Errorf("MIRRORS_CLIENT_GEO_RULES: rule %d: region must be a two-letter country code", i)
			}
		}
		var asn int64
		if raw.ASN != nil {
			asn = *raw.ASN
			if asn <= 0 || asn > 4294967295 {
				return nil, fmt.Errorf("MIRRORS_CLIENT_GEO_RULES: rule %d: asn must be between 1 and 4294967295", i)
			}
		}
		isp := strings.TrimSpace(raw.ISP)
		if isp != "" {
			if !utf8.ValidString(isp) || utf8.RuneCountInString(isp) > 128 {
				return nil, fmt.Errorf("MIRRORS_CLIENT_GEO_RULES: rule %d: isp must be at most 128 characters", i)
			}
		}
		if region == "" && asn == 0 && isp == "" {
			return nil, fmt.Errorf("MIRRORS_CLIENT_GEO_RULES: rule %d: at least one of region, asn or isp is required", i)
		}
		rules = append(rules, Rule{
			CIDR:    network.String(),
			Region:  region,
			ASN:     asn,
			ISP:     isp,
			network: *network,
			prefix:  ones,
			order:   i,
		})
	}
	sort.SliceStable(rules, func(a, b int) bool {
		if rules[a].prefix != rules[b].prefix {
			return rules[a].prefix > rules[b].prefix
		}
		return rules[a].order < rules[b].order
	})
	return &RuleSet{rules: rules}, nil
}

// Len returns the number of configured rules.
func (r *RuleSet) Len() int {
	if r == nil {
		return 0
	}
	return len(r.rules)
}

// Match returns the hints of the longest-prefix rule that contains ip.
func (r *RuleSet) Match(ip net.IP) (Hints, bool) {
	if r == nil || ip == nil {
		return Hints{}, false
	}
	for i := range r.rules {
		rule := &r.rules[i]
		if rule.network.Contains(ip) {
			return Hints{Region: rule.Region, ASN: rule.ASN, ISP: rule.ISP}, true
		}
	}
	return Hints{}, false
}
