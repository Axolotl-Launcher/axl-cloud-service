// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/domain"
)

func TestPublishCreateUpdateAndIdempotency(t *testing.T) {
	env := newTestEnv(t)
	id := "minecraft-net-article-one"
	article := sampleArticle(id)
	article["published_at"] = "2026-12-29T00:00:00Z"

	// A client-supplied change_kind is validated but normalized for a new article.
	rec := env.request(http.MethodPost, "/internal/articles/publish", map[string]any{
		"article":     article,
		"change_kind": "updated",
	}, env.authHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("publish status = %d body=%s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("internal Cache-Control = %q, want no-store", cc)
	}
	created := decodeMap(t, rec)
	assertKeys(t, created, []string{"id", "lang", "revision", "status", "changed", "change_kind", "published_at", "updated_at"})
	if created["id"] != id || created["lang"] != "zh-CN" || created["revision"] != float64(1) ||
		created["status"] != "published" || created["changed"] != true || created["change_kind"] != "published" {
		t.Fatalf("create response = %v", created)
	}
	if got := parseJSONTime(t, created["published_at"]); !got.Equal(time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("published_at = %s", got)
	}
	if got := parseJSONTime(t, created["updated_at"]); !got.Equal(env.clock.Now()) {
		t.Fatalf("updated_at = %s, want clock %s", got, env.clock.Now())
	}

	// Internal get exposes source_hash/status and all stored fields.
	rec = env.request(http.MethodGet, "/internal/articles/"+id, nil, env.authHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("internal get status = %d body=%s", rec.Code, rec.Body.String())
	}
	stored := decodeMap(t, rec)
	if stored["source_hash"] != hashOf('a') || stored["status"] != "published" || stored["revision"] != float64(1) {
		t.Fatalf("internal article = %v", stored)
	}
	assertKeys(t, stored, []string{
		"id", "lang", "source_url", "source_title", "author", "image_url", "source_published_at",
		"source_hash", "title", "summary", "body_html", "disclosure", "translation", "revision",
		"status", "published_at", "updated_at", "withdrawn_at", "withdraw_reason",
	})

	// Public feed and article see the created revision.
	rec = env.request(http.MethodGet, "/v1/news/feed", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("feed status = %d body=%s", rec.Code, rec.Body.String())
	}
	feed := decodeMap(t, rec)
	if feed["next_cursor"] != nil {
		t.Fatalf("next_cursor = %v, want null", feed["next_cursor"])
	}
	items := feed["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("feed items = %v", items)
	}
	item := items[0].(map[string]any)
	assertKeys(t, item, []string{
		"id", "lang", "title", "summary", "author", "source_url", "published_at",
		"updated_at", "revision", "translation", "disclosure",
	}, "image_url")
	if item["id"] != id || item["revision"] != float64(1) || item["title"] != "标题 "+id || item["image_url"] == nil {
		t.Fatalf("feed item = %v", item)
	}
	translation := item["translation"].(map[string]any)
	assertKeys(t, translation, []string{"kind", "translated_at"}, "provider", "model", "prompt_version")
	if translation["kind"] != "machine" || translation["provider"] != "openai" || translation["model"] != "gpt-5" || translation["prompt_version"] != "prompt-v1" {
		t.Fatalf("translation = %v", translation)
	}

	rec = env.request(http.MethodGet, "/v1/news/articles/"+id, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("article status = %d body=%s", rec.Code, rec.Body.String())
	}
	full := decodeMap(t, rec)
	assertKeys(t, full, []string{
		"id", "lang", "title", "summary", "author", "source_url", "published_at",
		"updated_at", "revision", "translation", "disclosure", "body_html", "source", "license_notice",
	}, "image_url")
	source := full["source"].(map[string]any)
	assertKeys(t, source, []string{"url", "title", "published_at"})
	if source["url"] != "https://www.minecraft.net/en-us/article/"+id || source["title"] != "Source "+id {
		t.Fatalf("source = %v", source)
	}
	if got := parseJSONTime(t, source["published_at"]); !got.Equal(time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("source.published_at = %s", got)
	}
	notice := full["license_notice"].(string)
	if !strings.Contains(notice, source["url"].(string)) || !strings.Contains(notice, "原文链接") || !strings.Contains(notice, "机器翻译") {
		t.Fatalf("license_notice = %q", notice)
	}
	if full["disclosure"] != domain.DefaultDisclosure {
		t.Fatalf("disclosure = %v", full["disclosure"])
	}
	if full["body_html"] != "<p>正文 <strong>加粗</strong></p>" {
		t.Fatalf("body_html = %v", full["body_html"])
	}

	// One published change since before creation.
	changes := env.changes(t, "/v1/news/changes?since=2026-01-01T00:00:00Z")
	if len(changes.entries) != 1 || changes.entries[0]["id"] != id || changes.entries[0]["change_kind"] != "published" || changes.entries[0]["revision"] != float64(1) {
		t.Fatalf("changes = %v", changes.entries)
	}

	// Same source_hash is a no-op even when the title/body differ.
	env.clock.Advance(time.Minute)
	noopArticle := sampleArticle(id)
	noopArticle["title"] = "不应生效的标题"
	noopArticle["body_html"] = "<p>不应生效</p>"
	noopArticle["translation"].(map[string]any)["translated_at"] = "2027-01-01T00:00:00Z"
	rec = env.publish(noopArticle)
	if rec.Code != http.StatusOK {
		t.Fatalf("noop publish status = %d body=%s", rec.Code, rec.Body.String())
	}
	noop := decodeMap(t, rec)
	if noop["changed"] != false || noop["revision"] != float64(1) || noop["status"] != "published" {
		t.Fatalf("noop response = %v", noop)
	}
	if _, exists := noop["change_kind"]; exists {
		t.Fatalf("noop response should omit change_kind: %v", noop)
	}
	if got := parseJSONTime(t, noop["updated_at"]); !got.Equal(time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("noop updated_at = %s, want original timestamp", got)
	}
	fullAfterNoop := env.article(t, "/v1/news/articles/"+id)
	if fullAfterNoop["title"] != "标题 "+id || fullAfterNoop["body_html"] != "<p>正文 <strong>加粗</strong></p>" {
		t.Fatalf("no-op modified article: %v", fullAfterNoop)
	}
	if got := env.changes(t, "/v1/news/changes?since=2026-01-01T00:00:00Z"); len(got.entries) != 1 {
		t.Fatalf("no-op added changes: %v", got.entries)
	}

	// New source_hash creates revision 2 and an updated change; published_at is preserved.
	env.clock.Advance(time.Minute)
	updatedArticle := sampleArticle(id)
	setHash(updatedArticle, hashOf('b'))
	updatedArticle["title"] = "第二版标题"
	updatedArticle["body_html"] = "<p>第二版正文</p>"
	updatedArticle["published_at"] = "2027-02-01T00:00:00Z"
	rec = env.request(http.MethodPost, "/internal/articles/publish", map[string]any{
		"article":     updatedArticle,
		"change_kind": "updated",
	}, env.authHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("update publish status = %d body=%s", rec.Code, rec.Body.String())
	}
	updated := decodeMap(t, rec)
	if updated["changed"] != true || updated["revision"] != float64(2) || updated["status"] != "published" || updated["change_kind"] != "updated" {
		t.Fatalf("update response = %v", updated)
	}
	if got := parseJSONTime(t, updated["published_at"]); !got.Equal(time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("update published_at = %s, want preserved original", got)
	}
	if got := parseJSONTime(t, updated["updated_at"]); !got.Equal(env.clock.Now()) {
		t.Fatalf("update updated_at = %s", got)
	}
	full = env.article(t, "/v1/news/articles/"+id)
	if full["title"] != "第二版标题" || full["body_html"] != "<p>第二版正文</p>" || full["revision"] != float64(2) {
		t.Fatalf("article after update = %v", full)
	}
	changes = env.changes(t, "/v1/news/changes?since=2026-01-01T00:00:00Z")
	if len(changes.entries) != 2 || changes.entries[1]["change_kind"] != "updated" || changes.entries[1]["revision"] != float64(2) {
		t.Fatalf("changes after update = %v", changes.entries)
	}
	if changes.nextSince != changes.entries[1]["changed_at"] {
		t.Fatalf("next_since = %q, want last changed_at %v", changes.nextSince, changes.entries[1]["changed_at"])
	}
}

type changesResult struct {
	entries   []map[string]any
	nextSince string
}

func (e *testEnv) changes(t *testing.T, target string) changesResult {
	t.Helper()
	rec := e.request(http.MethodGet, target, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("changes status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeMap(t, rec)
	rawEntries, ok := body["changes"].([]any)
	if !ok {
		t.Fatalf("changes = %v", body["changes"])
	}
	res := changesResult{nextSince: body["next_since"].(string)}
	for _, raw := range rawEntries {
		res.entries = append(res.entries, raw.(map[string]any))
	}
	return res
}

func (e *testEnv) article(t *testing.T, target string) map[string]any {
	t.Helper()
	rec := e.request(http.MethodGet, target, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("article status = %d body=%s", rec.Code, rec.Body.String())
	}
	return decodeMap(t, rec)
}

func TestPublishDefaultsAndAllowedHTML(t *testing.T) {
	env := newTestEnv(t)
	body := `<h2>二级标题</h2><h3>三级</h3><h4>四级</h4>` +
		`<p>段落 <strong>粗体</strong> <em>斜体</em><br><a href="https://www.minecraft.net/en-us/article/x" title="原文">链接</a></p>` +
		`<ul><li>项目一</li></ul><ol><li>项目二</li></ol>` +
		`<blockquote>引用</blockquote><pre><code>fmt.Println("hi")</code></pre>` +
		`<figure><img src="https://www.minecraft.net/images/x.jpg" alt="图"><figcaption>图注</figcaption></figure>` +
		`<table><thead><tr><th>头</th></tr></thead><tbody><tr><td>值</td></tr></tbody></table>`
	article := map[string]any{
		"id":                  "minimal-article",
		"source_url":          "https://www.minecraft.net/en-us/article/minimal",
		"source_title":        "Minimal Source",
		"image_url":           nil,
		"source_published_at": "2026-12-30T08:00:00Z",
		"source_hash":         hashOf('c'),
		"title":               "最小文章",
		"body_html":           body,
		"translation": map[string]any{
			"kind":          "machine",
			"translated_at": "2026-12-31T10:00:00Z",
		},
	}
	created := env.mustPublish(article)
	if created["lang"] != "zh-CN" || created["revision"] != float64(1) || created["change_kind"] != "published" {
		t.Fatalf("defaults create = %v", created)
	}
	if got := parseJSONTime(t, created["published_at"]); !got.Equal(env.clock.Now()) {
		t.Fatalf("default published_at = %s, want now %s", got, env.clock.Now())
	}

	rec := env.request(http.MethodGet, "/v1/news/articles/minimal-article", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("article status = %d body=%s", rec.Code, rec.Body.String())
	}
	full := decodeMap(t, rec)
	if _, exists := full["image_url"]; exists {
		t.Fatalf("nil image_url should be omitted, got %v", full["image_url"])
	}
	if full["author"] != "" || full["summary"] != "" || full["disclosure"] != domain.DefaultDisclosure {
		t.Fatalf("defaults not applied: %v", full)
	}
	if full["body_html"] != body {
		t.Fatalf("allowed body_html was altered: %v", full["body_html"])
	}
	translation := full["translation"].(map[string]any)
	assertKeys(t, translation, []string{"kind", "translated_at"})
	if translation["kind"] != "machine" || parseJSONTime(t, translation["translated_at"]) != time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC) {
		t.Fatalf("translation = %v", translation)
	}
}

func TestPublishValidation(t *testing.T) {
	env := newTestEnv(t)
	mutate := func(fn func(map[string]any)) map[string]any {
		a := sampleArticle("valid-id")
		fn(a)
		return a
	}
	cases := []struct {
		name    string
		article map[string]any
	}{
		{name: "missing id", article: mutate(func(a map[string]any) { delete(a, "id") })},
		{name: "empty id", article: mutate(func(a map[string]any) { a["id"] = "" })},
		{name: "id leading dash", article: mutate(func(a map[string]any) { a["id"] = "-bad" })},
		{name: "id space", article: mutate(func(a map[string]any) { a["id"] = "has space" })},
		{name: "id slash", article: mutate(func(a map[string]any) { a["id"] = "a/b" })},
		{name: "id too long", article: mutate(func(a map[string]any) { a["id"] = strings.Repeat("a", 192) })},
		{name: "bad lang underscore", article: mutate(func(a map[string]any) { a["lang"] = "zh_CN" })},
		{name: "bad lang short", article: mutate(func(a map[string]any) { a["lang"] = "z" })},
		{name: "bad lang too long", article: mutate(func(a map[string]any) { a["lang"] = strings.Repeat("a", 36) })},
		{name: "bad lang empty subtag", article: mutate(func(a map[string]any) { a["lang"] = "zh--CN" })},
		{name: "missing source_url", article: mutate(func(a map[string]any) { delete(a, "source_url") })},
		{name: "relative source_url", article: mutate(func(a map[string]any) { a["source_url"] = "/article/x" })},
		{name: "ftp source_url", article: mutate(func(a map[string]any) { a["source_url"] = "ftp://example.com/a" })},
		{name: "javascript source_url", article: mutate(func(a map[string]any) { a["source_url"] = "javascript:alert(1)" })},
		{name: "hostless source_url", article: mutate(func(a map[string]any) { a["source_url"] = "https://" })},
		{name: "empty image_url", article: mutate(func(a map[string]any) { a["image_url"] = "" })},
		{name: "bad image_url scheme", article: mutate(func(a map[string]any) { a["image_url"] = "ftp://example.com/a.jpg" })},
		{name: "javascript image_url", article: mutate(func(a map[string]any) { a["image_url"] = "javascript:alert(1)" })},
		{name: "data image_url", article: mutate(func(a map[string]any) { a["image_url"] = "data:image/png;base64,AAAA" })},
		{name: "missing source_title", article: mutate(func(a map[string]any) { delete(a, "source_title") })},
		{name: "blank source_title", article: mutate(func(a map[string]any) { a["source_title"] = "  " })},
		{name: "long source_title", article: mutate(func(a map[string]any) { a["source_title"] = strings.Repeat("s", 501) })},
		{name: "long author", article: mutate(func(a map[string]any) { a["author"] = strings.Repeat("a", 301) })},
		{name: "missing source_published_at", article: mutate(func(a map[string]any) { delete(a, "source_published_at") })},
		{name: "bad source_published_at", article: mutate(func(a map[string]any) { a["source_published_at"] = "2026-12-30" })},
		{name: "missing source_hash", article: mutate(func(a map[string]any) { delete(a, "source_hash") })},
		{name: "uppercase source_hash", article: mutate(func(a map[string]any) { a["source_hash"] = strings.Repeat("A", 64) })},
		{name: "short source_hash", article: mutate(func(a map[string]any) { a["source_hash"] = strings.Repeat("a", 63) })},
		{name: "non-hex source_hash", article: mutate(func(a map[string]any) { a["source_hash"] = strings.Repeat("g", 64) })},
		{name: "missing title", article: mutate(func(a map[string]any) { delete(a, "title") })},
		{name: "blank title", article: mutate(func(a map[string]any) { a["title"] = " \t " })},
		{name: "long title", article: mutate(func(a map[string]any) { a["title"] = strings.Repeat("字", 301) })},
		{name: "long summary", article: mutate(func(a map[string]any) { a["summary"] = strings.Repeat("字", 1001) })},
		{name: "missing body_html", article: mutate(func(a map[string]any) { delete(a, "body_html") })},
		{name: "blank body_html", article: mutate(func(a map[string]any) { a["body_html"] = "   " })},
		{name: "oversized body_html", article: mutate(func(a map[string]any) { a["body_html"] = strings.Repeat("a", MaxBodyHTMLBytes+1) })},
		{name: "long disclosure", article: mutate(func(a map[string]any) { a["disclosure"] = strings.Repeat("字", 2001) })},
		{name: "missing translation", article: mutate(func(a map[string]any) { delete(a, "translation") })},
		{name: "translation null", article: mutate(func(a map[string]any) { a["translation"] = nil })},
		{name: "wrong translation kind", article: mutate(func(a map[string]any) { a["translation"].(map[string]any)["kind"] = "human" })},
		{name: "missing translation kind", article: mutate(func(a map[string]any) { delete(a["translation"].(map[string]any), "kind") })},
		{name: "missing translated_at", article: mutate(func(a map[string]any) { delete(a["translation"].(map[string]any), "translated_at") })},
		{name: "bad translated_at", article: mutate(func(a map[string]any) { a["translation"].(map[string]any)["translated_at"] = "yesterday" })},
		{name: "long provider", article: mutate(func(a map[string]any) { a["translation"].(map[string]any)["provider"] = strings.Repeat("p", 65) })},
		{name: "long model", article: mutate(func(a map[string]any) { a["translation"].(map[string]any)["model"] = strings.Repeat("m", 129) })},
		{name: "long prompt_version", article: mutate(func(a map[string]any) { a["translation"].(map[string]any)["prompt_version"] = strings.Repeat("v", 65) })},
		{name: "bad published_at", article: mutate(func(a map[string]any) { a["published_at"] = "not-a-time" })},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.publish(tc.article)
			assertError(t, rec, http.StatusBadRequest, "invalid_request")
			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Fatalf("Cache-Control = %q, want no-store", cc)
			}
		})
	}

	// Body-level errors.
	subtests := []struct {
		name string
		body any
		code int
		err  string
	}{
		{name: "invalid json", body: "{not json", code: http.StatusBadRequest, err: "invalid_request"},
		{name: "empty body", body: "", code: http.StatusBadRequest, err: "invalid_request"},
		{name: "array body", body: "[]", code: http.StatusBadRequest, err: "invalid_request"},
		{name: "missing article", body: `{}`, code: http.StatusBadRequest, err: "invalid_request"},
		{name: "null article", body: `{"article":null}`, code: http.StatusBadRequest, err: "invalid_request"},
		{name: "withdrawn change_kind", body: map[string]any{"article": sampleArticle("valid-id"), "change_kind": "withdrawn"}, code: http.StatusBadRequest, err: "invalid_request"},
		{name: "invalid change_kind", body: map[string]any{"article": sampleArticle("valid-id"), "change_kind": "other"}, code: http.StatusBadRequest, err: "invalid_request"},
	}
	for _, tc := range subtests {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.request(http.MethodPost, "/internal/articles/publish", tc.body, env.authHeaders())
			assertError(t, rec, tc.code, tc.err)
		})
	}

	// None of the rejected requests may have written data.
	rec := env.request(http.MethodGet, "/v1/news/feed", nil, nil)
	feed := decodeMap(t, rec)
	if items := feed["items"].([]any); len(items) != 0 {
		t.Fatalf("rejected publishes leaked into feed: %v", items)
	}
	changes := env.changes(t, "/v1/news/changes?since=2026-01-01T00:00:00Z")
	if len(changes.entries) != 0 {
		t.Fatalf("rejected publishes added changes: %v", changes.entries)
	}
}

func TestPublishUnsafeHTML(t *testing.T) {
	env := newTestEnv(t)
	cases := []struct {
		name string
		html string
	}{
		{name: "script", html: `<p>ok</p><script>alert(1)</script>`},
		{name: "uppercase script", html: `<SCRIPT>alert(1)</SCRIPT>`},
		{name: "script no close", html: `<p>x</p><script src="https://evil.example/x.js">`},
		{name: "style", html: `<style>p{color:red}</style><p>x</p>`},
		{name: "onclick", html: `<p onclick="alert(1)">x</p>`},
		{name: "onerror quoted", html: `<img src="https://www.minecraft.net/a.png" onerror="alert(1)">`},
		{name: "onerror unquoted", html: `<img src="https://www.minecraft.net/a.png" onerror=alert(1)>`},
		{name: "onmouseover", html: `<p onmouseover = "x()">x</p>`},
		{name: "javascript href", html: `<a href="javascript:alert(1)">x</a>`},
		{name: "mixed case javascript href", html: `<a href="jAvAsCrIpT:alert(1)">x</a>`},
		{name: "entity obfuscated javascript href", html: `<a href="java&#x09;script:alert(1)">x</a>`},
		{name: "whitespace obfuscated javascript href", html: "<a href=\"java\nscript:alert(1)\">x</a>"},
		{name: "data img", html: `<img src="data:image/png;base64,AAAA">`},
		{name: "uppercase data img", html: `<img src="DATA:image/svg+xml,<svg></svg>">`},
		{name: "style attr javascript", html: `<p style="background:url(javascript:alert(1))">x</p>`},
		{name: "iframe javascript", html: `<iframe src="javascript:alert(1)"></iframe>`},
		{name: "relative anchor", html: `<a href="/relative/path">x</a>`},
		{name: "empty anchor href", html: `<a href="">x</a>`},
		{name: "relative image", html: `<img src="/img.png">`},
		{name: "object tag", html: `<object data="https://example.com/x"></object>`},
		{name: "embed tag", html: `<embed src="https://example.com/x">`},
		{name: "form tag", html: `<form action="https://example.com"><p>x</p></form>`},
		{name: "svg tag", html: `<svg><p>x</p></svg>`},
		{name: "srcset", html: `<img src="https://www.minecraft.net/a.png" srcset="https://www.minecraft.net/a.png 2x">`},
		{name: "srcdoc", html: `<iframe srcdoc="<script>alert(1)</script>"></iframe>`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			article := sampleArticle("unsafe-" + strings.ReplaceAll(tc.name, " ", "-"))
			article["id"] = "unsafe-html"
			article["body_html"] = tc.html
			rec := env.publish(article)
			assertError(t, rec, http.StatusBadRequest, "unsafe_html")
		})
	}
	rec := env.request(http.MethodGet, "/v1/news/feed", nil, nil)
	if items := decodeMap(t, rec)["items"].([]any); len(items) != 0 {
		t.Fatalf("unsafe HTML publish leaked: %v", items)
	}
}

func TestWithdrawAndRepublish(t *testing.T) {
	env := newTestEnv(t)
	id := "withdraw-article"
	article := sampleArticle(id)
	article["published_at"] = "2026-12-29T00:00:00Z"
	env.mustPublish(article)

	env.clock.Advance(time.Minute)
	rec := env.withdraw(id, map[string]any{"reason": "内容有误"})
	if rec.Code != http.StatusOK {
		t.Fatalf("withdraw status = %d body=%s", rec.Code, rec.Body.String())
	}
	withdrawn := decodeMap(t, rec)
	assertKeys(t, withdrawn, []string{"id", "lang", "status", "revision", "changed", "withdrawn_at", "updated_at"})
	if withdrawn["id"] != id || withdrawn["lang"] != "zh-CN" || withdrawn["status"] != "withdrawn" ||
		withdrawn["changed"] != true || withdrawn["revision"] != float64(2) {
		t.Fatalf("withdraw response = %v", withdrawn)
	}
	withdrawnAt := parseJSONTime(t, withdrawn["withdrawn_at"])
	if !withdrawnAt.Equal(env.clock.Now()) {
		t.Fatalf("withdrawn_at = %s, want %s", withdrawnAt, env.clock.Now())
	}

	rec = env.request(http.MethodGet, "/internal/articles/"+id, nil, env.authHeaders())
	stored := decodeMap(t, rec)
	if stored["status"] != "withdrawn" || stored["withdraw_reason"] != "内容有误" || stored["revision"] != float64(2) {
		t.Fatalf("internal after withdraw = %v", stored)
	}
	if parseJSONTime(t, stored["withdrawn_at"]) != withdrawnAt {
		t.Fatalf("internal withdrawn_at = %v", stored["withdrawn_at"])
	}

	// Public feed/article exclude withdrawn items.
	rec = env.request(http.MethodGet, "/v1/news/feed", nil, nil)
	if items := decodeMap(t, rec)["items"].([]any); len(items) != 0 {
		t.Fatalf("withdrawn item still in feed: %v", items)
	}
	rec = env.request(http.MethodGet, "/v1/news/articles/"+id, nil, nil)
	assertError(t, rec, http.StatusNotFound, "not_found")

	// Changes include the withdrawal so consumers can remove it.
	changes := env.changes(t, "/v1/news/changes?since=2026-01-01T00:00:00Z")
	if len(changes.entries) != 2 || changes.entries[1]["change_kind"] != "withdrawn" || changes.entries[1]["revision"] != float64(2) {
		t.Fatalf("changes after withdraw = %v", changes.entries)
	}

	// Withdrawing again is idempotent and does not bump revision or change feed.
	env.clock.Advance(time.Minute)
	rec = env.withdraw(id, map[string]any{"reason": "另一个原因"})
	if rec.Code != http.StatusOK {
		t.Fatalf("idempotent withdraw status = %d body=%s", rec.Code, rec.Body.String())
	}
	again := decodeMap(t, rec)
	if again["changed"] != false || again["status"] != "withdrawn" || again["revision"] != float64(2) {
		t.Fatalf("idempotent withdraw = %v", again)
	}
	if parseJSONTime(t, again["withdrawn_at"]) != withdrawnAt {
		t.Fatalf("idempotent withdraw changed withdrawn_at")
	}
	if len(env.changes(t, "/v1/news/changes?since=2026-01-01T00:00:00Z").entries) != 2 {
		t.Fatalf("idempotent withdraw added change row")
	}
	// Empty body is allowed for withdraw.
	rec = env.withdraw(id, nil)
	if rec.Code != http.StatusOK || decodeMap(t, rec)["changed"] != false {
		t.Fatalf("empty-body idempotent withdraw status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Unknown id, wrong language, invalid payload, and revision conflicts.
	assertError(t, env.withdraw("missing-id", map[string]any{}), http.StatusNotFound, "not_found")
	assertError(t, env.withdraw(id, map[string]any{"lang": "en-US"}), http.StatusNotFound, "not_found")
	assertError(t, env.withdraw(id, map[string]any{"lang": "zh_CN"}), http.StatusBadRequest, "invalid_request")
	assertError(t, env.withdraw("Bad%20Id", map[string]any{}), http.StatusNotFound, "not_found")
	assertError(t, env.withdraw(id, `{"bad json"`), http.StatusBadRequest, "invalid_request")
	assertError(t, env.withdraw(id, map[string]any{"revision": 1}), http.StatusConflict, "revision_conflict")
	assertError(t, env.withdraw(id, map[string]any{"revision": 0}), http.StatusBadRequest, "invalid_request")
	assertError(t, env.withdraw(id, map[string]any{"reason": strings.Repeat("r", 1001)}), http.StatusBadRequest, "invalid_request")
	if rec := env.withdraw(id, map[string]any{"revision": 2}); rec.Code != http.StatusOK {
		t.Fatalf("matching revision idempotent withdraw status = %d", rec.Code)
	}

	// Republish with the same hash is a no-op and keeps the article withdrawn.
	env.clock.Advance(time.Minute)
	same := sampleArticle(id)
	same["title"] = "不应发布"
	rec = env.publish(same)
	if rec.Code != http.StatusOK {
		t.Fatalf("same-hash republish status = %d body=%s", rec.Code, rec.Body.String())
	}
	sameOut := decodeMap(t, rec)
	if sameOut["changed"] != false || sameOut["status"] != "withdrawn" || sameOut["revision"] != float64(2) {
		t.Fatalf("same-hash republish = %v", sameOut)
	}
	assertError(t, env.request(http.MethodGet, "/v1/news/articles/"+id, nil, nil), http.StatusNotFound, "not_found")
	if len(env.changes(t, "/v1/news/changes?since=2026-01-01T00:00:00Z").entries) != 2 {
		t.Fatalf("same-hash republish added change row")
	}

	// Republish with a new hash publishes revision 3 and clears withdrawal fields.
	env.clock.Advance(time.Minute)
	rep := sampleArticle(id)
	setHash(rep, hashOf('d'))
	rep["title"] = "重新发布"
	rep["body_html"] = "<p>重新发布正文</p>"
	rep["published_at"] = "2027-01-05T00:00:00Z"
	rec = env.publish(rep)
	if rec.Code != http.StatusOK {
		t.Fatalf("republish status = %d body=%s", rec.Code, rec.Body.String())
	}
	repOut := decodeMap(t, rec)
	if repOut["changed"] != true || repOut["status"] != "published" || repOut["revision"] != float64(3) || repOut["change_kind"] != "published" {
		t.Fatalf("republish response = %v", repOut)
	}
	if got := parseJSONTime(t, repOut["published_at"]); !got.Equal(time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("republish published_at = %s", got)
	}
	rec = env.request(http.MethodGet, "/internal/articles/"+id, nil, env.authHeaders())
	stored = decodeMap(t, rec)
	if stored["withdrawn_at"] != nil || stored["withdraw_reason"] != nil || stored["status"] != "published" {
		t.Fatalf("internal after republish = %v", stored)
	}
	full := env.article(t, "/v1/news/articles/"+id)
	if full["title"] != "重新发布" || full["revision"] != float64(3) {
		t.Fatalf("public article after republish = %v", full)
	}
	changes = env.changes(t, "/v1/news/changes?since=2026-01-01T00:00:00Z")
	if len(changes.entries) != 3 || changes.entries[2]["change_kind"] != "published" || changes.entries[2]["revision"] != float64(3) {
		t.Fatalf("changes after republish = %v", changes.entries)
	}

	// Language scoping: withdrawing en-US leaves zh-CN untouched.
	en := sampleArticle("english-article")
	en["lang"] = "en-US"
	env.mustPublish(en)
	rec = env.withdraw("english-article", map[string]any{"lang": "en-US"})
	if rec.Code != http.StatusOK {
		t.Fatalf("en withdraw status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeMap(t, rec); got["lang"] != "en-US" || got["changed"] != true {
		t.Fatalf("en withdraw = %v", got)
	}
}

func TestRestoreRevision(t *testing.T) {
	env := newTestEnv(t)
	id := "restore-article"
	env.mustPublish(sampleArticle(id)) // rev1 "Title a"

	env.clock.Advance(time.Minute)
	v2 := sampleArticle(id)
	setHash(v2, hashOf('b'))
	v2["title"] = "V2"
	v2["body_html"] = "<p>v2</p>"
	env.mustPublish(v2) // rev2 updated

	env.clock.Advance(time.Minute)
	restore := func(rev string) *httptest.ResponseRecorder {
		return env.request(http.MethodPost, "/internal/articles/"+id+"/revisions/"+rev+"/restore", nil, env.authHeaders())
	}

	assertError(t, env.request(http.MethodPost, "/internal/articles/missing/revisions/1/restore", nil, env.authHeaders()), http.StatusNotFound, "not_found")
	assertError(t, restore("99"), http.StatusNotFound, "revision_not_found")
	assertError(t, restore("abc"), http.StatusBadRequest, "invalid_request")
	assertError(t, restore("0"), http.StatusBadRequest, "invalid_request")
	assertError(t, env.request(http.MethodPost, "/internal/articles/Bad%20Id/revisions/1/restore", nil, env.authHeaders()), http.StatusNotFound, "not_found")

	// Restoring the current revision is a no-op.
	rec := restore("2")
	if rec.Code != http.StatusOK {
		t.Fatalf("restore current status = %d body=%s", rec.Code, rec.Body.String())
	}
	same := decodeMap(t, rec)
	if same["changed"] != false || same["revision"] != float64(2) || same["status"] != "published" {
		t.Fatalf("restore current = %v", same)
	}

	// Restoring revision 1 creates revision 3 with the old content.
	env.clock.Advance(time.Minute)
	rec = restore("1")
	if rec.Code != http.StatusOK {
		t.Fatalf("restore rev1 status = %d body=%s", rec.Code, rec.Body.String())
	}
	restored := decodeMap(t, rec)
	if restored["changed"] != true || restored["status"] != "published" || restored["revision"] != float64(3) || restored["change_kind"] != "updated" {
		t.Fatalf("restore rev1 = %v", restored)
	}
	full := env.article(t, "/v1/news/articles/"+id)
	if full["title"] != "标题 "+id || full["body_html"] != "<p>正文 <strong>加粗</strong></p>" || full["revision"] != float64(3) {
		t.Fatalf("article after restore = %v", full)
	}
	if got := parseJSONTime(t, full["published_at"]); !got.Equal(time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("restored published_at = %s, want preserved", got)
	}
	changes := env.changes(t, "/v1/news/changes?since=2026-01-01T00:00:00Z")
	kinds := []string{}
	for _, c := range changes.entries {
		kinds = append(kinds, c["change_kind"].(string))
	}
	if strings.Join(kinds, ",") != "published,updated,updated" {
		t.Fatalf("changes after restore = %v", kinds)
	}
	if changes.entries[2]["revision"] != float64(3) {
		t.Fatalf("restore change = %v", changes.entries[2])
	}

	// Restoring revision 2 brings back V2 as revision 4.
	env.clock.Advance(time.Minute)
	rec = restore("2")
	if rec.Code != http.StatusOK {
		t.Fatalf("restore rev2 status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeMap(t, rec); got["revision"] != float64(4) || got["changed"] != true {
		t.Fatalf("restore rev2 = %v", got)
	}
	full = env.article(t, "/v1/news/articles/"+id)
	if full["title"] != "V2" || full["revision"] != float64(4) {
		t.Fatalf("article after restore rev2 = %v", full)
	}

	// Restoring while withdrawn republishes with change_kind published.
	env.clock.Advance(time.Minute)
	rec = env.withdraw(id, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("withdraw status = %d", rec.Code)
	}
	env.clock.Advance(time.Minute)
	rec = restore("1")
	if rec.Code != http.StatusOK {
		t.Fatalf("restore while withdrawn status = %d body=%s", rec.Code, rec.Body.String())
	}
	out := decodeMap(t, rec)
	if out["changed"] != true || out["revision"] != float64(6) || out["status"] != "published" || out["change_kind"] != "published" {
		t.Fatalf("restore while withdrawn = %v", out)
	}
	full = env.article(t, "/v1/news/articles/"+id)
	if full["title"] != "标题 "+id || full["revision"] != float64(6) {
		t.Fatalf("article after restore while withdrawn = %v", full)
	}

	// Language can be passed in the body or query string; unknown language is 404.
	env.mustPublish(func() map[string]any {
		a := sampleArticle(id)
		a["lang"] = "en-US"
		return a
	}())
	rec = env.request(http.MethodPost, "/internal/articles/"+id+"/revisions/1/restore?lang=en-US", nil, env.authHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("restore via query lang status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeMap(t, rec); got["lang"] != "en-US" {
		t.Fatalf("restore via query lang = %v", got)
	}
	rec = env.request(http.MethodPost, "/internal/articles/"+id+"/revisions/1/restore", map[string]any{"lang": "ja-JP"}, env.authHeaders())
	assertError(t, rec, http.StatusNotFound, "not_found")
}

func TestInternalAuth(t *testing.T) {
	env := newTestEnv(t)
	article := sampleArticle("auth-article")

	// No credentials.
	rec := env.publishRaw(article, nil)
	assertError(t, rec, http.StatusUnauthorized, "unauthorized")
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("401 Cache-Control = %q, want no-store", cc)
	}
	// Wrong bearer token.
	rec = env.publishRaw(article, map[string]string{"Authorization": "Bearer wrong"})
	assertError(t, rec, http.StatusUnauthorized, "unauthorized")
	// Wrong X-Service-Token.
	rec = env.publishRaw(article, map[string]string{"X-Service-Token": "wrong"})
	assertError(t, rec, http.StatusUnauthorized, "unauthorized")
	// GET endpoints are protected too.
	for _, target := range []string{
		"/internal/articles/auth-article",
	} {
		rec = env.request(http.MethodGet, target, nil, nil)
		assertError(t, rec, http.StatusUnauthorized, "unauthorized")
	}
	assertError(t, env.request(http.MethodPost, "/internal/articles/auth-article/withdraw", nil, nil), http.StatusUnauthorized, "unauthorized")
	assertError(t, env.request(http.MethodPost, "/internal/articles/auth-article/revisions/1/restore", nil, nil), http.StatusUnauthorized, "unauthorized")

	// Valid bearer token works.
	rec = env.publishRaw(sampleArticle("auth-article"), env.authHeaders())
	if rec.Code != http.StatusOK {
		t.Fatalf("valid bearer status = %d body=%s", rec.Code, rec.Body.String())
	}
	// Valid X-Service-Token works for idempotent republish.
	rec = env.publishRaw(sampleArticle("auth-article"), map[string]string{"X-Service-Token": testToken})
	if rec.Code != http.StatusOK || decodeMap(t, rec)["changed"] != false {
		t.Fatalf("valid X-Service-Token status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Public endpoints need no auth.
	if rec := env.request(http.MethodGet, "/v1/news/feed", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("public feed status = %d", rec.Code)
	}

	// Unconfigured service token returns 503 service_auth_unconfigured.
	unconfigured := newTestEnv(t, func(o *Options) { o.ServiceToken = "" })
	rec = unconfigured.request(http.MethodPost, "/internal/articles/publish", map[string]any{"article": sampleArticle("auth-article")}, map[string]string{"Authorization": "Bearer anything"})
	assertError(t, rec, http.StatusServiceUnavailable, "service_auth_unconfigured")
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("503 Cache-Control = %q, want no-store", cc)
	}
	assertError(t, unconfigured.request(http.MethodGet, "/internal/articles/auth-article", nil, nil), http.StatusServiceUnavailable, "service_auth_unconfigured")
	assertError(t, unconfigured.withdraw("auth-article", nil), http.StatusServiceUnavailable, "service_auth_unconfigured")
}

func TestConcurrentPublishIdempotent(t *testing.T) {
	env := newTestEnv(t)
	const workers = 12
	var wg sync.WaitGroup
	results := make([]*httptest.ResponseRecorder, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := env.publish(sampleArticle("concurrent-article"))
			results[idx] = rec
		}(i)
	}
	wg.Wait()
	changedCount := 0
	for i, rec := range results {
		if rec.Code != http.StatusOK {
			t.Fatalf("worker %d status = %d body=%s", i, rec.Code, rec.Body.String())
		}
		body := decodeMap(t, rec)
		if body["revision"] != float64(1) || body["status"] != "published" {
			t.Fatalf("worker %d body = %v", i, body)
		}
		if body["changed"] == true {
			changedCount++
			if body["change_kind"] != "published" {
				t.Fatalf("worker %d changed kind = %v", i, body["change_kind"])
			}
		}
	}
	if changedCount != 1 {
		t.Fatalf("changedCount = %d, want 1", changedCount)
	}
	changes := env.changes(t, "/v1/news/changes?since=2026-01-01T00:00:00Z")
	if len(changes.entries) != 1 || changes.entries[0]["revision"] != float64(1) {
		t.Fatalf("changes = %v", changes.entries)
	}
	full := env.article(t, "/v1/news/articles/concurrent-article")
	if full["revision"] != float64(1) {
		t.Fatalf("feed revision = %v", full["revision"])
	}
}
