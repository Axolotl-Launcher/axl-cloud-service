// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
)

func probeRequest(t *testing.T, handler http.Handler, rawQuery string) (*httptest.ResponseRecorder, ProbeResult) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/internal/probe?"+rawQuery, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var result ProbeResult
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatalf("decode probe result: %v (body=%q)", err, rec.Body.String())
		}
	}
	return rec, result
}

func newProbeEcho() *echo.Echo {
	e := echo.New()
	e.GET("/internal/probe", ProbeHandler())
	return e
}

func TestProbeHandlerReportsStatus(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusNoContent)
		case "/down":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	e := newProbeEcho()

	rec, result := probeRequest(t, e, "url="+url.QueryEscape(upstream.URL+"/ok"))
	if rec.Code != http.StatusOK || !result.OK || result.Status != http.StatusNoContent || result.Error != "" {
		t.Fatalf("ok probe = %d %+v", rec.Code, result)
	}

	rec, result = probeRequest(t, e, "url="+url.QueryEscape(upstream.URL+"/down"))
	if rec.Code != http.StatusOK || result.OK || result.Status != http.StatusServiceUnavailable {
		t.Fatalf("down probe = %d %+v", rec.Code, result)
	}
}

func TestProbeHandlerDoesNotFollowRedirects(t *testing.T) {
	var redirectHits atomic.Int32
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer redirectTarget.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, redirectTarget.URL, http.StatusFound)
	}))
	defer upstream.Close()

	e := newProbeEcho()
	rec, result := probeRequest(t, e, "url="+url.QueryEscape(upstream.URL+"/"))
	if rec.Code != http.StatusOK || result.OK || result.Status != http.StatusFound {
		t.Fatalf("redirect probe = %d %+v", rec.Code, result)
	}
	if redirectHits.Load() != 0 {
		t.Fatalf("probe followed redirect %d times", redirectHits.Load())
	}
}

func TestProbeHandlerReportsNetworkErrorsAndTimeouts(t *testing.T) {
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closed.URL
	closed.Close()

	e := newProbeEcho()
	rec, result := probeRequest(t, e, "url="+url.QueryEscape(closedURL+"/healthz"))
	if rec.Code != http.StatusOK || result.OK || result.Status != 0 || result.Error == "" {
		t.Fatalf("closed upstream probe = %d %+v", rec.Code, result)
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer slow.Close()
	rec, result = probeRequest(t, e, "url="+url.QueryEscape(slow.URL+"/healthz")+"&timeout_ms=100")
	if rec.Code != http.StatusOK || result.OK || result.Status != 0 || !result.Timeout || result.Error == "" {
		t.Fatalf("timeout probe = %d %+v", rec.Code, result)
	}
}

func TestProbeHandlerRejectsInvalidRequests(t *testing.T) {
	e := newProbeEcho()
	cases := []string{
		"",
		"url=",
		"url=" + url.QueryEscape("ftp://example.com/healthz"),
		"url=" + url.QueryEscape("http://user@example.com/healthz"),
		"url=" + url.QueryEscape("/relative"),
		"url=" + url.QueryEscape("http://example.com") + "&timeout_ms=10",
		"url=" + url.QueryEscape("http://example.com") + "&timeout_ms=abc",
		"url=" + url.QueryEscape("http://example.com") + "&timeout_ms=99999",
		"url=" + url.QueryEscape("http://example.com/"+strings.Repeat("a", 2100)),
	}
	for _, query := range cases {
		rec, _ := probeRequest(t, e, query)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("query %q: status = %d, want 400 (body=%s)", query, rec.Code, rec.Body.String())
		}
	}
}
