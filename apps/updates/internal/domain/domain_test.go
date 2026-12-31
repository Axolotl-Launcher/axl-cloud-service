// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package domain

import (
	"strings"
	"testing"
	"time"
)

func TestStrictSemver(t *testing.T) {
	valid := []string{"1.2.3", "0.0.0", "1.10.0", "1.0.0-beta.1", "1.0.0+build.5", "1.0.0-beta.1+build.5"}
	for _, v := range valid {
		if !ValidVersion(v) {
			t.Errorf("rejected valid version %q", v)
		}
	}
	invalid := []string{"v1.2.3", "1.2", "01.2.3", "1.2.3-beta.01", "1.2.3 ", "1.2.3.4", "1.2.3-", ""}
	for _, v := range invalid {
		if ValidVersion(v) {
			t.Errorf("accepted invalid version %q", v)
		}
	}
	if CoreVersion("1.2.3+build.5") != "1.2.3" {
		t.Fatalf("CoreVersion build metadata: %q", CoreVersion("1.2.3+build.5"))
	}
	if CoreVersion("1.2.3-beta.1+build.5") != "1.2.3-beta.1" {
		t.Fatalf("CoreVersion prerelease: %q", CoreVersion("1.2.3-beta.1+build.5"))
	}
}

func TestLegacyChannelEligibility(t *testing.T) {
	stable := Version{Version: "1.10.0", Status: StatusPublished, Channels: []string{ChannelRelease}}
	betaPre := Version{Version: "1.11.0-beta.2", Status: StatusPublished, Channels: []string{ChannelBeta}}
	releasePre := Version{Version: "1.11.0-beta.2", Status: StatusPublished, Channels: []string{ChannelRelease}}
	betaStable := Version{Version: "1.12.0", Status: StatusPublished, Channels: []string{ChannelBeta}}
	revoked := Version{Version: "2.0.0", Status: StatusRevoked, Channels: []string{ChannelRelease}}
	draft := Version{Version: "2.1.0", Status: StatusDraft, Channels: []string{ChannelRelease}}

	if !LegacyChannelEligible(stable, ChannelRelease) || !LegacyChannelEligible(stable, ChannelBeta) {
		t.Fatal("stable release must be eligible for release and beta")
	}
	if LegacyChannelEligible(betaPre, ChannelRelease) {
		t.Fatal("prerelease must not be eligible for release")
	}
	if !LegacyChannelEligible(betaPre, ChannelBeta) {
		t.Fatal("beta prerelease must be eligible for beta")
	}
	if LegacyChannelEligible(releasePre, ChannelRelease) {
		t.Fatal("prerelease on release membership must not be eligible for release")
	}
	if LegacyChannelEligible(betaStable, ChannelBeta) || LegacyChannelEligible(betaStable, ChannelRelease) {
		t.Fatal("stable version only on beta membership is not legacy-eligible")
	}
	if LegacyChannelEligible(revoked, ChannelRelease) || LegacyChannelEligible(draft, ChannelRelease) {
		t.Fatal("revoked/draft versions must never be eligible")
	}
	if LegacyChannelEligible(Version{Version: "not-semver", Status: StatusPublished, Channels: []string{ChannelRelease}}, ChannelRelease) {
		t.Fatal("invalid semver must not be eligible")
	}
}

func TestLegacyUniversalAndAmbiguity(t *testing.T) {
	a := Artifact{ID: "a", Platform: PlatformDarwin, Architecture: ArchUniversal, Kind: "updater"}
	targets := LegacyArtifactTargets([]Artifact{a}, 0)
	if strings.Join(targets, ",") != "darwin-aarch64,darwin-x86_64" {
		t.Fatalf("universal mapping = %v", targets)
	}
	b := Artifact{ID: "b", Platform: PlatformDarwin, Architecture: ArchX8664, Kind: "updater"}
	targets = LegacyArtifactTargets([]Artifact{a, b}, 0)
	if strings.Join(targets, ",") != "darwin-aarch64" {
		t.Fatalf("universal collided mapping = %v", targets)
	}
	// Explicit target_platforms wins.
	c := Artifact{ID: "c", Platform: PlatformWindows, Architecture: ArchX8664, Kind: "updater", TargetPlatforms: []string{"windows-x86_64", "linux-x86_64"}}
	targets = LegacyArtifactTargets([]Artifact{c}, 0)
	if strings.Join(targets, ",") != "windows-x86_64,linux-x86_64" {
		t.Fatalf("explicit targets = %v", targets)
	}
	if LegacyArtifactPlatform(c) != "windows-x86_64" {
		t.Fatalf("legacy platform = %q", LegacyArtifactPlatform(c))
	}
	if LegacyArtifactPlatform(Artifact{Platform: PlatformDarwin, Kind: "installer"}) != "macos" {
		t.Fatal("darwin package platform should map to macos")
	}
}

func TestArtifactValidAndRevocationNotice(t *testing.T) {
	sha := strings.Repeat("a", 64)
	v := Version{Version: "1.2.3"}
	a := Artifact{Filename: "file.bin", RelativePath: "dist/1.2.3/file.bin", SizeBytes: 10, SHA256: sha}
	if !ArtifactValid(v, a) {
		t.Fatal("valid artifact rejected")
	}
	for _, mutate := range []func(*Artifact){
		func(x *Artifact) { x.Filename = "../file.bin" },
		func(x *Artifact) { x.RelativePath = "dist/9.9.9/file.bin" },
		func(x *Artifact) { x.SizeBytes = -1 },
		func(x *Artifact) { x.SHA256 = "abc" },
	} {
		cp := a
		mutate(&cp)
		if ArtifactValid(v, cp) {
			t.Fatalf("invalid artifact accepted: %+v", cp)
		}
	}
	sig := "  "
	if SignedUpdater(Artifact{Kind: "updater", Signature: &sig}) {
		t.Fatal("blank signature must not count as signed")
	}
	good := "tauri-sig"
	if !SignedUpdater(Artifact{Kind: "updater", Signature: &good}) {
		t.Fatal("signed updater rejected")
	}

	now := time.Now()
	title := "Notice title"
	revoked := Version{
		Version:               "1.0.0",
		Title:                 "Release title",
		Status:                StatusRevoked,
		RevokedAt:             &now,
		RevocationTitle:       &title,
		RevocationImpact:      strPtr("impact"),
		RevocationRemediation: strPtr("remediation"),
		RevocationAdvisoryURL: strPtr("https://example.com"),
	}
	notice, ok := RevocationNoticeFor(revoked)
	if !ok || notice.Title != "Notice title" || notice.Impact != "impact" || notice.Remediation != "remediation" || notice.AdvisoryURL != "https://example.com" {
		t.Fatalf("notice = %+v ok=%v", notice, ok)
	}
	if _, ok := RevocationNoticeFor(Version{Version: "1.0.0", Status: StatusPublished}); ok {
		t.Fatal("published version must not produce a notice")
	}
}

func strPtr(s string) *string { return &s }
