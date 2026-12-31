// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/blob"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/assets/internal/store"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit/etag"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit/httprange"
	"github.com/labstack/echo/v5"
)

const (
	cacheControlImmutable = "public, max-age=31536000, immutable"
	cacheControlNoStore   = "no-store"
)

// dist serves GET/HEAD/OPTIONS /dist/:version/:filename.
func (h *Handler) dist(c *echo.Context) error {
	servicekit.SetRouteClass(c, "assets.download")
	req := c.Request()
	hdr := c.Response().Header()
	isHead := req.Method == http.MethodHead
	hdr.Set("Cache-Control", cacheControlNoStore)

	if req.Method == http.MethodOptions {
		hdr.Set("Allow", "GET, HEAD, OPTIONS")
		hdr.Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
		hdr.Set("Access-Control-Allow-Headers", "Range, If-None-Match, If-Range")
		hdr.Set("Access-Control-Max-Age", "86400")
		c.Response().WriteHeader(http.StatusNoContent)
		return nil
	}

	version := c.Param("version")
	filename := c.Param("filename")
	if !blob.ValidVersion(version) || !blob.ValidFilename(filename) {
		return h.fail(c, isHead, http.StatusBadRequest, "invalid_request", "invalid version or filename")
	}

	if h.opts.DistServer != "" {
		target := h.opts.DistServer + "/" + url.PathEscape(version) + "/" + url.PathEscape(filename)
		if raw := req.URL.RawQuery; raw != "" {
			target += "?" + raw
		}
		hdr.Set("Location", target)
		hdr.Set("Cache-Control", cacheControlNoStore)
		c.Response().WriteHeader(http.StatusFound)
		return nil
	}

	ctx := req.Context()
	row, err := h.svc.GetBlob(ctx, version, filename)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return h.fail(c, isHead, http.StatusNotFound, "not_found", "artifact not found")
		}
		slog.Error("assets manifest lookup failed", "error", err, "version", version, "filename", filename)
		return h.fail(c, isHead, http.StatusInternalServerError, "internal_error", "internal server error")
	}
	if row.Revoked && !h.opts.AllowRevokedDownloads {
		return h.fail(c, isHead, http.StatusNotFound, "not_found", "artifact not found")
	}

	var (
		path    string
		present bool
	)
	if row.State == store.StateStored {
		path, err = h.svc.BlobPath(version, filename)
		if err != nil {
			return h.fail(c, isHead, http.StatusBadRequest, "invalid_request", "invalid artifact path")
		}
		info, statErr := os.Lstat(path)
		switch {
		case statErr == nil:
			if !info.Mode().IsRegular() {
				return h.fail(c, isHead, http.StatusConflict, "unsafe_storage_path", "artifact storage path is not a regular file")
			}
			if info.Size() != row.SizeBytes {
				return h.fail(c, isHead, http.StatusServiceUnavailable, "artifact_unavailable", "stored artifact does not match manifest size")
			}
			present = true
		case errors.Is(statErr, os.ErrNotExist):
			present = false
		default:
			slog.Error("assets stat failed", "error", statErr, "version", version, "filename", filename)
			return h.fail(c, isHead, http.StatusServiceUnavailable, "artifact_unavailable", "artifact storage is unavailable")
		}
	}

	if !present {
		if location, ok := h.githubFallback(ctx, version, filename, row); ok {
			hdr.Set("Location", location)
			hdr.Set("Cache-Control", cacheControlNoStore)
			c.Response().WriteHeader(http.StatusFound)
			return nil
		}
		return h.fail(c, isHead, http.StatusNotFound, "not_found", "artifact not found")
	}

	resp := c.Response()
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if location, ok := h.githubFallback(ctx, version, filename, row); ok {
				hdr.Set("Location", location)
				hdr.Set("Cache-Control", cacheControlNoStore)
				resp.WriteHeader(http.StatusFound)
				return nil
			}
			return h.fail(c, isHead, http.StatusNotFound, "not_found", "artifact not found")
		}
		slog.Error("assets open failed", "error", err, "version", version, "filename", filename)
		return h.fail(c, isHead, http.StatusServiceUnavailable, "artifact_unavailable", "artifact storage is unavailable")
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		slog.Error("assets fstat failed", "error", err, "version", version, "filename", filename)
		return h.fail(c, isHead, http.StatusServiceUnavailable, "artifact_unavailable", "artifact storage is unavailable")
	}
	if !info.Mode().IsRegular() {
		return h.fail(c, isHead, http.StatusConflict, "unsafe_storage_path", "artifact storage path is not a regular file")
	}
	if info.Size() != row.SizeBytes {
		return h.fail(c, isHead, http.StatusServiceUnavailable, "artifact_unavailable", "stored artifact does not match manifest size")
	}
	size := info.Size()

	etagValue := `"` + strings.ToLower(row.SHA256) + `"`
	contentType := row.ContentType
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/octet-stream"
	}
	hdr.Set("ETag", etagValue)
	hdr.Set("Accept-Ranges", "bytes")
	hdr.Set("Cache-Control", cacheControlImmutable)
	hdr.Set("Content-Type", contentType)
	hdr.Set("X-Content-Type-Options", "nosniff")

	if etag.IfNoneMatch(req, etagValue) {
		resp.WriteHeader(http.StatusNotModified)
		return nil
	}

	status := http.StatusOK
	start := int64(0)
	length := size
	if rangeHeader := strings.TrimSpace(req.Header.Get("Range")); rangeHeader != "" {
		if httprange.IfRangeMatches(req.Header.Get("If-Range"), etagValue, row.UpdatedAt) {
			rng, parseErr := httprange.Parse(rangeHeader, size)
			switch {
			case parseErr == nil:
				status = http.StatusPartialContent
				start = rng.Start
				length = rng.Length()
				hdr.Set("Content-Range", httprange.ContentRange(rng, size))
			case errors.Is(parseErr, httprange.ErrUnsatisfiable):
				hdr.Set("Content-Range", httprange.UnsatisfiedContentRange(size))
				return h.fail(c, isHead, http.StatusRequestedRangeNotSatisfiable, "range_not_satisfiable", "requested range is not satisfiable")
			default:
				// Malformed or multi-range headers are ignored; the full
				// representation is served.
			}
		}
	}

	hdr.Set("Content-Length", strconv.FormatInt(length, 10))
	resp.WriteHeader(status)
	if isHead || length == 0 {
		return nil
	}
	if start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			slog.Error("assets seek failed", "error", err, "version", version, "filename", filename)
			return nil
		}
	}
	if _, err := io.CopyN(resp, f, length); err != nil {
		slog.Warn("assets stream interrupted", "error", err, "version", version, "filename", filename)
	}
	return nil
}

// fail renders an error for /dist; HEAD responses are header-only.
func (h *Handler) fail(c *echo.Context, isHead bool, status int, code, message string) error {
	c.Response().Header().Set("Cache-Control", cacheControlNoStore)
	if isHead {
		writeHeadEnvelope(c, status, code, message)
		return nil
	}
	return servicekit.NewAPIError(status, code, message)
}

// githubFallback returns the GitHub release download URL when the version
// manifest carries release metadata and the version is not revoked.
func (h *Handler) githubFallback(ctx context.Context, version, filename string, row store.Blob) (string, bool) {
	rows, err := h.svc.ListVersionBlobs(ctx, version)
	if err != nil {
		slog.Error("assets manifest fallback lookup failed", "error", err, "version", version)
		return "", false
	}
	revoked := row.Revoked
	tag := ""
	hasRelease := false
	for _, candidate := range rows {
		if candidate.Revoked {
			revoked = true
		}
		if !hasRelease && candidate.ReleaseTag != nil && *candidate.ReleaseTag != "" && candidate.ReleaseID != nil {
			tag = *candidate.ReleaseTag
			hasRelease = true
		}
	}
	if revoked || !hasRelease {
		return "", false
	}
	location := "https://github.com/" + h.opts.GitHubRepo + "/releases/download/" +
		url.PathEscape(tag) + "/" + url.PathEscape(filename)
	return location, true
}
