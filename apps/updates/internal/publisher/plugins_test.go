// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package publisher

import (
	"sort"
	"testing"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

func TestComputeKeepSet(t *testing.T) {
	now := time.Now()
	mk := func(version, status string, channels ...string) domain.Version {
		return domain.Version{Version: version, Status: status, Channels: channels, PublishedAt: &now}
	}
	channels := []domain.Channel{
		{Key: "release"}, {Key: "beta"}, {Key: "canary"},
	}
	versions := []domain.Version{
		mk("1.0.0", domain.StatusPublished, "release"),
		mk("1.1.0", domain.StatusPublished, "release"),
		mk("1.2.0", domain.StatusPublished, "release"),
		mk("1.3.0", domain.StatusPublished, "release"),
		mk("1.4.0", domain.StatusPublished, "release"),
		mk("1.9.0", domain.StatusRevoked, "release"),
		mk("1.8.0", domain.StatusDraft, "release"),
		mk("2.0.0-beta.1", domain.StatusPublished, "beta"),
		mk("2.0.0-beta.2", domain.StatusPublished, "beta"),
		mk("2.0.0-beta.3", domain.StatusPublished, "beta"),
		mk("2.0.0-beta.4", domain.StatusPublished, "beta"),
		mk("2.1.0-alpha.1", domain.StatusPublished, "canary"),
		mk("3.0.0", domain.StatusPending, "release"),
	}
	got := computeKeepSet(versions, channels)
	want := []string{"1.2.0", "1.3.0", "1.4.0", "2.0.0-beta.2", "2.0.0-beta.3", "2.0.0-beta.4", "2.1.0-alpha.1", "3.0.0"}
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("keep = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("keep = %v, want %v", got, want)
		}
	}
}
