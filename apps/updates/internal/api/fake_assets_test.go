// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/assetsclient"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
)

type fakeAssets struct {
	t      *testing.T
	server *httptest.Server

	mu            sync.Mutex
	stageStatus   int
	pruneStatus   int
	notifyStatus  int
	stageRequests map[string]assetsclient.StageRequest
	stageCalls    map[string]int
	pruneKeeps    [][]string
	notifications []string
	stageHook     func(version string, req assetsclient.StageRequest)
	pruneHook     func(keep []string)
}

func newFakeAssets(t *testing.T) *fakeAssets {
	t.Helper()
	f := &fakeAssets{
		t:             t,
		stageRequests: map[string]assetsclient.StageRequest{},
		stageCalls:    map[string]int{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/dl/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, f.sigContent(path.Base(r.URL.Path)))
	})
	mux.HandleFunc("/internal/releases/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/internal/releases/")
		switch {
		case strings.HasSuffix(rest, "/stage") && r.Method == http.MethodPost:
			verEsc := strings.TrimSuffix(rest, "/stage")
			version, _ := url.PathUnescape(verEsc)
			var req assetsclient.StageRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			f.mu.Lock()
			if r.Header.Get("Authorization") != "Bearer svc-token" {
				f.mu.Unlock()
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			f.stageRequests[version] = req
			f.stageCalls[version]++
			status := f.stageStatus
			hook := f.stageHook
			f.mu.Unlock()
			if hook != nil {
				hook(version, req)
			}
			if status != 0 && status != http.StatusOK {
				http.Error(w, "stage failed", status)
				return
			}
			resp := assetsclient.StageResponse{Version: version}
			for _, a := range req.Artifacts {
				sha := a.SHA256
				if !domain.LowerHashValid(sha) {
					sum := sha256.Sum256([]byte(a.Filename))
					sha = hex.EncodeToString(sum[:])
				}
				size := a.SizeBytes
				if size <= 0 {
					size = 123
				}
				resp.Stored = append(resp.Stored, assetsclient.StoredArtifact{
					Filename:     a.Filename,
					SizeBytes:    size,
					SHA256:       sha,
					RelativePath: "dist/" + version + "/" + a.Filename,
					ContentType:  "application/octet-stream",
				})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
		case strings.HasSuffix(rest, "/restore"), strings.HasSuffix(rest, "/revoke") || r.Method == http.MethodDelete:
			f.mu.Lock()
			f.notifications = append(f.notifications, r.Method+" "+r.URL.Path)
			status := f.notifyStatus
			f.mu.Unlock()
			if status != 0 && status >= 400 {
				http.Error(w, "notify failed", status)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("/internal/prune", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			KeepVersions []string `json:"keep_versions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.pruneKeeps = append(f.pruneKeeps, append([]string(nil), body.KeepVersions...))
		status := f.pruneStatus
		hook := f.pruneHook
		f.mu.Unlock()
		if hook != nil {
			hook(body.KeepVersions)
		}
		if status != 0 && status >= 400 {
			http.Error(w, "prune failed", status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"pruned":[]}`)
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeAssets) sigContent(filename string) string {
	return "sig-for-" + filename
}

func (f *fakeAssets) setStageStatus(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stageStatus = status
}

func (f *fakeAssets) setPruneStatus(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pruneStatus = status
}

func (f *fakeAssets) setNotifyStatus(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notifyStatus = status
}

func (f *fakeAssets) setStageHook(hook func(version string, req assetsclient.StageRequest)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stageHook = hook
}

func (f *fakeAssets) getStageRequest(version string) (assetsclient.StageRequest, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	req, ok := f.stageRequests[version]
	return req, ok
}

func (f *fakeAssets) getStageCalls(version string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stageCalls[version]
}

func (f *fakeAssets) lastPruneKeep() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pruneKeeps) == 0 {
		return nil
	}
	return append([]string(nil), f.pruneKeeps[len(f.pruneKeeps)-1]...)
}

func (f *fakeAssets) getNotifications() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.notifications...)
}

func testPipelineServer(t *testing.T, fake *fakeAssets, mutate func(*Options)) *testServer {
	t.Helper()
	opts := Options{
		AdminToken:           testAdminToken,
		InternalServiceToken: "svc-token",
		AssetsInternalURL:    fake.server.URL,
	}
	if mutate != nil {
		mutate(&opts)
	}
	return newTestServerWithOptions(t, opts, opts.AdminToken)
}
