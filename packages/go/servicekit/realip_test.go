// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package servicekit

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
)

func mustParseCIDRs(t *testing.T, spec string) []*net.IPNet {
	t.Helper()
	nets, err := ParseCIDRs(spec)
	if err != nil {
		t.Fatalf("ParseCIDRs(%q): %v", spec, err)
	}
	return nets
}

func TestParseCIDRs(t *testing.T) {
	nets, err := ParseCIDRs("")
	if err != nil || len(nets) != 0 {
		t.Fatalf("ParseCIDRs(empty) = %v, %v", nets, err)
	}
	nets, err = ParseCIDRs(" 127.0.0.0/8 , ::1/128 ")
	if err != nil || len(nets) != 2 {
		t.Fatalf("ParseCIDRs = %d nets, %v", len(nets), err)
	}
	if _, err := ParseCIDRs("127.0.0.0/8, not-a-cidr"); err == nil {
		t.Error("expected error for invalid CIDR")
	}
	if _, err := ParseCIDRs("127.0.0.1"); err == nil {
		t.Error("expected error for missing mask")
	}
}

func TestResolveClientIP(t *testing.T) {
	loopback := mustParseCIDRs(t, "127.0.0.0/8,::1/128")
	withProxy := mustParseCIDRs(t, "127.0.0.0/8,::1/128,198.51.100.0/24")

	cases := []struct {
		name    string
		remote  string
		headers map[string]string
		trusted []*net.IPNet
		want    string
	}{
		{
			name:    "untrusted peer ignores X-Forwarded-For",
			remote:  "203.0.113.5:1234",
			headers: map[string]string{"X-Forwarded-For": "1.1.1.1"},
			want:    "203.0.113.5",
		},
		{
			name:    "untrusted peer ignores X-Real-IP",
			remote:  "203.0.113.5:1234",
			headers: map[string]string{"X-Real-IP": "1.1.1.1"},
			trusted: loopback,
			want:    "203.0.113.5",
		},
		{
			name:    "trusted peer walks XFF right to left",
			remote:  "127.0.0.1:1234",
			headers: map[string]string{"X-Forwarded-For": "203.0.113.9, 198.51.100.7"},
			trusted: loopback,
			want:    "198.51.100.7",
		},
		{
			name:    "trusted chain skips trusted proxies",
			remote:  "127.0.0.1:1234",
			headers: map[string]string{"X-Forwarded-For": "203.0.113.9, 198.51.100.7"},
			trusted: withProxy,
			want:    "203.0.113.9",
		},
		{
			name:    "all hops trusted returns leftmost",
			remote:  "127.0.0.1:1234",
			headers: map[string]string{"X-Forwarded-For": "127.0.0.2, 198.51.100.7"},
			trusted: withProxy,
			want:    "127.0.0.2",
		},
		{
			name:    "X-Real-IP from trusted peer",
			remote:  "127.0.0.1:1234",
			headers: map[string]string{"X-Real-IP": "203.0.113.20"},
			trusted: loopback,
			want:    "203.0.113.20",
		},
		{
			name:    "XFF preferred over X-Real-IP",
			remote:  "127.0.0.1:1234",
			headers: map[string]string{"X-Forwarded-For": "203.0.113.9", "X-Real-IP": "203.0.113.99"},
			trusted: loopback,
			want:    "203.0.113.9",
		},
		{
			name:    "empty XFF allows X-Real-IP",
			remote:  "127.0.0.1:1234",
			headers: map[string]string{"X-Forwarded-For": " , ", "X-Real-IP": "203.0.113.20"},
			trusted: loopback,
			want:    "203.0.113.20",
		},
		{
			name:    "malformed XFF falls back to peer",
			remote:  "127.0.0.1:1234",
			headers: map[string]string{"X-Forwarded-For": "203.0.113.9, garbage"},
			trusted: loopback,
			want:    "127.0.0.1",
		},
		{
			name:    "IPv6 trusted peer",
			remote:  "[::1]:1234",
			headers: map[string]string{"X-Forwarded-For": "2001:db8::1"},
			trusted: loopback,
			want:    "2001:db8::1",
		},
		{
			name:    "IPv6 untrusted peer",
			remote:  "[2001:db8::2]:1234",
			headers: map[string]string{"X-Forwarded-For": "203.0.113.9"},
			trusted: loopback,
			want:    "2001:db8::2",
		},
		{
			name:   "bare remote address",
			remote: "203.0.113.7",
			want:   "203.0.113.7",
		},
		{
			name:   "invalid remote address",
			remote: "not-an-ip",
			want:   "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tc.remote
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			if got := ResolveClientIP(req, tc.trusted); got != tc.want {
				t.Errorf("ResolveClientIP = %q, want %q", got, tc.want)
			}
		})
	}

	// Multiple X-Forwarded-For header lines are combined in order.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Add("X-Forwarded-For", "203.0.113.9")
	req.Header.Add("X-Forwarded-For", "198.51.100.7")
	if got := ResolveClientIP(req, loopback); got != "198.51.100.7" {
		t.Errorf("multi-header XFF = %q, want 198.51.100.7", got)
	}
	if got := ResolveClientIP(nil, loopback); got != "" {
		t.Errorf("ResolveClientIP(nil) = %q", got)
	}
}

func TestRealIPMiddlewareAndEchoExtractor(t *testing.T) {
	s, _ := newTestServer(t)
	s.Echo.GET("/ip", func(c *echo.Context) error {
		return c.String(http.StatusOK, RealIP(c)+"|"+c.RealIP())
	})

	rec := doRequestFrom(t, s.Handler(), "127.0.0.1:1234", http.MethodGet, "/ip", map[string]string{
		"X-Forwarded-For": "203.0.113.9",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got, want := rec.Body.String(), "203.0.113.9|203.0.113.9"; got != want {
		t.Errorf("trusted proxy result = %q, want %q", got, want)
	}

	rec = doRequestFrom(t, s.Handler(), "198.51.100.5:1234", http.MethodGet, "/ip", map[string]string{
		"X-Forwarded-For": "203.0.113.9",
	})
	if got, want := rec.Body.String(), "198.51.100.5|198.51.100.5"; got != want {
		t.Errorf("untrusted peer result = %q, want %q", got, want)
	}
}

func TestRealIPFallbackWithoutMiddleware(t *testing.T) {
	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.5:1234"
	req.Header.Set("X-Forwarded-For", "1.1.1.1")
	c := e.NewContext(req, httptest.NewRecorder())
	if got := RealIP(c); got != "203.0.113.5" {
		t.Errorf("RealIP without middleware = %q, want direct peer", got)
	}
	if got := RealIP(nil); got != "" {
		t.Errorf("RealIP(nil) = %q", got)
	}
}

func TestCloudflareCIDRs(t *testing.T) {
	list := CloudflareCIDRs()
	if len(list) != 22 {
		t.Fatalf("CloudflareCIDRs len = %d, want 22 (15 IPv4 + 7 IPv6)", len(list))
	}
	for _, want := range []string{"173.245.48.0/20", "104.16.0.0/13", "131.0.72.0/22", "2400:cb00::/32", "2606:4700::/32", "2c0f:f248::/32"} {
		found := false
		for _, entry := range list {
			if entry == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("embedded Cloudflare list missing %s", want)
		}
	}
	nets, err := ParseCloudflareCIDRs(nil)
	if err != nil || len(nets) != 22 {
		t.Fatalf("ParseCloudflareCIDRs(nil) = %d nets, %v", len(nets), err)
	}
	if _, err := ParseCloudflareCIDRs([]string{"not-a-cidr"}); err == nil {
		t.Error("expected error for invalid Cloudflare CIDR")
	}
	if _, err := ParseCIDRs(strings.Join(CloudflareCIDRs(), ",")); err != nil {
		t.Errorf("embedded list should be valid CIDRs: %v", err)
	}

	// The returned slice must be a copy.
	list[0] = "mutated"
	if CloudflareCIDRs()[0] == "mutated" {
		t.Error("CloudflareCIDRs must return a copy")
	}
}

func TestCloudflareOnlyDisabledByDefault(t *testing.T) {
	s, _ := newTestServer(t)
	s.Echo.GET("/cf", func(c *echo.Context) error { return c.String(http.StatusOK, "ok") })
	rec := doRequestFrom(t, s.Handler(), "203.0.113.5:1234", http.MethodGet, "/cf", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 when gate is disabled", rec.Code)
	}
}

func TestCloudflareOnlyGate(t *testing.T) {
	s, _ := newTestServer(t, WithCloudflareOnly(true))
	s.Echo.GET("/cf", func(c *echo.Context) error { return c.String(http.StatusOK, "ok") })

	cases := []struct {
		name    string
		remote  string
		headers map[string]string
		want    int
	}{
		{"cloudflare IPv4 allowed", "173.245.48.10:443", nil, http.StatusOK},
		{"cloudflare IPv6 allowed", "[2606:4700::1]:443", nil, http.StatusOK},
		{"cloudflare 104.16 range allowed", "104.16.5.5:443", nil, http.StatusOK},
		{"non-cloudflare rejected", "203.0.113.5:1234", nil, http.StatusForbidden},
		{"untrusted peer spoofing XFF rejected", "203.0.113.5:1234", map[string]string{
			"X-Forwarded-For": "173.245.48.10",
		}, http.StatusForbidden},
		{"cloudflare peer with spoofed XFF still allowed", "173.245.48.10:443", map[string]string{
			"X-Forwarded-For": "203.0.113.5",
		}, http.StatusOK},
		{"local proxy in front of cloudflare allowed", "127.0.0.1:1234", map[string]string{
			"X-Forwarded-For": "203.0.113.5, 173.245.48.10",
		}, http.StatusOK},
		{"local direct request rejected", "127.0.0.1:1234", nil, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doRequestFrom(t, s.Handler(), tc.remote, http.MethodGet, "/cf", tc.headers)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == http.StatusForbidden {
				env := decodeErrorEnvelope(t, rec)
				if env.Error.Code != "cloudflare_only" {
					t.Errorf("code = %q, want cloudflare_only", env.Error.Code)
				}
				if env.Error.RequestID != rec.Header().Get(HeaderRequestID) {
					t.Error("request_id mismatch on 403")
				}
			} else if rec.Body.String() != "ok" {
				t.Errorf("body = %q, want ok", rec.Body.String())
			}
		})
	}
}

func TestCloudflareOnlyOverrideCIDRs(t *testing.T) {
	s, _ := newTestServer(t, WithCloudflareOnly(true), WithCloudflareCIDRs("203.0.113.0/24"))
	s.Echo.GET("/cf", func(c *echo.Context) error { return c.String(http.StatusOK, "ok") })

	rec := doRequestFrom(t, s.Handler(), "203.0.113.5:1234", http.MethodGet, "/cf", nil)
	if rec.Code != http.StatusOK {
		t.Errorf("override range status = %d, want 200", rec.Code)
	}
	rec = doRequestFrom(t, s.Handler(), "173.245.48.10:443", http.MethodGet, "/cf", nil)
	if rec.Code != http.StatusForbidden {
		t.Errorf("default CF IP with override status = %d, want 403", rec.Code)
	}
}

func TestCloudflareOnlyFactory(t *testing.T) {
	mw, err := CloudflareOnly("203.0.113.0/24")
	if err != nil {
		t.Fatalf("CloudflareOnly: %v", err)
	}
	e := echo.New()
	e.HTTPErrorHandler = func(c *echo.Context, err error) { WriteError(c, err) }
	e.Use(mw)
	e.GET("/x", func(c *echo.Context) error { return c.String(http.StatusOK, "ok") })

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.RemoteAddr = "203.0.113.5:1234"
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("allowed status = %d, want 200", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/x", nil)
	req.RemoteAddr = "198.51.100.1:1234"
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("rejected status = %d, want 403", rec.Code)
	}
	if env := decodeErrorEnvelope(t, rec); env.Error.Code != "cloudflare_only" {
		t.Errorf("code = %q", env.Error.Code)
	}

	if _, err := CloudflareOnly("not-a-cidr"); err == nil {
		t.Error("expected error for invalid CIDR override")
	}
}
