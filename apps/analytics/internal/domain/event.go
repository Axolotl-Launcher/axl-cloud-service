// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package domain defines the analytics event contract, validation, privacy
// derivations (daily rotating hashes), inconsistency heuristics and report
// window helpers.
package domain

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Batch and field limits from the internal event contract.
const (
	MaxEventsPerBatch      = 500
	MaxInconsistencyReason = 10

	maxServiceLen         = 64
	maxRouteClassLen      = 64
	maxSourceLen          = 64
	maxLauncherVersionLen = 64
	maxChannelLen         = 32
	maxPlatformLen        = 32
	maxArchLen            = 32
	maxPackageKindLen     = 64
	maxUserAgentLen       = 512
	maxClientIPLen        = 64
	maxInstallIDLen       = 128
	maxRequestIDLen       = 128
	maxUpstreamLen        = 64
	maxErrorCodeLen       = 64
	maxReasonLen          = 64

	DefaultOutcome           = "ok"
	FutureSkewTolerance      = 24 * time.Hour
	maxEventTimeLayout       = time.RFC3339
	dayLayout                = "2006-01-02"
	reasonPlatformUAMismatch = "platform_ua_mismatch"
	reasonMissingCheckFields = "missing_check_fields"
	reasonUnknownSource      = "unknown_source"
	reasonInvalidVersion     = "invalid_launcher_version"
)

// Known route classes accepted at ingest.
const (
	RouteUpdateCheck       = "update_check"
	RouteDownloadResolve   = "download_resolve"
	RouteDownloadFetch     = "download_fetch"
	RouteSecurityFetch     = "security_fetch"
	RouteAnnouncementFetch = "announcement_fetch"
	RouteNewsFetch         = "news_fetch"
	RouteAdmin             = "admin"
	RouteWebhook           = "webhook"
	RouteOther             = "other"
)

var routeClasses = []string{
	RouteUpdateCheck,
	RouteDownloadResolve,
	RouteDownloadFetch,
	RouteSecurityFetch,
	RouteAnnouncementFetch,
	RouteNewsFetch,
	RouteAdmin,
	RouteWebhook,
	RouteOther,
}

var routeClassSet = func() map[string]struct{} {
	out := make(map[string]struct{}, len(routeClasses))
	for _, c := range routeClasses {
		out[c] = struct{}{}
	}
	return out
}()

var outcomes = []string{"ok", "not_modified", "invalid", "rejected", "rate_limited", "error"}

var outcomeSet = func() map[string]struct{} {
	out := make(map[string]struct{}, len(outcomes))
	for _, o := range outcomes {
		out[o] = struct{}{}
	}
	return out
}()

// AllowedSources is the source allowlist used by the inconsistency check.
var AllowedSources = map[string]struct{}{
	"auto": {}, "manual": {}, "website": {}, "mirror": {}, "cli": {},
	"browser": {}, "tool": {}, "unknown": {}, "healthcheck": {},
}

var semverLike = regexp.MustCompile(`^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

// KnownRouteClasses returns the accepted route classes.
func KnownRouteClasses() []string { return append([]string(nil), routeClasses...) }

// KnownOutcomes returns the accepted outcomes.
func KnownOutcomes() []string { return append([]string(nil), outcomes...) }

// IsKnownRouteClass reports whether value is an accepted route class.
func IsKnownRouteClass(value string) bool {
	_, ok := routeClassSet[value]
	return ok
}

// IsKnownOutcome reports whether value is an accepted outcome.
func IsKnownOutcome(value string) bool {
	_, ok := outcomeSet[value]
	return ok
}

// IsFailureOutcome reports whether an outcome counts as a failure in rollups
// (anything other than ok and not_modified).
func IsFailureOutcome(outcome string) bool {
	return outcome != "ok" && outcome != "not_modified"
}

// Event is a validated, enriched analytics event. The raw install_id is never
// part of this structure; only InstallIDHash is retained.
type Event struct {
	ID                   int64     `json:"id"`
	OccurredAt           time.Time `json:"occurred_at"`
	Service              string    `json:"service"`
	RouteClass           string    `json:"route_class"`
	Outcome              string    `json:"outcome"`
	Status               *int      `json:"status"`
	LatencyMS            *float64  `json:"latency_ms"`
	Bytes                int64     `json:"bytes"`
	Source               string    `json:"source"`
	LauncherVersion      string    `json:"launcher_version"`
	Channel              string    `json:"channel"`
	Platform             string    `json:"platform"`
	Arch                 string    `json:"arch"`
	PackageKind          string    `json:"package_kind"`
	Priority             bool      `json:"priority"`
	UserAgent            string    `json:"user_agent"`
	ClientIP             string    `json:"client_ip"`
	UserAgentClass       string    `json:"user_agent_class"`
	IPHashDaily          string    `json:"ip_hash_daily"`
	InstallIDHash        string    `json:"install_id_hash"`
	Inconsistent         bool      `json:"inconsistent"`
	InconsistencyReasons []string  `json:"inconsistency_reasons"`
	RequestID            string    `json:"request_id"`
	Upstream             string    `json:"upstream"`
	ErrorCode            string    `json:"error_code"`
	IngestedAt           time.Time `json:"ingested_at"`
}

// eventPayload mirrors the wire event. Pointer fields distinguish omitted
// values from zero values. Unknown fields are ignored.
type eventPayload struct {
	OccurredAt           *string   `json:"occurred_at"`
	Service              *string   `json:"service"`
	RouteClass           *string   `json:"route_class"`
	Outcome              *string   `json:"outcome"`
	Status               *int      `json:"status"`
	LatencyMS            *float64  `json:"latency_ms"`
	Bytes                *int64    `json:"bytes"`
	Source               *string   `json:"source"`
	LauncherVersion      *string   `json:"launcher_version"`
	Channel              *string   `json:"channel"`
	Platform             *string   `json:"platform"`
	Arch                 *string   `json:"arch"`
	PackageKind          *string   `json:"package_kind"`
	Priority             *bool     `json:"priority"`
	UserAgent            *string   `json:"user_agent"`
	ClientIP             *string   `json:"client_ip"`
	InstallID            *string   `json:"install_id"`
	RequestID            *string   `json:"request_id"`
	Upstream             *string   `json:"upstream"`
	ErrorCode            *string   `json:"error_code"`
	InconsistencyReasons *[]string `json:"inconsistency_reasons"`
}

// ParseEvent validates one raw JSON event, truncates overlong strings and
// derives the privacy-preserving hashes, user-agent class and inconsistency
// flags. Events that violate the contract are rejected with an error.
func ParseEvent(raw json.RawMessage, now time.Time, secret []byte, maxAgeDays int) (Event, error) {
	var p eventPayload
	if len(raw) == 0 {
		return Event{}, errors.New("empty event")
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return Event{}, fmt.Errorf("decode event: %w", err)
	}
	if p.OccurredAt == nil {
		return Event{}, errors.New("occurred_at is required")
	}
	occurredRaw := strings.TrimSpace(*p.OccurredAt)
	if occurredRaw == "" {
		return Event{}, errors.New("occurred_at is required")
	}
	occurredAt, err := time.Parse(maxEventTimeLayout, occurredRaw)
	if err != nil {
		return Event{}, errors.New("occurred_at must be RFC3339")
	}
	occurredAt = occurredAt.UTC().Truncate(time.Microsecond)

	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	if maxAgeDays < 1 {
		maxAgeDays = 1
	}
	if occurredAt.Before(now.Add(-time.Duration(maxAgeDays) * 24 * time.Hour)) {
		return Event{}, fmt.Errorf("occurred_at is older than %d days", maxAgeDays)
	}
	if occurredAt.After(now.Add(FutureSkewTolerance)) {
		return Event{}, errors.New("occurred_at is more than 24 hours in the future")
	}

	if p.RouteClass == nil {
		return Event{}, errors.New("route_class is required")
	}
	routeClass := strings.TrimSpace(*p.RouteClass)
	if routeClass == "" || len(routeClass) > maxRouteClassLen || !IsKnownRouteClass(routeClass) {
		return Event{}, fmt.Errorf("route_class %q is not a known route class", routeClass)
	}

	outcome := DefaultOutcome
	if p.Outcome != nil {
		if v := strings.TrimSpace(*p.Outcome); v != "" {
			if !IsKnownOutcome(v) {
				return Event{}, fmt.Errorf("outcome %q is not a known outcome", v)
			}
			outcome = v
		}
	}

	var status *int
	if p.Status != nil {
		if *p.Status < 100 || *p.Status > 599 {
			return Event{}, errors.New("status must be between 100 and 599")
		}
		v := *p.Status
		status = &v
	}

	var latency *float64
	if p.LatencyMS != nil {
		v := *p.LatencyMS
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return Event{}, errors.New("latency_ms must be a finite number >= 0")
		}
		latency = &v
	}

	var byteCount int64
	if p.Bytes != nil {
		if *p.Bytes < 0 {
			return Event{}, errors.New("bytes must be >= 0")
		}
		byteCount = *p.Bytes
	}

	priority := false
	if p.Priority != nil {
		priority = *p.Priority
	}

	userAgent := ""
	if p.UserAgent != nil {
		userAgent = truncateRunes(*p.UserAgent, maxUserAgentLen)
	}

	rawClientIP := ""
	if p.ClientIP != nil {
		rawClientIP = *p.ClientIP
	}
	clientIP := normalizeClientIP(rawClientIP)

	installID := ""
	if p.InstallID != nil {
		installID = truncateRunes(strings.TrimSpace(*p.InstallID), maxInstallIDLen)
	}

	providedReasons := make([]string, 0)
	if p.InconsistencyReasons != nil {
		for _, reason := range *p.InconsistencyReasons {
			clean := truncateRunes(strings.TrimSpace(reason), maxReasonLen)
			if clean == "" {
				continue
			}
			providedReasons = append(providedReasons, clean)
			if len(providedReasons) >= MaxInconsistencyReason {
				break
			}
		}
	}

	e := Event{
		OccurredAt:      occurredAt,
		Service:         cleanField(p.Service, maxServiceLen),
		RouteClass:      routeClass,
		Outcome:         outcome,
		Status:          status,
		LatencyMS:       latency,
		Bytes:           byteCount,
		Source:          cleanField(p.Source, maxSourceLen),
		LauncherVersion: cleanField(p.LauncherVersion, maxLauncherVersionLen),
		Channel:         cleanField(p.Channel, maxChannelLen),
		Platform:        cleanField(p.Platform, maxPlatformLen),
		Arch:            cleanField(p.Arch, maxArchLen),
		PackageKind:     cleanField(p.PackageKind, maxPackageKindLen),
		Priority:        priority,
		UserAgent:       userAgent,
		ClientIP:        clientIP,
		RequestID:       cleanField(p.RequestID, maxRequestIDLen),
		Upstream:        cleanField(p.Upstream, maxUpstreamLen),
		ErrorCode:       cleanField(p.ErrorCode, maxErrorCodeLen),
	}

	e.UserAgentClass = ClassifyUserAgent(e.UserAgent)

	day := e.OccurredAt.UTC().Format(dayLayout)
	if clientIP != "" {
		e.IPHashDaily = dailyHash(secret, "ip", day, clientIP)
	}
	if installID != "" {
		e.InstallIDHash = dailyHash(secret, "install", day, installID)
	}

	reasons := mergeReasons(automaticReasons(&e), providedReasons)
	e.InconsistencyReasons = reasons
	e.Inconsistent = len(reasons) > 0
	return e, nil
}

func cleanField(value *string, max int) string {
	if value == nil {
		return ""
	}
	return truncateRunes(strings.TrimSpace(*value), max)
}

func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max])
}

func normalizeClientIP(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = truncateRunes(s, maxClientIPLen)
	if ip := net.ParseIP(s); ip != nil {
		return ip.String()
	}
	return s
}

// dailyHash derives a per-day key from the master secret and computes an
// HMAC-SHA256 over value:
//
//	key  = HMAC-SHA256(secret, label + ":" + YYYY-MM-DD)
//	hash = hex(HMAC-SHA256(key, value))
//
// label is "ip" for IP addresses and "install" for install identifiers, which
// domain-separates the two hash families. The day is the UTC date of the
// event's occurred_at.
func dailyHash(secret []byte, label, day, value string) string {
	keyMAC := hmac.New(sha256.New, secret)
	_, _ = keyMAC.Write([]byte(label + ":" + day))
	key := keyMAC.Sum(nil)

	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

// ClassifyUserAgent maps a raw user agent into a small documented class.
func ClassifyUserAgent(userAgent string) string {
	s := strings.ToLower(strings.TrimSpace(userAgent))
	switch {
	case s == "":
		return "unknown"
	case strings.Contains(s, "axolotl") || strings.Contains(s, "sundial"):
		return "launcher"
	case strings.Contains(s, "curl/"):
		return "curl"
	case strings.Contains(s, "wget/"):
		return "wget"
	case strings.Contains(s, "axios/"):
		return "axios"
	case strings.Contains(s, "okhttp"):
		return "okhttp"
	case strings.Contains(s, "python-requests") || strings.Contains(s, "python-urllib"):
		return "python-requests"
	case strings.Contains(s, "go-http-client"):
		return "go-http-client"
	case strings.Contains(s, "java/") || strings.Contains(s, "apache-httpclient"):
		return "java"
	case strings.Contains(s, "mozilla/"):
		return "browser"
	default:
		return "unknown"
	}
}

func automaticReasons(e *Event) []string {
	reasons := make([]string, 0, 4)
	if declared := normalizePlatform(e.Platform); declared != "" {
		if uaOS := detectUserAgentOS(e.UserAgent); uaOS != "" && uaOS != declared {
			reasons = append(reasons, reasonPlatformUAMismatch)
		}
	}
	if e.RouteClass == RouteUpdateCheck {
		if e.LauncherVersion == "" || e.Channel == "" || e.Platform == "" || e.Arch == "" || e.PackageKind == "" {
			reasons = append(reasons, reasonMissingCheckFields)
		}
	}
	if e.Source != "" {
		if _, ok := AllowedSources[strings.ToLower(e.Source)]; !ok {
			reasons = append(reasons, reasonUnknownSource)
		}
	}
	if e.LauncherVersion != "" && !semverLike.MatchString(e.LauncherVersion) {
		reasons = append(reasons, reasonInvalidVersion)
	}
	return reasons
}

func detectUserAgentOS(userAgent string) string {
	s := strings.ToLower(userAgent)
	switch {
	case s == "":
		return ""
	case strings.Contains(s, "windows"):
		return "windows"
	case strings.Contains(s, "android"):
		return "android"
	case strings.Contains(s, "iphone") || strings.Contains(s, "ipad"):
		return "ios"
	case strings.Contains(s, "mac os x") || strings.Contains(s, "macintosh") || strings.Contains(s, "macos"):
		return "macos"
	case strings.Contains(s, "linux"):
		return "linux"
	default:
		return ""
	}
}

func normalizePlatform(platform string) string {
	s := strings.ToLower(strings.TrimSpace(platform))
	switch {
	case s == "":
		return ""
	case strings.HasPrefix(s, "windows"), s == "win", strings.HasPrefix(s, "win32"), strings.HasPrefix(s, "win64"), strings.HasPrefix(s, "win-"):
		return "windows"
	case strings.HasPrefix(s, "linux"):
		return "linux"
	case s == "mac", s == "osx", s == "os x", strings.HasPrefix(s, "macos"), strings.HasPrefix(s, "darwin"), strings.HasPrefix(s, "mac-"):
		return "macos"
	case strings.HasPrefix(s, "android"):
		return "android"
	case s == "ios":
		return "ios"
	default:
		return ""
	}
}

func mergeReasons(auto, provided []string) []string {
	out := make([]string, 0, MaxInconsistencyReason)
	seen := make(map[string]struct{}, MaxInconsistencyReason)
	add := func(reason string) {
		if len(out) >= MaxInconsistencyReason {
			return
		}
		if _, ok := seen[reason]; ok {
			return
		}
		seen[reason] = struct{}{}
		out = append(out, reason)
	}
	for _, r := range auto {
		add(r)
	}
	for _, r := range provided {
		add(r)
	}
	return out
}
