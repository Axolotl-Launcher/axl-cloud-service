// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package geo

import (
	"net"
	"strings"
	"testing"
)

func TestParseRulesEmpty(t *testing.T) {
	for _, raw := range []string{"", "   ", "\n\t"} {
		rs, err := ParseRules(raw)
		if err != nil {
			t.Fatalf("ParseRules(%q) error: %v", raw, err)
		}
		if rs.Len() != 0 {
			t.Fatalf("expected 0 rules, got %d", rs.Len())
		}
		if _, ok := rs.Match(net.ParseIP("10.0.0.1")); ok {
			t.Fatalf("empty rule set must not match")
		}
	}
}

func TestParseRulesValidAndNormalization(t *testing.T) {
	raw := `[
		{"cidr":"10.0.0.0/8","region":"us","asn":701,"isp":"  Verizon  "},
		{"cidr":"10.20.30.0/24","region":"cn","asn":4134},
		{"cidr":"192.0.2.0/24","isp":"Example ISP"},
		{"cidr":"2001:db8::/32","region":"JP"}
	]`
	rs, err := ParseRules(raw)
	if err != nil {
		t.Fatalf("ParseRules: %v", err)
	}
	if rs.Len() != 4 {
		t.Fatalf("Len=%d, want 4", rs.Len())
	}
	hints, ok := rs.Match(net.ParseIP("10.1.2.3"))
	if !ok {
		t.Fatalf("expected match")
	}
	if hints.Region != "US" || hints.ASN != 701 || hints.ISP != "Verizon" {
		t.Fatalf("unexpected hints: %+v", hints)
	}
	hints, ok = rs.Match(net.ParseIP("192.0.2.9"))
	if !ok || hints.Region != "" || hints.ASN != 0 || hints.ISP != "Example ISP" {
		t.Fatalf("unexpected isp-only hints: %+v ok=%v", hints, ok)
	}
	hints, ok = rs.Match(net.ParseIP("2001:db8::1"))
	if !ok || hints.Region != "JP" {
		t.Fatalf("unexpected ipv6 hints: %+v ok=%v", hints, ok)
	}
}

func TestParseRulesInvalid(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"not json", "{", "invalid JSON"},
		{"not array", `{"cidr":"10.0.0.0/8","region":"US"}`, "invalid JSON"},
		{"unknown field", `[{"cidr":"10.0.0.0/8","region":"US","extra":1}]`, "unknown field"},
		{"trailing data", `[{"cidr":"10.0.0.0/8","region":"US"}] []`, "trailing"},
		{"missing cidr", `[{"region":"US"}]`, "cidr is required"},
		{"invalid cidr", `[{"cidr":"10.0.0.0","region":"US"}]`, "invalid cidr"},
		{"invalid prefix", `[{"cidr":"10.0.0.0/33","region":"US"}]`, "invalid cidr"},
		{"rule without hints", `[{"cidr":"10.0.0.0/8"}]`, "at least one"},
		{"invalid region", `[{"cidr":"10.0.0.0/8","region":"CHN"}]`, "region must be"},
		{"numeric region", `[{"cidr":"10.0.0.0/8","region":"C1"}]`, "region must be"},
		{"zero asn", `[{"cidr":"10.0.0.0/8","asn":0}]`, "asn must be"},
		{"negative asn", `[{"cidr":"10.0.0.0/8","asn":-5}]`, "asn must be"},
		{"huge asn", `[{"cidr":"2001:db8::/32","asn":4294967296}]`, "asn must be"},
		{"empty isp", `[{"cidr":"10.0.0.0/8","isp":"   "}]`, "at least one"},
		{"long isp", `[{"cidr":"10.0.0.0/8","isp":"` + strings.Repeat("x", 129) + `"}]`, "at most 128"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseRules(tc.raw)
			if err == nil {
				t.Fatalf("expected error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestMatchLongestPrefix(t *testing.T) {
	rs, err := ParseRules(`[
		{"cidr":"10.0.0.0/8","region":"US","asn":701},
		{"cidr":"10.20.0.0/16","region":"SG","asn":100},
		{"cidr":"10.20.30.0/24","region":"CN","asn":4134,"isp":"Chinanet"}
	]`)
	if err != nil {
		t.Fatalf("ParseRules: %v", err)
	}
	hints, ok := rs.Match(net.ParseIP("10.20.30.40"))
	if !ok || hints.Region != "CN" || hints.ASN != 4134 || hints.ISP != "Chinanet" {
		t.Fatalf("expected /24 rule, got %+v ok=%v", hints, ok)
	}
	// IPv4-mapped IPv6 address must match the IPv4 rules.
	hints, ok = rs.Match(net.ParseIP("::ffff:10.20.30.40"))
	if !ok || hints.Region != "CN" {
		t.Fatalf("expected IPv4-mapped match, got %+v ok=%v", hints, ok)
	}
	hints, ok = rs.Match(net.ParseIP("10.20.31.40"))
	if !ok || hints.Region != "SG" || hints.ASN != 100 {
		t.Fatalf("expected /16 rule, got %+v ok=%v", hints, ok)
	}
	hints, ok = rs.Match(net.ParseIP("10.99.1.1"))
	if !ok || hints.Region != "US" || hints.ASN != 701 {
		t.Fatalf("expected /8 rule, got %+v ok=%v", hints, ok)
	}
	if _, ok := rs.Match(net.ParseIP("192.0.2.1")); ok {
		t.Fatalf("unexpected match for 192.0.2.1")
	}
	if _, ok := rs.Match(net.ParseIP("2001:db8::1")); ok {
		t.Fatalf("unexpected match for IPv6 address")
	}
	if _, ok := rs.Match(nil); ok {
		t.Fatalf("nil IP must not match")
	}
}

func TestMatchEqualPrefixKeepsConfigOrder(t *testing.T) {
	rs, err := ParseRules(`[
		{"cidr":"10.0.0.0/8","region":"US"},
		{"cidr":"10.0.0.0/8","region":"CA"}
	]`)
	if err != nil {
		t.Fatalf("ParseRules: %v", err)
	}
	hints, ok := rs.Match(net.ParseIP("10.1.1.1"))
	if !ok || hints.Region != "US" {
		t.Fatalf("expected first rule to win, got %+v", hints)
	}
}

func TestNilRuleSet(t *testing.T) {
	var rs *RuleSet
	if rs.Len() != 0 {
		t.Fatalf("nil rule set Len=%d", rs.Len())
	}
	if _, ok := rs.Match(net.ParseIP("10.0.0.1")); ok {
		t.Fatalf("nil rule set must not match")
	}
}
