// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package blob

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/store"
)

// StagingDirName is the directory under DIST_ROOT used for in-flight
// downloads. It is never served publicly and never touched by prune/delete.
const StagingDirName = ".staging"

// Options configures the blob service.
type Options struct {
	DistRoot         string
	MaxArtifactBytes int64
	DownloadTimeout  time.Duration
	ReadOnly         bool
	Now              func() time.Time
	HTTPClient       *http.Client
}

// Service owns the local blob directory and serializes mutating operations.
type Service struct {
	store   store.Store
	opts    Options
	staging string
	client  *http.Client
	mu      sync.Mutex
}

// New creates a Service, ensuring DIST_ROOT and its staging directory exist.
func New(st store.Store, opts Options) (*Service, error) {
	if st == nil {
		return nil, fmt.Errorf("store is required")
	}
	if strings.TrimSpace(opts.DistRoot) == "" {
		return nil, fmt.Errorf("DIST_ROOT is required")
	}
	root, err := filepath.Abs(opts.DistRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve DIST_ROOT: %w", err)
	}
	opts.DistRoot = filepath.Clean(root)
	if opts.MaxArtifactBytes <= 0 {
		return nil, fmt.Errorf("MaxArtifactBytes must be positive")
	}
	if opts.DownloadTimeout <= 0 {
		return nil, fmt.Errorf("DownloadTimeout must be positive")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	staging := filepath.Join(opts.DistRoot, StagingDirName)
	if !opts.ReadOnly {
		if err := os.MkdirAll(staging, 0o755); err != nil {
			return nil, fmt.Errorf("create dist root: %w", err)
		}
	}
	client := opts.HTTPClient
	if client == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		// Artifacts must be fetched byte-for-byte; never let the transport
		// transparently decompress an encoded response.
		transport.DisableCompression = true
		client = &http.Client{Transport: transport}
	}
	return &Service{
		store:   st,
		opts:    opts,
		staging: staging,
		client:  client,
	}, nil
}

// DistRoot returns the absolute root directory managed by the service.
func (s *Service) DistRoot() string { return s.opts.DistRoot }

// MaxArtifactBytes returns the configured per-artifact size cap.
func (s *Service) MaxArtifactBytes() int64 { return s.opts.MaxArtifactBytes }

// StagingDir returns the staging directory path.
func (s *Service) StagingDir() string { return s.staging }

// Store returns the backing store.
func (s *Service) Store() store.Store { return s.store }

// CheckReadable verifies that the distribution directory can be listed.
func (s *Service) CheckReadable(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := os.ReadDir(s.opts.DistRoot); err != nil {
		return fmt.Errorf("dist root unreadable: %w", err)
	}
	return nil
}

// CheckWritable verifies that DIST_ROOT and its staging directory accept new
// files. It is used as a readiness probe.
func (s *Service) CheckWritable(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Stat(s.opts.DistRoot)
	if err != nil {
		return fmt.Errorf("dist root unavailable: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("dist root is not a directory")
	}
	f, err := os.CreateTemp(s.staging, ".ready-*")
	if err != nil {
		return fmt.Errorf("staging directory not writable: %w", err)
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

// BlobPath resolves the absolute on-disk path for a registered artifact and
// rejects anything that could escape DIST_ROOT.
func (s *Service) BlobPath(version, filename string) (string, error) {
	if !ValidVersion(version) {
		return "", errInvalid("invalid version")
	}
	if !ValidFilename(filename) {
		return "", errInvalid("invalid filename")
	}
	root := s.opts.DistRoot
	p := filepath.Join(root, version, filename)
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errInvalid("path escapes dist root")
	}
	return p, nil
}

// GetBlob returns the manifest row for (version, filename).
func (s *Service) GetBlob(ctx context.Context, version, filename string) (store.Blob, error) {
	return s.store.GetBlob(ctx, version, filename)
}

// ListVersionBlobs returns all manifest rows of a version ordered by filename.
func (s *Service) ListVersionBlobs(ctx context.Context, version string) ([]store.Blob, error) {
	return s.store.ListBlobsByVersion(ctx, version)
}

// Revoke marks every manifest row of version revoked. The reason is accepted
// for audit compatibility but not persisted by the assets store.
func (s *Service) Revoke(ctx context.Context, version, reason string) (int64, error) {
	if !ValidVersion(version) {
		return 0, errInvalid("invalid version")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.store.MarkVersionRevoked(ctx, version, s.opts.Now().UTC())
	if err != nil {
		return 0, fmt.Errorf("revoke version: %w", err)
	}
	return n, nil
}

// Restore clears the revoked flag for every manifest row of version.
func (s *Service) Restore(ctx context.Context, version string) (int64, error) {
	if !ValidVersion(version) {
		return 0, errInvalid("invalid version")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.store.MarkVersionRestored(ctx, version, s.opts.Now().UTC())
	if err != nil {
		return 0, fmt.Errorf("restore version: %w", err)
	}
	return n, nil
}

// Delete removes only the manifest-registered files of version from disk and
// deletes their manifest rows. Unknown files, directories and in-flight
// staging files are never touched. The returned count is the number of
// manifest rows removed.
func (s *Service) Delete(ctx context.Context, version string) (int64, error) {
	if !ValidVersion(version) {
		return 0, errInvalid("invalid version")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.store.ListBlobsByVersion(ctx, version)
	if err != nil {
		return 0, fmt.Errorf("list version blobs: %w", err)
	}
	for _, row := range rows {
		path, err := s.BlobPath(version, row.Filename)
		if err != nil {
			return 0, fmt.Errorf("manifest path for %s: %w", row.Filename, err)
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, fmt.Errorf("remove blob %s: %w", row.Filename, err)
		}
	}
	removed, err := s.store.DeleteVersion(ctx, version)
	if err != nil {
		return 0, fmt.Errorf("delete version rows: %w", err)
	}
	return int64(len(removed)), nil
}

// Prune removes local files for stored, non-revoked manifest rows whose
// version is not in keepVersions and marks those rows state=pruned while
// retaining their metadata. Revoked versions are excluded from automatic
// pruning. Unknown files and directories are never touched. An empty
// keepVersions list is rejected to avoid catastrophic pruning.
func (s *Service) Prune(ctx context.Context, keepVersions []string) (PruneResult, error) {
	if len(keepVersions) == 0 {
		return PruneResult{}, errInvalid("keep_versions must not be empty")
	}
	keep := make([]string, 0, len(keepVersions))
	keepSet := make(map[string]struct{}, len(keepVersions))
	for _, raw := range keepVersions {
		v := strings.TrimSpace(raw)
		if !ValidVersion(v) {
			return PruneResult{}, errInvalid("keep_versions contains an invalid version")
		}
		if _, ok := keepSet[v]; ok {
			continue
		}
		keepSet[v] = struct{}{}
		keep = append(keep, v)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.store.ListBlobs(ctx)
	if err != nil {
		return PruneResult{}, fmt.Errorf("list blobs: %w", err)
	}
	now := s.opts.Now().UTC()
	type aggregate struct {
		files int
		bytes int64
	}
	pruned := make(map[string]*aggregate)
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return PruneResult{}, fmt.Errorf("prune canceled: %w", err)
		}
		if row.State != store.StateStored || row.Revoked {
			continue
		}
		if _, ok := keepSet[row.Version]; ok {
			continue
		}
		path, err := s.BlobPath(row.Version, row.Filename)
		if err != nil {
			return PruneResult{}, fmt.Errorf("manifest path for %s/%s: %w", row.Version, row.Filename, err)
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return PruneResult{}, fmt.Errorf("remove blob %s/%s: %w", row.Version, row.Filename, err)
		}
		if err := s.store.MarkPruned(ctx, row.Version, row.Filename, now); err != nil {
			return PruneResult{}, fmt.Errorf("mark blob %s/%s pruned: %w", row.Version, row.Filename, err)
		}
		agg := pruned[row.Version]
		if agg == nil {
			agg = &aggregate{}
			pruned[row.Version] = agg
		}
		agg.files++
		agg.bytes += row.SizeBytes
	}

	result := PruneResult{Pruned: make([]PrunedVersion, 0, len(pruned)), KeptVersions: keep}
	for version, agg := range pruned {
		result.Pruned = append(result.Pruned, PrunedVersion{
			Version: version,
			Files:   agg.files,
			Bytes:   agg.bytes,
		})
	}
	sort.Slice(result.Pruned, func(i, j int) bool { return result.Pruned[i].Version < result.Pruned[j].Version })
	return result, nil
}

// PruneResult is the response body of POST /internal/prune.
type PruneResult struct {
	Pruned       []PrunedVersion `json:"pruned"`
	KeptVersions []string        `json:"kept_versions"`
}

// PrunedVersion summarizes the files pruned for one version.
type PrunedVersion struct {
	Version string `json:"version"`
	Files   int    `json:"files"`
	Bytes   int64  `json:"bytes"`
}
