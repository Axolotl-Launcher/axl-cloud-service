// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

func TestAssetsNotificationsBestEffort(t *testing.T) {
	fake := newFakeAssets(t)
	ts := testPipelineServer(t, fake, nil)
	seedVersion(t, ts.store, "1.0.0", domain.StatusPublished, []string{"release"},
		testArtifact("1.0.0", "n100", "installer", "windows", "x86_64", nil, true))
	seedVersion(t, ts.store, "2.0.0", domain.StatusPublished, []string{"release"},
		testArtifact("2.0.0", "n200", "installer", "windows", "x86_64", nil, true))

	// v1 revoke -> assets revoke notification.
	v1, _ := ts.store.GetVersion(t.Context(), "1.0.0")
	headers := map[string]string{"Authorization": "Bearer " + testAdminToken, "If-Match": `"` + itoa(v1.Revision) + `"`}
	rec := ts.do(http.MethodPost, "/v1/admin/versions/1.0.0/revoke", headers, map[string]any{"reason": "bad"})
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke status=%d body=%s", rec.Code, rec.Body.String())
	}
	// legacy restore -> assets restore notification.
	rec = ts.do(http.MethodPost, "/api/admin/versions/1.0.0/restore", authHeaders(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", rec.Code, rec.Body.String())
	}
	// legacy delete -> assets delete notification.
	rec = ts.do(http.MethodDelete, "/api/admin/versions/1.0.0", authHeaders(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", rec.Code, rec.Body.String())
	}
	notes := fake.getNotifications()
	want := []string{
		"POST /internal/releases/1.0.0/revoke",
		"POST /internal/releases/1.0.0/restore",
		"DELETE /internal/releases/1.0.0",
	}
	if strings.Join(notes, ",") != strings.Join(want, ",") {
		t.Fatalf("notifications = %v, want %v", notes, want)
	}

	// Assets failure is logged but must not fail the local admin action.
	fake.setNotifyStatus(http.StatusInternalServerError)
	rec = ts.do(http.MethodPost, "/api/admin/versions/2.0.0/revoke", authHeaders(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke with failing assets status=%d body=%s", rec.Code, rec.Body.String())
	}
	v2, _ := ts.store.GetVersion(t.Context(), "2.0.0")
	if v2.Status != domain.StatusRevoked {
		t.Fatalf("local revoke did not persist: %+v", v2)
	}
}
