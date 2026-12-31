// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package routes implements the declarative gateway routing table. It maps an
// incoming HTTP method and path to a route class, the owning upstream service
// and per-class gateway flags, or to a not-found / method-not-allowed result.
package routes

import (
	"fmt"
	"sort"
	"strings"
)

// RouteClass identifies a bounded-cardinality gateway route class. The values
// are used as the route_class label in logs and metrics and as the base name
// of per-class rate limits.
type RouteClass string

// Route classes.
const (
	ClassAnnouncementsPublic RouteClass = "announcements.public"
	ClassAnnouncementsAdmin  RouteClass = "announcements.admin"
	ClassUpdatesPublic       RouteClass = "updates.public"
	ClassUpdatesAdmin        RouteClass = "updates.admin"
	ClassUpdatesWebhook      RouteClass = "updates.webhook"
	ClassAssetsDownload      RouteClass = "assets.download"
	ClassDownloadsPublic     RouteClass = "downloads.public"
	ClassMirrorsAgent        RouteClass = "mirrors.agent"
	ClassMirrorsAdmin        RouteClass = "mirrors.admin"
	ClassSecurityPublic      RouteClass = "security.public"
	ClassSecurityAdmin       RouteClass = "security.admin"
	ClassNewsPublic          RouteClass = "news.public"
	ClassAnalyticsAdmin      RouteClass = "analytics.admin"
)

// Upstream identifies an owning backend service.
type Upstream string

// Upstream service names.
const (
	UpstreamAnnouncements Upstream = "announcements"
	UpstreamUpdates       Upstream = "updates"
	UpstreamAssets        Upstream = "assets"
	UpstreamMirrors       Upstream = "mirrors"
	UpstreamSecurity      Upstream = "security"
	UpstreamNews          Upstream = "news"
	UpstreamAnalytics     Upstream = "analytics"
)

// QuotaUpdatesCheck is the rate-limit quota used by update-check traffic
// (/v1/updates/check and /v1/updates/recheck). It is separate from the
// updates.public quota so an exhausted check quota never blocks other public
// update endpoints such as /latest.
const QuotaUpdatesCheck = "updates.check"

// Flags describes gateway-level handling required for a route class.
type Flags uint32

// Route flags.
const (
	// FlagAdminRequired requires a non-empty Authorization: Bearer header at
	// the gateway. Token/JWT verification is the upstream's responsibility.
	FlagAdminRequired Flags = 1 << iota
	// FlagCORS marks a CORS-public class: responses carry
	// Access-Control-Allow-Origin: * and preflight requests are answered at
	// the gateway.
	FlagCORS
	// FlagCloudflareOnly applies the Cloudflare-only origin gate when enabled.
	FlagCloudflareOnly
	// FlagUpdateCheck routes the request through the dedicated update-check
	// rate-limit quota keyed by X-Axl-Install-Id or the resolved client IP.
	FlagUpdateCheck
)

// Has reports whether all bits in flag are set.
func (f Flags) Has(flag Flags) bool {
	return f&flag == flag
}

// Rule is one declarative routing rule. Patterns are matched against the
// request path exactly: a "{name}" segment matches one non-empty path segment,
// and a trailing "*" matches the remaining path (possibly empty). Rules are
// evaluated in table order. A nil/empty Methods slice means any method.
type Rule struct {
	Class    RouteClass
	Upstream Upstream
	Patterns []string
	Methods  []string
	Flags    Flags
}

// Outcome is the result kind of Classify.
type Outcome uint8

// Classification outcomes.
const (
	OutcomeNotFound Outcome = iota
	OutcomeMatched
	OutcomeMethodNotAllowed
)

// Result is the outcome of classifying a request.
type Result struct {
	Outcome  Outcome
	Class    RouteClass
	Upstream Upstream
	Flags    Flags
	// Allow lists the sorted declared methods across every rule whose path
	// pattern matches, and is populated only for OutcomeMethodNotAllowed.
	Allow []string
}

// Quota returns the rate-limit quota name for a matched result.
func (r Result) Quota() string {
	if r.Flags.Has(FlagUpdateCheck) {
		return QuotaUpdatesCheck
	}
	return string(r.Class)
}

var routeTable = []Rule{
	{
		Class:    ClassAnnouncementsPublic,
		Upstream: UpstreamAnnouncements,
		Patterns: []string{"/api/public/announcements", "/v1/announcements"},
		Methods:  []string{"GET", "HEAD", "OPTIONS"},
		Flags:    FlagCORS,
	},
	{
		Class:    ClassAnnouncementsAdmin,
		Upstream: UpstreamAnnouncements,
		Patterns: []string{
			"/v1/admin/announcements",
			"/v1/admin/announcements/{id}",
			"/v1/admin/announcements/{id}/publish",
			"/v1/admin/announcements/{id}/withdraw",
		},
		Flags: FlagAdminRequired,
	},
	{
		Class:    ClassUpdatesPublic,
		Upstream: UpstreamUpdates,
		Patterns: []string{
			"/api/health",
			"/latest",
			"/api/versions",
			"/api/versions/{version}",
		},
		Methods: []string{"GET", "HEAD"},
	},
	{
		Class:    ClassUpdatesPublic,
		Upstream: UpstreamUpdates,
		Patterns: []string{
			"/api/downloads/latest",
			"/api/downloads/{version}",
		},
		Methods: []string{"GET", "HEAD", "OPTIONS"},
	},
	{
		Class:    ClassUpdatesPublic,
		Upstream: UpstreamUpdates,
		Patterns: []string{"/api/downloads/*"},
		Methods:  []string{"OPTIONS"},
	},
	{
		Class:    ClassUpdatesPublic,
		Upstream: UpstreamUpdates,
		Patterns: []string{"/v1/updates/check"},
		Methods:  []string{"GET", "HEAD"},
		Flags:    FlagUpdateCheck,
	},
	{
		Class:    ClassUpdatesPublic,
		Upstream: UpstreamUpdates,
		Patterns: []string{"/v1/updates/notices"},
		Methods:  []string{"GET", "HEAD"},
	},
	{
		Class:    ClassUpdatesPublic,
		Upstream: UpstreamUpdates,
		Patterns: []string{"/v1/updates/recheck"},
		Methods:  []string{"POST"},
		Flags:    FlagUpdateCheck,
	},
	{
		Class:    ClassUpdatesAdmin,
		Upstream: UpstreamUpdates,
		Patterns: []string{"/api/admin/*", "/v1/admin/versions*", "/v1/admin/min-supported*"},
		Flags:    FlagAdminRequired,
	},
	{
		Class:    ClassUpdatesWebhook,
		Upstream: UpstreamUpdates,
		Patterns: []string{"/api/webhook/release", "/api/webhooks/github"},
		Methods:  []string{"POST"},
	},
	{
		Class:    ClassAssetsDownload,
		Upstream: UpstreamAssets,
		Patterns: []string{"/dist/*"},
		Methods:  []string{"GET", "HEAD", "OPTIONS"},
		Flags:    FlagCloudflareOnly,
	},
	{
		Class:    ClassDownloadsPublic,
		Upstream: UpstreamMirrors,
		Patterns: []string{"/dl/*", "/v1/downloads/resolve"},
		Methods:  []string{"GET", "HEAD"},
	},
	{
		Class:    ClassMirrorsAgent,
		Upstream: UpstreamMirrors,
		Patterns: []string{"/v1/mirror-agent/*"},
	},
	{
		Class:    ClassMirrorsAdmin,
		Upstream: UpstreamMirrors,
		Patterns: []string{"/v1/admin/mirrors*"},
		Flags:    FlagAdminRequired,
	},
	{
		Class:    ClassSecurityPublic,
		Upstream: UpstreamSecurity,
		Patterns: []string{"/v1/security/feed"},
		Methods:  []string{"GET", "HEAD", "OPTIONS"},
		Flags:    FlagCORS,
	},
	{
		Class:    ClassSecurityAdmin,
		Upstream: UpstreamSecurity,
		Patterns: []string{"/v1/admin/security/*"},
		Flags:    FlagAdminRequired,
	},
	{
		Class:    ClassNewsPublic,
		Upstream: UpstreamNews,
		Patterns: []string{"/v1/news/*"},
		Methods:  []string{"GET", "HEAD", "OPTIONS"},
		Flags:    FlagCORS,
	},
	{
		Class:    ClassAnalyticsAdmin,
		Upstream: UpstreamAnalytics,
		Patterns: []string{"/v1/admin/analytics/*"},
		Flags:    FlagAdminRequired,
	},
}

// Rules returns a copy of the ordered declarative routing table.
func Rules() []Rule {
	out := make([]Rule, len(routeTable))
	for i, rule := range routeTable {
		out[i] = Rule{
			Class:    rule.Class,
			Upstream: rule.Upstream,
			Patterns: append([]string(nil), rule.Patterns...),
			Methods:  append([]string(nil), rule.Methods...),
			Flags:    rule.Flags,
		}
	}
	return out
}

type patternSegment struct {
	param   bool
	literal string
}

type compiledPattern struct {
	isWildcard bool
	prefix     string
	segments   []patternSegment
}

type compiledRule struct {
	rule      Rule
	patterns  []compiledPattern
	anyMethod bool
	methods   map[string]struct{}
}

var compiledRules = mustCompile(routeTable)

func mustCompile(rules []Rule) []compiledRule {
	compiled, err := compile(rules)
	if err != nil {
		panic("routes: invalid routing table: " + err.Error())
	}
	return compiled
}

func compile(rules []Rule) ([]compiledRule, error) {
	out := make([]compiledRule, 0, len(rules))
	for i, rule := range rules {
		if rule.Class == "" {
			return nil, fmt.Errorf("rule %d: empty class", i)
		}
		if rule.Upstream == "" {
			return nil, fmt.Errorf("rule %d: empty upstream", i)
		}
		if len(rule.Patterns) == 0 {
			return nil, fmt.Errorf("rule %d (%s): no patterns", i, rule.Class)
		}
		cr := compiledRule{rule: rule, anyMethod: len(rule.Methods) == 0}
		if !cr.anyMethod {
			cr.methods = make(map[string]struct{}, len(rule.Methods))
			for _, method := range rule.Methods {
				if method == "" || strings.ToUpper(method) != method {
					return nil, fmt.Errorf("rule %d (%s): invalid method %q", i, rule.Class, method)
				}
				cr.methods[method] = struct{}{}
			}
		}
		for _, pattern := range rule.Patterns {
			cp, err := compilePattern(pattern)
			if err != nil {
				return nil, fmt.Errorf("rule %d (%s): %w", i, rule.Class, err)
			}
			cr.patterns = append(cr.patterns, cp)
		}
		out = append(out, cr)
	}
	return out, nil
}

func compilePattern(pattern string) (compiledPattern, error) {
	if !strings.HasPrefix(pattern, "/") {
		return compiledPattern{}, fmt.Errorf("pattern %q must start with /", pattern)
	}
	if strings.HasSuffix(pattern, "*") {
		prefix := pattern[:len(pattern)-1]
		if strings.ContainsAny(prefix, "*{}") {
			return compiledPattern{}, fmt.Errorf("pattern %q has an unsupported wildcard", pattern)
		}
		if prefix == "" {
			return compiledPattern{}, fmt.Errorf("pattern %q has an empty wildcard prefix", pattern)
		}
		return compiledPattern{isWildcard: true, prefix: prefix}, nil
	}

	if pattern == "/" {
		return compiledPattern{segments: []patternSegment{{literal: ""}}}, nil
	}
	parts := strings.Split(pattern[1:], "/")
	segments := make([]patternSegment, 0, len(parts))
	for _, part := range parts {
		switch {
		case strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}") && len(part) > 2:
			if strings.ContainsAny(part[1:len(part)-1], "{}") {
				return compiledPattern{}, fmt.Errorf("pattern %q has a malformed parameter", pattern)
			}
			segments = append(segments, patternSegment{param: true})
		case strings.ContainsAny(part, "{}*"):
			return compiledPattern{}, fmt.Errorf("pattern %q has an unsupported segment %q", pattern, part)
		default:
			segments = append(segments, patternSegment{literal: part})
		}
	}
	return compiledPattern{segments: segments}, nil
}

func (p compiledPattern) match(path string) bool {
	if p.isWildcard {
		return strings.HasPrefix(path, p.prefix)
	}
	if path == "/" {
		return len(p.segments) == 1 && !p.segments[0].param && p.segments[0].literal == ""
	}
	if !strings.HasPrefix(path, "/") {
		return false
	}
	rest := path[1:]
	for i, seg := range p.segments {
		var current string
		if i == len(p.segments)-1 {
			if strings.IndexByte(rest, '/') >= 0 {
				return false
			}
			current = rest
			rest = ""
		} else {
			idx := strings.IndexByte(rest, '/')
			if idx < 0 {
				return false
			}
			current = rest[:idx]
			rest = rest[idx+1:]
		}
		if seg.param {
			if current == "" {
				return false
			}
		} else if current != seg.literal {
			return false
		}
	}
	return rest == ""
}

func (cr compiledRule) matchesPath(path string) bool {
	for _, p := range cr.patterns {
		if p.match(path) {
			return true
		}
	}
	return false
}

func (cr compiledRule) allowsMethod(method string) bool {
	if cr.anyMethod {
		return true
	}
	_, ok := cr.methods[method]
	return ok
}

// Classify matches method and path against the ordered routing table.
//
// The first rule whose pattern matches the path and whose method set allows
// method wins. When a path matches at least one rule but no rule allows the
// method, OutcomeMethodNotAllowed is returned with Allow containing the sorted
// union of the declared methods across all rules matching that path. Paths
// that match no rule (including /internal/*) yield OutcomeNotFound.
func Classify(method, path string) Result {
	var (
		allowed  map[string]struct{}
		allowAny bool
		flags    Flags
	)
	for _, cr := range compiledRules {
		if !cr.matchesPath(path) {
			continue
		}
		if cr.allowsMethod(method) {
			return Result{
				Outcome:  OutcomeMatched,
				Class:    cr.rule.Class,
				Upstream: cr.rule.Upstream,
				Flags:    cr.rule.Flags,
			}
		}
		flags |= cr.rule.Flags
		if cr.anyMethod {
			allowAny = true
			continue
		}
		if allowed == nil {
			allowed = make(map[string]struct{}, len(cr.methods))
		}
		for m := range cr.methods {
			allowed[m] = struct{}{}
		}
	}
	if len(allowed) == 0 && !allowAny {
		return Result{Outcome: OutcomeNotFound}
	}
	allow := make([]string, 0, len(allowed))
	for m := range allowed {
		allow = append(allow, m)
	}
	sort.Strings(allow)
	return Result{Outcome: OutcomeMethodNotAllowed, Flags: flags, Allow: allow}
}
