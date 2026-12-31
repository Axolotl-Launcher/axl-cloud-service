// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package rollout

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

var testNow = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

func testChannels() []domain.Channel {
	return []domain.Channel{
		{Key: domain.ChannelRelease, DisplayName: "Release", AllowsPrerelease: false, SortOrder: 0},
		{Key: domain.ChannelBeta, DisplayName: "Beta", AllowsPrerelease: true, SortOrder: 1},
		{Key: domain.ChannelCanary, DisplayName: "Canary", AllowsPrerelease: true, SortOrder: 2},
	}
}

func shaFor(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

func mkArtifact(version, id, kind, platform, arch string, roles []string, ready bool) domain.Artifact {
	filename := id + "-" + platform + "-" + arch
	if roles == nil {
		if kind == "updater" {
			roles = []string{domain.RoleUpdater}
		} else {
			roles = []string{domain.RoleFull}
		}
	}
	return domain.Artifact{
		ID:           id,
		Version:      version,
		Platform:     platform,
		Architecture: arch,
		Kind:         kind,
		Filename:     filename,
		RelativePath: "dist/" + version + "/" + filename,
		SizeBytes:    100,
		SHA256:       shaFor(id),
		Roles:        roles,
		InstallMethod: func() string {
			if kind == "updater" {
				return domain.InstallMethodInApp
			}
			return domain.InstallMethodExternal
		}(),
		Ready: ready,
	}
}

func mkVersion(version, status string, channels []string, artifacts ...domain.Artifact) domain.Version {
	pub := testNow
	v := domain.Version{
		Version:     version,
		VersionCore: domain.CoreVersion(version),
		Title:       "Axolotl " + version,
		Notes:       "notes " + version,
		Status:      status,
		Revision:    1,
		Channels:    channels,
		Artifacts:   artifacts,
		CreatedAt:   testNow,
		UpdatedAt:   testNow,
	}
	if status == domain.StatusPublished || status == domain.StatusRevoked {
		v.PublishedAt = &pub
	}
	if status == domain.StatusRevoked {
		v.RevokedAt = &pub
		reason := "security issue"
		v.RevokeReason = &reason
	}
	return v
}

func simplePlan(version, channel, platform, kind, salt string, normal, priority int) domain.Plan {
	return domain.Plan{
		Version:        version,
		Channel:        channel,
		Platform:       platform,
		PackageKind:    kind,
		NormalRateBP:   normal,
		PriorityRateBP: priority,
		Salt:           salt,
	}
}

func baseCtx() ClientContext {
	return ClientContext{
		Source:         "auto",
		CurrentVersion: "1.0.0",
		Channel:        "release",
		Platform:       "windows",
		Arch:           "x86_64",
		PackageKind:    "installer",
		InstallID:      "install-1",
	}
}

func TestBucketDeterministicAndDistribution(t *testing.T) {
	salt := "0123456789abcdef0123456789abcdef"
	if a, b := Bucket(salt, "install-1"), Bucket(salt, "install-1"); a != b {
		t.Fatalf("bucket not deterministic: %d != %d", a, b)
	}
	if a, b := Bucket(salt, "install-1"), Bucket("another-salt", "install-1"); a == b {
		t.Log("warning: different salts produced same bucket (possible but unlikely)")
	}
	// 10k install ids at 25% rollout should be close to 2500.
	eligible := 0
	const n = 10000
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("install-%d", i)
		if Bucket(salt, id) < 2500 {
			eligible++
		}
	}
	if eligible < 2350 || eligible > 2650 {
		t.Fatalf("bucket distribution out of tolerance: %d / %d at 25%%", eligible, n)
	}
	// Every bucket is in range.
	for i := 0; i < 1000; i++ {
		if b := Bucket(salt, fmt.Sprintf("id-%d", i)); b >= 10000 {
			t.Fatalf("bucket out of range: %d", b)
		}
	}
}

func TestBucketIndependentOfPlatformAndUA(t *testing.T) {
	salt := "saltsaltsaltsaltsaltsaltsaltsalt"
	ctx := baseCtx()
	ctx.CurrentVersion = "1.0.0"
	ctx.Priority = false
	// Same salt and install id across two platform plans selects the same
	// eligibility outcome.
	for i := 0; i < 200; i++ {
		id := fmt.Sprintf("id-%d", i)
		ctx.InstallID = id
		ctx.Platform = "windows"
		v := mkVersion("2.0.0", domain.StatusPublished, []string{"release"},
			mkArtifact("2.0.0", "win", "installer", "windows", "x86_64", nil, true),
			mkArtifact("2.0.0", "lnx", "installer", "linux", "x86_64", nil, true))
		cat := NewCatalog(testChannels(), []domain.Version{v},
			[]domain.Plan{
				simplePlan("2.0.0", "release", "windows", "installer", salt, 777, 777),
				simplePlan("2.0.0", "release", "linux", "installer", salt, 777, 777),
			}, nil)
		rWin, err := Resolve(ctx, cat, testNow, "")
		if err != nil {
			t.Fatal(err)
		}
		ctx.Platform = "linux"
		rLinux, err := Resolve(ctx, cat, testNow, "")
		if err != nil {
			t.Fatal(err)
		}
		if (rWin.Recommended != nil) != (rLinux.Recommended != nil) {
			t.Fatalf("bucket eligibility depends on platform for %s", id)
		}
	}
}

func TestRolloutMonotonicExpansionAndShrink(t *testing.T) {
	salt := "aabbccddeeff00112233445566778899"
	ctx := baseCtx()
	v := mkVersion("2.0.0", domain.StatusPublished, []string{"release"},
		mkArtifact("2.0.0", "i1", "installer", "windows", "x86_64", nil, true))
	selected := func(rate int) map[string]bool {
		cat := NewCatalog(testChannels(), []domain.Version{v},
			[]domain.Plan{simplePlan("2.0.0", "release", "windows", "installer", salt, rate, rate)}, nil)
		out := map[string]bool{}
		for i := 0; i < 2000; i++ {
			id := fmt.Sprintf("install-%d", i)
			ctx.InstallID = id
			res, err := Resolve(ctx, cat, testNow, "")
			if err != nil {
				t.Fatal(err)
			}
			if res.Recommended != nil {
				out[id] = true
			}
		}
		return out
	}
	small := selected(500)
	large := selected(1500)
	if len(small) == 0 || len(small) == len(large) {
		t.Fatalf("unexpected selection sizes: %d vs %d", len(small), len(large))
	}
	for id := range small {
		if !large[id] {
			t.Fatalf("expanding rate removed previously eligible install %s", id)
		}
	}
	if len(large) <= len(small) {
		t.Fatalf("expanding rate did not add installs: %d -> %d", len(small), len(large))
	}
	// Shrinking removes only clients, never adds.
	shrunk := selected(100)
	for id := range shrunk {
		if !small[id] {
			t.Fatalf("shrinking rate added unexpected install %s", id)
		}
	}
	if len(shrunk) >= len(small) {
		t.Fatalf("shrinking rate did not remove installs: %d -> %d", len(small), len(shrunk))
	}
}

func TestRolloutZeroRatePausedAndFallback(t *testing.T) {
	newer := mkVersion("2.0.0", domain.StatusPublished, []string{"release"},
		mkArtifact("2.0.0", "i2", "installer", "windows", "x86_64", nil, true))
	older := mkVersion("1.9.0", domain.StatusPublished, []string{"release"},
		mkArtifact("1.9.0", "i1", "installer", "windows", "x86_64", nil, true))
	fullOlder := simplePlan("1.9.0", "release", "windows", "installer", "salt-old", 10000, 10000)
	ctx := baseCtx()

	cases := []struct {
		name string
		plan domain.Plan
		want string
	}{
		{"zero rate skipped", simplePlan("2.0.0", "release", "windows", "installer", "salt-new", 0, 0), "1.9.0"},
		{"paused skipped", func() domain.Plan {
			p := simplePlan("2.0.0", "release", "windows", "installer", "salt-new", 10000, 10000)
			p.Paused = true
			return p
		}(), "1.9.0"},
		{"full newer selected", simplePlan("2.0.0", "release", "windows", "installer", "salt-new", 10000, 10000), "2.0.0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cat := NewCatalog(testChannels(), []domain.Version{newer, older},
				[]domain.Plan{tc.plan, fullOlder}, nil)
			res, err := Resolve(ctx, cat, testNow, "")
			if err != nil {
				t.Fatal(err)
			}
			if res.Recommended == nil || res.Recommended.Version != tc.want {
				t.Fatalf("got %+v, want %s", res.Recommended, tc.want)
			}
		})
	}
}

func TestRolloutFallsThroughWhenNewerBucketMisses(t *testing.T) {
	salt := "salt-new-000000000000000000000000"
	// Find an install id that is not in the 10% bucket.
	var missID string
	for i := 0; i < 1000; i++ {
		id := fmt.Sprintf("miss-%d", i)
		if Bucket(salt, id) >= 1000 {
			missID = id
			break
		}
	}
	if missID == "" {
		t.Fatal("could not find miss install id")
	}
	newer := mkVersion("2.0.0", domain.StatusPublished, []string{"release"},
		mkArtifact("2.0.0", "i2", "installer", "windows", "x86_64", nil, true))
	older := mkVersion("1.9.0", domain.StatusPublished, []string{"release"},
		mkArtifact("1.9.0", "i1", "installer", "windows", "x86_64", nil, true))
	cat := NewCatalog(testChannels(), []domain.Version{newer, older}, []domain.Plan{
		simplePlan("2.0.0", "release", "windows", "installer", salt, 1000, 1000),
		simplePlan("1.9.0", "release", "windows", "installer", "salt-old", 10000, 10000),
	}, nil)
	ctx := baseCtx()
	ctx.InstallID = missID
	res, err := Resolve(ctx, cat, testNow, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Recommended == nil || res.Recommended.Version != "1.9.0" {
		t.Fatalf("expected fallback to 1.9.0, got %+v", res.Recommended)
	}
}

func TestRolloutPriorityUsesPriorityRate(t *testing.T) {
	v := mkVersion("2.0.0", domain.StatusPublished, []string{"release"},
		mkArtifact("2.0.0", "i1", "installer", "windows", "x86_64", nil, true))
	// normal = 0, priority = 10000: only priority clients are eligible.
	cat := NewCatalog(testChannels(), []domain.Version{v},
		[]domain.Plan{simplePlan("2.0.0", "release", "windows", "installer", "salt", 0, 10000)}, nil)
	ctx := baseCtx()
	res, _ := Resolve(ctx, cat, testNow, "")
	if res.Recommended != nil {
		t.Fatalf("normal client selected at normal_rate_bp=0")
	}
	ctx.Priority = true
	res, _ = Resolve(ctx, cat, testNow, "")
	if res.Recommended == nil {
		t.Fatalf("priority client not selected at priority_rate_bp=10000")
	}
	// priority_rate_bp = 0 while normal_rate_bp = 10000: priority uses its own rate.
	cat = NewCatalog(testChannels(), []domain.Version{v},
		[]domain.Plan{simplePlan("2.0.0", "release", "windows", "installer", "salt", 10000, 0)}, nil)
	ctx.Priority = true
	res, _ = Resolve(ctx, cat, testNow, "")
	if res.Recommended != nil {
		t.Fatalf("priority client selected with priority_rate_bp=0")
	}
	// priority set is a superset of normal set for equal-ish rates.
	salt := "priority-salt-00000000000000000000"
	cat = NewCatalog(testChannels(), []domain.Version{v},
		[]domain.Plan{simplePlan("2.0.0", "release", "windows", "installer", salt, 500, 1500)}, nil)
	for i := 0; i < 500; i++ {
		id := fmt.Sprintf("p-%d", i)
		ctx.InstallID = id
		ctx.Priority = false
		normalRes, _ := Resolve(ctx, cat, testNow, "")
		ctx.Priority = true
		prioRes, _ := Resolve(ctx, cat, testNow, "")
		if normalRes.Recommended != nil && prioRes.Recommended == nil {
			t.Fatalf("priority client lost eligibility for %s", id)
		}
	}
}

func TestRolloutSemverRules(t *testing.T) {
	t.Run("release excludes prerelease", func(t *testing.T) {
		pre := mkVersion("2.0.0-beta.1", domain.StatusPublished, []string{"release"},
			mkArtifact("2.0.0-beta.1", "p", "installer", "windows", "x86_64", nil, true))
		cat := NewCatalog(testChannels(), []domain.Version{pre},
			[]domain.Plan{
				simplePlan("2.0.0-beta.1", "release", "windows", "installer", "s", 10000, 10000),
				simplePlan("2.0.0-beta.1", "beta", "windows", "installer", "s", 10000, 10000),
			}, nil)
		res, err := Resolve(baseCtx(), cat, testNow, "")
		if err != nil {
			t.Fatal(err)
		}
		if res.Recommended != nil {
			t.Fatalf("release channel selected prerelease %s", res.Recommended.Version)
		}
		ctx := baseCtx()
		ctx.Channel = "beta"
		res, err = Resolve(ctx, cat, testNow, "")
		if err != nil {
			t.Fatal(err)
		}
		if res.Recommended == nil || res.Recommended.Version != "2.0.0-beta.1" {
			t.Fatalf("beta channel did not select prerelease: %+v", res.Recommended)
		}
	})

	t.Run("build metadata ignored", func(t *testing.T) {
		withBuild := mkVersion("1.0.0+build.5", domain.StatusPublished, []string{"release"},
			mkArtifact("1.0.0+build.5", "b", "installer", "windows", "x86_64", nil, true))
		cat := NewCatalog(testChannels(), []domain.Version{withBuild},
			[]domain.Plan{simplePlan("1.0.0+build.5", "release", "windows", "installer", "s", 10000, 10000)}, nil)
		res, err := Resolve(baseCtx(), cat, testNow, "")
		if err != nil {
			t.Fatal(err)
		}
		if res.Recommended != nil {
			t.Fatalf("1.0.0+build.5 must not be greater than 1.0.0")
		}
	})

	t.Run("prerelease ordering and numeric semver", func(t *testing.T) {
		older := mkVersion("1.0.0-beta.1", domain.StatusPublished, []string{"beta"},
			mkArtifact("1.0.0-beta.1", "old", "installer", "windows", "x86_64", nil, true))
		newer := mkVersion("1.0.0-beta.2", domain.StatusPublished, []string{"beta"},
			mkArtifact("1.0.0-beta.2", "new", "installer", "windows", "x86_64", nil, true))
		cat := NewCatalog(testChannels(), []domain.Version{newer, older}, []domain.Plan{
			simplePlan("1.0.0-beta.1", "beta", "windows", "installer", "s1", 10000, 10000),
			simplePlan("1.0.0-beta.2", "beta", "windows", "installer", "s2", 10000, 10000),
		}, nil)
		ctx := baseCtx()
		ctx.Channel = "beta"
		ctx.CurrentVersion = "1.0.0-beta.1"
		res, _ := Resolve(ctx, cat, testNow, "")
		if res.Recommended == nil || res.Recommended.Version != "1.0.0-beta.2" {
			t.Fatalf("prerelease ordering wrong: %+v", res.Recommended)
		}
		// Numeric, not lexicographic.
		v199 := mkVersion("1.9.9", domain.StatusPublished, []string{"release"},
			mkArtifact("1.9.9", "a", "installer", "windows", "x86_64", nil, true))
		v1100 := mkVersion("1.10.0", domain.StatusPublished, []string{"release"},
			mkArtifact("1.10.0", "b", "installer", "windows", "x86_64", nil, true))
		cat = NewCatalog(testChannels(), []domain.Version{v199, v1100}, []domain.Plan{
			simplePlan("1.9.9", "release", "windows", "installer", "s1", 10000, 10000),
			simplePlan("1.10.0", "release", "windows", "installer", "s2", 10000, 10000),
		}, nil)
		ctx = baseCtx()
		ctx.CurrentVersion = "1.9.9"
		res, _ = Resolve(ctx, cat, testNow, "")
		if res.Recommended == nil || res.Recommended.Version != "1.10.0" {
			t.Fatalf("expected 1.10.0 over 1.9.9: %+v", res.Recommended)
		}
	})

	t.Run("artifact selection and upgrade method", func(t *testing.T) {
		v := mkVersion("2.0.0", domain.StatusPublished, []string{"release"},
			mkArtifact("2.0.0", "u", "updater", "windows", "x86_64", nil, true),
			mkArtifact("2.0.0", "i", "installer", "windows", "x86_64", nil, true),
			mkArtifact("2.0.0", "otherarch", "installer", "windows", "aarch64", nil, true),
			mkArtifact("2.0.0", "notready", "portable", "windows", "x86_64", nil, false))
		cat := NewCatalog(testChannels(), []domain.Version{v},
			[]domain.Plan{simplePlan("2.0.0", "release", "windows", "installer", "s", 10000, 10000)}, nil)
		res, err := Resolve(baseCtx(), cat, testNow, "")
		if err != nil {
			t.Fatal(err)
		}
		if res.Recommended == nil {
			t.Fatal("no recommendation")
		}
		if res.Recommended.UpgradeMethod != domain.InstallMethodExternal {
			t.Fatalf("upgrade method = %q", res.Recommended.UpgradeMethod)
		}
		if len(res.Recommended.Artifacts) != 2 {
			t.Fatalf("expected installer + updater artifacts, got %d", len(res.Recommended.Artifacts))
		}
		primary := res.Recommended.Artifacts[0]
		if primary.ID != "i" || res.Recommended.SizeBytes != primary.SizeBytes {
			t.Fatalf("primary artifact/size wrong: %+v size=%d", primary, res.Recommended.SizeBytes)
		}
		// Updater-only package kind uses in_app_updater.
		v2 := mkVersion("2.0.0", domain.StatusPublished, []string{"release"},
			mkArtifact("2.0.0", "u", "updater", "windows", "x86_64", nil, true))
		cat = NewCatalog(testChannels(), []domain.Version{v2},
			[]domain.Plan{simplePlan("2.0.0", "release", "windows", "installer", "s", 10000, 10000)}, nil)
		res, _ = Resolve(baseCtx(), cat, testNow, "")
		if res.Recommended == nil || res.Recommended.UpgradeMethod != domain.InstallMethodInApp {
			t.Fatalf("expected updater-only recommendation with in_app_updater: %+v", res.Recommended)
		}
	})
}

func TestRolloutForceRepairGating(t *testing.T) {
	help := "https://help.axlmc.org/repair"
	// Target version 2.0.0 with a healthy repair artifact.
	repairArt := mkArtifact("2.0.0", "rep", "installer", "windows", "x86_64", []string{domain.RoleFull, domain.RoleRepair}, true)
	target := mkVersion("2.0.0", domain.StatusPublished, []string{"release"}, repairArt)
	minVersion := mkVersion("1.5.0", domain.StatusPublished, []string{"release"},
		mkArtifact("1.5.0", "m", "installer", "windows", "x86_64", nil, true))

	plans := []domain.Plan{simplePlan("2.0.0", "release", "windows", "installer", "s2", 10000, 10000)}
	minRule := domain.MinSupported{Channel: "release", Platform: "windows", PackageKind: "installer", MinVersion: "1.5.0", Revision: 1}

	t.Run("below min with healthy repair forces", func(t *testing.T) {
		cat := NewCatalog(testChannels(), []domain.Version{target, minVersion}, plans, []domain.MinSupported{minRule})
		res, err := Resolve(baseCtx(), cat, testNow, help)
		if err != nil {
			t.Fatal(err)
		}
		if !res.ForceUpdate {
			t.Fatal("expected force_update=true")
		}
		if res.Repair != nil {
			t.Fatalf("expected nil repair block when forcing, got %+v", res.Repair)
		}
	})

	t.Run("below min with missing repair gives guidance", func(t *testing.T) {
		noRepair := mkVersion("2.0.0", domain.StatusPublished, []string{"release"},
			mkArtifact("2.0.0", "full", "installer", "windows", "x86_64", nil, true))
		cat := NewCatalog(testChannels(), []domain.Version{noRepair, minVersion}, plans, []domain.MinSupported{minRule})
		res, err := Resolve(baseCtx(), cat, testNow, help)
		if err != nil {
			t.Fatal(err)
		}
		if res.ForceUpdate {
			t.Fatal("expected force_update=false without repair artifact")
		}
		if res.Repair == nil || res.Repair.Available || res.Repair.Message == "" || res.Repair.HelpURL != help || res.Repair.ManualDownloadURL != help {
			t.Fatalf("unexpected repair block: %+v", res.Repair)
		}
	})

	t.Run("below min with unready repair gives guidance", func(t *testing.T) {
		unready := mkArtifact("2.0.0", "rep", "installer", "windows", "x86_64", []string{domain.RoleFull, domain.RoleRepair}, false)
		v := mkVersion("2.0.0", domain.StatusPublished, []string{"release"},
			unready, mkArtifact("2.0.0", "full", "installer", "windows", "x86_64", nil, true))
		cat := NewCatalog(testChannels(), []domain.Version{v, minVersion}, plans, []domain.MinSupported{minRule})
		res, _ := Resolve(baseCtx(), cat, testNow, help)
		if res.ForceUpdate || res.Repair == nil || res.Repair.Available {
			t.Fatalf("expected no force with repair guidance: force=%v repair=%+v", res.ForceUpdate, res.Repair)
		}
	})

	t.Run("at or above min does not force", func(t *testing.T) {
		ctx := baseCtx()
		ctx.CurrentVersion = "1.5.0"
		cat := NewCatalog(testChannels(), []domain.Version{target, minVersion}, plans, []domain.MinSupported{minRule})
		res, _ := Resolve(ctx, cat, testNow, help)
		if res.ForceUpdate || res.Repair != nil {
			t.Fatalf("at min should not force: force=%v repair=%+v", res.ForceUpdate, res.Repair)
		}
		ctx.CurrentVersion = "1.6.0"
		res, _ = Resolve(ctx, cat, testNow, help)
		if res.ForceUpdate || res.Repair != nil {
			t.Fatalf("above min should not force")
		}
	})

	t.Run("revoked min version suspends rule", func(t *testing.T) {
		revokedMin := mkVersion("1.5.0", domain.StatusRevoked, []string{"release"},
			mkArtifact("1.5.0", "m", "installer", "windows", "x86_64", nil, true))
		cat := NewCatalog(testChannels(), []domain.Version{target, revokedMin}, plans, []domain.MinSupported{minRule})
		res, _ := Resolve(baseCtx(), cat, testNow, help)
		if res.ForceUpdate || res.Repair != nil {
			t.Fatalf("revoked min version should suspend force: force=%v repair=%+v", res.ForceUpdate, res.Repair)
		}
	})

	t.Run("missing min version suspends rule", func(t *testing.T) {
		cat := NewCatalog(testChannels(), []domain.Version{target}, plans, []domain.MinSupported{minRule})
		res, _ := Resolve(baseCtx(), cat, testNow, help)
		if res.ForceUpdate || res.Repair != nil {
			t.Fatalf("missing min version should suspend force: force=%v repair=%+v", res.ForceUpdate, res.Repair)
		}
	})

	t.Run("below min with no recommendation does not force", func(t *testing.T) {
		cat := NewCatalog(testChannels(), []domain.Version{minVersion}, nil, []domain.MinSupported{minRule})
		res, _ := Resolve(baseCtx(), cat, testNow, help)
		if res.ForceUpdate {
			t.Fatal("must not force without a recommendation")
		}
		if res.Repair == nil || res.Repair.Available {
			t.Fatalf("expected repair guidance block: %+v", res.Repair)
		}
	})

	t.Run("contract target rule lookup", func(t *testing.T) {
		cat := NewCatalog(testChannels(), []domain.Version{target, minVersion}, plans,
			[]domain.MinSupported{{Channel: "release", Platform: "windows-x86_64", PackageKind: "*", MinVersion: "1.5.0", Revision: 1}})
		res, _ := Resolve(baseCtx(), cat, testNow, help)
		if !res.ForceUpdate {
			t.Fatal("expected target-style min-supported rule to apply")
		}
	})
}

func TestRolloutRevocationNoticeAndRecheck(t *testing.T) {
	revokedCurrent := mkVersion("1.0.0", domain.StatusRevoked, []string{"release"})
	impact := "Remote code execution risk."
	remediation := "Upgrade to 2.0.0 immediately."
	advisory := "https://security.axlmc.org/advisory/1"
	revokedCurrent.Title = "Broken release"
	revokedCurrent.RevocationImpact = &impact
	revokedCurrent.RevocationRemediation = &remediation
	revokedCurrent.RevocationAdvisoryURL = &advisory

	target := mkVersion("2.0.0", domain.StatusPublished, []string{"release"},
		mkArtifact("2.0.0", "inst", "installer", "windows", "x86_64", nil, true))
	oldPublished := mkVersion("1.5.0", domain.StatusPublished, []string{"release"},
		mkArtifact("1.5.0", "old", "installer", "windows", "x86_64", nil, true))
	cat := NewCatalog(testChannels(), []domain.Version{revokedCurrent, target, oldPublished}, []domain.Plan{
		simplePlan("2.0.0", "release", "windows", "installer", "s", 10000, 10000),
	}, nil)

	res, err := Resolve(baseCtx(), cat, testNow, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Recommended == nil || res.Recommended.Version != "2.0.0" {
		t.Fatalf("revoked version must never be recommended: %+v", res.Recommended)
	}
	if len(res.Notices) != 1 {
		t.Fatalf("expected one revocation notice, got %+v", res.Notices)
	}
	n := res.Notices[0]
	if n.Version != "1.0.0" || n.Title != "Broken release" || n.Impact != impact || n.Remediation != remediation || n.AdvisoryURL != advisory {
		t.Fatalf("unexpected notice: %+v", n)
	}

	// Recheck cases.
	goodSHA := target.Artifacts[0].SHA256
	if ok, reason := Recheck(res, baseCtx(), cat, "2.0.0", goodSHA); !ok || reason != "" {
		t.Fatalf("expected installable: ok=%v reason=%q", ok, reason)
	}
	if ok, reason := Recheck(res, baseCtx(), cat, "1.0.0", goodSHA); ok || reason != "revoked" {
		t.Fatalf("expected revoked: ok=%v reason=%q", ok, reason)
	}
	if ok, reason := Recheck(res, baseCtx(), cat, "3.0.0", goodSHA); ok || reason != "recommendation_changed" {
		t.Fatalf("expected recommendation_changed for missing target: ok=%v reason=%q", ok, reason)
	}
	if ok, reason := Recheck(res, baseCtx(), cat, "2.0.0", strings.Repeat("0", 64)); ok || reason != "artifact_unavailable" {
		t.Fatalf("expected artifact_unavailable: ok=%v reason=%q", ok, reason)
	}
	oldSHA := oldPublished.Artifacts[0].SHA256
	if ok, reason := Recheck(res, baseCtx(), cat, "1.5.0", oldSHA); ok || reason != "recommendation_changed" {
		t.Fatalf("expected recommendation_changed for non-recommended target: ok=%v reason=%q", ok, reason)
	}
	// Unready artifact is unavailable.
	unreadyTarget := mkVersion("2.0.0", domain.StatusPublished, []string{"release"},
		mkArtifact("2.0.0", "inst", "installer", "windows", "x86_64", nil, false))
	cat2 := NewCatalog(testChannels(), []domain.Version{unreadyTarget}, []domain.Plan{
		simplePlan("2.0.0", "release", "windows", "installer", "s", 10000, 10000),
	}, nil)
	res2 := Result{}
	if ok, reason := Recheck(res2, baseCtx(), cat2, "2.0.0", unreadyTarget.Artifacts[0].SHA256); ok || reason != "artifact_unavailable" {
		t.Fatalf("expected artifact_unavailable for unready artifact: ok=%v reason=%q", ok, reason)
	}
	// Fallback notice fields.
	fallback := domain.Version{Version: "1.1.0", Status: domain.StatusRevoked}
	notice, ok := domain.RevocationNoticeFor(fallback)
	if !ok || notice.Impact == "" || notice.Remediation == "" || notice.Title != "1.1.0" {
		t.Fatalf("fallback notice fields missing: %+v", notice)
	}
}

func TestRolloutRevisionDeterministicAndContentSensitive(t *testing.T) {
	v := mkVersion("2.0.0", domain.StatusPublished, []string{"release"},
		mkArtifact("2.0.0", "i", "installer", "windows", "x86_64", nil, true))
	plans := []domain.Plan{simplePlan("2.0.0", "release", "windows", "installer", "s", 10000, 10000)}
	cat := NewCatalog(testChannels(), []domain.Version{v}, plans, nil)
	ctx := baseCtx()
	r1, err := Resolve(ctx, cat, testNow, "")
	if err != nil {
		t.Fatal(err)
	}
	r2, _ := Resolve(ctx, cat, testNow.Add(time.Hour), "")
	if r1.Revision != r2.Revision {
		t.Fatalf("revision should not depend on checked_at: %s vs %s", r1.Revision, r2.Revision)
	}
	ctx.InstallID = "another-install"
	r3, _ := Resolve(ctx, cat, testNow, "")
	if r1.Revision != r3.Revision {
		t.Fatalf("revision should not depend on install id when recommendation is identical")
	}
	v2 := v
	v2.Title = "New title"
	cat2 := NewCatalog(testChannels(), []domain.Version{v2}, plans, nil)
	r4, _ := Resolve(ctx, cat2, testNow, "")
	if r4.Revision == r1.Revision {
		t.Fatalf("revision should change when title changes")
	}
	// Force flag changes revision.
	cat3 := NewCatalog(testChannels(), []domain.Version{v, mkVersion("1.5.0", domain.StatusPublished, []string{"release"})},
		plans, []domain.MinSupported{{Channel: "release", Platform: "windows", PackageKind: "installer", MinVersion: "1.5.0", Revision: 1}})
	r5, _ := Resolve(baseCtx(), cat3, testNow, "")
	if r5.ForceUpdate {
		t.Fatal("test setup should not force")
	}
	vRepair := v
	repairArt := mkArtifact("2.0.0", "ir", "installer", "windows", "x86_64", []string{domain.RoleFull, domain.RoleRepair}, true)
	vRepair.Artifacts = []domain.Artifact{repairArt}
	cat4 := NewCatalog(testChannels(), []domain.Version{vRepair, mkVersion("1.5.0", domain.StatusPublished, []string{"release"})},
		plans, []domain.MinSupported{{Channel: "release", Platform: "windows", PackageKind: "installer", MinVersion: "1.5.0", Revision: 1}})
	r6, _ := Resolve(baseCtx(), cat4, testNow, "")
	if !r6.ForceUpdate || r6.Revision == r5.Revision {
		t.Fatalf("force transition should change revision")
	}
}
