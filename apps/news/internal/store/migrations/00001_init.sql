-- SPDX-FileCopyrightText: 2026 Axolotl Team
-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up
CREATE SCHEMA IF NOT EXISTS news;

CREATE TABLE IF NOT EXISTS news.articles (
    id TEXT NOT NULL,
    lang TEXT NOT NULL,
    source_url TEXT NOT NULL,
    source_title TEXT NOT NULL,
    author TEXT NOT NULL DEFAULT '',
    image_url TEXT,
    source_published_at TIMESTAMPTZ NOT NULL,
    source_hash TEXT NOT NULL,
    title TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    body_html TEXT NOT NULL,
    disclosure TEXT NOT NULL,
    translation JSONB NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1,
    status TEXT NOT NULL CHECK (status IN ('published', 'superseded', 'withdrawn')),
    published_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    withdrawn_at TIMESTAMPTZ,
    withdraw_reason TEXT,
    PRIMARY KEY (id, lang),
    CONSTRAINT articles_id_format CHECK (id ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,190}$'),
    CONSTRAINT articles_revision_positive CHECK (revision >= 1)
);

CREATE INDEX IF NOT EXISTS articles_lang_status_published_idx
    ON news.articles (lang, status, published_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS news.article_revisions (
    id TEXT NOT NULL,
    lang TEXT NOT NULL,
    revision INTEGER NOT NULL,
    title TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    body_html TEXT NOT NULL,
    source_hash TEXT NOT NULL,
    translation JSONB NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('published', 'superseded', 'withdrawn')),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (id, lang, revision)
);

CREATE TABLE IF NOT EXISTS news.news_changes (
    seq BIGSERIAL PRIMARY KEY,
    article_id TEXT NOT NULL,
    lang TEXT NOT NULL,
    revision INTEGER NOT NULL,
    change_kind TEXT NOT NULL CHECK (change_kind IN ('published', 'updated', 'withdrawn')),
    changed_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS news_changes_lang_changed_seq_idx
    ON news.news_changes (lang, changed_at, seq);

-- +goose Down
DROP TABLE IF EXISTS news.news_changes;
DROP TABLE IF EXISTS news.article_revisions;
DROP TABLE IF EXISTS news.articles;
DROP SCHEMA IF EXISTS news;
