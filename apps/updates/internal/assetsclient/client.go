// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package assetsclient is a small HTTP client for the assets service internal
// endpoints used by the release publisher and admin notifications.
package assetsclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client talks to the assets service internal API.
type Client struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
}

// New creates an assets client. baseURL is the assets service origin without
// a trailing slash; an empty baseURL means unconfigured.
func New(baseURL, token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		BaseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:      token,
		HTTPClient: httpClient,
	}
}

// Configured reports whether an assets internal base URL is configured.
func (c *Client) Configured() bool {
	return c != nil && c.BaseURL != ""
}

// StageArtifact is one artifact entry of a stage request.
type StageArtifact struct {
	Filename          string `json:"filename"`
	URL               string `json:"url"`
	SizeBytes         int64  `json:"size_bytes"`
	SHA256            string `json:"sha256,omitempty"`
	SignatureFilename string `json:"signature_filename,omitempty"`
	Signature         string `json:"signature,omitempty"`
}

// StageRequest is the body of POST /internal/releases/{version}/stage.
type StageRequest struct {
	ReleaseTag string          `json:"release_tag"`
	ReleaseID  int64           `json:"release_id"`
	Channels   []string        `json:"channels"`
	Artifacts  []StageArtifact `json:"artifacts"`
}

// StoredArtifact is one entry of the stage response.
type StoredArtifact struct {
	Filename     string `json:"filename"`
	SizeBytes    int64  `json:"size_bytes"`
	SHA256       string `json:"sha256"`
	RelativePath string `json:"relative_path"`
	ContentType  string `json:"content_type"`
}

// StageResponse is returned by POST /internal/releases/{version}/stage.
type StageResponse struct {
	Version string           `json:"version"`
	Stored  []StoredArtifact `json:"stored"`
}

func (c *Client) do(ctx context.Context, method, path string, body any) (int, []byte, error) {
	if !c.Configured() {
		return 0, nil, fmt.Errorf("assets service is not configured (ASSETS_INTERNAL_URL is empty)")
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 512 {
			msg = msg[:512]
		}
		return resp.StatusCode, data, fmt.Errorf("assets service %s %s returned HTTP %d: %s", method, path, resp.StatusCode, msg)
	}
	return resp.StatusCode, data, nil
}

// Stage asks the assets service to stage and verify all artifacts of a
// version. It returns the parsed stage response.
func (c *Client) Stage(ctx context.Context, version string, req StageRequest) (*StageResponse, error) {
	if req.Channels == nil {
		req.Channels = []string{}
	}
	if req.Artifacts == nil {
		req.Artifacts = []StageArtifact{}
	}
	_, data, err := c.do(ctx, http.MethodPost, "/internal/releases/"+url.PathEscape(version)+"/stage", req)
	if err != nil {
		return nil, err
	}
	var out StageResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode assets stage response: %w", err)
	}
	return &out, nil
}

// Prune asks the assets service to remove files of versions not in keep.
func (c *Client) Prune(ctx context.Context, keep []string) (string, error) {
	if keep == nil {
		keep = []string{}
	}
	_, data, err := c.do(ctx, http.MethodPost, "/internal/prune", map[string]any{"keep_versions": keep})
	if err != nil {
		return "", err
	}
	msg := strings.TrimSpace(string(data))
	if len(msg) > 1024 {
		msg = msg[:1024]
	}
	return msg, nil
}

func (c *Client) notify(ctx context.Context, method, path string) error {
	if !c.Configured() {
		return nil
	}
	_, _, err := c.do(ctx, method, path, nil)
	return err
}

// NotifyRestore calls POST /internal/releases/{version}/restore.
func (c *Client) NotifyRestore(ctx context.Context, version string) error {
	return c.notify(ctx, http.MethodPost, "/internal/releases/"+url.PathEscape(version)+"/restore")
}

// NotifyRevoke calls POST /internal/releases/{version}/revoke.
func (c *Client) NotifyRevoke(ctx context.Context, version string) error {
	return c.notify(ctx, http.MethodPost, "/internal/releases/"+url.PathEscape(version)+"/revoke")
}

// NotifyDelete calls DELETE /internal/releases/{version}.
func (c *Client) NotifyDelete(ctx context.Context, version string) error {
	return c.notify(ctx, http.MethodDelete, "/internal/releases/"+url.PathEscape(version))
}
