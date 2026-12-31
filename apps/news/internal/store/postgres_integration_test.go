// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/news/internal/domain"
)

// TestPostgresStoreIntegration exercises the PostgreSQL store when
// TEST_DATABASE_URL is set. It is skipped otherwise so unit test runs never
// require a database.
func TestPostgresStoreIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	if err := Migrate(ctx, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer s.Close()
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}

	id := fmt.Sprintf("it-%d", time.Now().UnixNano())
	defer cleanupPostgresIntegration(t, dsn, id)
	now := time.Now().UTC().Truncate(time.Microsecond)

	// Create.
	in := testInput(id, "zh-CN", hashOf('a'))
	out, err := s.PublishArticle(ctx, in, now)
	if err != nil {
		t.Fatalf("publish create: %v", err)
	}
	if !out.Changed || out.ChangeKind != domain.ChangeKindPublished || out.Article.Revision != 1 || out.Article.Status != domain.StatusPublished {
		t.Fatalf("create outcome = %+v", out)
	}
	if !out.Article.PublishedAt.Equal(now) || !out.Article.UpdatedAt.Equal(now) {
		t.Fatalf("create timestamps = %s / %s", out.Article.PublishedAt, out.Article.UpdatedAt)
	}

	// Same source_hash is a no-op.
	noop := testInput(id, "zh-CN", hashOf('a'))
	noop.Title = "ignored"
	out, err = s.PublishArticle(ctx, noop, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("publish noop: %v", err)
	}
	if out.Changed || out.Article.Revision != 1 || out.Article.Title != "Title a" {
		t.Fatalf("noop outcome = %+v", out)
	}

	// New source_hash creates revision 2 and an updated change.
	upd := testInput(id, "zh-CN", hashOf('b'))
	upd.Title = "Title B"
	out, err = s.PublishArticle(ctx, upd, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("publish update: %v", err)
	}
	if !out.Changed || out.ChangeKind != domain.ChangeKindUpdated || out.Article.Revision != 2 || out.Article.Title != "Title B" {
		t.Fatalf("update outcome = %+v", out)
	}
	if !out.Article.PublishedAt.Equal(now) {
		t.Fatalf("update published_at = %s, want %s", out.Article.PublishedAt, now)
	}

	got, err := s.GetArticle(ctx, id, "zh-CN")
	if err != nil {
		t.Fatalf("GetArticle: %v", err)
	}
	if got.SourceHash != hashOf('b') || got.Title != "Title B" || got.Revision != 2 || got.Translation.Provider != "openai" {
		t.Fatalf("GetArticle = %+v", got)
	}
	if _, err := s.GetArticle(ctx, id+"-missing", "zh-CN"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetArticle missing err = %v", err)
	}

	// Feed listing includes the article and honors cursor pagination.
	feed, err := s.ListPublished(ctx, "zh-CN", 500, nil)
	if err != nil {
		t.Fatalf("ListPublished: %v", err)
	}
	found := false
	for _, a := range feed {
		if a.ID == id {
			found = true
			if a.Revision != 2 || a.Title != "Title B" {
				t.Fatalf("feed article = %+v", a)
			}
		}
	}
	if !found {
		t.Fatalf("ListPublished did not return %s", id)
	}

	// Changes contain our published and updated entries in ascending order.
	changes, err := s.ListChanges(ctx, "zh-CN", now.Add(-time.Hour), 500)
	if err != nil {
		t.Fatalf("ListChanges: %v", err)
	}
	var mine []domain.NewsChange
	for _, c := range changes {
		if c.ArticleID == id {
			mine = append(mine, c)
		}
	}
	if len(mine) != 2 || mine[0].ChangeKind != domain.ChangeKindPublished || mine[0].Revision != 1 ||
		mine[1].ChangeKind != domain.ChangeKindUpdated || mine[1].Revision != 2 {
		t.Fatalf("changes for %s = %+v", id, mine)
	}
	if !mine[0].ChangedAt.Before(mine[1].ChangedAt) && !mine[0].ChangedAt.Equal(mine[1].ChangedAt) {
		t.Fatalf("changes out of order: %+v", mine)
	}
	if mine[1].Seq <= mine[0].Seq {
		t.Fatalf("change seq not increasing: %+v", mine)
	}

	// Withdraw with revision conflict, then succeed and stay idempotent.
	wrong := 1
	var conflict *RevisionConflictError
	if _, err := s.WithdrawArticle(ctx, id, "zh-CN", "reason", &wrong, now.Add(3*time.Minute)); !errors.As(err, &conflict) || conflict.Current != 2 {
		t.Fatalf("withdraw conflict err = %v", err)
	}
	if _, err := s.WithdrawArticle(ctx, id+"-missing", "zh-CN", "", nil, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("withdraw missing err = %v", err)
	}
	t3 := now.Add(3 * time.Minute)
	wout, err := s.WithdrawArticle(ctx, id, "zh-CN", "reason", nil, t3)
	if err != nil {
		t.Fatalf("WithdrawArticle: %v", err)
	}
	if !wout.Changed || wout.Article.Status != domain.StatusWithdrawn || wout.Article.Revision != 3 || wout.Article.WithdrawnAt == nil || !wout.Article.WithdrawnAt.Equal(t3) {
		t.Fatalf("withdraw outcome = %+v", wout)
	}
	if wout.Article.WithdrawReason == nil || *wout.Article.WithdrawReason != "reason" {
		t.Fatalf("withdraw reason = %v", wout.Article.WithdrawReason)
	}
	wout, err = s.WithdrawArticle(ctx, id, "zh-CN", "again", nil, now.Add(4*time.Minute))
	if err != nil || wout.Changed || wout.Article.Revision != 3 {
		t.Fatalf("idempotent withdraw = %+v err=%v", wout, err)
	}
	feed, err = s.ListPublished(ctx, "zh-CN", 500, nil)
	if err != nil {
		t.Fatalf("ListPublished after withdraw: %v", err)
	}
	for _, a := range feed {
		if a.ID == id {
			t.Fatalf("withdrawn article still listed: %+v", a)
		}
	}
	got, err = s.GetArticle(ctx, id, "zh-CN")
	if err != nil || got.Status != domain.StatusWithdrawn || got.WithdrawReason == nil {
		t.Fatalf("GetArticle after withdraw = %+v err=%v", got, err)
	}

	// Republish with a new hash creates revision 4 with change_kind published.
	rep := testInput(id, "zh-CN", hashOf('c'))
	rep.Title = "Title C"
	t5 := now.Add(5 * time.Minute)
	out, err = s.PublishArticle(ctx, rep, t5)
	if err != nil {
		t.Fatalf("republish: %v", err)
	}
	if !out.Changed || out.ChangeKind != domain.ChangeKindPublished || out.Article.Revision != 4 || out.Article.Status != domain.StatusPublished || out.Article.WithdrawnAt != nil || out.Article.WithdrawReason != nil {
		t.Fatalf("republish outcome = %+v", out)
	}
	if !out.Article.PublishedAt.Equal(t5) {
		t.Fatalf("republish published_at = %s, want %s", out.Article.PublishedAt, t5)
	}

	// Restore revision 1 creates revision 5 with the old content.
	if _, err := s.RestoreRevision(ctx, id, "zh-CN", 99, t5); !errors.Is(err, ErrRevisionNotFound) {
		t.Fatalf("restore missing revision err = %v", err)
	}
	if _, err := s.RestoreRevision(ctx, id+"-missing", "zh-CN", 1, t5); !errors.Is(err, ErrNotFound) {
		t.Fatalf("restore missing article err = %v", err)
	}
	t6 := now.Add(6 * time.Minute)
	out, err = s.RestoreRevision(ctx, id, "zh-CN", 1, t6)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !out.Changed || out.ChangeKind != domain.ChangeKindUpdated || out.Article.Revision != 5 || out.Article.Title != "Title a" || out.Article.SourceHash != hashOf('a') {
		t.Fatalf("restore outcome = %+v", out)
	}
	if !out.Article.PublishedAt.Equal(t5) {
		t.Fatalf("restore published_at = %s, want preserved %s", out.Article.PublishedAt, t5)
	}
	changes, err = s.ListChanges(ctx, "zh-CN", now.Add(-time.Hour), 500)
	if err != nil {
		t.Fatalf("ListChanges final: %v", err)
	}
	mine = mine[:0]
	for _, c := range changes {
		if c.ArticleID == id {
			mine = append(mine, c)
		}
	}
	if len(mine) != 5 {
		t.Fatalf("len(changes) = %d, want 5: %+v", len(mine), mine)
	}
	wantKinds := []string{"published", "updated", "withdrawn", "published", "updated"}
	for i, want := range wantKinds {
		if mine[i].ChangeKind != want {
			t.Fatalf("change[%d].kind = %q, want %q", i, mine[i].ChangeKind, want)
		}
	}
}

func cleanupPostgresIntegration(t *testing.T, dsn, id string) {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Logf("cleanup open: %v", err)
		return
	}
	defer db.Close()
	for _, stmt := range []string{
		`DELETE FROM news.news_changes WHERE article_id = $1`,
		`DELETE FROM news.article_revisions WHERE id = $1`,
		`DELETE FROM news.articles WHERE id = $1`,
	} {
		if _, err := db.Exec(stmt, id); err != nil {
			t.Logf("cleanup %q: %v", stmt, err)
		}
	}
}
