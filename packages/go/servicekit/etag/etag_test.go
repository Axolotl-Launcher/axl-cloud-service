// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package etag

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStrong(t *testing.T) {
	got := Strong([]byte("hello"))
	want := `"2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"`
	if got != want {
		t.Errorf("Strong(hello) = %s, want %s", got, want)
	}
	empty := Strong(nil)
	if empty != Strong([]byte{}) {
		t.Errorf("Strong(nil) != Strong(empty)")
	}
	if !strings.HasPrefix(empty, `"`) || !strings.HasSuffix(empty, `"`) {
		t.Errorf("Strong(nil) not quoted: %s", empty)
	}
	if Strong([]byte("a")) == Strong([]byte("b")) {
		t.Error("different inputs produced the same ETag")
	}
}

func TestMatch(t *testing.T) {
	cases := []struct {
		name   string
		header string
		etag   string
		want   bool
	}{
		{"exact strong", `"abc"`, `"abc"`, true},
		{"weak header matches strong", `W/"abc"`, `"abc"`, true},
		{"strong header matches weak etag", `"abc"`, `W/"abc"`, true},
		{"both weak", `W/"abc"`, `W/"abc"`, true},
		{"mismatch", `"def"`, `"abc"`, false},
		{"list contains match", `"x", "abc", "y"`, `"abc"`, true},
		{"list contains weak match", `"x", W/"abc"`, `"abc"`, true},
		{"list without match", `"x", "y"`, `"abc"`, false},
		{"wildcard", `*`, `"abc"`, true},
		{"wildcard in list", `"x", *`, `"abc"`, true},
		{"empty header", ``, `"abc"`, false},
		{"empty etag", `"abc"`, ``, false},
		{"empty etag wildcard", `*`, ``, false},
		{"whitespace", "  \"abc\"  ", `"abc"`, true},
		{"malformed unclosed quote", `"abc`, `"abc"`, false},
		{"comma inside quotes", `"a,b"`, `"a,b"`, true},
		{"comma inside quotes in list", `"x", "a,b"`, `"a,b"`, true},
		{"weak prefix inside quotes is opaque", `"W/abc"`, `"abc"`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Match(tc.header, tc.etag); got != tc.want {
				t.Errorf("Match(%q, %q) = %v, want %v", tc.header, tc.etag, got, tc.want)
			}
		})
	}
}

func TestIfNoneMatch(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if IfNoneMatch(req, `"abc"`) {
		t.Error("request without header should not match")
	}
	req.Header.Set("If-None-Match", `"abc"`)
	if !IfNoneMatch(req, `"abc"`) {
		t.Error("matching If-None-Match not detected")
	}
	if IfNoneMatch(nil, `"abc"`) {
		t.Error("nil request should not match")
	}
}

func TestNotModified(t *testing.T) {
	tag := Strong([]byte("payload"))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	if NotModified(rec, req, tag) {
		t.Fatal("NotModified should be false without If-None-Match")
	}
	if got := rec.Header().Get("ETag"); got != tag {
		t.Errorf("ETag = %q, want %q", got, tag)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("code = %d, want default 200", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("If-None-Match", tag)
	rec = httptest.NewRecorder()
	if !NotModified(rec, req, tag) {
		t.Fatal("NotModified should be true for matching tag")
	}
	if rec.Code != http.StatusNotModified {
		t.Errorf("code = %d, want 304", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("304 response has body %q", rec.Body.String())
	}
	if got := rec.Header().Get("ETag"); got != tag {
		t.Errorf("ETag on 304 = %q, want %q", got, tag)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("If-None-Match", "*")
	rec = httptest.NewRecorder()
	if !NotModified(rec, req, tag) {
		t.Fatal("wildcard If-None-Match should match")
	}
	if rec.Code != http.StatusNotModified {
		t.Errorf("wildcard code = %d, want 304", rec.Code)
	}
}
