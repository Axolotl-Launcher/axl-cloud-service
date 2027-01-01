// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package assetsclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// RegisterArtifact describes one manifest-only (pruned) artifact row. A
// non-empty SignatureOf marks the entry as a detached signature companion.
type RegisterArtifact struct {
	Filename    string `json:"filename"`
	SizeBytes   int64  `json:"size_bytes"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"content_type,omitempty"`
	SignatureOf string `json:"signature_of,omitempty"`
}

// RegisterRequest registers pruned manifest rows in the assets service.
type RegisterRequest struct {
	ReleaseTag string             `json:"release_tag,omitempty"`
	ReleaseID  *int64             `json:"release_id,omitempty"`
	Channels   []string           `json:"channels,omitempty"`
	Revoked    bool               `json:"revoked,omitempty"`
	Artifacts  []RegisterArtifact `json:"artifacts"`
}

// RegisterResponse is returned by POST /internal/releases/{version}/manifest.
type RegisterResponse struct {
	Version    string `json:"version"`
	Registered int    `json:"registered"`
	Existing   int    `json:"existing"`
}

// RegisterPruned asks the assets service to record metadata-only (pruned)
// manifest rows for a version without downloading files.
func (c *Client) RegisterPruned(ctx context.Context, version string, req RegisterRequest) (*RegisterResponse, error) {
	if req.Channels == nil {
		req.Channels = []string{}
	}
	if req.Artifacts == nil {
		req.Artifacts = []RegisterArtifact{}
	}
	_, data, err := c.do(ctx, http.MethodPost, "/internal/releases/"+url.PathEscape(version)+"/manifest", req)
	if err != nil {
		return nil, err
	}
	var out RegisterResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode assets manifest response: %w", err)
	}
	if strings.TrimSpace(out.Version) != "" && out.Version != version {
		return nil, fmt.Errorf("assets service registered version %q for %q", out.Version, version)
	}
	return &out, nil
}
