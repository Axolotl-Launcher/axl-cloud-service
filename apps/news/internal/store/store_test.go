// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/domain"
)

func testInput(id, lang, hash string) PublishInput {
	image := "https://www.minecraft.net/images/" + id + ".jpg"
	return PublishInput{
		ID:                id,
		Lang:              lang,
		SourceURL:         "https://www.minecraft.net/en-us/article/" + id,
		SourceTitle:       "Source " + id,
		Author:            "Mojang",
		ImageURL:          &image,
		SourcePublishedAt: time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC),
		SourceHash:        hash,
		Title:             "Title " + hash[:1],
		Summary:           "Summary",
		BodyHTML:          "<p>Body " + hash[:1] + "</p>",
		Disclosure:        domain.DefaultDisclosure,
		Translation: domain.Translation{
			Kind:          domain.TranslationKindMachine,
			Provider:      "openai",
			Model:         "gpt-5",
			PromptVersion: "v1",
			TranslatedAt:  time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC),
		},
	}
}

func hashOf(ch byte) string {
	return strings.Repeat(string(ch), 64)
}

func TestMemoryStorePublishLifecycle(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	t0 := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	// Create.
	in := testInput("article-one", "zh-CN", hashOf('a'))
	out, err := s.PublishArticle(ctx, in, t0)
	if err != nil {
		t.Fatalf("PublishArticle create: %v", err)
	}
	if !out.Changed || out.ChangeKind != domain.ChangeKindPublished {
		t.Fatalf("create outcome = %+v", out)
	}
	if out.Article.Revision != 1 || out.Article.Status != domain.StatusPublished {
		t.Fatalf("created article = %+v", out.Article)
	}
	if !out.Article.PublishedAt.Equal(t0) || !out.Article.UpdatedAt.Equal(t0) {
		t.Fatalf("timestamps = published %s updated %s", out.Article.PublishedAt, out.Article.UpdatedAt)
	}
	if out.Article.WithdrawnAt != nil || out.Article.WithdrawReason != nil {
		t.Fatalf("unexpected withdrawal fields: %+v", out.Article)
	}

	got, err := s.GetArticle(ctx, "article-one", "zh-CN")
	if err != nil {
		t.Fatalf("GetArticle: %v", err)
	}
	if got.SourceHash != hashOf('a') || got.Title != "Title a" || got.SourceURL != in.SourceURL {
		t.Fatalf("got = %+v", got)
	}
	if _, err := s.GetArticle(ctx, "missing", "zh-CN"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetArticle missing err = %v, want ErrNotFound", err)
	}

	feed, err := s.ListPublished(ctx, "zh-CN", 10, nil)
	if err != nil || len(feed) != 1 || feed[0].ID != "article-one" {
		t.Fatalf("ListPublished = %+v err=%v", feed, err)
	}
	if other, err := s.ListPublished(ctx, "en-US", 10, nil); err != nil || len(other) != 0 {
		t.Fatalf("ListPublished other lang = %+v err=%v", other, err)
	}
	changes, err := s.ListChanges(ctx, "zh-CN", t0.Add(-time.Hour), 10)
	if err != nil || len(changes) != 1 || changes[0].ChangeKind != domain.ChangeKindPublished || changes[0].Revision != 1 || changes[0].Seq != 1 {
		t.Fatalf("ListChanges after create = %+v err=%v", changes, err)
	}

	// Same source_hash is an idempotent no-op even if other fields differ.
	noop := testInput("article-one", "zh-CN", hashOf('a'))
	noop.Title = "Changed title ignored"
	t1 := t0.Add(time.Minute)
	out, err = s.PublishArticle(ctx, noop, t1)
	if err != nil {
		t.Fatalf("PublishArticle noop: %v", err)
	}
	if out.Changed || out.ChangeKind != "" || out.Article.Revision != 1 || out.Article.Title != "Title a" {
		t.Fatalf("noop outcome = %+v", out)
	}
	if !out.Article.UpdatedAt.Equal(t0) {
		t.Fatalf("noop updated_at = %s, want %s", out.Article.UpdatedAt, t0)
	}
	changes, _ = s.ListChanges(ctx, "zh-CN", t0.Add(-time.Hour), 10)
	if len(changes) != 1 {
		t.Fatalf("noop added change rows: %+v", changes)
	}

	// New source_hash bumps the revision and snapshots the previous state.
	upd := testInput("article-one", "zh-CN", hashOf('b'))
	upd.Title = "Title B"
	upd.BodyHTML = "<p>Body B</p>"
	t2 := t0.Add(2 * time.Minute)
	out, err = s.PublishArticle(ctx, upd, t2)
	if err != nil {
		t.Fatalf("PublishArticle update: %v", err)
	}
	if !out.Changed || out.ChangeKind != domain.ChangeKindUpdated || out.Article.Revision != 2 {
		t.Fatalf("update outcome = %+v", out)
	}
	if out.Article.Title != "Title B" || out.Article.SourceHash != hashOf('b') {
		t.Fatalf("updated article = %+v", out.Article)
	}
	if !out.Article.PublishedAt.Equal(t0) || !out.Article.UpdatedAt.Equal(t2) {
		t.Fatalf("update timestamps = %s / %s", out.Article.PublishedAt, out.Article.UpdatedAt)
	}
	changes, _ = s.ListChanges(ctx, "zh-CN", t0.Add(-time.Hour), 10)
	if len(changes) != 2 || changes[1].ChangeKind != domain.ChangeKindUpdated || changes[1].Revision != 2 {
		t.Fatalf("changes after update = %+v", changes)
	}

	// Explicit published_at is honored on creation.
	explicit := testInput("article-two", "zh-CN", hashOf('a'))
	pub := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	explicit.PublishedAt = &pub
	out, err = s.PublishArticle(ctx, explicit, t2)
	if err != nil {
		t.Fatalf("PublishArticle explicit published_at: %v", err)
	}
	if !out.Article.PublishedAt.Equal(pub) {
		t.Fatalf("published_at = %s, want %s", out.Article.PublishedAt, pub)
	}

	// Withdraw validation and state transitions.
	if _, err := s.WithdrawArticle(ctx, "missing", "zh-CN", "", nil, t2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("WithdrawArticle missing err = %v", err)
	}
	wrongRev := 1
	var conflict *RevisionConflictError
	if _, err := s.WithdrawArticle(ctx, "article-one", "zh-CN", "r", &wrongRev, t2); !errors.As(err, &conflict) || conflict.Current != 2 {
		t.Fatalf("WithdrawArticle conflict err = %v", err)
	}
	t3 := t0.Add(3 * time.Minute)
	wout, err := s.WithdrawArticle(ctx, "article-one", "zh-CN", "legal reason", nil, t3)
	if err != nil {
		t.Fatalf("WithdrawArticle: %v", err)
	}
	if !wout.Changed || wout.Article.Status != domain.StatusWithdrawn || wout.Article.Revision != 3 {
		t.Fatalf("withdraw outcome = %+v", wout)
	}
	if wout.Article.WithdrawnAt == nil || !wout.Article.WithdrawnAt.Equal(t3) || wout.Article.WithdrawReason == nil || *wout.Article.WithdrawReason != "legal reason" {
		t.Fatalf("withdraw metadata = %+v", wout.Article)
	}
	feed, _ = s.ListPublished(ctx, "zh-CN", 10, nil)
	if len(feed) != 1 || feed[0].ID != "article-two" {
		t.Fatalf("ListPublished after withdraw = %+v", feed)
	}
	got, _ = s.GetArticle(ctx, "article-one", "zh-CN")
	if got.Status != domain.StatusWithdrawn || got.WithdrawnAt == nil {
		t.Fatalf("GetArticle withdrawn = %+v", got)
	}
	changes, _ = s.ListChanges(ctx, "zh-CN", t0.Add(-time.Hour), 10)
	// changes: article-one published, updated, withdrawn; article-two published at t2.
	if len(changes) != 4 {
		t.Fatalf("len(changes) = %d, want 4: %+v", len(changes), changes)
	}
	last := changes[3]
	if last.ArticleID != "article-one" || last.ChangeKind != domain.ChangeKindWithdrawn || last.Revision != 3 {
		t.Fatalf("withdraw change = %+v", last)
	}

	// Withdrawing again is idempotent.
	t4 := t0.Add(4 * time.Minute)
	wout, err = s.WithdrawArticle(ctx, "article-one", "zh-CN", "different", nil, t4)
	if err != nil {
		t.Fatalf("WithdrawArticle idempotent: %v", err)
	}
	if wout.Changed || wout.Article.Revision != 3 || !wout.Article.UpdatedAt.Equal(t3) {
		t.Fatalf("idempotent withdraw outcome = %+v", wout)
	}
	changes, _ = s.ListChanges(ctx, "zh-CN", t0.Add(-time.Hour), 10)
	if len(changes) != 4 {
		t.Fatalf("idempotent withdraw added change rows: %+v", changes)
	}
	matchingRev := 3
	if wout, err = s.WithdrawArticle(ctx, "article-one", "zh-CN", "", &matchingRev, t4); err != nil || wout.Changed {
		t.Fatalf("idempotent withdraw with revision = %+v err=%v", wout, err)
	}

	// Republishing a withdrawn article with the same hash is a no-op.
	same := testInput("article-one", "zh-CN", hashOf('b'))
	out, err = s.PublishArticle(ctx, same, t4)
	if err != nil {
		t.Fatalf("PublishArticle withdrawn same hash: %v", err)
	}
	if out.Changed || out.Article.Status != domain.StatusWithdrawn || out.Article.Revision != 3 {
		t.Fatalf("withdrawn same-hash outcome = %+v", out)
	}

	// Republishing with a new hash creates a new published revision from scratch.
	rep := testInput("article-one", "zh-CN", hashOf('c'))
	rep.PublishedAt = &pub
	t5 := t0.Add(5 * time.Minute)
	out, err = s.PublishArticle(ctx, rep, t5)
	if err != nil {
		t.Fatalf("PublishArticle republish: %v", err)
	}
	if !out.Changed || out.ChangeKind != domain.ChangeKindPublished || out.Article.Revision != 4 || out.Article.Status != domain.StatusPublished {
		t.Fatalf("republish outcome = %+v", out)
	}
	if out.Article.WithdrawnAt != nil || out.Article.WithdrawReason != nil {
		t.Fatalf("republish did not clear withdrawal metadata: %+v", out.Article)
	}
	if !out.Article.PublishedAt.Equal(pub) || !out.Article.UpdatedAt.Equal(t5) {
		t.Fatalf("republish timestamps = %s / %s", out.Article.PublishedAt, out.Article.UpdatedAt)
	}
	changes, _ = s.ListChanges(ctx, "zh-CN", t0.Add(-time.Hour), 10)
	if len(changes) != 5 || changes[4].ChangeKind != domain.ChangeKindPublished || changes[4].Revision != 4 {
		t.Fatalf("changes after republish = %+v", changes)
	}

	// Restore validation and snapshots.
	if _, err := s.RestoreRevision(ctx, "missing", "zh-CN", 1, t5); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RestoreRevision missing article err = %v", err)
	}
	if _, err := s.RestoreRevision(ctx, "article-one", "zh-CN", 99, t5); !errors.Is(err, ErrRevisionNotFound) {
		t.Fatalf("RestoreRevision missing revision err = %v", err)
	}
	if out, err = s.RestoreRevision(ctx, "article-one", "zh-CN", 4, t5); err != nil || out.Changed {
		t.Fatalf("RestoreRevision current = %+v err=%v", out, err)
	}
	t6 := t0.Add(6 * time.Minute)
	out, err = s.RestoreRevision(ctx, "article-one", "zh-CN", 1, t6)
	if err != nil {
		t.Fatalf("RestoreRevision rev1: %v", err)
	}
	if !out.Changed || out.ChangeKind != domain.ChangeKindUpdated || out.Article.Revision != 5 {
		t.Fatalf("restore outcome = %+v", out)
	}
	if out.Article.Title != "Title a" || out.Article.BodyHTML != "<p>Body a</p>" || out.Article.SourceHash != hashOf('a') {
		t.Fatalf("restored content = %+v", out.Article)
	}
	if !out.Article.PublishedAt.Equal(pub) || !out.Article.UpdatedAt.Equal(t6) {
		t.Fatalf("restore timestamps = %s / %s", out.Article.PublishedAt, out.Article.UpdatedAt)
	}
	// Restoring the withdrawn snapshot (revision 3) is allowed and republishes its content.
	t7 := t0.Add(7 * time.Minute)
	out, err = s.RestoreRevision(ctx, "article-one", "zh-CN", 3, t7)
	if err != nil {
		t.Fatalf("RestoreRevision rev3: %v", err)
	}
	if !out.Changed || out.Article.Revision != 6 || out.Article.Title != "Title B" || out.Article.Status != domain.StatusPublished {
		t.Fatalf("restore rev3 outcome = %+v", out)
	}
	changes, _ = s.ListChanges(ctx, "zh-CN", t0.Add(-time.Hour), 20)
	if len(changes) != 7 || changes[5].ChangeKind != domain.ChangeKindUpdated || changes[6].ChangeKind != domain.ChangeKindUpdated {
		t.Fatalf("changes after restores = %+v", changes)
	}
}

func TestMemoryStoreFeedCursorOrdering(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	base := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	pub := func(id string, at time.Time, lang string) {
		t.Helper()
		in := testInput(id, lang, hashOf('a'))
		atCopy := at
		in.PublishedAt = &atCopy
		if _, err := s.PublishArticle(ctx, in, base); err != nil {
			t.Fatalf("publish %s: %v", id, err)
		}
	}
	pub("a", base.Add(1*time.Hour), "zh-CN")
	pub("b", base.Add(2*time.Hour), "zh-CN")
	pub("c", base.Add(2*time.Hour), "zh-CN")
	pub("d", base.Add(3*time.Hour), "zh-CN")
	pub("e", base.Add(4*time.Hour), "en-US")

	all, err := s.ListPublished(ctx, "zh-CN", 10, nil)
	if err != nil {
		t.Fatalf("ListPublished: %v", err)
	}
	gotIDs := make([]string, len(all))
	for i, a := range all {
		gotIDs[i] = a.ID
	}
	want := []string{"d", "c", "b", "a"}
	if strings.Join(gotIDs, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", gotIDs, want)
	}

	page1, _ := s.ListPublished(ctx, "zh-CN", 2, nil)
	if len(page1) != 2 || page1[0].ID != "d" || page1[1].ID != "c" {
		t.Fatalf("page1 = %+v", page1)
	}
	cursor := &domain.Cursor{PublishedAt: page1[1].PublishedAt, ID: page1[1].ID}
	page2, _ := s.ListPublished(ctx, "zh-CN", 2, cursor)
	if len(page2) != 2 || page2[0].ID != "b" || page2[1].ID != "a" {
		t.Fatalf("page2 = %+v", page2)
	}
	cursor = &domain.Cursor{PublishedAt: page2[1].PublishedAt, ID: page2[1].ID}
	page3, _ := s.ListPublished(ctx, "zh-CN", 2, cursor)
	if len(page3) != 0 {
		t.Fatalf("page3 = %+v, want empty", page3)
	}
	// Cursor on the tie at 2h must include the smaller id (b) next.
	tieCursor := &domain.Cursor{PublishedAt: base.Add(2 * time.Hour), ID: "c"}
	afterTie, _ := s.ListPublished(ctx, "zh-CN", 10, tieCursor)
	if len(afterTie) != 2 || afterTie[0].ID != "b" || afterTie[1].ID != "a" {
		t.Fatalf("after tie cursor = %+v", afterTie)
	}
}

func TestMemoryStoreChangesOrderingAndFilter(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	t0 := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	in := testInput("a", "zh-CN", hashOf('a'))
	if _, err := s.PublishArticle(ctx, in, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishArticle(ctx, testInput("b", "zh-CN", hashOf('a')), t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishArticle(ctx, testInput("c", "en-US", hashOf('a')), t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// Same timestamp on a second change: ordering falls back to seq ASC.
	if _, err := s.WithdrawArticle(ctx, "a", "zh-CN", "", nil, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListChanges(ctx, "zh-CN", t0.Add(-time.Second), 10)
	if err != nil {
		t.Fatalf("ListChanges: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("len = %d, want 3: %+v", len(all), all)
	}
	if all[0].ArticleID != "a" || all[0].ChangeKind != domain.ChangeKindPublished {
		t.Fatalf("change[0] = %+v", all[0])
	}
	if all[1].ArticleID != "b" || all[1].Revision != 1 {
		t.Fatalf("change[1] = %+v", all[1])
	}
	if all[2].ArticleID != "a" || all[2].ChangeKind != domain.ChangeKindWithdrawn || all[2].Revision != 2 {
		t.Fatalf("change[2] = %+v", all[2])
	}
	strict, _ := s.ListChanges(ctx, "zh-CN", t0.Add(30*time.Second), 10)
	if len(strict) != 2 || strict[0].ArticleID != "b" || strict[1].ArticleID != "a" || strict[1].ChangeKind != domain.ChangeKindWithdrawn {
		t.Fatalf("strict since = %+v", strict)
	}
	exclusive, _ := s.ListChanges(ctx, "zh-CN", t0.Add(time.Minute), 10)
	if len(exclusive) != 0 {
		t.Fatalf("changes at exactly since must be excluded: %+v", exclusive)
	}
	limited, _ := s.ListChanges(ctx, "zh-CN", t0.Add(-time.Second), 1)
	if len(limited) != 1 || limited[0].ArticleID != "a" {
		t.Fatalf("limited = %+v", limited)
	}
	en, _ := s.ListChanges(ctx, "en-US", t0.Add(-time.Second), 10)
	if len(en) != 1 || en[0].Lang != "en-US" || en[0].Revision != 1 {
		t.Fatalf("en changes = %+v", en)
	}
}

func TestMemoryStoreContextCancellation(t *testing.T) {
	s := NewMemoryStore()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Ping(ctx); err == nil {
		t.Fatalf("Ping with canceled context succeeded")
	}
	if _, err := s.PublishArticle(ctx, testInput("a", "zh-CN", hashOf('a')), time.Now()); err == nil {
		t.Fatalf("PublishArticle with canceled context succeeded")
	}
	if _, err := s.GetArticle(ctx, "a", "zh-CN"); err == nil {
		t.Fatalf("GetArticle with canceled context succeeded")
	}
}
