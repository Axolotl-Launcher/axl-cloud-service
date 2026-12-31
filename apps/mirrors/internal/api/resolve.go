// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/catalog"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/geo"
	"github.com/Axolotl-Launcher/axl-cloud-service/packages/go/servicekit"
	"github.com/labstack/echo/v5"
)

// Candidate priorities follow the contract rule that lower values are
// preferred: geo/ASN/ISP matching mirrors first, then origin, then GitHub,
// then non-matching mirrors ordered by weight.
const (
	priorityOrigin       = 2000
	priorityGitHub       = 2100
	priorityMatchBase    = 1000
	priorityNonMatchBase = 3000
)

type downloadArtifactRef struct {
	ID        string `json:"id"`
	Filename  string `json:"filename"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
}

type downloadCandidate struct {
	URL      string `json:"url"`
	Source   string `json:"source"`
	Region   string `json:"region,omitempty"`
	Priority int    `json:"priority"`
	MirrorID string `json:"mirror_id,omitempty"`
}

type resolveResponse struct {
	Artifact   downloadArtifactRef `json:"artifact"`
	Candidates []downloadCandidate `json:"candidates"`
	ExpiresAt  time.Time           `json:"expires_at"`
}

func (h *Handler) resolveDownload(c *echo.Context) error {
	hdr := c.Response().Header()
	hdr.Set("Cache-Control", "no-store")

	artifactID := strings.TrimSpace(c.QueryParam("artifact_id"))
	if artifactID == "" {
		return servicekit.BadRequest("missing_artifact_id", "artifact_id query parameter is required")
	}
	if len(artifactID) > 128 {
		return servicekit.BadRequest("invalid_artifact_id", "artifact_id must be at most 128 characters")
	}
	if platform := c.QueryParam("platform"); platform != "" && !validPlatform(platform) {
		return servicekit.BadRequest("invalid_platform", "platform must be one of windows, linux or darwin")
	}
	if arch := c.QueryParam("arch"); arch != "" && !validArch(arch) {
		return servicekit.BadRequest("invalid_arch", "arch must be one of x86_64 or aarch64")
	}

	ctx := c.Request().Context()
	artifact, apiErr := h.loadPublicArtifact(ctx, artifactID)
	if apiErr != nil {
		if apiErr.Status == http.StatusServiceUnavailable {
			hdr.Set("Retry-After", itoa(h.opts.RetryAfterSeconds))
		}
		return apiErr
	}
	candidates, err := h.buildCandidates(ctx, c, artifact)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		hdr.Set("Retry-After", itoa(h.opts.RetryAfterSeconds))
		return servicekit.ServiceUnavailable("download_sources_unavailable", "no download source is currently available for this artifact")
	}
	now := h.now().UTC()
	hdr.Set("Cache-Control", fmt.Sprintf("private, max-age=%d", h.opts.ResolveCacheMaxAgeSeconds))
	hdr.Set("Vary", HeaderCountry)
	return writeJSON(c, http.StatusOK, resolveResponse{
		Artifact: downloadArtifactRef{
			ID:        artifact.ID,
			Filename:  artifact.Filename,
			SizeBytes: artifact.SizeBytes,
			SHA256:    artifact.SHA256,
		},
		Candidates: candidates,
		ExpiresAt:  now.Add(h.opts.ResolveTTL),
	})
}

func (h *Handler) downloadPermalink(c *echo.Context) error {
	hdr := c.Response().Header()
	hdr.Set("Cache-Control", "no-store")

	artifactID := c.Param("artifact_id")
	if artifactID == "" || len(artifactID) > 128 {
		return servicekit.NotFound("artifact_not_found", "artifact not found")
	}
	ctx := c.Request().Context()
	artifact, apiErr := h.loadPublicArtifact(ctx, artifactID)
	if apiErr != nil {
		if apiErr.Status == http.StatusServiceUnavailable {
			hdr.Set("Retry-After", itoa(h.opts.RetryAfterSeconds))
		}
		return apiErr
	}
	candidates, err := h.buildCandidates(ctx, c, artifact)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		hdr.Set("Retry-After", itoa(h.opts.RetryAfterSeconds))
		return servicekit.ServiceUnavailable("download_sources_unavailable", "no download source is currently available for this artifact")
	}
	hdr.Set("Location", candidates[0].URL)
	c.Response().WriteHeader(http.StatusFound)
	return nil
}

func (h *Handler) loadPublicArtifact(ctx context.Context, id string) (catalog.Artifact, *servicekit.APIError) {
	artifact, err := h.opts.Catalog.GetArtifact(ctx, id)
	if err != nil {
		if errors.Is(err, catalog.ErrArtifactNotFound) {
			return catalog.Artifact{}, servicekit.NotFound("artifact_not_found", "artifact not found")
		}
		return catalog.Artifact{}, servicekit.ServiceUnavailable("artifact_catalog_unavailable", "artifact catalog is temporarily unavailable")
	}
	if artifact.Revoked {
		return catalog.Artifact{}, servicekit.NotFound("artifact_revoked", "artifact has been revoked")
	}
	if !artifact.Ready {
		return catalog.Artifact{}, servicekit.NotFound("artifact_not_found", "artifact not found")
	}
	return artifact, nil
}

func validPlatform(p string) bool {
	switch p {
	case "windows", "linux", "darwin":
		return true
	default:
		return false
	}
}

func validArch(a string) bool {
	switch a {
	case "x86_64", "aarch64":
		return true
	default:
		return false
	}
}

func mirrorHealthy(m domain.Mirror, now time.Time, ttl time.Duration) bool {
	if !m.Enabled || m.LastSeenAt == nil {
		return false
	}
	return now.Sub(*m.LastSeenAt) <= ttl
}

func mirrorArtifactURL(baseURL, version, filename string) string {
	return baseURL + "/" + url.PathEscape(version) + "/" + url.PathEscape(filename)
}

func mirrorMatchesRegion(regions []string, region string) bool {
	if region == "" {
		return false
	}
	for _, r := range regions {
		if r == region || r == "*" {
			return true
		}
	}
	return false
}

func containsISPFold(isps []string, isp string) bool {
	for _, candidate := range isps {
		if strings.EqualFold(candidate, isp) {
			return true
		}
	}
	return false
}

// scoreMirror returns the candidate priority (lower is preferred) and whether
// any geo/ASN/ISP hint matched the mirror.
func scoreMirror(m domain.Mirror, hints geo.Hints) (int, bool) {
	weight := m.Weight
	if weight < 0 {
		weight = 0
	}
	if weight > domain.MaxWeight {
		weight = domain.MaxWeight
	}
	bonus := 0
	if mirrorMatchesRegion(m.Regions, hints.Region) {
		bonus += 400
	}
	if hints.ASN > 0 && slices.Contains(m.ASNs, hints.ASN) {
		bonus += 200
	}
	if hints.ISP != "" && containsISPFold(m.ISPs, hints.ISP) {
		bonus += 100
	}
	if bonus > 0 {
		return priorityMatchBase - (bonus + weight/100), true
	}
	return priorityNonMatchBase + (domain.MaxWeight - weight), false
}

type scoredCandidate struct {
	candidate downloadCandidate
	weight    int
}

func (h *Handler) buildCandidates(ctx context.Context, c *echo.Context, artifact catalog.Artifact) ([]downloadCandidate, error) {
	hints := h.resolveClientHints(c)
	now := h.now()

	mirrors, err := h.store.ListMirrors(ctx)
	if err != nil {
		return nil, fmt.Errorf("list mirrors: %w", err)
	}
	available, err := h.store.ListAvailableArtifactsForArtifact(ctx, artifact.ID)
	if err != nil {
		return nil, fmt.Errorf("list mirror artifacts: %w", err)
	}

	scored := make([]scoredCandidate, 0, len(mirrors)+2)
	for _, m := range mirrors {
		if _, ok := available[m.ID]; !ok {
			continue
		}
		if !mirrorHealthy(m, now, h.opts.HeartbeatTTL) {
			continue
		}
		priority, _ := scoreMirror(m, hints)
		region := ""
		if len(m.Regions) > 0 {
			region = m.Regions[0]
		}
		scored = append(scored, scoredCandidate{
			candidate: downloadCandidate{
				URL:      mirrorArtifactURL(m.PublicBaseURL, artifact.Version, artifact.Filename),
				Source:   "mirror",
				Region:   region,
				Priority: priority,
				MirrorID: m.ID,
			},
			weight: m.Weight,
		})
	}
	if origin := strings.TrimSpace(artifact.URLOrigin); origin != "" {
		scored = append(scored, scoredCandidate{
			candidate: downloadCandidate{URL: origin, Source: "origin", Priority: priorityOrigin},
		})
	}
	if artifact.URLGitHub != nil {
		if github := strings.TrimSpace(*artifact.URLGitHub); github != "" {
			scored = append(scored, scoredCandidate{
				candidate: downloadCandidate{URL: github, Source: "github", Priority: priorityGitHub},
			})
		}
	}

	sort.SliceStable(scored, func(i, j int) bool {
		a, b := scored[i], scored[j]
		if a.candidate.Priority != b.candidate.Priority {
			return a.candidate.Priority < b.candidate.Priority
		}
		if a.weight != b.weight {
			return a.weight > b.weight
		}
		if a.candidate.MirrorID != b.candidate.MirrorID {
			return a.candidate.MirrorID < b.candidate.MirrorID
		}
		return a.candidate.Source < b.candidate.Source
	})
	out := make([]downloadCandidate, len(scored))
	for i, s := range scored {
		out[i] = s.candidate
	}
	return out, nil
}

func (h *Handler) resolveClientHints(c *echo.Context) geo.Hints {
	var hints geo.Hints
	if ip := net.ParseIP(servicekit.RealIP(c)); ip != nil && h.opts.GeoRules != nil {
		if matched, ok := h.opts.GeoRules.Match(ip); ok {
			hints = matched
		}
	}
	if hints.Region == "" {
		hints.Region = h.honoredCountry(c)
	}
	if hints.Region == "" {
		hints.Region = h.opts.DefaultRegion
	}
	return hints
}

// honoredCountry returns the CF-IPCountry hint only when the direct TCP peer
// is a configured trusted proxy or a Cloudflare edge address. Client-supplied
// ASN or ISP headers are never trusted.
func (h *Handler) honoredCountry(c *echo.Context) string {
	req := c.Request()
	if req == nil {
		return ""
	}
	peer := peerIP(req.RemoteAddr)
	if peer == nil {
		return ""
	}
	if !ipInNets(peer, h.opts.TrustedProxies) && !ipInNets(peer, defaultCloudflareNets()) {
		return ""
	}
	return domain.NormalizeCountry(req.Header.Get(HeaderCountry))
}

func peerIP(remoteAddr string) net.IP {
	host := strings.TrimSpace(remoteAddr)
	if host == "" {
		return nil
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return nil
	}
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	return ip
}

func ipInNets(ip net.IP, nets []*net.IPNet) bool {
	if ip == nil {
		return false
	}
	for _, network := range nets {
		if network != nil && network.Contains(ip) {
			return true
		}
	}
	return false
}
