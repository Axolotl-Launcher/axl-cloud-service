// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"sort"
	"sync"
	"time"
)

type blobKey struct {
	version  string
	filename string
}

// MemoryStore is a concurrency-safe in-memory Store used for tests and local
// development when DATABASE_URL is not configured.
type MemoryStore struct {
	mu    sync.RWMutex
	blobs map[blobKey]Blob
}

// NewMemoryStore creates an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{blobs: map[blobKey]Blob{}}
}

func (s *MemoryStore) Ping(context.Context) error { return nil }
func (s *MemoryStore) Close()                     {}

func (s *MemoryStore) GetBlob(_ context.Context, version, filename string) (Blob, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.blobs[blobKey{version: version, filename: filename}]
	if !ok {
		return Blob{}, ErrNotFound
	}
	return cloneBlob(b), nil
}

func (s *MemoryStore) ListBlobsByVersion(_ context.Context, version string) ([]Blob, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Blob, 0)
	for key, b := range s.blobs {
		if key.version == version {
			out = append(out, cloneBlob(b))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Filename < out[j].Filename })
	return out, nil
}

func (s *MemoryStore) ListBlobs(_ context.Context) ([]Blob, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Blob, 0, len(s.blobs))
	for _, b := range s.blobs {
		out = append(out, cloneBlob(b))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Version != out[j].Version {
			return out[i].Version < out[j].Version
		}
		return out[i].Filename < out[j].Filename
	})
	return out, nil
}

func (s *MemoryStore) StageBlobs(_ context.Context, in StageInput, now time.Time) ([]Blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now = now.UTC()
	out := make([]Blob, 0, len(in.Blobs))
	for _, sb := range in.Blobs {
		key := blobKey{version: in.Version, filename: sb.Filename}
		existing, found := s.blobs[key]
		b := Blob{
			Version:      in.Version,
			Filename:     sb.Filename,
			SizeBytes:    sb.SizeBytes,
			SHA256:       sb.SHA256,
			RelativePath: sb.RelativePath,
			ContentType:  sb.ContentType,
			Channels:     mergeChannels(nil, in.Channels),
			IsSignature:  sb.IsSignature,
			State:        StateStored,
			Revoked:      false,
			RevokedAt:    nil,
			CreatedAt:    now,
			UpdatedAt:    now,
		}
		if sb.SignatureOf != nil {
			v := *sb.SignatureOf
			b.SignatureOf = &v
		}
		if in.ReleaseTag != nil {
			v := *in.ReleaseTag
			b.ReleaseTag = &v
		}
		if in.ReleaseID != nil {
			v := *in.ReleaseID
			b.ReleaseID = &v
		}
		if found {
			b.CreatedAt = existing.CreatedAt
			b.Channels = mergeChannels(existing.Channels, in.Channels)
			if in.ReleaseTag == nil {
				b.ReleaseTag = existing.ReleaseTag
			}
			if in.ReleaseID == nil {
				b.ReleaseID = existing.ReleaseID
			}
		}
		if b.Channels == nil {
			b.Channels = []string{}
		}
		stored := cloneBlob(b)
		s.blobs[key] = stored
		out = append(out, cloneBlob(stored))
	}
	return out, nil
}

func (s *MemoryStore) RegisterPrunedBlobs(_ context.Context, in StageInput, revoked bool, now time.Time) (int, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now = now.UTC()
	registered, existing := 0, 0
	for _, sb := range in.Blobs {
		key := blobKey{version: in.Version, filename: sb.Filename}
		if _, found := s.blobs[key]; found {
			existing++
			continue
		}
		b := Blob{
			Version:      in.Version,
			Filename:     sb.Filename,
			SizeBytes:    sb.SizeBytes,
			SHA256:       sb.SHA256,
			RelativePath: sb.RelativePath,
			ContentType:  sb.ContentType,
			Channels:     mergeChannels(nil, in.Channels),
			IsSignature:  sb.IsSignature,
			State:        StatePruned,
			Revoked:      revoked,
			CreatedAt:    now,
			UpdatedAt:    now,
		}
		if revoked {
			at := now
			b.RevokedAt = &at
		}
		if sb.SignatureOf != nil {
			v := *sb.SignatureOf
			b.SignatureOf = &v
		}
		if in.ReleaseTag != nil {
			v := *in.ReleaseTag
			b.ReleaseTag = &v
		}
		if in.ReleaseID != nil {
			v := *in.ReleaseID
			b.ReleaseID = &v
		}
		if b.Channels == nil {
			b.Channels = []string{}
		}
		s.blobs[key] = cloneBlob(b)
		registered++
	}
	return registered, existing, nil
}

func (s *MemoryStore) MarkVersionRevoked(_ context.Context, version string, now time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now = now.UTC()
	var count int64
	for key, b := range s.blobs {
		if key.version != version {
			continue
		}
		b.Revoked = true
		if b.RevokedAt == nil {
			t := now
			b.RevokedAt = &t
		}
		b.UpdatedAt = now
		s.blobs[key] = b
		count++
	}
	return count, nil
}

func (s *MemoryStore) MarkVersionRestored(_ context.Context, version string, now time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now = now.UTC()
	var count int64
	for key, b := range s.blobs {
		if key.version != version {
			continue
		}
		b.Revoked = false
		b.RevokedAt = nil
		b.UpdatedAt = now
		s.blobs[key] = b
		count++
	}
	return count, nil
}

func (s *MemoryStore) MarkPruned(_ context.Context, version, filename string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := blobKey{version: version, filename: filename}
	b, ok := s.blobs[key]
	if !ok {
		return ErrNotFound
	}
	b.State = StatePruned
	b.UpdatedAt = now.UTC()
	s.blobs[key] = b
	return nil
}

func (s *MemoryStore) DeleteVersion(_ context.Context, version string) ([]Blob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := make([]Blob, 0)
	for key, b := range s.blobs {
		if key.version != version {
			continue
		}
		removed = append(removed, cloneBlob(b))
		delete(s.blobs, key)
	}
	sort.Slice(removed, func(i, j int) bool { return removed[i].Filename < removed[j].Filename })
	return removed, nil
}
