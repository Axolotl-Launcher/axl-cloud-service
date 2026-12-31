// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (e *testEnv) seed(id, lang, publishedAt string) map[string]any {
	e.t.Helper()
	a := sampleArticle(id)
	if lang != "" {
		a["lang"] = lang
	}
	if publishedAt != "" {
		a["published_at"] = publishedAt
	}
	return e.mustPublish(a)
}

func (e *testEnv) feed(t *testing.T, target string) (map[string]any, string) {
	t.Helper()
	rec := e.request(http.MethodGet, target, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s status = %d body=%s", target, rec.Code, rec.Body.String())
	}
	return decodeMap(t, rec), rec.Body.String()
}

func feedIDs(feed map[string]any) []string {
	items := feed["items"].([]any)
	ids := make([]string, len(items))
	for i, raw := range items {
		ids[i] = raw.(map[string]any)["id"].(string)
	}
	return ids
}

func TestFeedOrderingPaginationAndValidation(t *testing.T) {
	env := newTestEnv(t)
	// Publish out of order to verify server-side ordering by published_at DESC, id DESC.
	env.seed("article-a", "", "2026-12-01T00:00:00Z")
	env.seed("article-b", "", "2026-12-02T00:00:00Z")
	env.seed("article-c", "", "2026-12-03T00:00:00Z")
	env.seed("article-d", "", "2026-12-03T00:00:00Z") // tie with c, id d > c
	env.seed("article-e", "", "2026-12-04T00:00:00Z")
	env.seed("english-article", "en-US", "2026-12-05T00:00:00Z")
	env.seed("withdrawn-article", "", "2026-12-06T00:00:00Z")
	if rec := env.withdraw("withdrawn-article", nil); rec.Code != http.StatusOK {
		t.Fatalf("withdraw status = %d", rec.Code)
	}

	wantOrder := "article-e,article-d,article-c,article-b,article-a"

	feed, raw := env.feed(t, "/v1/news/feed")
	if strings.Contains(raw, `"items":null`) {
		t.Fatalf("items serialized as null: %s", raw)
	}
	assertKeys(t, feed, []string{"items", "next_cursor"})
	if got := strings.Join(feedIDs(feed), ","); got != wantOrder {
		t.Fatalf("default feed order = %s, want %s (raw=%s)", got, wantOrder, raw)
	}
	if feed["next_cursor"] != nil {
		t.Fatalf("next_cursor = %v, want null", feed["next_cursor"])
	}
	items := feed["items"].([]any)
	first := items[0].(map[string]any)
	assertKeys(t, first, []string{
		"id", "lang", "title", "summary", "author", "source_url", "published_at",
		"updated_at", "revision", "translation", "disclosure",
	}, "image_url")
	if first["lang"] != "zh-CN" || first["revision"] != float64(1) || first["image_url"] == nil {
		t.Fatalf("first item = %v", first)
	}
	translation := first["translation"].(map[string]any)
	assertKeys(t, translation, []string{"kind", "translated_at"}, "provider", "model", "prompt_version")
	if translation["kind"] != "machine" {
		t.Fatalf("translation kind = %v", translation["kind"])
	}

	// Explicit pagination walks all pages with a stable cursor.
	var walked []string
	cursor := ""
	for page := 0; page < 5; page++ {
		target := "/v1/news/feed?limit=2"
		if cursor != "" {
			target += "&cursor=" + cursor
		}
		pageFeed, _ := env.feed(t, target)
		pageItems := pageFeed["items"].([]any)
		if len(pageItems) == 0 {
			break
		}
		for _, raw := range pageItems {
			walked = append(walked, raw.(map[string]any)["id"].(string))
		}
		next, _ := pageFeed["next_cursor"].(string)
		if next == "" {
			if pageFeed["next_cursor"] != nil {
				t.Fatalf("next_cursor has unexpected type: %v", pageFeed["next_cursor"])
			}
			break
		}
		cursor = next
	}
	if got := strings.Join(walked, ","); got != wantOrder {
		t.Fatalf("walked feed = %s, want %s", got, wantOrder)
	}

	// The cursor is opaque base64url and does not leak JSON punctuation.
	page1, _ := env.feed(t, "/v1/news/feed?limit=2")
	cursor1 := page1["next_cursor"].(string)
	if strings.ContainsAny(cursor1, "+/=") {
		t.Fatalf("cursor is not raw base64url: %q", cursor1)
	}
	page2, _ := env.feed(t, "/v1/news/feed?limit=2&cursor="+cursor1)
	if got := strings.Join(feedIDs(page2), ","); got != "article-c,article-b" {
		t.Fatalf("page2 ids = %s", got)
	}
	page3, _ := env.feed(t, "/v1/news/feed?limit=1&cursor="+page2["next_cursor"].(string))
	if got := strings.Join(feedIDs(page3), ","); got != "article-a" || page3["next_cursor"] != nil {
		t.Fatalf("page3 = %v", page3)
	}
	// limit=50 is accepted and returns all items.
	big, _ := env.feed(t, "/v1/news/feed?limit=50")
	if len(big["items"].([]any)) != 5 {
		t.Fatalf("limit=50 returned %d items", len(big["items"].([]any)))
	}

	// Language handling.
	en, _ := env.feed(t, "/v1/news/feed?lang=en-US")
	if got := strings.Join(feedIDs(en), ","); got != "english-article" {
		t.Fatalf("en-US feed = %s", got)
	}
	normalized, _ := env.feed(t, "/v1/news/feed?lang=ZH-cn")
	if got := strings.Join(feedIDs(normalized), ","); got != wantOrder {
		t.Fatalf("normalized lang feed = %s", got)
	}
	unknownRaw := env.request(http.MethodGet, "/v1/news/feed?lang=xx-YY", nil, nil)
	if unknownRaw.Code != http.StatusOK {
		t.Fatalf("unknown lang status = %d", unknownRaw.Code)
	}
	if !strings.Contains(unknownRaw.Body.String(), `"items":[]`) || !strings.Contains(unknownRaw.Body.String(), `"next_cursor":null`) {
		t.Fatalf("unknown lang body = %s", unknownRaw.Body.String())
	}

	// Invalid query parameters return 400 with the shared envelope.
	badQueries := []string{
		"/v1/news/feed?limit=0",
		"/v1/news/feed?limit=51",
		"/v1/news/feed?limit=-1",
		"/v1/news/feed?limit=abc",
		"/v1/news/feed?limit=",
		"/v1/news/feed?lang=z",
		"/v1/news/feed?lang=zh_CN",
		"/v1/news/feed?lang=",
		"/v1/news/feed?lang=" + strings.Repeat("a", 36),
		"/v1/news/feed?cursor=not-base64!!",
		"/v1/news/feed?cursor=eyJpZCI6MX0",
		"/v1/news/feed?cursor=" + strings.Repeat("a", 513),
		"/v1/news/feed?cursor=eyJwdWJsaXNoZWRfYXQiOiJiYWQiLCJpZCI6ImEiLCJleHRyYSI6MX0",
	}
	for _, target := range badQueries {
		t.Run(target, func(t *testing.T) {
			rec := env.request(http.MethodGet, target, nil, nil)
			assertError(t, rec, http.StatusBadRequest, "invalid_request")
			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Fatalf("error Cache-Control = %q, want no-store", cc)
			}
		})
	}
}

func TestPublicArticleAndNotFound(t *testing.T) {
	env := newTestEnv(t)
	env.seed("article-one", "", "2026-12-29T00:00:00Z")

	rec := env.request(http.MethodGet, "/v1/news/articles/article-one", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("article status = %d body=%s", rec.Code, rec.Body.String())
	}
	full := decodeMap(t, rec)
	assertKeys(t, full, []string{
		"id", "lang", "title", "summary", "author", "source_url", "published_at",
		"updated_at", "revision", "translation", "disclosure", "body_html", "source", "license_notice",
	}, "image_url")
	if full["id"] != "article-one" || full["lang"] != "zh-CN" || full["revision"] != float64(1) {
		t.Fatalf("article = %v", full)
	}
	source := full["source"].(map[string]any)
	assertKeys(t, source, []string{"url", "title", "published_at"})
	if source["url"] != "https://www.minecraft.net/en-us/article/article-one" || source["title"] != "Source article-one" {
		t.Fatalf("source = %v", source)
	}
	if got := parseJSONTime(t, source["published_at"]); !got.Equal(time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("source.published_at = %s", got)
	}
	if got := parseJSONTime(t, full["published_at"]); !got.Equal(time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("published_at = %s", got)
	}
	notice := full["license_notice"].(string)
	if !strings.Contains(notice, source["url"].(string)) || !strings.Contains(notice, "原文链接") || !strings.Contains(notice, "非官方机器翻译") {
		t.Fatalf("license_notice = %q", notice)
	}
	if !strings.Contains(notice, full["disclosure"].(string)) {
		t.Fatalf("license_notice should include disclosure %q: %q", full["disclosure"], notice)
	}
	// Lang query is validated and normalized; a different localization is 404.
	if rec := env.request(http.MethodGet, "/v1/news/articles/article-one?lang=zh-cn", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("normalized lang article status = %d", rec.Code)
	}
	assertError(t, env.request(http.MethodGet, "/v1/news/articles/article-one?lang=en-US", nil, nil), http.StatusNotFound, "not_found")
	assertError(t, env.request(http.MethodGet, "/v1/news/articles/article-one?lang=z", nil, nil), http.StatusBadRequest, "invalid_request")

	// Unknown and malformed ids are 404.
	assertError(t, env.request(http.MethodGet, "/v1/news/articles/does-not-exist", nil, nil), http.StatusNotFound, "not_found")
	assertError(t, env.request(http.MethodGet, "/v1/news/articles/-bad", nil, nil), http.StatusNotFound, "not_found")
	assertError(t, env.request(http.MethodGet, "/v1/news/articles/"+strings.Repeat("a", 192), nil, nil), http.StatusNotFound, "not_found")

	// Not-found envelope details and headers.
	rec = env.request(http.MethodGet, "/v1/news/articles/does-not-exist", nil, nil)
	_, _, _ = errorEnvelope(t, rec)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("404 Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("ETag") != "" {
		t.Fatalf("404 ETag = %q, want empty", rec.Header().Get("ETag"))
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("404 CORS header = %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}

	// Withdrawn articles are 404 on the public surface.
	if rec := env.withdraw("article-one", nil); rec.Code != http.StatusOK {
		t.Fatalf("withdraw status = %d", rec.Code)
	}
	assertError(t, env.request(http.MethodGet, "/v1/news/articles/article-one", nil, nil), http.StatusNotFound, "not_found")
}

func TestPublicCachingETagCORSAndHead(t *testing.T) {
	env := newTestEnv(t)
	env.seed("cache-article", "", "2026-12-29T00:00:00Z")

	// Feed GET.
	rec := env.request(http.MethodGet, "/v1/news/feed", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("feed status = %d", rec.Code)
	}
	body := rec.Body.Bytes()
	sum := sha256.Sum256(body)
	wantTag := `"` + hex.EncodeToString(sum[:]) + `"`
	etagHeader := rec.Header().Get("ETag")
	if etagHeader != wantTag {
		t.Fatalf("ETag = %q, want strong sha256 %q", etagHeader, wantTag)
	}
	if got := rec.Header().Get("Cache-Control"); got != FeedCacheControl {
		t.Fatalf("Cache-Control = %q, want %q", got, FeedCacheControl)
	}
	if FeedCacheControl != "public, max-age=300, s-maxage=3600, stale-while-revalidate=86400" {
		t.Fatalf("FeedCacheControl = %q", FeedCacheControl)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(body)) {
		t.Fatalf("Content-Length = %q, want %d", got, len(body))
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("Access-Control-Allow-Origin = %q", got)
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Fatalf("missing X-Request-ID")
	}

	// Conditional requests: exact, weak, list, wildcard, mismatch.
	for _, inm := range []string{etagHeader, "W/" + etagHeader, `"other", ` + etagHeader, "*"} {
		req := env.request(http.MethodGet, "/v1/news/feed", nil, map[string]string{"If-None-Match": inm})
		if req.Code != http.StatusNotModified {
			t.Fatalf("If-None-Match %q status = %d, want 304", inm, req.Code)
		}
		if req.Body.Len() != 0 {
			t.Fatalf("304 body = %q, want empty", req.Body.String())
		}
		if req.Header().Get("ETag") != etagHeader {
			t.Fatalf("304 ETag = %q, want %q", req.Header().Get("ETag"), etagHeader)
		}
		if req.Header().Get("Cache-Control") != FeedCacheControl {
			t.Fatalf("304 Cache-Control = %q", req.Header().Get("Cache-Control"))
		}
		if req.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("304 CORS = %q", req.Header().Get("Access-Control-Allow-Origin"))
		}
	}
	miss := env.request(http.MethodGet, "/v1/news/feed", nil, map[string]string{"If-None-Match": `"does-not-match"`})
	if miss.Code != http.StatusOK || miss.Body.Len() == 0 {
		t.Fatalf("mismatched If-None-Match status = %d bodyLen=%d", miss.Code, miss.Body.Len())
	}

	// HEAD has the same headers as GET and no body.
	head := env.request(http.MethodHead, "/v1/news/feed", nil, nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("HEAD feed status=%d bodyLen=%d", head.Code, head.Body.Len())
	}
	if head.Header().Get("ETag") != etagHeader || head.Header().Get("Cache-Control") != FeedCacheControl {
		t.Fatalf("HEAD feed headers = %v", head.Header())
	}
	if head.Header().Get("Content-Length") != strconv.Itoa(len(body)) {
		t.Fatalf("HEAD Content-Length = %q, want %d", head.Header().Get("Content-Length"), len(body))
	}
	head304 := env.request(http.MethodHead, "/v1/news/feed", nil, map[string]string{"If-None-Match": etagHeader})
	if head304.Code != http.StatusNotModified || head304.Body.Len() != 0 {
		t.Fatalf("HEAD 304 status=%d bodyLen=%d", head304.Code, head304.Body.Len())
	}

	// CORS preflight.
	preflight := env.request(http.MethodOptions, "/v1/news/feed", nil, map[string]string{
		"Origin":                        "https://launcher.example",
		"Access-Control-Request-Method": "GET",
	})
	if preflight.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d body=%s", preflight.Code, preflight.Body.String())
	}
	if preflight.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("preflight ACAO = %q", preflight.Header().Get("Access-Control-Allow-Origin"))
	}
	allowMethods := preflight.Header().Get("Access-Control-Allow-Methods")
	if !strings.Contains(allowMethods, "GET") || !strings.Contains(allowMethods, "HEAD") || !strings.Contains(allowMethods, "OPTIONS") {
		t.Fatalf("preflight allow methods = %q", allowMethods)
	}

	// Article caching, ETag, 304 and HEAD.
	articleRec := env.request(http.MethodGet, "/v1/news/articles/cache-article", nil, nil)
	if articleRec.Code != http.StatusOK {
		t.Fatalf("article status = %d", articleRec.Code)
	}
	articleTag := `"` + sha256hex(articleRec.Body.Bytes()) + `"`
	if articleRec.Header().Get("ETag") != articleTag {
		t.Fatalf("article ETag = %q, want %q", articleRec.Header().Get("ETag"), articleTag)
	}
	if articleRec.Header().Get("Cache-Control") != FeedCacheControl {
		t.Fatalf("article Cache-Control = %q", articleRec.Header().Get("Cache-Control"))
	}
	article304 := env.request(http.MethodGet, "/v1/news/articles/cache-article", nil, map[string]string{"If-None-Match": articleTag})
	if article304.Code != http.StatusNotModified || article304.Body.Len() != 0 {
		t.Fatalf("article 304 status=%d bodyLen=%d", article304.Code, article304.Body.Len())
	}
	articleHead := env.request(http.MethodHead, "/v1/news/articles/cache-article", nil, nil)
	if articleHead.Code != http.StatusOK || articleHead.Body.Len() != 0 || articleHead.Header().Get("ETag") != articleTag {
		t.Fatalf("article HEAD status=%d bodyLen=%d etag=%q", articleHead.Code, articleHead.Body.Len(), articleHead.Header().Get("ETag"))
	}

	// Changes caching, ETag, 304 and HEAD.
	changesTarget := "/v1/news/changes?since=2026-01-01T00:00:00Z"
	changesRec := env.request(http.MethodGet, changesTarget, nil, nil)
	if changesRec.Code != http.StatusOK {
		t.Fatalf("changes status = %d body=%s", changesRec.Code, changesRec.Body.String())
	}
	if got := changesRec.Header().Get("Cache-Control"); got != "public, max-age=60, s-maxage=300" {
		t.Fatalf("changes Cache-Control = %q", got)
	}
	changesTag := changesRec.Header().Get("ETag")
	if changesTag == "" {
		t.Fatalf("missing changes ETag")
	}
	changes304 := env.request(http.MethodGet, changesTarget, nil, map[string]string{"If-None-Match": changesTag})
	if changes304.Code != http.StatusNotModified || changes304.Body.Len() != 0 {
		t.Fatalf("changes 304 status=%d bodyLen=%d", changes304.Code, changes304.Body.Len())
	}
	changesHead := env.request(http.MethodHead, changesTarget, nil, nil)
	if changesHead.Code != http.StatusOK || changesHead.Body.Len() != 0 || changesHead.Header().Get("ETag") != changesTag {
		t.Fatalf("changes HEAD status=%d bodyLen=%d etag=%q", changesHead.Code, changesHead.Body.Len(), changesHead.Header().Get("ETag"))
	}

	// Updating the article changes the feed ETag and invalidates the old one.
	env.clock.Advance(time.Minute)
	upd := sampleArticle("cache-article")
	setHash(upd, hashOf('b'))
	upd["title"] = "更新后的标题"
	upd["published_at"] = "2026-12-29T00:00:00Z"
	env.mustPublish(upd)
	after := env.request(http.MethodGet, "/v1/news/feed", nil, map[string]string{"If-None-Match": etagHeader})
	if after.Code != http.StatusOK {
		t.Fatalf("stale ETag status = %d, want 200", after.Code)
	}
	if after.Header().Get("ETag") == etagHeader {
		t.Fatalf("feed ETag did not change after update")
	}
	newFeed := decodeMap(t, after)
	if item := newFeed["items"].([]any)[0].(map[string]any); item["revision"] != float64(2) || item["title"] != "更新后的标题" {
		t.Fatalf("updated feed item = %v", item)
	}
}

func sha256hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestChangesFeed(t *testing.T) {
	env := newTestEnv(t)
	// Use sub-second precision to verify RFC 3339 timestamps with fractional
	// seconds round-trip through since/next_since.
	env.clock.Set(time.Date(2027, 1, 1, 12, 0, 0, 123456000, time.UTC))
	t0 := env.clock.Now()
	env.mustPublish(sampleArticle("a"))

	env.clock.Advance(time.Minute)
	t1 := env.clock.Now()
	upd := sampleArticle("a")
	setHash(upd, hashOf('b'))
	env.mustPublish(upd)

	env.clock.Advance(time.Minute)
	t2 := env.clock.Now()
	env.mustPublish(sampleArticle("b"))

	env.clock.Advance(time.Minute)
	t3 := env.clock.Now()
	if rec := env.withdraw("a", map[string]any{"reason": "撤回"}); rec.Code != http.StatusOK {
		t.Fatalf("withdraw status = %d", rec.Code)
	}

	env.clock.Advance(time.Minute)
	t4 := env.clock.Now()
	en := sampleArticle("c")
	en["lang"] = "en-US"
	env.mustPublish(en)

	res := env.changes(t, "/v1/news/changes?since=2027-01-01T11:00:00Z")
	if len(res.entries) != 4 {
		t.Fatalf("len(changes) = %d, want 4: %v", len(res.entries), res.entries)
	}
	type changeWant struct {
		id         string
		revision   int
		changeKind string
		at         time.Time
	}
	wants := []changeWant{
		{"a", 1, "published", t0},
		{"a", 2, "updated", t1},
		{"b", 1, "published", t2},
		{"a", 3, "withdrawn", t3},
	}
	lastAt := time.Time{}
	for i, want := range wants {
		entry := res.entries[i]
		assertKeys(t, entry, []string{"id", "lang", "revision", "change_kind", "changed_at"})
		if entry["id"] != want.id || entry["lang"] != "zh-CN" || entry["revision"] != float64(want.revision) || entry["change_kind"] != want.changeKind {
			t.Fatalf("change[%d] = %v, want %+v", i, entry, want)
		}
		at := parseJSONTime(t, entry["changed_at"])
		if !at.Equal(want.at) {
			t.Fatalf("change[%d].changed_at = %s, want %s", i, at, want.at)
		}
		if !at.After(lastAt) {
			t.Fatalf("changes not in ascending order at %d: %s", i, at)
		}
		lastAt = at
	}
	if got := mustParseTime(t, res.nextSince); !got.Equal(t3) {
		t.Fatalf("next_since = %s, want %s", got, t3)
	}

	// since is exclusive: changes at exactly since are excluded.
	strict := env.changes(t, "/v1/news/changes?since="+t1.Format(time.RFC3339Nano))
	if len(strict.entries) != 2 || strict.entries[0]["id"] != "b" || strict.entries[1]["change_kind"] != "withdrawn" {
		t.Fatalf("strict since = %v", strict.entries)
	}
	// Offsets are accepted and converted to UTC.
	offsetSince := t1.In(time.FixedZone("UTC+8", 8*3600)).Format(time.RFC3339Nano)
	offset := env.changes(t, "/v1/news/changes?since="+strings.ReplaceAll(offsetSince, "+", "%2B"))
	if len(offset.entries) != 2 || offset.entries[0]["id"] != "b" {
		t.Fatalf("offset since = %v (since=%s)", offset.entries, offsetSince)
	}

	// Pagination via next_since.
	page1 := env.changes(t, "/v1/news/changes?since=2027-01-01T11:00:00Z&limit=2")
	if len(page1.entries) != 2 || page1.entries[0]["id"] != "a" || page1.entries[1]["change_kind"] != "updated" {
		t.Fatalf("page1 = %v", page1.entries)
	}
	if got := mustParseTime(t, page1.nextSince); !got.Equal(t1) {
		t.Fatalf("page1 next_since = %s, want %s", got, t1)
	}
	page2 := env.changes(t, "/v1/news/changes?since="+page1.nextSince+"&limit=2")
	if len(page2.entries) != 2 || page2.entries[0]["id"] != "b" || page2.entries[1]["change_kind"] != "withdrawn" {
		t.Fatalf("page2 = %v", page2.entries)
	}
	if got := mustParseTime(t, page2.nextSince); !got.Equal(t3) {
		t.Fatalf("page2 next_since = %s, want %s", got, t3)
	}
	page3 := env.changes(t, "/v1/news/changes?since="+page2.nextSince)
	if len(page3.entries) != 0 {
		t.Fatalf("page3 = %v, want empty", page3.entries)
	}
	if got := mustParseTime(t, page3.nextSince); !got.Equal(t3) {
		t.Fatalf("page3 next_since = %s, want echo %s", got, t3)
	}

	// Language scoping.
	enRes := env.changes(t, "/v1/news/changes?since=2027-01-01T11:00:00Z&lang=en-US")
	if len(enRes.entries) != 1 || enRes.entries[0]["id"] != "c" || enRes.entries[0]["lang"] != "en-US" {
		t.Fatalf("en changes = %v", enRes.entries)
	}
	if got := env.changes(t, "/v1/news/changes?since=2027-01-01T11:00:00Z&lang=en-US").nextSince; got != t4.Format(time.RFC3339Nano) {
		t.Fatalf("en next_since = %q, want %q", got, t4.Format(time.RFC3339Nano))
	}
	frRec := env.request(http.MethodGet, "/v1/news/changes?since=2027-01-01T11:00:00Z&lang=fr-FR", nil, nil)
	if frRec.Code != http.StatusOK || !strings.Contains(frRec.Body.String(), `"changes":[]`) {
		t.Fatalf("empty lang changes status=%d body=%s", frRec.Code, frRec.Body.String())
	}
	if got := env.changes(t, "/v1/news/changes?since=2027-01-01T11:00:00Z&lang=fr-FR").nextSince; got != "2027-01-01T11:00:00Z" {
		t.Fatalf("fr next_since = %q", got)
	}

	// Validation.
	bad := []string{
		"/v1/news/changes",
		"/v1/news/changes?since=",
		"/v1/news/changes?since=not-a-time",
		"/v1/news/changes?since=2027-01-01",
		"/v1/news/changes?since=2027-01-01T00:00:00Z&limit=0",
		"/v1/news/changes?since=2027-01-01T00:00:00Z&limit=201",
		"/v1/news/changes?since=2027-01-01T00:00:00Z&limit=abc",
		"/v1/news/changes?since=2027-01-01T00:00:00Z&limit=",
		"/v1/news/changes?since=2027-01-01T00:00:00Z&lang=z",
	}
	for _, target := range bad {
		t.Run(target, func(t *testing.T) {
			rec := env.request(http.MethodGet, target, nil, nil)
			assertError(t, rec, http.StatusBadRequest, "invalid_request")
		})
	}
	// limit=200 is the documented maximum.
	if rec := env.request(http.MethodGet, "/v1/news/changes?since=2027-01-01T11:00:00Z&limit=200", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("limit=200 status = %d", rec.Code)
	}
}

func mustParseTime(t *testing.T, raw string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t.Fatalf("parse time %q: %v", raw, err)
	}
	return parsed.UTC()
}

func TestOpenAPI(t *testing.T) {
	env := newTestEnv(t)
	rec := env.request(http.MethodGet, "/openapi", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("openapi status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/yaml") {
		t.Fatalf("openapi Content-Type = %q", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "openapi: 3.1.0") || !strings.Contains(body, "/v1/news/feed") || !strings.Contains(body, "/v1/news/changes") {
		t.Fatalf("openapi body is missing expected content")
	}
	tag := rec.Header().Get("ETag")
	if tag == "" {
		t.Fatalf("openapi missing ETag")
	}
	notModified := env.request(http.MethodGet, "/openapi", nil, map[string]string{"If-None-Match": tag})
	if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 {
		t.Fatalf("openapi 304 status=%d bodyLen=%d", notModified.Code, notModified.Body.Len())
	}
	head := env.request(http.MethodHead, "/openapi", nil, nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("openapi HEAD status=%d bodyLen=%d", head.Code, head.Body.Len())
	}
	if got := head.Header().Get("Content-Length"); got != strconv.Itoa(len(body)) {
		t.Fatalf("openapi HEAD Content-Length = %q, want %d", got, len(body))
	}
}
