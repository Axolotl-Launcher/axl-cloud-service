// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package routes

import (
	"reflect"
	"testing"
)

func TestClassifyMatched(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		method   string
		path     string
		class    RouteClass
		upstream Upstream
		flags    Flags
		quota    string
	}{
		{
			name: "announcements public legacy", method: "GET", path: "/api/public/announcements",
			class: ClassAnnouncementsPublic, upstream: UpstreamAnnouncements, flags: FlagCORS, quota: string(ClassAnnouncementsPublic),
		},
		{
			name: "announcements public v1 head", method: "HEAD", path: "/v1/announcements",
			class: ClassAnnouncementsPublic, upstream: UpstreamAnnouncements, flags: FlagCORS, quota: string(ClassAnnouncementsPublic),
		},
		{
			name: "announcements public options", method: "OPTIONS", path: "/v1/announcements",
			class: ClassAnnouncementsPublic, upstream: UpstreamAnnouncements, flags: FlagCORS, quota: string(ClassAnnouncementsPublic),
		},
		{
			name: "announcements admin collection any method", method: "PUT", path: "/v1/admin/announcements",
			class: ClassAnnouncementsAdmin, upstream: UpstreamAnnouncements, flags: FlagAdminRequired, quota: string(ClassAnnouncementsAdmin),
		},
		{
			name: "announcements admin item", method: "PATCH", path: "/v1/admin/announcements/ann-1",
			class: ClassAnnouncementsAdmin, upstream: UpstreamAnnouncements, flags: FlagAdminRequired, quota: string(ClassAnnouncementsAdmin),
		},
		{
			name: "announcements admin publish", method: "POST", path: "/v1/admin/announcements/ann-1/publish",
			class: ClassAnnouncementsAdmin, upstream: UpstreamAnnouncements, flags: FlagAdminRequired, quota: string(ClassAnnouncementsAdmin),
		},
		{
			name: "announcements admin withdraw", method: "DELETE", path: "/v1/admin/announcements/ann-1/withdraw",
			class: ClassAnnouncementsAdmin, upstream: UpstreamAnnouncements, flags: FlagAdminRequired, quota: string(ClassAnnouncementsAdmin),
		},
		{
			name: "updates health", method: "GET", path: "/api/health",
			class: ClassUpdatesPublic, upstream: UpstreamUpdates, quota: string(ClassUpdatesPublic),
		},
		{
			name: "updates latest head", method: "HEAD", path: "/latest",
			class: ClassUpdatesPublic, upstream: UpstreamUpdates, quota: string(ClassUpdatesPublic),
		},
		{
			name: "updates versions", method: "GET", path: "/api/versions",
			class: ClassUpdatesPublic, upstream: UpstreamUpdates, quota: string(ClassUpdatesPublic),
		},
		{
			name: "updates version", method: "GET", path: "/api/versions/1.2.3",
			class: ClassUpdatesPublic, upstream: UpstreamUpdates, quota: string(ClassUpdatesPublic),
		},
		{
			name: "updates downloads latest", method: "GET", path: "/api/downloads/latest",
			class: ClassUpdatesPublic, upstream: UpstreamUpdates, quota: string(ClassUpdatesPublic),
		},
		{
			name: "updates downloads version", method: "HEAD", path: "/api/downloads/1.2.3",
			class: ClassUpdatesPublic, upstream: UpstreamUpdates, quota: string(ClassUpdatesPublic),
		},
		{
			name: "updates downloads version options", method: "OPTIONS", path: "/api/downloads/1.2.3",
			class: ClassUpdatesPublic, upstream: UpstreamUpdates, quota: string(ClassUpdatesPublic),
		},
		{
			name: "updates downloads wildcard options", method: "OPTIONS", path: "/api/downloads/a/b/c",
			class: ClassUpdatesPublic, upstream: UpstreamUpdates, quota: string(ClassUpdatesPublic),
		},
		{
			name: "updates check", method: "GET", path: "/v1/updates/check",
			class: ClassUpdatesPublic, upstream: UpstreamUpdates, flags: FlagUpdateCheck, quota: QuotaUpdatesCheck,
		},
		{
			name: "updates check head", method: "HEAD", path: "/v1/updates/check",
			class: ClassUpdatesPublic, upstream: UpstreamUpdates, flags: FlagUpdateCheck, quota: QuotaUpdatesCheck,
		},
		{
			name: "updates notices", method: "GET", path: "/v1/updates/notices",
			class: ClassUpdatesPublic, upstream: UpstreamUpdates, quota: string(ClassUpdatesPublic),
		},
		{
			name: "updates recheck", method: "POST", path: "/v1/updates/recheck",
			class: ClassUpdatesPublic, upstream: UpstreamUpdates, flags: FlagUpdateCheck, quota: QuotaUpdatesCheck,
		},
		{
			name: "updates admin legacy prefix", method: "DELETE", path: "/api/admin/anything/here",
			class: ClassUpdatesAdmin, upstream: UpstreamUpdates, flags: FlagAdminRequired, quota: string(ClassUpdatesAdmin),
		},
		{
			name: "updates admin versions exact", method: "GET", path: "/v1/admin/versions",
			class: ClassUpdatesAdmin, upstream: UpstreamUpdates, flags: FlagAdminRequired, quota: string(ClassUpdatesAdmin),
		},
		{
			name: "updates admin version nested", method: "PATCH", path: "/v1/admin/versions/1.0.0/plans/release/windows/in_app_updater",
			class: ClassUpdatesAdmin, upstream: UpstreamUpdates, flags: FlagAdminRequired, quota: string(ClassUpdatesAdmin),
		},
		{
			name: "updates admin min supported exact", method: "PUT", path: "/v1/admin/min-supported",
			class: ClassUpdatesAdmin, upstream: UpstreamUpdates, flags: FlagAdminRequired, quota: string(ClassUpdatesAdmin),
		},
		{
			name: "updates admin min supported nested", method: "GET", path: "/v1/admin/min-supported/release/windows-x64",
			class: ClassUpdatesAdmin, upstream: UpstreamUpdates, flags: FlagAdminRequired, quota: string(ClassUpdatesAdmin),
		},
		{
			name: "updates webhook release", method: "POST", path: "/api/webhook/release",
			class: ClassUpdatesWebhook, upstream: UpstreamUpdates, quota: string(ClassUpdatesWebhook),
		},
		{
			name: "updates webhooks github", method: "POST", path: "/api/webhooks/github",
			class: ClassUpdatesWebhook, upstream: UpstreamUpdates, quota: string(ClassUpdatesWebhook),
		},
		{
			name: "assets download get", method: "GET", path: "/dist/1.0.0/app.exe",
			class: ClassAssetsDownload, upstream: UpstreamAssets, flags: FlagCloudflareOnly, quota: string(ClassAssetsDownload),
		},
		{
			name: "assets download head", method: "HEAD", path: "/dist/1.0.0/nested/file.bin",
			class: ClassAssetsDownload, upstream: UpstreamAssets, flags: FlagCloudflareOnly, quota: string(ClassAssetsDownload),
		},
		{
			name: "assets download options passthrough", method: "OPTIONS", path: "/dist/1.0.0/app.exe",
			class: ClassAssetsDownload, upstream: UpstreamAssets, flags: FlagCloudflareOnly, quota: string(ClassAssetsDownload),
		},
		{
			name: "downloads dl artifact", method: "GET", path: "/dl/artifact-42",
			class: ClassDownloadsPublic, upstream: UpstreamMirrors, quota: string(ClassDownloadsPublic),
		},
		{
			name: "downloads dl head nested", method: "HEAD", path: "/dl/artifact/extra",
			class: ClassDownloadsPublic, upstream: UpstreamMirrors, quota: string(ClassDownloadsPublic),
		},
		{
			name: "downloads resolve", method: "GET", path: "/v1/downloads/resolve",
			class: ClassDownloadsPublic, upstream: UpstreamMirrors, quota: string(ClassDownloadsPublic),
		},
		{
			name: "mirrors agent any method", method: "POST", path: "/v1/mirror-agent/heartbeat",
			class: ClassMirrorsAgent, upstream: UpstreamMirrors, quota: string(ClassMirrorsAgent),
		},
		{
			name: "mirrors agent nested put", method: "PUT", path: "/v1/mirror-agent/manifest/extra",
			class: ClassMirrorsAgent, upstream: UpstreamMirrors, quota: string(ClassMirrorsAgent),
		},
		{
			name: "security feed get", method: "GET", path: "/v1/security/feed",
			class: ClassSecurityPublic, upstream: UpstreamSecurity, flags: FlagCORS, quota: string(ClassSecurityPublic),
		},
		{
			name: "security feed head", method: "HEAD", path: "/v1/security/feed",
			class: ClassSecurityPublic, upstream: UpstreamSecurity, flags: FlagCORS, quota: string(ClassSecurityPublic),
		},
		{
			name: "security feed options", method: "OPTIONS", path: "/v1/security/feed",
			class: ClassSecurityPublic, upstream: UpstreamSecurity, flags: FlagCORS, quota: string(ClassSecurityPublic),
		},
		{
			name: "security admin advisories", method: "GET", path: "/v1/admin/security/advisories",
			class: ClassSecurityAdmin, upstream: UpstreamSecurity, flags: FlagAdminRequired, quota: string(ClassSecurityAdmin),
		},
		{
			name: "security admin revoke any method", method: "DELETE", path: "/v1/admin/security/advisories/adv-1/revoke",
			class: ClassSecurityAdmin, upstream: UpstreamSecurity, flags: FlagAdminRequired, quota: string(ClassSecurityAdmin),
		},
		{
			name: "security admin rules nested", method: "PATCH", path: "/v1/admin/security/rules/rule-1",
			class: ClassSecurityAdmin, upstream: UpstreamSecurity, flags: FlagAdminRequired, quota: string(ClassSecurityAdmin),
		},
		{
			name: "news feed", method: "GET", path: "/v1/news/feed",
			class: ClassNewsPublic, upstream: UpstreamNews, flags: FlagCORS, quota: string(ClassNewsPublic),
		},
		{
			name: "news article", method: "HEAD", path: "/v1/news/articles/art-1",
			class: ClassNewsPublic, upstream: UpstreamNews, flags: FlagCORS, quota: string(ClassNewsPublic),
		},
		{
			name: "news changes options", method: "OPTIONS", path: "/v1/news/changes",
			class: ClassNewsPublic, upstream: UpstreamNews, flags: FlagCORS, quota: string(ClassNewsPublic),
		},
		{
			name: "analytics overview", method: "GET", path: "/v1/admin/analytics/overview",
			class: ClassAnalyticsAdmin, upstream: UpstreamAnalytics, flags: FlagAdminRequired, quota: string(ClassAnalyticsAdmin),
		},
		{
			name: "analytics any method nested", method: "POST", path: "/v1/admin/analytics/breakdown/extra",
			class: ClassAnalyticsAdmin, upstream: UpstreamAnalytics, flags: FlagAdminRequired, quota: string(ClassAnalyticsAdmin),
		},
		{
			name: "mirrors admin list", method: "GET", path: "/v1/admin/mirrors",
			class: ClassMirrorsAdmin, upstream: UpstreamMirrors, flags: FlagAdminRequired, quota: string(ClassMirrorsAdmin),
		},
		{
			name: "mirrors admin rotate token", method: "POST", path: "/v1/admin/mirrors/mir-1/token/rotate",
			class: ClassMirrorsAdmin, upstream: UpstreamMirrors, flags: FlagAdminRequired, quota: string(ClassMirrorsAdmin),
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Classify(tc.method, "", tc.path)
			if got.Outcome != OutcomeMatched {
				t.Fatalf("Classify(%s, %s).Outcome = %v, want matched", tc.method, tc.path, got.Outcome)
			}
			if got.Class != tc.class {
				t.Errorf("Class = %q, want %q", got.Class, tc.class)
			}
			if got.Upstream != tc.upstream {
				t.Errorf("Upstream = %q, want %q", got.Upstream, tc.upstream)
			}
			if got.Flags != tc.flags {
				t.Errorf("Flags = %v, want %v", got.Flags, tc.flags)
			}
			if got.Quota() != tc.quota {
				t.Errorf("Quota = %q, want %q", got.Quota(), tc.quota)
			}
			if len(got.Allow) != 0 {
				t.Errorf("Allow = %v, want empty for matched result", got.Allow)
			}
		})
	}
}

func TestClassifyNotFound(t *testing.T) {
	t.Parallel()

	paths := []string{
		"/",
		"",
		"/api/public/announcements/extra",
		"/api/public/announcements/",
		"/v1/admin/announcements/foo/unknown",
		"/v1/admin/announcements/",
		"/internal/health",
		"/internal/metrics",
		"/internal/anything/nested",
		"/internal",
		"/v1/admin/security",
		"/v1/unknown",
		"/api/unknown",
		"/dist",
		"/dl",
		"/v1/news",
		"/v1/mirror-agent",
		"/api/downloads",
		"/latest/extra",
		"/api/versions/1/2",
	}

	for _, path := range paths {
		path := path
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			for _, method := range []string{"GET", "POST", "OPTIONS"} {
				got := Classify(method, "", path)
				if got.Outcome != OutcomeNotFound {
					t.Errorf("Classify(%s, %q) = %+v, want not found", method, path, got)
				}
			}
		})
	}
}

func TestClassifyMethodNotAllowed(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		method string
		path   string
		allow  []string
		flags  Flags
	}{
		{
			name: "announcements public post", method: "POST", path: "/api/public/announcements",
			allow: []string{"GET", "HEAD", "OPTIONS"}, flags: FlagCORS,
		},
		{
			name: "latest delete", method: "DELETE", path: "/latest",
			allow: []string{"GET", "HEAD"},
		},
		{
			name: "versions options", method: "OPTIONS", path: "/api/versions",
			allow: []string{"GET", "HEAD"},
		},
		{
			name: "downloads nested get only options allowed", method: "GET", path: "/api/downloads/a/b",
			allow: []string{"OPTIONS"},
		},
		{
			name: "updates check post", method: "POST", path: "/v1/updates/check",
			allow: []string{"GET", "HEAD"}, flags: FlagUpdateCheck,
		},
		{
			name: "updates notices post", method: "POST", path: "/v1/updates/notices",
			allow: []string{"GET", "HEAD"},
		},
		{
			name: "updates recheck get", method: "GET", path: "/v1/updates/recheck",
			allow: []string{"POST"}, flags: FlagUpdateCheck,
		},
		{
			name: "webhooks github get", method: "GET", path: "/api/webhooks/github",
			allow: []string{"POST"},
		},
		{
			name: "webhook release get", method: "GET", path: "/api/webhook/release",
			allow: []string{"POST"},
		},
		{
			name: "assets post", method: "POST", path: "/dist/1.0.0/app.exe",
			allow: []string{"GET", "HEAD", "OPTIONS"}, flags: FlagCloudflareOnly,
		},
		{
			name: "downloads resolve post", method: "POST", path: "/v1/downloads/resolve",
			allow: []string{"GET", "HEAD"},
		},
		{
			name: "dl post", method: "POST", path: "/dl/artifact-1",
			allow: []string{"GET", "HEAD"},
		},
		{
			name: "security feed post", method: "POST", path: "/v1/security/feed",
			allow: []string{"GET", "HEAD", "OPTIONS"}, flags: FlagCORS,
		},
		{
			name: "news post", method: "POST", path: "/v1/news/feed",
			allow: []string{"GET", "HEAD", "OPTIONS"}, flags: FlagCORS,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Classify(tc.method, "", tc.path)
			if got.Outcome != OutcomeMethodNotAllowed {
				t.Fatalf("Classify(%s, %q).Outcome = %v, want method not allowed", tc.method, tc.path, got.Outcome)
			}
			if !reflect.DeepEqual(got.Allow, tc.allow) {
				t.Errorf("Allow = %v, want %v", got.Allow, tc.allow)
			}
			if got.Flags != tc.flags {
				t.Errorf("Flags = %v, want %v", got.Flags, tc.flags)
			}
			if got.Class != "" || got.Upstream != "" {
				t.Errorf("Class/Upstream = %q/%q, want empty for 405", got.Class, got.Upstream)
			}
		})
	}
}

func TestAllowIsSortedUnion(t *testing.T) {
	t.Parallel()
	got := Classify("POST", "", "/v1/news/feed")
	if got.Outcome != OutcomeMethodNotAllowed {
		t.Fatalf("Outcome = %v, want method not allowed", got.Outcome)
	}
	want := []string{"GET", "HEAD", "OPTIONS"}
	if !reflect.DeepEqual(got.Allow, want) {
		t.Fatalf("Allow = %v, want %v", got.Allow, want)
	}
}

func TestRulesCopyAndCoverage(t *testing.T) {
	t.Parallel()

	rules := Rules()
	if len(rules) == 0 {
		t.Fatal("Rules() returned no rules")
	}
	// Mutating the returned copy must not affect the compiled table.
	var newsRule *Rule
	for i := range rules {
		if rules[i].Class == ClassNewsPublic {
			newsRule = &rules[i]
			break
		}
	}
	if newsRule == nil {
		t.Fatal("Rules() is missing the news.public rule")
	}
	original := newsRule.Patterns[0]
	newsRule.Patterns[0] = "/mutated"
	if got := Classify("GET", "", original); got.Outcome != OutcomeMatched {
		t.Fatalf("mutating Rules() result changed compiled table: %+v", got)
	}

	seenClasses := make(map[RouteClass]bool)
	seenUpstreams := make(map[Upstream]bool)
	for _, rule := range rules {
		seenClasses[rule.Class] = true
		seenUpstreams[rule.Upstream] = true
		if len(rule.Patterns) == 0 {
			t.Errorf("rule %s has no patterns", rule.Class)
		}
		for _, method := range rule.Methods {
			if method == "" || method != upper(method) {
				t.Errorf("rule %s has invalid method %q", rule.Class, method)
			}
		}
	}

	allClasses := []RouteClass{
		ClassAnnouncementsPublic,
		ClassAnnouncementsAdmin,
		ClassUpdatesPublic,
		ClassUpdatesAdmin,
		ClassUpdatesWebhook,
		ClassAssetsDownload,
		ClassDownloadsPublic,
		ClassMirrorsAgent,
		ClassMirrorsAdmin,
		ClassSecurityPublic,
		ClassSecurityAdmin,
		ClassNewsPublic,
		ClassAnalyticsAdmin,
		ClassAdminUI,
	}
	for _, class := range allClasses {
		if !seenClasses[class] {
			t.Errorf("class %s is missing from the route table", class)
		}
	}
	allUpstreams := []Upstream{
		UpstreamAnnouncements,
		UpstreamUpdates,
		UpstreamAssets,
		UpstreamMirrors,
		UpstreamSecurity,
		UpstreamNews,
		UpstreamAnalytics,
		UpstreamAxoadmin,
	}
	for _, upstream := range allUpstreams {
		if !seenUpstreams[upstream] {
			t.Errorf("upstream %s is missing from the route table", upstream)
		}
	}
}

func TestNormalizeHost(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"ADMIN.AXLMC.ORG":              "admin.axlmc.org",
		"admin.axlmc.org:443":          "admin.axlmc.org",
		"admin.axlmc.org.":             "admin.axlmc.org",
		"admin.axlmc.org.:8443":        "admin.axlmc.org",
		"  Admin-New.Axlmc.Org:8080  ": "admin-new.axlmc.org",
		"":                             "",
		"   ":                          "",
		"[2001:db8::1]:8080":           "2001:db8::1",
	}
	for input, want := range cases {
		if got := NormalizeHost(input); got != want {
			t.Errorf("NormalizeHost(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestClassifyAdminUIHostPrecedence(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		method   string
		host     string
		path     string
		class    RouteClass
		upstream Upstream
		flags    Flags
	}{
		{
			name: "admin host wins over updates admin path", method: "POST", host: "admin.axlmc.org", path: "/api/admin/updates/foo",
			class: ClassAdminUI, upstream: UpstreamAxoadmin,
		},
		{
			name: "api host keeps updates admin", method: "POST", host: "api.axlmc.org", path: "/api/admin/updates/foo",
			class: ClassUpdatesAdmin, upstream: UpstreamUpdates, flags: FlagAdminRequired,
		},
		{
			name: "admin-new host public announcements path", method: "GET", host: "admin-new.axlmc.org", path: "/api/public/announcements",
			class: ClassAdminUI, upstream: UpstreamAxoadmin,
		},
		{
			name: "admin host any method and path", method: "DELETE", host: "admin.axlmc.org", path: "/internal/metrics",
			class: ClassAdminUI, upstream: UpstreamAxoadmin,
		},
		{
			name: "admin host with uppercase port and trailing dot", method: "OPTIONS", host: "ADMIN.AXLMC.ORG.:8443", path: "/latest",
			class: ClassAdminUI, upstream: UpstreamAxoadmin,
		},
		{
			name: "non-admin host keeps path rules", method: "GET", host: "api.axlmc.org", path: "/api/public/announcements",
			class: ClassAnnouncementsPublic, upstream: UpstreamAnnouncements, flags: FlagCORS,
		},
		{
			name: "suffix lookalike host is not admin", method: "GET", host: "notadmin.axlmc.org", path: "/latest",
			class: ClassUpdatesPublic, upstream: UpstreamUpdates,
		},
		{
			name: "empty host keeps path rules", method: "GET", host: "", path: "/v1/security/feed",
			class: ClassSecurityPublic, upstream: UpstreamSecurity, flags: FlagCORS,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Classify(tc.method, tc.host, tc.path)
			if got.Outcome != OutcomeMatched {
				t.Fatalf("Classify(%s, %q, %s).Outcome = %v, want matched", tc.method, tc.host, tc.path, got.Outcome)
			}
			if got.Class != tc.class {
				t.Errorf("Class = %q, want %q", got.Class, tc.class)
			}
			if got.Upstream != tc.upstream {
				t.Errorf("Upstream = %q, want %q", got.Upstream, tc.upstream)
			}
			if got.Flags != tc.flags {
				t.Errorf("Flags = %v, want %v", got.Flags, tc.flags)
			}
		})
	}
}

func TestClassifyAdminUIQuotaAndHostOverride(t *testing.T) {
	t.Parallel()

	got := Classify("POST", "admin.axlmc.org", "/api/admin/updates/foo")
	if got.Quota() != string(ClassAdminUI) {
		t.Errorf("Quota = %q, want %q", got.Quota(), string(ClassAdminUI))
	}
	if got.Quota() == string(ClassUpdatesAdmin) {
		t.Errorf("Quota unexpectedly equals updates.admin")
	}
	upstream, ok := ClassUpstream(ClassAdminUI)
	if !ok || upstream != UpstreamAxoadmin {
		t.Errorf("ClassUpstream(admin.ui) = %q, %v; want axoadmin, true", upstream, ok)
	}

	classifier, err := NewClassifier([]string{"Ops.Example.com:443", "ops.example.com."})
	if err != nil {
		t.Fatalf("NewClassifier: %v", err)
	}
	custom := classifier.Classify("GET", "ops.example.com", "/latest")
	if custom.Class != ClassAdminUI || custom.Upstream != UpstreamAxoadmin {
		t.Errorf("custom admin host = %+v, want admin.ui/axoadmin", custom)
	}
	// The default hosts no longer match when overridden.
	defaultHost := classifier.Classify("GET", "admin.axlmc.org", "/latest")
	if defaultHost.Class != ClassUpdatesPublic {
		t.Errorf("overridden default host class = %q, want updates.public", defaultHost.Class)
	}
	if _, err := NewClassifier([]string{""}); err == nil {
		t.Error("NewClassifier with empty host succeeded, want error")
	}
}

func TestAllClassesAndUpstreams(t *testing.T) {
	t.Parallel()

	classes := AllClasses()
	if len(classes) != 14 {
		t.Errorf("AllClasses() returned %d classes, want 14: %v", len(classes), classes)
	}
	hasAdminUI := false
	for _, class := range classes {
		if class == ClassAdminUI {
			hasAdminUI = true
		}
		if _, ok := ClassUpstream(class); !ok {
			t.Errorf("ClassUpstream(%q) not found", class)
		}
	}
	if !hasAdminUI {
		t.Error("AllClasses() is missing admin.ui")
	}
	upstreams := AllUpstreams()
	if len(upstreams) != 8 {
		t.Errorf("AllUpstreams() returned %d upstreams, want 8: %v", len(upstreams), upstreams)
	}
	if !IsUpstream(UpstreamAxoadmin) {
		t.Error("IsUpstream(axoadmin) = false, want true")
	}
	if IsUpstream("sponsors") {
		t.Error("IsUpstream(sponsors) = true, want false")
	}
}

func upper(s string) string {
	out := []byte(s)
	for i, b := range out {
		if b >= 'a' && b <= 'z' {
			out[i] = b - 'a' + 'A'
		}
	}
	return string(out)
}

func TestCompileRejectsInvalidRules(t *testing.T) {
	t.Parallel()

	validRule := func() Rule {
		return Rule{
			Class:    ClassSecurityPublic,
			Upstream: UpstreamSecurity,
			Patterns: []string{"/v1/security/feed"},
			Methods:  []string{"GET"},
		}
	}

	cases := []struct {
		name   string
		mutate func(*Rule)
	}{
		{name: "empty class", mutate: func(r *Rule) { r.Class = "" }},
		{name: "empty upstream", mutate: func(r *Rule) { r.Upstream = "" }},
		{name: "no patterns", mutate: func(r *Rule) { r.Patterns = nil }},
		{name: "lowercase method", mutate: func(r *Rule) { r.Methods = []string{"get"} }},
		{name: "pattern without leading slash", mutate: func(r *Rule) { r.Patterns = []string{"v1/security"} }},
		{name: "wildcard not trailing", mutate: func(r *Rule) { r.Patterns = []string{"/v1/*/feed"} }},
		{name: "parameter with wildcard", mutate: func(r *Rule) { r.Patterns = []string{"/v1/{id}*"} }},
		{name: "malformed parameter", mutate: func(r *Rule) { r.Patterns = []string{"/v1/{id"} }},
		{name: "invalid host", mutate: func(r *Rule) { r.Hosts = []string{"/bad"} }},
		{name: "empty parameter", mutate: func(r *Rule) { r.Patterns = []string{"/v1/{}"} }},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rule := validRule()
			tc.mutate(&rule)
			if _, err := compile([]Rule{rule}); err == nil {
				t.Fatalf("compile accepted invalid rule %+v", rule)
			}
		})
	}

	if _, err := compile([]Rule{validRule()}); err != nil {
		t.Fatalf("compile rejected valid rule: %v", err)
	}
}

func TestMatchPatternEdgeCases(t *testing.T) {
	t.Parallel()

	patterns := []struct {
		pattern string
		path    string
		want    bool
	}{
		{"/api/versions/{version}", "/api/versions/1.2.3", true},
		{"/api/versions/{version}", "/api/versions/1.2.3/extra", false},
		{"/api/versions/{version}", "/api/versions/", false},
		{"/api/versions/{version}", "/api/versions", false},
		{"/dist/*", "/dist/a", true},
		{"/dist/*", "/dist/a/b", true},
		{"/dist/*", "/dist/", true},
		{"/dist/*", "/dist", false},
		{"/v1/admin/versions*", "/v1/admin/versions", true},
		{"/v1/admin/versions*", "/v1/admin/versions/1.0.0", true},
		{"/v1/admin/versions*", "/v1/admin/version", false},
		{"/", "/", true},
		{"/", "/x", false},
	}

	for _, tc := range patterns {
		cp, err := compilePattern(tc.pattern)
		if err != nil {
			t.Fatalf("compilePattern(%q): %v", tc.pattern, err)
		}
		if got := cp.match(tc.path); got != tc.want {
			t.Errorf("pattern %q match %q = %v, want %v", tc.pattern, tc.path, got, tc.want)
		}
	}
}
