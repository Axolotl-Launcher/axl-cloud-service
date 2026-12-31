// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestIngestAuth(t *testing.T) {
	env := newTestEnv(t, nil)
	body := `{"events":[{"occurred_at":"2027-01-05T10:00:00Z","route_class":"other"}]}`

	rec := env.postEvents(body, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401", rec.Code)
	}
	if e := errorEnvelope(t, rec); e.Error.Code != "unauthorized" || e.Error.RequestID == "" {
		t.Errorf("envelope = %+v", e.Error)
	}
	rec = env.postEvents(body, "wrong-token")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", rec.Code)
	}
	rec = env.postEvents(body, testServiceToken)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("service token status = %d, body=%s", rec.Code, rec.Body.String())
	}
	// Authorization bearer is also accepted by servicekit ServiceAuth.
	rec = env.request(http.MethodPost, "/internal/events", body, map[string]string{
		"Authorization": "Bearer " + testServiceToken,
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("bearer service token status = %d, body=%s", rec.Code, rec.Body.String())
	}

	unconfigured := newTestEnv(t, func(o *Options) { o.ServiceToken = "" })
	rec = unconfigured.postEvents(body, testServiceToken)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured status = %d, want 503", rec.Code)
	}
	if e := errorEnvelope(t, rec); e.Error.Code != "service_auth_unconfigured" {
		t.Errorf("error code = %q", e.Error.Code)
	}
}

func TestIngestMalformedBodies(t *testing.T) {
	env := newTestEnv(t, nil)
	validEvent := `{"occurred_at":"2027-01-05T10:00:00Z","route_class":"other"}`
	events501 := make([]string, 501)
	for i := range events501 {
		events501[i] = validEvent
	}
	cases := map[string]string{
		"empty body":          ``,
		"not json":            `not json`,
		"json array":          `[{"occurred_at":"2027-01-05T10:00:00Z","route_class":"other"}]`,
		"missing events":      `{}`,
		"null events":         `{"events":null}`,
		"events object":       `{"events":{}}`,
		"events string":       `{"events":"nope"}`,
		"trailing garbage":    `{"events":[]} garbage`,
		"too many events 501": `{"events":[` + strings.Join(events501, ",") + `]}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rec := env.postEvents(body, testServiceToken)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
			envelope := errorEnvelope(t, rec)
			if envelope.Error.Code != "invalid_request" {
				t.Errorf("error code = %q, want invalid_request", envelope.Error.Code)
			}
			if envelope.Error.RequestID == "" {
				t.Errorf("missing request_id in error envelope")
			}
		})
	}

	// Empty events array is a valid request.
	rec := env.postEvents(`{"events":[]}`, testServiceToken)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("empty events status = %d", rec.Code)
	}
	var resp ingestResponse
	decodeJSON(t, rec, &resp)
	if resp.Accepted != 0 || resp.Rejected != 0 {
		t.Errorf("empty events response = %+v", resp)
	}

	// Exactly 500 events are accepted (with unknown top-level fields ignored).
	events500 := make([]string, 500)
	for i := range events500 {
		events500[i] = validEvent
	}
	rec = env.postEvents(`{"extra":true,"events":[`+strings.Join(events500, ",")+`]}`, testServiceToken)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("500 events status = %d, body=%s", rec.Code, rec.Body.String())
	}
	decodeJSON(t, rec, &resp)
	if resp.Accepted != 500 || resp.Rejected != 0 {
		t.Errorf("500 events response = %+v", resp)
	}
}

func TestIngestBatchCountsAcceptAndReject(t *testing.T) {
	env := newTestEnv(t, nil)
	body := `{"events":[
		{"occurred_at":"2027-01-05T10:00:00Z","route_class":"other"},
		{"route_class":"other"},
		{"occurred_at":"2027-01-05T10:00:00Z","route_class":"updates.check"},
		{"occurred_at":"2027-01-05T10:00:00Z","route_class":"other","outcome":"boom"},
		{"occurred_at":"2027-01-05T10:00:00Z","route_class":"other","status":600},
		{"occurred_at":"2027-01-05T10:00:00Z","route_class":"other","bytes":-5},
		"not an object",
		{"occurred_at":"2027-01-05T11:00:00Z","route_class":"update_check"},
		{"occurred_at":"2026-12-20T10:00:00Z","route_class":"other"},
		{"occurred_at":"2027-01-06T12:00:01Z","route_class":"other"}
	]}`
	rec := env.postEvents(body, testServiceToken)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", rec.Code, rec.Body.String())
	}
	var resp ingestResponse
	decodeJSON(t, rec, &resp)
	if resp.Accepted != 2 || resp.Rejected != 8 {
		t.Fatalf("response = %+v, want accepted=2 rejected=8", resp)
	}
	events := env.store.Events()
	if len(events) != 2 {
		t.Fatalf("stored events = %d, want 2", len(events))
	}
	if events[1].RouteClass != "update_check" || !events[1].Inconsistent {
		t.Errorf("second accepted event should be inconsistent update_check: %+v", events[1])
	}
	foundMissing := false
	for _, reason := range events[1].InconsistencyReasons {
		if reason == "missing_check_fields" {
			foundMissing = true
		}
	}
	if !foundMissing {
		t.Errorf("reasons = %v, want missing_check_fields", events[1].InconsistencyReasons)
	}
}

func expectedHash(secret, label, day, value string) string {
	keyMAC := hmac.New(sha256.New, []byte(secret))
	keyMAC.Write([]byte(label + ":" + day))
	key := keyMAC.Sum(nil)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestIngestTruncationAndDerivation(t *testing.T) {
	env := newTestEnv(t, nil)
	long := strings.Repeat("s", 200)
	longReasons := make([]string, 0, 12)
	for i := 0; i < 12; i++ {
		longReasons = append(longReasons, string(rune('a'+i))+strings.Repeat("r", 100))
	}
	events := []map[string]any{
		{
			"occurred_at": "2027-01-05T08:00:00Z", "route_class": "other",
			"service": long, "launcher_version": long, "channel": long, "platform": long,
			"arch": long, "package_kind": long, "user_agent": "Mozilla/5.0 " + strings.Repeat("u", 600),
			"client_ip": " 2001:0db8:0000::0001 ", "install_id": "inst-secret-123",
			"request_id": long, "upstream": long, "error_code": long,
			"inconsistency_reasons": longReasons,
		},
		{
			"occurred_at": "2027-01-05T23:00:00Z", "route_class": "other",
			"client_ip": "2001:db8::1", "install_id": "inst-secret-123",
		},
		{
			"occurred_at": "2027-01-06T01:00:00Z", "route_class": "other",
			"client_ip": "2001:db8::1", "install_id": "inst-secret-123",
		},
		{
			"occurred_at": "2027-01-05T09:00:00Z", "route_class": "other",
		},
	}
	env.ingest(t, events)
	stored := env.store.Events()
	if len(stored) != 4 {
		t.Fatalf("stored = %d, want 4", len(stored))
	}
	e := stored[0]
	if got := len([]rune(e.Service)); got != 64 {
		t.Errorf("service length = %d, want 64", got)
	}
	if got := len([]rune(e.Channel)); got != 32 {
		t.Errorf("channel length = %d, want 32", got)
	}
	if got := len([]rune(e.Platform)); got != 32 {
		t.Errorf("platform length = %d, want 32", got)
	}
	if got := len([]rune(e.Arch)); got != 32 {
		t.Errorf("arch length = %d, want 32", got)
	}
	if got := len([]rune(e.PackageKind)); got != 64 {
		t.Errorf("package_kind length = %d, want 64", got)
	}
	if got := len([]rune(e.UserAgent)); got != 512 {
		t.Errorf("user_agent length = %d, want 512", got)
	}
	if e.UserAgentClass != "browser" {
		t.Errorf("user_agent_class = %q, want browser", e.UserAgentClass)
	}
	if e.ClientIP != "2001:db8::1" {
		t.Errorf("client_ip = %q", e.ClientIP)
	}
	if got := len([]rune(e.RequestID)); got != 128 {
		t.Errorf("request_id length = %d, want 128", got)
	}
	if got := len([]rune(e.Upstream)); got != 64 {
		t.Errorf("upstream length = %d, want 64", got)
	}
	if got := len([]rune(e.ErrorCode)); got != 64 {
		t.Errorf("error_code length = %d, want 64", got)
	}
	if len(e.InconsistencyReasons) != 10 {
		t.Errorf("reasons count = %d, want 10", len(e.InconsistencyReasons))
	}
	for _, reason := range e.InconsistencyReasons {
		if len([]rune(reason)) > 64 {
			t.Errorf("reason too long: %d", len([]rune(reason)))
		}
	}

	wantDay1IP := expectedHash(testIPSecret, "ip", "2027-01-05", "2001:db8::1")
	wantDay2IP := expectedHash(testIPSecret, "ip", "2027-01-06", "2001:db8::1")
	wantDay1Install := expectedHash(testIPSecret, "install", "2027-01-05", "inst-secret-123")
	wantDay2Install := expectedHash(testIPSecret, "install", "2027-01-06", "inst-secret-123")
	if e.IPHashDaily != wantDay1IP {
		t.Errorf("ip_hash_daily = %q, want %q", e.IPHashDaily, wantDay1IP)
	}
	if e.InstallIDHash != wantDay1Install {
		t.Errorf("install_id_hash = %q, want %q", e.InstallIDHash, wantDay1Install)
	}
	if stored[1].IPHashDaily != e.IPHashDaily || stored[1].InstallIDHash != e.InstallIDHash {
		t.Errorf("hashes must be stable within the same UTC day")
	}
	if stored[2].IPHashDaily != wantDay2IP || stored[2].InstallIDHash != wantDay2Install {
		t.Errorf("hashes must rotate across UTC days: %q %q", stored[2].IPHashDaily, stored[2].InstallIDHash)
	}
	if stored[2].IPHashDaily == stored[1].IPHashDaily || stored[2].InstallIDHash == stored[1].InstallIDHash {
		t.Errorf("hashes did not change across days")
	}
	if stored[3].IPHashDaily != "" || stored[3].InstallIDHash != "" {
		t.Errorf("missing client_ip/install_id must yield empty hashes")
	}

	// Raw install_id is never stored anywhere in the memory rows.
	raw, _ := json.Marshal(stored)
	if strings.Contains(string(raw), "inst-secret-123") {
		t.Errorf("raw install_id leaked into stored events")
	}
	if strings.Contains(string(raw), `"install_id"`) {
		t.Errorf("raw install_id field present in stored events")
	}
	if got := len(env.store.EgressRows()); got != 2 {
		t.Errorf("egress rows = %d, want 2 (one per day, canonical IP)", got)
	}
}

func TestHealthAndReadiness(t *testing.T) {
	env := newTestEnv(t, nil)
	rec := env.request(http.MethodGet, "/healthz", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz status = %d", rec.Code)
	}
	var health map[string]any
	decodeJSON(t, rec, &health)
	if health["status"] != "ok" || health["service"] != "axl-analytics-test" {
		t.Errorf("health body = %+v", health)
	}
	rec = env.request(http.MethodGet, "/readyz", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("readyz status = %d body=%s", rec.Code, rec.Body.String())
	}
	var ready struct {
		Status string `json:"status"`
		Checks map[string]struct {
			Status string `json:"status"`
		} `json:"checks"`
	}
	decodeJSON(t, rec, &ready)
	if ready.Status != "ok" || ready.Checks["store"].Status != "ok" {
		t.Errorf("readyz body = %+v", ready)
	}
}

func TestReportEventsAreConsistent(t *testing.T) {
	// Guard: the shared report fixture only marks r2 inconsistent.
	env := newTestEnv(t, nil)
	env.ingest(t, reportEvents())
	for _, ev := range env.store.Events() {
		wantInconsistent := ev.RequestID == "r2"
		if ev.Inconsistent != wantInconsistent {
			t.Errorf("event %s inconsistent=%v reasons=%v, want %v", ev.RequestID, ev.Inconsistent, ev.InconsistencyReasons, wantInconsistent)
		}
		if ev.RequestID == "r2" {
			if len(ev.InconsistencyReasons) != 1 || ev.InconsistencyReasons[0] != "manual_flag" {
				t.Errorf("r2 reasons = %v", ev.InconsistencyReasons)
			}
		}
	}
}
