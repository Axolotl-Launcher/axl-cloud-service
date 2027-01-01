// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package blob

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/store"
)

// RegisterArtifact is one manifest entry registered without downloading a
// local file. SignatureOf marks the entry as a detached signature companion.
type RegisterArtifact struct {
	Filename    string `json:"filename"`
	SizeBytes   int64  `json:"size_bytes"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"content_type,omitempty"`
	SignatureOf string `json:"signature_of,omitempty"`
}

// RegisterRequest registers pruned manifest rows (metadata only). Such rows
// answer /dist requests with the GitHub release 302 fallback.
type RegisterRequest struct {
	ReleaseTag string             `json:"release_tag,omitempty"`
	ReleaseID  *int64             `json:"release_id,omitempty"`
	Channels   []string           `json:"channels,omitempty"`
	Revoked    bool               `json:"revoked,omitempty"`
	Artifacts  []RegisterArtifact `json:"artifacts"`
}

// RegisterResult reports how many manifest rows were inserted or already
// existed.
type RegisterResult struct {
	Version    string `json:"version"`
	Registered int    `json:"registered"`
	Existing   int    `json:"existing"`
}

// RegisterPruned validates and inserts metadata-only (pruned) manifest rows for
// a version. Existing rows are preserved.
func (s *Service) RegisterPruned(ctx context.Context, version string, req RegisterRequest) (RegisterResult, error) {
	if !ValidVersion(version) {
		return RegisterResult{}, errInvalid("invalid version")
	}
	channels, err := normalizeChannels(req.Channels)
	if err != nil {
		return RegisterResult{}, err
	}
	if len(req.Artifacts) == 0 {
		return RegisterResult{}, errInvalid("artifacts must contain at least one entry")
	}
	blobs := make([]store.StageBlob, 0, len(req.Artifacts))
	names := make(map[string]struct{}, len(req.Artifacts))
	for i, a := range req.Artifacts {
		filename := strings.TrimSpace(a.Filename)
		if !ValidFilename(filename) {
			return RegisterResult{}, errInvalid(fmt.Sprintf("artifact %d has invalid filename %q", i, a.Filename))
		}
		if _, dup := names[filename]; dup {
			return RegisterResult{}, errInvalid(fmt.Sprintf("duplicate filename %q", filename))
		}
		names[filename] = struct{}{}
		if a.SizeBytes < 0 {
			return RegisterResult{}, errInvalid(fmt.Sprintf("artifact %q size_bytes must not be negative", filename))
		}
		sha, err := normalizeSHA256(a.SHA256)
		if err != nil {
			return RegisterResult{}, errInvalid(fmt.Sprintf("artifact %q sha256: %v", filename, err))
		}
		contentType := strings.TrimSpace(a.ContentType)
		if contentType == "" {
			contentType = ContentTypeFor(filename)
		}
		sigOf := strings.TrimSpace(a.SignatureOf)
		if sigOf != "" {
			if !ValidFilename(sigOf) {
				return RegisterResult{}, errInvalid(fmt.Sprintf("artifact %q has invalid signature_of %q", filename, a.SignatureOf))
			}
			if sigOf == filename {
				return RegisterResult{}, errInvalid(fmt.Sprintf("artifact %q signature_of must differ from filename", filename))
			}
		}
		var signatureOf *string
		if sigOf != "" {
			v := sigOf
			signatureOf = &v
		}
		blobs = append(blobs, store.StageBlob{
			Filename:     filename,
			SizeBytes:    a.SizeBytes,
			SHA256:       sha,
			RelativePath: path.Join(version, filename),
			ContentType:  contentType,
			SignatureOf:  signatureOf,
			IsSignature:  signatureOf != nil,
		})
	}
	for _, sb := range blobs {
		if sb.SignatureOf == nil {
			continue
		}
		if _, ok := names[*sb.SignatureOf]; !ok {
			return RegisterResult{}, errInvalid(fmt.Sprintf("artifact %q signature_of references unknown artifact %q", sb.Filename, *sb.SignatureOf))
		}
	}
	var releaseTag *string
	if tag := strings.TrimSpace(req.ReleaseTag); tag != "" {
		v := tag
		releaseTag = &v
	}
	var releaseID *int64
	if req.ReleaseID != nil {
		v := *req.ReleaseID
		releaseID = &v
	}
	registered, existing, err := s.store.RegisterPrunedBlobs(ctx, store.StageInput{
		Version:    version,
		ReleaseTag: releaseTag,
		ReleaseID:  releaseID,
		Channels:   channels,
		Blobs:      blobs,
	}, req.Revoked, time.Now().UTC())
	if err != nil {
		return RegisterResult{}, err
	}
	return RegisterResult{Version: version, Registered: registered, Existing: existing}, nil
}
