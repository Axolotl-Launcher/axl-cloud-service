// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package domain

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

var testSecret = []byte("unit-test-secret")

func fixedNow() time.Time {
	return time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)
}

func parseJSON(t *testing.T, raw string) Event {
	t.Helper()
	ev, err := ParseEvent(json.RawMessage(raw), fixedNow(), testSecret, 7)
	if err != nil {
		t.Fatalf("ParseEvent(%s): %v", raw, err)
	}
	return ev
}

func expectReject(t *testing.T, raw string) {
	t.Helper()
	if _, err := ParseEvent(json.RawMessage(raw), fixedNow(), testSecret, 7); err == nil {
		t.Fatalf("expected rejection for %s", raw)
	}
}

func TestParseEventAcceptedWithDefaults(t *testing.T) {
	ev := parseJSON(t, `{
		"occurred_at":"2027-01-05T10:00:00Z",
		"route_class":"update_check",
		"unknown_field":"ignored"
	}`)
	if ev.Outcome != "ok" {
		t.Errorf("Outcome = %q, want ok", ev.Outcome)
	}
	if ev.Status != nil || ev.LatencyMS != nil {
		t.Errorf("status/latency should be nil")
	}
	if ev.Bytes != 0 || ev.Priority {
		t.Errorf("unexpected defaults: %+v", ev)
	}
	// update_check without launcher_version/channel/platform/arch/package_kind
	if !ev.Inconsistent || !slices.Equal(ev.InconsistencyReasons, []string{"missing_check_fields"}) {
		t.Errorf("reasons = %v, want [missing_check_fields]", ev.InconsistencyReasons)
	}
	if !ev.OccurredAt.Equal(time.Date(2027, 1, 5, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("OccurredAt = %v", ev.OccurredAt)
	}
}

func TestParseEventFullValid(t *testing.T) {
	ev := parseJSON(t, `{
		"occurred_at":"2027-01-05T10:00:00+02:00",
		"service":"updates",
		"route_class":"update_check",
		"outcome":"not_modified",
		"status":304,
		"latency_ms":12.5,
		"bytes":1024,
		"source":"auto",
		"launcher_version":"1.9.4",
		"channel":"stable",
		"platform":"windows",
		"arch":"x64",
		"package_kind":"installer",
		"priority":true,
		"user_agent":"AxolotlLauncher/1.9.4 (Windows NT 10.0; Win64; x64)",
		"client_ip":"203.0.113.9",
		"install_id":"install-abc",
		"request_id":"req-1",
		"upstream":"github",
		"error_code":"",
		"inconsistency_reasons":[]
	}`)
	if ev.Inconsistent {
		t.Errorf("valid event marked inconsistent: %v", ev.InconsistencyReasons)
	}
	if ev.Outcome != "not_modified" || ev.Status == nil || *ev.Status != 304 {
		t.Errorf("unexpected outcome/status: %+v", ev)
	}
	if ev.LatencyMS == nil || *ev.LatencyMS != 12.5 {
		t.Errorf("latency = %v", ev.LatencyMS)
	}
	if ev.Bytes != 1024 || !ev.Priority || ev.Service != "updates" {
		t.Errorf("unexpected fields: %+v", ev)
	}
	if ev.UserAgentClass != "launcher" {
		t.Errorf("UserAgentClass = %q", ev.UserAgentClass)
	}
	if ev.IPHashDaily == "" || len(ev.IPHashDaily) != 64 {
		t.Errorf("IPHashDaily = %q", ev.IPHashDaily)
	}
	if ev.InstallIDHash == "" || len(ev.InstallIDHash) != 64 {
		t.Errorf("InstallIDHash = %q", ev.InstallIDHash)
	}
	if !ev.OccurredAt.Equal(time.Date(2027, 1, 5, 8, 0, 0, 0, time.UTC)) {
		t.Errorf("OccurredAt = %v", ev.OccurredAt)
	}
}

func TestDailyHashesRotateAndAreDomainSeparated(t *testing.T) {
	day1 := parseJSON(t, `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","client_ip":"203.0.113.9","install_id":"same"}`)
	day1b := parseJSON(t, `{"occurred_at":"2027-01-05T23:59:59Z","route_class":"other","client_ip":"203.0.113.9","install_id":"same"}`)
	day2 := parseJSON(t, `{"occurred_at":"2027-01-06T00:00:00Z","route_class":"other","client_ip":"203.0.113.9","install_id":"same"}`)
	if day1.IPHashDaily != day1b.IPHashDaily {
		t.Errorf("ip hash must be stable within the same UTC day")
	}
	if day1.InstallIDHash != day1b.InstallIDHash {
		t.Errorf("install hash must be stable within the same UTC day")
	}
	if day1.IPHashDaily == day2.IPHashDaily {
		t.Errorf("ip hash must change across UTC days")
	}
	if day1.InstallIDHash == day2.InstallIDHash {
		t.Errorf("install hash must change across UTC days")
	}
	if day1.IPHashDaily == day1.InstallIDHash {
		t.Errorf("ip and install hashes must be domain separated")
	}
	wantIP := dailyHash(testSecret, "ip", "2027-01-05", "203.0.113.9")
	if day1.IPHashDaily != wantIP {
		t.Errorf("IPHashDaily = %q, want %q", day1.IPHashDaily, wantIP)
	}
	empty := parseJSON(t, `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other"}`)
	if empty.IPHashDaily != "" || empty.InstallIDHash != "" {
		t.Errorf("empty client_ip/install_id must produce empty hashes: %+v", empty)
	}
}

func TestClientIPNormalization(t *testing.T) {
	ev := parseJSON(t, `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","client_ip":"  2001:0db8:0000::0001  "}`)
	if ev.ClientIP != "2001:db8::1" {
		t.Errorf("ClientIP = %q, want canonical IPv6", ev.ClientIP)
	}
	want := dailyHash(testSecret, "ip", "2027-01-05", "2001:db8::1")
	if ev.IPHashDaily != want {
		t.Errorf("IPHashDaily does not use the normalized IP")
	}
	invalid := parseJSON(t, `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","client_ip":"not-an-ip"}`)
	if invalid.ClientIP != "not-an-ip" || invalid.IPHashDaily == "" {
		t.Errorf("non-IP client_ip should be trimmed and hashed: %+v", invalid)
	}
}

func TestClassifyUserAgent(t *testing.T) {
	cases := []struct {
		ua   string
		want string
	}{
		{"", "unknown"},
		{"   ", "unknown"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36", "browser"},
		{"curl/8.5.0", "curl"},
		{"Wget/1.21.4", "wget"},
		{"axios/1.6.0", "axios"},
		{"okhttp/4.12.0", "okhttp"},
		{"python-requests/2.31.0", "python-requests"},
		{"Go-http-client/1.1", "go-http-client"},
		{"Java/17.0.9", "java"},
		{"AxolotlLauncher/1.9.4", "launcher"},
		{"Project-Sundial/0.2.0", "launcher"},
		{"SomeCustomTool/1.0", "unknown"},
	}
	for _, tc := range cases {
		if got := ClassifyUserAgent(tc.ua); got != tc.want {
			t.Errorf("ClassifyUserAgent(%q) = %q, want %q", tc.ua, got, tc.want)
		}
	}
}

func TestInconsistencyHeuristics(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "platform ua mismatch",
			raw:  `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","platform":"windows","user_agent":"Mozilla/5.0 (X11; Linux x86_64)"}`,
			want: []string{"platform_ua_mismatch"},
		},
		{
			name: "platform matches ua",
			raw:  `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","platform":"windows","user_agent":"Mozilla/5.0 (Windows NT 10.0; Win64; x64)"}`,
			want: nil,
		},
		{
			name: "ua does not identify os",
			raw:  `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","platform":"windows","user_agent":"curl/8.5.0"}`,
			want: nil,
		},
		{
			name: "macos ua with darwin platform",
			raw:  `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","platform":"darwin-arm64","user_agent":"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)"}`,
			want: nil,
		},
		{
			name: "update check missing fields",
			raw:  `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"update_check","launcher_version":"1.9.4","channel":"stable","platform":"windows","arch":"x64"}`,
			want: []string{"missing_check_fields"},
		},
		{
			name: "non update route missing fields",
			raw:  `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"download_resolve"}`,
			want: nil,
		},
		{
			name: "unknown source",
			raw:  `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","source":"scanner"}`,
			want: []string{"unknown_source"},
		},
		{
			name: "allowed healthcheck source",
			raw:  `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","source":"healthcheck"}`,
			want: nil,
		},
		{
			name: "non semver version",
			raw:  `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","launcher_version":"1.9"}`,
			want: []string{"invalid_launcher_version"},
		},
		{
			name: "semver with v prefix and prerelease",
			raw:  `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","launcher_version":"v1.9.4-beta.1+build5"}`,
			want: nil,
		},
		{
			name: "provided reasons merged and deduplicated",
			raw:  `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","source":"scanner","inconsistency_reasons":["unknown_source","manual_flag"]}`,
			want: []string{"unknown_source", "manual_flag"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := parseJSON(t, tc.raw)
			if len(tc.want) == 0 {
				if ev.Inconsistent || len(ev.InconsistencyReasons) != 0 {
					t.Fatalf("reasons = %v, want none", ev.InconsistencyReasons)
				}
				return
			}
			if !ev.Inconsistent {
				t.Fatalf("event should be inconsistent")
			}
			if !slices.Equal(ev.InconsistencyReasons, tc.want) {
				t.Errorf("reasons = %v, want %v", ev.InconsistencyReasons, tc.want)
			}
		})
	}
}

func TestParseEventRejections(t *testing.T) {
	cases := map[string]string{
		"empty object":        `{}`,
		"missing occurred_at": `{"route_class":"other"}`,
		"null event":          `null`,
		"array event":         `[]`,
		"malformed json":      `{"occurred_at":`,
		"bad occurred_at":     `{"occurred_at":"yesterday","route_class":"other"}`,
		"missing route class": `{"occurred_at":"2027-01-05T08:00:00Z"}`,
		"unknown route class": `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"updates.check"}`,
		"invalid outcome":     `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","outcome":"boom"}`,
		"status low":          `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","status":99}`,
		"status zero":         `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","status":0}`,
		"status high":         `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","status":600}`,
		"negative latency":    `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","latency_ms":-1}`,
		"negative bytes":      `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","bytes":-1}`,
		"wrong field type":    `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","status":"200"}`,
		"wrong reasons type":  `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","inconsistency_reasons":[1]}`,
		"too old":             `{"occurred_at":"2026-12-29T11:59:59Z","route_class":"other"}`,
		"too far in future":   `{"occurred_at":"2027-01-06T12:00:01Z","route_class":"other"}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			expectReject(t, raw)
		})
	}
}

func TestParseEventTimeBoundaries(t *testing.T) {
	// Exactly maxAgeDays in the past and exactly 24h in the future are accepted.
	parseJSON(t, `{"occurred_at":"2026-12-29T12:00:00Z","route_class":"other"}`)
	parseJSON(t, `{"occurred_at":"2027-01-06T12:00:00Z","route_class":"other"}`)
	parseJSON(t, `{"occurred_at":"2027-01-05T12:00:00Z","route_class":"other"}`)
}

func TestParseEventTruncationAndReasonCaps(t *testing.T) {
	long := strings.Repeat("x", 200)
	reasons := make([]string, 0, 12)
	for i := 0; i < 12; i++ {
		reasons = append(reasons, string(rune('a'+i))+strings.Repeat("r", 100))
	}
	reasonsJSON, _ := json.Marshal(reasons)
	raw := `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","service":"` + long +
		`","channel":"` + long + `","platform":"` + long + `","arch":"` + long +
		`","package_kind":"` + long + `","source":"` + long + `","user_agent":"` + strings.Repeat("u", 600) +
		`","client_ip":"` + strings.Repeat("1", 100) + `","install_id":"` + strings.Repeat("i", 200) +
		`","request_id":"` + long + `","upstream":"` + long + `","error_code":"` + long +
		`","inconsistency_reasons":` + string(reasonsJSON) + `}`
	ev := parseJSON(t, raw)
	if got := len([]rune(ev.Service)); got != 64 {
		t.Errorf("service length = %d, want 64", got)
	}
	if got := len([]rune(ev.Channel)); got != 32 {
		t.Errorf("channel length = %d, want 32", got)
	}
	if got := len([]rune(ev.Platform)); got != 32 {
		t.Errorf("platform length = %d, want 32", got)
	}
	if got := len([]rune(ev.Arch)); got != 32 {
		t.Errorf("arch length = %d, want 32", got)
	}
	if got := len([]rune(ev.PackageKind)); got != 64 {
		t.Errorf("package_kind length = %d, want 64", got)
	}
	if got := len([]rune(ev.Source)); got != 64 {
		t.Errorf("source length = %d, want 64", got)
	}
	if got := len([]rune(ev.UserAgent)); got != 512 {
		t.Errorf("user_agent length = %d, want 512", got)
	}
	if got := len([]rune(ev.ClientIP)); got != 64 {
		t.Errorf("client_ip length = %d, want 64", got)
	}
	if got := len([]rune(ev.RequestID)); got != 128 {
		t.Errorf("request_id length = %d, want 128", got)
	}
	if got := len([]rune(ev.Upstream)); got != 64 {
		t.Errorf("upstream length = %d, want 64", got)
	}
	if got := len([]rune(ev.ErrorCode)); got != 64 {
		t.Errorf("error_code length = %d, want 64", got)
	}
	if len(ev.InconsistencyReasons) != MaxInconsistencyReason {
		t.Errorf("reasons count = %d, want %d", len(ev.InconsistencyReasons), MaxInconsistencyReason)
	}
	for _, reason := range ev.InconsistencyReasons {
		if len([]rune(reason)) > maxReasonLen {
			t.Errorf("reason too long: %d", len([]rune(reason)))
		}
	}
	// install_id is truncated to 128 runes before hashing.
	wantInstall := dailyHash(testSecret, "install", "2027-01-05", strings.Repeat("i", 128))
	if ev.InstallIDHash != wantInstall {
		t.Errorf("InstallIDHash was not derived from the truncated install_id")
	}
	// The raw install id must not appear anywhere in the stored event.
	encoded, _ := json.Marshal(ev)
	if strings.Contains(string(encoded), strings.Repeat("i", 129)) {
		t.Errorf("raw install_id leaked into event JSON")
	}
}

func TestParseEventUnknownFieldsIgnored(t *testing.T) {
	ev := parseJSON(t, `{"occurred_at":"2027-01-05T08:00:00Z","route_class":"other","extra":{"nested":true},"url":"https://example.com/secret"}`)
	if ev.RouteClass != "other" {
		t.Errorf("RouteClass = %q", ev.RouteClass)
	}
}
