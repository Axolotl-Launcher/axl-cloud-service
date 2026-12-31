// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/catalog"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/mirrors/internal/geo"
)

type resolveBody struct {
	Artifact struct {
		ID        string `json:"id"`
		Filename  string `json:"filename"`
		SizeBytes int64  `json:"size_bytes"`
		SHA256    string `json:"sha256"`
	} `json:"artifact"`
	Candidates []downloadCandidate `json:"candidates"`
	ExpiresAt  time.Time           `json:"expires_at"`
}

func decodeResolve(t *testing.T, rec *httptest.ResponseRecorder) resolveBody {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body resolveBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode resolve: %v", err)
	}
	return body
}

func candidateSummary(cs []downloadCandidate) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Source + ":" + c.MirrorID
	}
	return out
}

func assertAscendingPriority(t *testing.T, cs []downloadCandidate) {
	t.Helper()
	for i := 1; i < len(cs); i++ {
		if cs[i].Priority < cs[i-1].Priority {
			t.Fatalf("candidates not sorted ascending by priority: %d after %d", cs[i].Priority, cs[i-1].Priority)
		}
	}
}

func TestResolveOriginAndGitHubAlwaysPresent(t *testing.T) {
	ts := newTestServer(t)
	art := testArtifact("art_1")
	ts.catalog.put(art)

	rec := ts.do("GET", "/v1/downloads/resolve?artifact_id=art_1", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeResolve(t, rec)
	if body.Artifact.ID != art.ID || body.Artifact.Filename != art.Filename || body.Artifact.SizeBytes != art.SizeBytes || body.Artifact.SHA256 != art.SHA256 {
		t.Fatalf("unexpected artifact ref: %+v", body.Artifact)
	}
	if len(body.Candidates) != 2 {
		t.Fatalf("expected origin + github, got %+v", body.Candidates)
	}
	if body.Candidates[0].Source != "origin" || body.Candidates[0].URL != art.URLOrigin || body.Candidates[0].Priority != priorityOrigin {
		t.Fatalf("unexpected origin candidate: %+v", body.Candidates[0])
	}
	if body.Candidates[0].MirrorID != "" || body.Candidates[0].Region != "" {
		t.Fatalf("origin candidate must not carry mirror fields: %+v", body.Candidates[0])
	}
	if body.Candidates[1].Source != "github" || body.Candidates[1].URL != *art.URLGitHub || body.Candidates[1].Priority != priorityGitHub {
		t.Fatalf("unexpected github candidate: %+v", body.Candidates[1])
	}
	if !body.ExpiresAt.Equal(apiFixedNow.Add(DefaultResolveTTL)) {
		t.Fatalf("expires_at=%s, want %s", body.ExpiresAt, apiFixedNow.Add(DefaultResolveTTL))
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, max-age=30" {
		t.Fatalf("Cache-Control=%q", got)
	}
	if got := rec.Header().Get("Vary"); got != "CF-IPCountry" {
		t.Fatalf("Vary=%q", got)
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Fatalf("missing X-Request-ID")
	}
}

func TestResolveGitHubOmittedWhenNull(t *testing.T) {
	ts := newTestServer(t)
	art := testArtifact("art_1")
	art.URLGitHub = nil
	ts.catalog.put(art)
	body := decodeResolve(t, ts.do("GET", "/v1/downloads/resolve?artifact_id=art_1", nil, nil, ""))
	if len(body.Candidates) != 1 || body.Candidates[0].Source != "origin" {
		t.Fatalf("expected only origin, got %+v", body.Candidates)
	}
}

func TestResolveGeoOrderingWithCountryHintAndWeights(t *testing.T) {
	ts := newTestServer(t)
	art := testArtifact("art_1")
	ts.catalog.put(art)

	cnLow := ts.seedHealthyMirror("tok-cn-low", func(m *domain.Mirror) {
		m.Regions = []string{"CN"}
		m.Weight = 500
	})
	cnHigh := ts.seedHealthyMirror("tok-cn-high", func(m *domain.Mirror) {
		m.Regions = []string{"CN"}
		m.Weight = 800
	})
	usMirror := ts.seedHealthyMirror("tok-us", func(m *domain.Mirror) {
		m.Regions = []string{"US"}
		m.Weight = 900
	})
	globalMirror := ts.seedHealthyMirror("tok-global", func(m *domain.Mirror) {
		m.Regions = []string{"*"}
		m.Weight = 10000
	})
	for _, m := range []domain.Mirror{cnLow, cnHigh, usMirror, globalMirror} {
		ts.addAvailable(m.ID, "art_1")
	}

	// Trusted proxy + CF-IPCountry: CN.
	rec := ts.do("GET", "/v1/downloads/resolve?artifact_id=art_1", map[string]string{"CF-IPCountry": "cn"}, nil, "127.0.0.1:4000")
	body := decodeResolve(t, rec)
	assertAscendingPriority(t, body.Candidates)
	got := candidateSummary(body.Candidates)
	// The wildcard "*" mirror matches any known client region and has the
	// highest weight, so it leads the geo-matching band.
	want := []string{"mirror:" + globalMirror.ID, "mirror:" + cnHigh.ID, "mirror:" + cnLow.ID, "origin:", "github:", "mirror:" + usMirror.ID}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("candidate order=%v, want %v", got, want)
	}
	if body.Candidates[0].Priority != 1000-(400+100) || body.Candidates[1].Priority != 1000-(400+8) || body.Candidates[2].Priority != 1000-(400+5) {
		t.Fatalf("unexpected matching mirror priorities: %+v %+v %+v", body.Candidates[0], body.Candidates[1], body.Candidates[2])
	}
	if body.Candidates[0].Region != "*" || body.Candidates[0].URL != "https://mirror.example/axolotl/1.9.4/Axolotl_1.9.4_x64-setup.exe" {
		t.Fatalf("unexpected mirror candidate: %+v", body.Candidates[0])
	}
	if body.Candidates[5].Priority != 3000+(10000-900) {
		t.Fatalf("unexpected non-matching priority: %+v", body.Candidates[5])
	}

	// Untrusted peer: CF-IPCountry must be ignored.
	rec = ts.do("GET", "/v1/downloads/resolve?artifact_id=art_1", map[string]string{"CF-IPCountry": "CN"}, nil, "203.0.113.10:5555")
	body = decodeResolve(t, rec)
	got = candidateSummary(body.Candidates)
	want = []string{"origin:", "github:", "mirror:" + globalMirror.ID, "mirror:" + usMirror.ID, "mirror:" + cnHigh.ID, "mirror:" + cnLow.ID}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("untrusted candidate order=%v, want %v", got, want)
	}
}

func TestResolveGeoRuleLongestPrefixASNAndISP(t *testing.T) {
	rules, err := geo.ParseRules(`[
		{"cidr":"10.0.0.0/8","region":"US","asn":701},
		{"cidr":"10.20.30.0/24","region":"CN","asn":4134,"isp":"Chinanet"}
	]`)
	if err != nil {
		t.Fatalf("ParseRules: %v", err)
	}
	ts := newTestServerWith(t, func(o *Options, _ *fakeCatalog) {
		o.GeoRules = rules
	})
	ts.catalog.put(testArtifact("art_1"))

	mAll := ts.seedHealthyMirror("tok-all", func(m *domain.Mirror) {
		m.Regions = []string{"CN"}
		m.ASNs = []int64{4134}
		m.ISPs = []string{"Chinanet"}
		m.Weight = 100
	})
	mRegion := ts.seedHealthyMirror("tok-region", func(m *domain.Mirror) {
		m.Regions = []string{"CN"}
		m.Weight = 100
	})
	mASN := ts.seedHealthyMirror("tok-asn", func(m *domain.Mirror) {
		m.ASNs = []int64{4134}
		m.Weight = 100
	})
	mISP := ts.seedHealthyMirror("tok-isp", func(m *domain.Mirror) {
		m.ISPs = []string{"chinanet"}
		m.Weight = 100
	})
	mOther := ts.seedHealthyMirror("tok-other", func(m *domain.Mirror) {
		m.Regions = []string{"US"}
		m.ASNs = []int64{9999}
		m.Weight = 200
	})
	mUS := ts.seedHealthyMirror("tok-us", func(m *domain.Mirror) {
		m.Regions = []string{"US"}
		m.ASNs = []int64{701}
		m.Weight = 100
	})
	for _, m := range []domain.Mirror{mAll, mRegion, mASN, mISP, mOther, mUS} {
		ts.addAvailable(m.ID, "art_1")
	}

	// Longest-prefix /24 match takes precedence over CF-IPCountry and the /8 rule.
	// Client-supplied ASN headers must be ignored.
	headers := map[string]string{
		"CF-IPCountry":    "US",
		"X-Forwarded-For": "10.20.30.40",
		"X-Client-ASN":    "9999",
	}
	rec := ts.do("GET", "/v1/downloads/resolve?artifact_id=art_1", headers, nil, "127.0.0.1:4000")
	body := decodeResolve(t, rec)
	assertAscendingPriority(t, body.Candidates)
	got := candidateSummary(body.Candidates)
	want := []string{
		"mirror:" + mAll.ID, "mirror:" + mRegion.ID, "mirror:" + mASN.ID, "mirror:" + mISP.ID,
		"origin:", "github:",
		"mirror:" + mOther.ID, "mirror:" + mUS.ID,
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("candidate order=%v, want %v", got, want)
	}
	if body.Candidates[0].Priority != 1000-(700+1) ||
		body.Candidates[1].Priority != 1000-(400+1) ||
		body.Candidates[2].Priority != 1000-(200+1) ||
		body.Candidates[3].Priority != 1000-(100+1) {
		t.Fatalf("unexpected bonus priorities: %d %d %d %d",
			body.Candidates[0].Priority, body.Candidates[1].Priority, body.Candidates[2].Priority, body.Candidates[3].Priority)
	}
	if body.Candidates[6].MirrorID != mOther.ID && body.Candidates[7].MirrorID != mOther.ID {
		t.Fatalf("X-Client-ASN spoof must not promote mOther: %v", got)
	}

	// A /8 address resolves the shorter-prefix rule and ignores the CN mirrors.
	headers = map[string]string{"X-Forwarded-For": "10.99.0.1"}
	rec = ts.do("GET", "/v1/downloads/resolve?artifact_id=art_1", headers, nil, "127.0.0.1:4000")
	body = decodeResolve(t, rec)
	got = candidateSummary(body.Candidates)
	if got[0] != "mirror:"+mUS.ID {
		t.Fatalf("expected /8 matched mirror first, got %v", got)
	}
	if body.Candidates[0].Priority != 1000-(600+1) {
		t.Fatalf("unexpected /8 match priority: %d", body.Candidates[0].Priority)
	}
}

func TestResolveDefaultRegionFallback(t *testing.T) {
	ts := newTestServerWith(t, func(o *Options, _ *fakeCatalog) {
		o.DefaultRegion = "JP"
	})
	ts.catalog.put(testArtifact("art_1"))
	jp := ts.seedHealthyMirror("tok-jp", func(m *domain.Mirror) {
		m.Regions = []string{"JP"}
		m.Weight = 100
	})
	ts.addAvailable(jp.ID, "art_1")
	body := decodeResolve(t, ts.do("GET", "/v1/downloads/resolve?artifact_id=art_1", nil, nil, ""))
	if body.Candidates[0].MirrorID != jp.ID {
		t.Fatalf("expected default region mirror first, got %+v", body.Candidates)
	}
}

func TestResolveHealthAndArtifactStateFiltering(t *testing.T) {
	ts := newTestServer(t)
	ts.catalog.put(testArtifact("art_1"))
	now := ts.clock.Now().UTC()

	eligible := ts.seedHealthyMirror("tok-eligible", func(m *domain.Mirror) {
		m.Weight = 500
	})
	ts.addAvailable(eligible.ID, "art_1")

	stale := ts.seedMirror("tok-stale", func(m *domain.Mirror) {
		t := now.Add(-10*time.Minute - time.Second)
		m.LastSeenAt = &t
	})
	ts.addAvailable(stale.ID, "art_1")

	boundary := ts.seedMirror("tok-boundary", func(m *domain.Mirror) {
		t := now.Add(-10 * time.Minute)
		m.LastSeenAt = &t
		m.Weight = 400
	})
	ts.addAvailable(boundary.ID, "art_1")

	disabled := ts.seedHealthyMirror("tok-disabled", func(m *domain.Mirror) {
		m.Enabled = false
	})
	ts.addAvailable(disabled.ID, "art_1")

	neverSeen := ts.seedMirror("tok-never", nil)
	ts.addAvailable(neverSeen.ID, "art_1")

	noRow := ts.seedHealthyMirror("tok-norow", nil)

	states := []struct {
		token  string
		state  string
		weight int
	}{
		{"tok-pending", domain.StatePending, 900},
		{"tok-failed", domain.StateFailed, 900},
		{"tok-purged", domain.StatePurged, 900},
	}
	for _, tc := range states {
		m := ts.seedHealthyMirror(tc.token, func(m *domain.Mirror) { m.Weight = tc.weight })
		ts.reportArtifacts(m.ID, domain.ArtifactReport{ArtifactID: "art_1", State: tc.state, Version: "1.9.4", Filename: "f.exe"})
	}
	purgePending := ts.seedHealthyMirror("tok-purge-pending", func(m *domain.Mirror) { m.Weight = 900 })
	ts.addAvailable(purgePending.ID, "art_1")
	ts.requestPurge(purgePending.ID, "art_1")

	body := decodeResolve(t, ts.do("GET", "/v1/downloads/resolve?artifact_id=art_1", nil, nil, ""))
	var mirrorIDs []string
	for _, c := range body.Candidates {
		if c.Source == "mirror" {
			mirrorIDs = append(mirrorIDs, c.MirrorID)
		}
	}
	if len(mirrorIDs) != 2 || mirrorIDs[0] != eligible.ID || mirrorIDs[1] != boundary.ID {
		t.Fatalf("expected eligible + boundary mirrors only, got %v", mirrorIDs)
	}
	if body.Candidates[len(body.Candidates)-1].Source != "mirror" || body.Candidates[len(body.Candidates)-1].MirrorID != boundary.ID {
		t.Fatalf("unexpected tail candidates: %+v", body.Candidates)
	}
	_ = noRow
}

func TestResolveNotFoundAndErrors(t *testing.T) {
	ts := newTestServer(t)

	requireError(t, ts.do("GET", "/v1/downloads/resolve", nil, nil, ""), http.StatusBadRequest, "missing_artifact_id")
	requireError(t, ts.do("GET", "/v1/downloads/resolve?artifact_id=", nil, nil, ""), http.StatusBadRequest, "missing_artifact_id")
	requireError(t, ts.do("GET", "/v1/downloads/resolve?artifact_id="+strings.Repeat("a", 129), nil, nil, ""), http.StatusBadRequest, "invalid_artifact_id")
	requireError(t, ts.do("GET", "/v1/downloads/resolve?artifact_id=art_1&platform=plan9", nil, nil, ""), http.StatusBadRequest, "invalid_platform")
	requireError(t, ts.do("GET", "/v1/downloads/resolve?artifact_id=art_1&arch=mips", nil, nil, ""), http.StatusBadRequest, "invalid_arch")

	requireError(t, ts.do("GET", "/v1/downloads/resolve?artifact_id=missing", nil, nil, ""), http.StatusNotFound, "artifact_not_found")

	unready := testArtifact("art_unready")
	unready.Ready = false
	ts.catalog.put(unready)
	requireError(t, ts.do("GET", "/v1/downloads/resolve?artifact_id=art_unready", nil, nil, ""), http.StatusNotFound, "artifact_not_found")

	revoked := testArtifact("art_revoked")
	revoked.Revoked = true
	ts.catalog.put(revoked)
	requireError(t, ts.do("GET", "/v1/downloads/resolve?artifact_id=art_revoked", nil, nil, ""), http.StatusNotFound, "artifact_revoked")

	revokedUnready := testArtifact("art_revoked_unready")
	revokedUnready.Revoked = true
	revokedUnready.Ready = false
	ts.catalog.put(revokedUnready)
	requireError(t, ts.do("GET", "/v1/downloads/resolve?artifact_id=art_revoked_unready", nil, nil, ""), http.StatusNotFound, "artifact_revoked")

	ts.catalog.setGetErr(catalog.ErrUnavailable)
	rec := ts.do("GET", "/v1/downloads/resolve?artifact_id=art_1", nil, nil, "")
	requireError(t, rec, http.StatusServiceUnavailable, "artifact_catalog_unavailable")
	if rec.Header().Get("Retry-After") != "30" {
		t.Fatalf("Retry-After=%q", rec.Header().Get("Retry-After"))
	}
	ts.catalog.setGetErr(nil)

	noSources := testArtifact("art_nosource")
	noSources.URLOrigin = ""
	noSources.URLGitHub = nil
	ts.catalog.put(noSources)
	rec = ts.do("GET", "/v1/downloads/resolve?artifact_id=art_nosource", nil, nil, "")
	requireError(t, rec, http.StatusServiceUnavailable, "download_sources_unavailable")
	if rec.Header().Get("Retry-After") != "30" {
		t.Fatalf("Retry-After=%q", rec.Header().Get("Retry-After"))
	}

	// Valid platform/arch hints are accepted and ignored for ordering.
	ts.catalog.put(testArtifact("art_ok"))
	if rec := ts.do("GET", "/v1/downloads/resolve?artifact_id=art_ok&platform=windows&arch=x86_64", nil, nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("valid platform/arch status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestResolveHEAD(t *testing.T) {
	ts := newTestServer(t)
	ts.catalog.put(testArtifact("art_1"))
	rec := ts.do("HEAD", "/v1/downloads/resolve?artifact_id=art_1", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD status=%d", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD body must be empty, got %q", rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "private, max-age=30" {
		t.Fatalf("HEAD Cache-Control=%q", rec.Header().Get("Cache-Control"))
	}
	if rec.Header().Get("Content-Length") == "" || rec.Header().Get("Content-Length") == "0" {
		t.Fatalf("HEAD Content-Length=%q", rec.Header().Get("Content-Length"))
	}
}

func TestPermalinkRedirect(t *testing.T) {
	ts := newTestServer(t)
	art := testArtifact("art_1")
	ts.catalog.put(art)

	// No mirrors: redirect to origin.
	rec := ts.do("GET", "/dl/art_1", nil, nil, "")
	if rec.Code != http.StatusFound {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != art.URLOrigin {
		t.Fatalf("Location=%q", loc)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control=%q", cc)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("redirect body=%q", rec.Body.String())
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Fatalf("missing X-Request-ID")
	}

	// Geo-matching mirror becomes the top candidate.
	cn := ts.seedHealthyMirror("tok-cn", func(m *domain.Mirror) {
		m.Regions = []string{"CN"}
		m.Weight = 100
	})
	ts.addAvailable(cn.ID, "art_1")
	rec = ts.do("GET", "/dl/art_1?platform=anything&arch=anything", map[string]string{"CF-IPCountry": "CN"}, nil, "127.0.0.1:4000")
	if rec.Code != http.StatusFound {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	wantMirror := "https://mirror.example/axolotl/1.9.4/Axolotl_1.9.4_x64-setup.exe"
	if loc := rec.Header().Get("Location"); loc != wantMirror {
		t.Fatalf("Location=%q, want %q", loc, wantMirror)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control=%q", cc)
	}

	// HEAD returns the same redirect headers without a body.
	rec = ts.do("HEAD", "/dl/art_1", map[string]string{"CF-IPCountry": "CN"}, nil, "127.0.0.1:4000")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != wantMirror || rec.Body.Len() != 0 {
		t.Fatalf("HEAD /dl status=%d loc=%q body=%q", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}

	// GitHub is used when no origin exists.
	ghOnly := testArtifact("art_gh")
	ghOnly.URLOrigin = ""
	ts.catalog.put(ghOnly)
	rec = ts.do("GET", "/dl/art_gh", nil, nil, "")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != *ghOnly.URLGitHub {
		t.Fatalf("github fallback status=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	// Error cases.
	requireError(t, ts.do("GET", "/dl/missing", nil, nil, ""), http.StatusNotFound, "artifact_not_found")
	revoked := testArtifact("art_revoked")
	revoked.Revoked = true
	ts.catalog.put(revoked)
	requireError(t, ts.do("GET", "/dl/art_revoked", nil, nil, ""), http.StatusNotFound, "artifact_revoked")
	unready := testArtifact("art_unready")
	unready.Ready = false
	ts.catalog.put(unready)
	requireError(t, ts.do("GET", "/dl/art_unready", nil, nil, ""), http.StatusNotFound, "artifact_not_found")

	noSources := testArtifact("art_nosource")
	noSources.URLOrigin = ""
	noSources.URLGitHub = nil
	ts.catalog.put(noSources)
	rec = ts.do("GET", "/dl/art_nosource", nil, nil, "")
	requireError(t, rec, http.StatusServiceUnavailable, "download_sources_unavailable")
	if rec.Header().Get("Retry-After") != "30" {
		t.Fatalf("Retry-After=%q", rec.Header().Get("Retry-After"))
	}

	ts.catalog.setGetErr(catalog.ErrUnavailable)
	rec = ts.do("GET", "/dl/art_1", nil, nil, "")
	requireError(t, rec, http.StatusServiceUnavailable, "artifact_catalog_unavailable")
	if rec.Header().Get("Retry-After") != "30" {
		t.Fatalf("Retry-After=%q", rec.Header().Get("Retry-After"))
	}
}

func TestPermalinkURLEscaping(t *testing.T) {
	ts := newTestServer(t)
	art := testArtifact("art_escape")
	art.Version = "1.9.4+build.1"
	art.Filename = "Axolotl setup (x64).exe"
	art.URLOrigin = "https://dist.example/dist/" + url.PathEscape(art.Version) + "/" + url.PathEscape(art.Filename)
	ts.catalog.put(art)
	rec := ts.do("GET", "/dl/art_escape", nil, nil, "")
	if rec.Code != http.StatusFound {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != art.URLOrigin {
		t.Fatalf("Location=%q, want %q", loc, art.URLOrigin)
	}
	mirror := ts.seedHealthyMirror("tok-esc", func(m *domain.Mirror) {
		m.Regions = []string{"CN"}
	})
	ts.addAvailable(mirror.ID, "art_escape")
	body := decodeResolve(t, ts.do("GET", "/v1/downloads/resolve?artifact_id=art_escape", map[string]string{"CF-IPCountry": "CN"}, nil, "127.0.0.1:4000"))
	wantMirrorURL := "https://mirror.example/axolotl/" + url.PathEscape(art.Version) + "/" + url.PathEscape(art.Filename)
	if body.Candidates[0].Source != "mirror" || body.Candidates[0].URL != wantMirrorURL {
		t.Fatalf("unexpected escaped mirror URL: %+v", body.Candidates[0])
	}
	// Sanity check our sha fixture stays lowercase hex.
	sum := sha256.Sum256([]byte(art.ID))
	if art.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("fixture sha mismatch")
	}
}
