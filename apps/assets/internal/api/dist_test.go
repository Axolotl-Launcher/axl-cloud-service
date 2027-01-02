// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
)

const immutableCacheControl = "public, max-age=31536000, immutable"

func TestReadOnlySlotServesRangesWithoutPublishingRoutes(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	stageSingle(t, e, "1.0.0", "data.bin", []byte("ready"), nil)
	reader := echo.New()
	Register(reader, e.svc, Options{ReadOnly: true, ServiceToken: testServiceToken})
	request := httptest.NewRequest(http.MethodGet, "/dist/1.0.0/data.bin", nil)
	request.Header.Set("Range", "bytes=0-1")
	rec := httptest.NewRecorder()
	reader.ServeHTTP(rec, request)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "re" {
		t.Fatalf("range status=%d body=%q", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	reader.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/releases/1.0.0/stage", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("publisher route on read-only slot returned %d", rec.Code)
	}
}

func stageSingle(t *testing.T, e *testEnv, version, filename string, content []byte, extra map[string]any) {
	t.Helper()
	fake := newFakeArtifacts(t)
	fake.set("/file", content)
	body := map[string]any{
		"artifacts": []map[string]any{{"filename": filename, "url": fake.url("/file")}},
	}
	for k, v := range extra {
		body[k] = v
	}
	rec := e.stage(version, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("stage %s/%s status = %d body=%s", version, filename, rec.Code, rec.Body.String())
	}
}

func TestDistLocalServingAndConditionals(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	data := seqBytes(100)
	stageSingle(t, e, "1.0.0", "data.bin", data, nil)
	etagValue := `"` + sha256Hex(data) + `"`

	rec := e.getDist("1.0.0", "data.bin", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d body=%s", rec.Code, rec.Body.String())
	}
	if string(rec.Body.Bytes()) != string(data) {
		t.Fatalf("GET body mismatch: %d bytes", rec.Body.Len())
	}
	headers := rec.Header()
	if headers.Get("ETag") != etagValue {
		t.Fatalf("ETag = %q, want %q", headers.Get("ETag"), etagValue)
	}
	if headers.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("Accept-Ranges = %q", headers.Get("Accept-Ranges"))
	}
	if headers.Get("Cache-Control") != immutableCacheControl {
		t.Fatalf("Cache-Control = %q", headers.Get("Cache-Control"))
	}
	if headers.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", headers.Get("X-Content-Type-Options"))
	}
	if headers.Get("Content-Length") != "100" {
		t.Fatalf("Content-Length = %q", headers.Get("Content-Length"))
	}
	if headers.Get("Content-Type") == "" {
		t.Fatalf("missing Content-Type")
	}
	if headers.Get("Content-Range") != "" {
		t.Fatalf("unexpected Content-Range on 200: %q", headers.Get("Content-Range"))
	}
	if headers.Get("X-Request-ID") == "" {
		t.Fatalf("missing X-Request-ID")
	}

	// Stable ETag across requests and If-None-Match variants.
	rec2 := e.getDist("1.0.0", "data.bin", map[string]string{"If-None-Match": etagValue})
	if rec2.Code != http.StatusNotModified || rec2.Body.Len() != 0 {
		t.Fatalf("If-None-Match exact: status=%d bodylen=%d", rec2.Code, rec2.Body.Len())
	}
	if rec2.Header().Get("ETag") != etagValue || rec2.Header().Get("Cache-Control") != immutableCacheControl {
		t.Fatalf("304 headers = %v", rec2.Header())
	}
	if rec2.Header().Get("X-Request-ID") == "" {
		t.Fatalf("304 missing X-Request-ID")
	}
	for name, header := range map[string]string{
		"list":  `"other", ` + etagValue + `, "another"`,
		"weak":  "W/" + etagValue,
		"star":  "*",
		"lower": `"other", ` + etagValue,
	} {
		rec := e.getDist("1.0.0", "data.bin", map[string]string{"If-None-Match": header})
		if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
			t.Fatalf("If-None-Match %s: status=%d bodylen=%d", name, rec.Code, rec.Body.Len())
		}
	}
	rec = e.getDist("1.0.0", "data.bin", map[string]string{"If-None-Match": `"not-the-etag"`})
	if rec.Code != http.StatusOK || rec.Body.Len() != len(data) {
		t.Fatalf("non-matching If-None-Match: status=%d bodylen=%d", rec.Code, rec.Body.Len())
	}

	// HEAD returns headers only.
	head := e.headDist("1.0.0", "data.bin", nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("HEAD status=%d bodylen=%d", head.Code, head.Body.Len())
	}
	if head.Header().Get("Content-Length") != "100" || head.Header().Get("ETag") != etagValue ||
		head.Header().Get("Cache-Control") != immutableCacheControl || head.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("HEAD headers = %v", head.Header())
	}
	head = e.headDist("1.0.0", "data.bin", map[string]string{"If-None-Match": etagValue})
	if head.Code != http.StatusNotModified || head.Body.Len() != 0 || head.Header().Get("ETag") != etagValue {
		t.Fatalf("HEAD 304 status=%d bodylen=%d headers=%v", head.Code, head.Body.Len(), head.Header())
	}

	// Range requests.
	rangeCases := []struct {
		name        string
		header      string
		wantStatus  int
		wantRange   string
		wantContent []byte
	}{
		{"prefix", "bytes=0-9", http.StatusPartialContent, "bytes 0-9/100", data[0:10]},
		{"open", "bytes=90-", http.StatusPartialContent, "bytes 90-99/100", data[90:100]},
		{"suffix", "bytes=-10", http.StatusPartialContent, "bytes 90-99/100", data[90:100]},
		{"clamped", "bytes=95-1000", http.StatusPartialContent, "bytes 95-99/100", data[95:100]},
		{"single byte", "bytes=50-50", http.StatusPartialContent, "bytes 50-50/100", data[50:51]},
	}
	for _, tc := range rangeCases {
		rec := e.getDist("1.0.0", "data.bin", map[string]string{"Range": tc.header})
		if rec.Code != tc.wantStatus {
			t.Fatalf("range %s status = %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Content-Range") != tc.wantRange {
			t.Fatalf("range %s Content-Range = %q, want %q", tc.name, rec.Header().Get("Content-Range"), tc.wantRange)
		}
		if string(rec.Body.Bytes()) != string(tc.wantContent) {
			t.Fatalf("range %s body mismatch", tc.name)
		}
		if rec.Header().Get("Content-Length") != itoa(len(tc.wantContent)) {
			t.Fatalf("range %s Content-Length = %q", tc.name, rec.Header().Get("Content-Length"))
		}
		if rec.Header().Get("ETag") != etagValue || rec.Header().Get("Accept-Ranges") != "bytes" ||
			rec.Header().Get("Cache-Control") != immutableCacheControl {
			t.Fatalf("range %s headers = %v", tc.name, rec.Header())
		}
	}

	// Unsatisfiable range.
	rec = e.getDist("1.0.0", "data.bin", map[string]string{"Range": "bytes=100-"})
	assertErrorCode(t, rec, http.StatusRequestedRangeNotSatisfiable, "range_not_satisfiable")
	if rec.Header().Get("Content-Range") != "bytes */100" {
		t.Fatalf("416 Content-Range = %q", rec.Header().Get("Content-Range"))
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("416 Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	// Malformed and multi-range headers are ignored and serve the full file.
	for _, header := range []string{"bytes=abc", "bytes=0-1,4-5", "items=0-1"} {
		rec := e.getDist("1.0.0", "data.bin", map[string]string{"Range": header})
		if rec.Code != http.StatusOK || rec.Body.Len() != len(data) {
			t.Fatalf("malformed range %q: status=%d bodylen=%d", header, rec.Code, rec.Body.Len())
		}
	}

	// If-Range evaluation.
	rec = e.getDist("1.0.0", "data.bin", map[string]string{"Range": "bytes=0-9", "If-Range": etagValue})
	if rec.Code != http.StatusPartialContent || rec.Body.Len() != 10 {
		t.Fatalf("matching If-Range status=%d len=%d", rec.Code, rec.Body.Len())
	}
	for _, header := range []string{`"different"`, "W/" + etagValue} {
		rec = e.getDist("1.0.0", "data.bin", map[string]string{"Range": "bytes=0-9", "If-Range": header})
		if rec.Code != http.StatusOK || rec.Body.Len() != len(data) {
			t.Fatalf("non-matching If-Range %q: status=%d len=%d", header, rec.Code, rec.Body.Len())
		}
	}

	// HEAD with a satisfiable range reports the range headers without a body.
	head = e.headDist("1.0.0", "data.bin", map[string]string{"Range": "bytes=0-9"})
	if head.Code != http.StatusPartialContent || head.Body.Len() != 0 || head.Header().Get("Content-Range") != "bytes 0-9/100" || head.Header().Get("Content-Length") != "10" {
		t.Fatalf("HEAD range status=%d bodylen=%d headers=%v", head.Code, head.Body.Len(), head.Header())
	}

	// OPTIONS.
	opt := e.request(http.MethodOptions, "/dist/1.0.0/data.bin", nil, nil)
	if opt.Code != http.StatusNoContent || opt.Body.Len() != 0 {
		t.Fatalf("OPTIONS status=%d bodylen=%d", opt.Code, opt.Body.Len())
	}
	if opt.Header().Get("Allow") != "GET, HEAD, OPTIONS" || opt.Header().Get("Access-Control-Allow-Methods") != "GET, HEAD, OPTIONS" {
		t.Fatalf("OPTIONS headers = %v", opt.Header())
	}
	if opt.Header().Get("X-Request-ID") == "" {
		t.Fatalf("OPTIONS missing X-Request-ID")
	}

	// Missing file errors, including header-only HEAD errors.
	rec = e.getDist("1.0.0", "missing.bin", nil)
	assertErrorCode(t, rec, http.StatusNotFound, "not_found")
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("404 Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	head = e.headDist("1.0.0", "missing.bin", nil)
	if head.Code != http.StatusNotFound || head.Body.Len() != 0 {
		t.Fatalf("HEAD 404 status=%d bodylen=%d body=%q", head.Code, head.Body.Len(), head.Body.String())
	}
	if !strings.HasPrefix(head.Header().Get("Content-Type"), "application/json") || head.Header().Get("X-Request-ID") == "" {
		t.Fatalf("HEAD 404 headers = %v", head.Header())
	}

	// Zero-byte artifact.
	empty := newTestEnv(t, testOptions{})
	stageSingle(t, empty, "1.0.0", "empty.bin", []byte{}, nil)
	rec = empty.getDist("1.0.0", "empty.bin", nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != "0" {
		t.Fatalf("empty file GET status=%d len=%d cl=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}
	rec = empty.getDist("1.0.0", "empty.bin", map[string]string{"Range": "bytes=0-"})
	assertErrorCode(t, rec, http.StatusRequestedRangeNotSatisfiable, "range_not_satisfiable")
	if rec.Header().Get("Content-Range") != "bytes */0" {
		t.Fatalf("empty 416 Content-Range = %q", rec.Header().Get("Content-Range"))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestDistFallbackAndRevokedStates(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	fake := newFakeArtifacts(t)
	fake.set("/v1", []byte("v1file"))
	fake.set("/v2", []byte("v2file"))
	fake.set("/v3", []byte("v3file"))

	rec := e.stage("1.0.0", map[string]any{
		"release_tag": "v1.0.0",
		"release_id":  77,
		"artifacts":   []map[string]any{{"filename": "file.bin", "url": fake.url("/v1")}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("stage 1.0.0 status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = e.stage("2.0.0", map[string]any{
		"artifacts": []map[string]any{{"filename": "no-rel.bin", "url": fake.url("/v2")}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("stage 2.0.0 status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = e.stage("3.0.0", map[string]any{
		"release_tag": "v3.0.0",
		"release_id":  78,
		"artifacts":   []map[string]any{{"filename": "rev.bin", "url": fake.url("/v3")}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("stage 3.0.0 status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := e.revoke("3.0.0", nil); rec.Code != http.StatusOK {
		t.Fatalf("revoke 3.0.0 status = %d", rec.Code)
	}

	rec = e.prune([]string{"2.0.0"})
	if rec.Code != http.StatusOK {
		t.Fatalf("prune status = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(e.filePath("1.0.0", "file.bin")); !os.IsNotExist(err) {
		t.Fatalf("pruned file still exists: %v", err)
	}

	// Pruned version with release metadata redirects to GitHub; query params
	// are not forwarded.
	req := httptest.NewRequest(http.MethodGet, "/dist/1.0.0/file.bin?token=abc&x=1", nil)
	rr := httptest.NewRecorder()
	e.http.ServeHTTP(rr, req)
	if rr.Code != http.StatusFound {
		t.Fatalf("fallback status = %d body=%s", rr.Code, rr.Body.String())
	}
	wantLoc := "https://github.com/Axolotl-Launcher/Axolotl/releases/download/v1.0.0/file.bin"
	if rr.Header().Get("Location") != wantLoc {
		t.Fatalf("fallback Location = %q, want %q", rr.Header().Get("Location"), wantLoc)
	}
	if rr.Header().Get("Cache-Control") != "no-store" || rr.Body.Len() != 0 {
		t.Fatalf("fallback headers/body wrong: %v bodylen=%d", rr.Header(), rr.Body.Len())
	}
	// HEAD also redirects.
	req = httptest.NewRequest(http.MethodHead, "/dist/1.0.0/file.bin?token=abc", nil)
	rr = httptest.NewRecorder()
	e.http.ServeHTTP(rr, req)
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != wantLoc || rr.Body.Len() != 0 {
		t.Fatalf("HEAD fallback status=%d loc=%q bodylen=%d", rr.Code, rr.Header().Get("Location"), rr.Body.Len())
	}

	// Unknown filename on a version with release metadata never falls back.
	rec = e.getDist("1.0.0", "other.bin", nil)
	assertErrorCode(t, rec, http.StatusNotFound, "not_found")

	// Missing local file without release metadata is 404.
	if err := os.Remove(e.filePath("2.0.0", "no-rel.bin")); err != nil {
		t.Fatal(err)
	}
	rec = e.getDist("2.0.0", "no-rel.bin", nil)
	assertErrorCode(t, rec, http.StatusNotFound, "not_found")

	// Revoked version is denied, and a missing file on a revoked version does
	// not fall back to GitHub even if the local file disappears.
	rec = e.getDist("3.0.0", "rev.bin", nil)
	assertErrorCode(t, rec, http.StatusNotFound, "not_found")
	if err := os.Remove(e.filePath("3.0.0", "rev.bin")); err != nil {
		t.Fatal(err)
	}
	rec = e.getDist("3.0.0", "rev.bin", nil)
	assertErrorCode(t, rec, http.StatusNotFound, "not_found")

	// Custom repository and URL escaping of tag/filename path segments.
	custom := newTestEnv(t, testOptions{GitHubRepo: "Acme/Widgets"})
	cfake := newFakeArtifacts(t)
	cfake.set("/custom", []byte("custom-content"))
	rec = custom.stage("4.0.0", map[string]any{
		"release_tag": "v4/4 beta",
		"release_id":  99,
		"artifacts":   []map[string]any{{"filename": "file+1.bin", "url": cfake.url("/custom")}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("custom stage status = %d body=%s", rec.Code, rec.Body.String())
	}
	if err := os.Remove(custom.filePath("4.0.0", "file+1.bin")); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/dist/4.0.0/file+1.bin?download=1", nil)
	rr = httptest.NewRecorder()
	custom.http.ServeHTTP(rr, req)
	wantCustom := "https://github.com/Acme/Widgets/releases/download/" + url.PathEscape("v4/4 beta") + "/" + url.PathEscape("file+1.bin")
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != wantCustom {
		t.Fatalf("custom fallback status=%d loc=%q want=%q", rr.Code, rr.Header().Get("Location"), wantCustom)
	}
	if strings.Contains(rr.Header().Get("Location"), "?") {
		t.Fatalf("fallback leaked query string: %q", rr.Header().Get("Location"))
	}
	if !strings.Contains(wantCustom, "v4%2F4%20beta") {
		t.Fatalf("test expectation wrong: %q", wantCustom)
	}
}

func TestDistServerRedirectMode(t *testing.T) {
	e := newTestEnv(t, testOptions{DistServer: "https://cdn.example/dist/"})
	req := httptest.NewRequest(http.MethodGet, "/dist/1.0.0/file.bin?x=1&y=2", nil)
	rr := httptest.NewRecorder()
	e.http.ServeHTTP(rr, req)
	want := "https://cdn.example/dist/1.0.0/file.bin?x=1&y=2"
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != want {
		t.Fatalf("DIST_SERVER redirect status=%d loc=%q want=%q", rr.Code, rr.Header().Get("Location"), want)
	}
	if rr.Header().Get("Cache-Control") != "no-store" || rr.Body.Len() != 0 {
		t.Fatalf("DIST_SERVER headers/body wrong: %v len=%d", rr.Header(), rr.Body.Len())
	}
	// No query string.
	rr = httptest.NewRecorder()
	e.http.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/dist/1.0.0/file.bin", nil))
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != "https://cdn.example/dist/1.0.0/file.bin" {
		t.Fatalf("DIST_SERVER clean redirect status=%d loc=%q", rr.Code, rr.Header().Get("Location"))
	}
	// HEAD redirects as well.
	rr = httptest.NewRecorder()
	e.http.ServeHTTP(rr, httptest.NewRequest(http.MethodHead, "/dist/1.0.0/file.bin?x=1", nil))
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != "https://cdn.example/dist/1.0.0/file.bin?x=1" || rr.Body.Len() != 0 {
		t.Fatalf("DIST_SERVER HEAD status=%d loc=%q bodylen=%d", rr.Code, rr.Header().Get("Location"), rr.Body.Len())
	}
	// OPTIONS stays local discovery.
	rr = httptest.NewRecorder()
	e.http.ServeHTTP(rr, httptest.NewRequest(http.MethodOptions, "/dist/1.0.0/file.bin", nil))
	if rr.Code != http.StatusNoContent || rr.Header().Get("Allow") != "GET, HEAD, OPTIONS" {
		t.Fatalf("DIST_SERVER OPTIONS status=%d headers=%v", rr.Code, rr.Header())
	}
	// Path safety still applies before redirecting.
	rec := e.getDist("1.0.0", "..", nil)
	assertErrorCode(t, rec, http.StatusBadRequest, "invalid_request")
	rec = e.getDist(".hidden", "file.bin", nil)
	assertErrorCode(t, rec, http.StatusBadRequest, "invalid_request")
}

func TestDistCloudflareGate(t *testing.T) {
	gated := newTestEnv(t, testOptions{CloudflareOnly: true})
	stageSingle(t, gated, "1.0.0", "file.bin", []byte("cf-file"), nil)

	rec := gated.getDist("1.0.0", "file.bin", nil)
	assertErrorCode(t, rec, http.StatusForbidden, "cloudflare_only")
	head := gated.headDist("1.0.0", "file.bin", nil)
	if head.Code != http.StatusForbidden || head.Body.Len() != 0 {
		t.Fatalf("gated HEAD status=%d bodylen=%d body=%q", head.Code, head.Body.Len(), head.Body.String())
	}
	opt := gated.request(http.MethodOptions, "/dist/1.0.0/file.bin", nil, nil)
	assertErrorCode(t, opt, http.StatusForbidden, "cloudflare_only")

	// Spoofed Cloudflare headers are not proof.
	rec = gated.getDist("1.0.0", "file.bin", map[string]string{
		"CF-Connecting-IP": "104.16.0.1",
		"CF-Ray":           "deadbeef",
	})
	assertErrorCode(t, rec, http.StatusForbidden, "cloudflare_only")

	doWithRemote := func(method, target, remote string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		req.RemoteAddr = remote
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rr := httptest.NewRecorder()
		gated.http.ServeHTTP(rr, req)
		return rr
	}
	// Direct Cloudflare edge peer is allowed.
	rr := doWithRemote(http.MethodGet, "/dist/1.0.0/file.bin", "103.21.244.10:443", nil)
	if rr.Code != http.StatusOK || rr.Body.String() != "cf-file" {
		t.Fatalf("CF peer status=%d body=%q", rr.Code, rr.Body.String())
	}
	rr = doWithRemote(http.MethodGet, "/dist/1.0.0/missing.bin", "103.21.244.10:443", nil)
	assertErrorCode(t, rr, http.StatusNotFound, "not_found")

	// Trusted proxy peer with a Cloudflare right-most untrusted hop.
	proxy := newTestEnv(t, testOptions{
		CloudflareOnly:    true,
		TrustedProxyCIDRs: "192.0.2.0/24",
	})
	stageSingle(t, proxy, "1.0.0", "file.bin", []byte("proxied-file"), nil)
	rec = proxy.getDist("1.0.0", "file.bin", map[string]string{"X-Forwarded-For": "203.0.113.9, 103.21.244.10"})
	if rec.Code != http.StatusOK || rec.Body.String() != "proxied-file" {
		t.Fatalf("trusted proxy CF chain status=%d body=%q", rec.Code, rec.Body.String())
	}
	rec = proxy.getDist("1.0.0", "file.bin", map[string]string{"X-Forwarded-For": "203.0.113.9"})
	assertErrorCode(t, rec, http.StatusForbidden, "cloudflare_only")
	rec = proxy.getDist("1.0.0", "file.bin", map[string]string{"X-Forwarded-For": "not-an-ip"})
	assertErrorCode(t, rec, http.StatusForbidden, "cloudflare_only")

	// Gate disabled allows non-Cloudflare clients.
	open := newTestEnv(t, testOptions{CloudflareOnly: false})
	stageSingle(t, open, "1.0.0", "file.bin", []byte("open-file"), nil)
	rec = open.getDist("1.0.0", "file.bin", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "open-file" {
		t.Fatalf("open env status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestDistPathTraversal(t *testing.T) {
	e := newTestEnv(t, testOptions{})
	stageSingle(t, e, "1.0.0", "ok.bin", []byte("safe-content"), nil)

	secretName := "secret-" + filepath.Base(e.root) + ".txt"
	secretPath := filepath.Join(filepath.Dir(e.root), secretName)
	if err := os.WriteFile(secretPath, []byte("TOP-SECRET-CONTENT"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(secretPath) })
	if err := os.WriteFile(filepath.Join(e.root, "notes.txt"), []byte("ROOT-SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}

	targets := []string{
		"/dist/1.0.0/..%2F" + secretName,
		"/dist/1.0.0/%2e%2e%2f" + secretName,
		"/dist/..%2F" + filepath.Base(e.root) + "%2F1.0.0%2Fok.bin",
		"/dist/1.0.0/foo%5Cbar.bin",
		"/dist/1.0.0/%2e%2e",
		"/dist/1.0.0/..",
		"/dist/1.0.0/.",
		"/dist/.staging/foo",
		"/dist/1.0.0/a/b",
		"/dist/1.0.0%5C/ok.bin",
		"/dist/1.0.0/" + secretName,
	}
	for _, target := range targets {
		rec := e.request(http.MethodGet, target, nil, nil)
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s status = %d body=%s", target, rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if strings.Contains(body, "TOP-SECRET-CONTENT") || strings.Contains(body, "ROOT-SECRET") {
			t.Fatalf("GET %s leaked secret content: %q", target, body)
		}
		if strings.Contains(body, "safe-content") {
			t.Fatalf("GET %s served safe file unexpectedly: %q", target, body)
		}
		head := e.request(http.MethodHead, target, nil, nil)
		if head.Code != http.StatusBadRequest && head.Code != http.StatusNotFound {
			t.Fatalf("HEAD %s status = %d", target, head.Code)
		}
		if head.Body.Len() != 0 {
			t.Fatalf("HEAD %s returned body %q", target, head.Body.String())
		}
	}

	rec := e.getDist("1.0.0", "ok.bin", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "safe-content" {
		t.Fatalf("legitimate file status=%d body=%q", rec.Code, rec.Body.String())
	}
}
