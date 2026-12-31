// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"errors"
	"net/http"
	"sort"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
	"github.com/labstack/echo/v5"
)

type releaseTaskDTO struct {
	ID         string     `json:"id"`
	Version    string     `json:"version"`
	Plugin     string     `json:"plugin"`
	Position   int        `json:"position"`
	Required   bool       `json:"required"`
	State      string     `json:"state"`
	Attempts   int        `json:"attempts"`
	LastError  string     `json:"last_error"`
	Log        string     `json:"log"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

type platformReadiness struct {
	Artifacts      int  `json:"artifacts"`
	ReadyArtifacts int  `json:"ready_artifacts"`
	Ready          bool `json:"ready"`
}

type versionReadiness struct {
	Version           string                       `json:"version"`
	Status            string                       `json:"status"`
	Ready             bool                         `json:"ready"`
	RequiredTasks     int                          `json:"required_tasks"`
	RequiredSucceeded int                          `json:"required_succeeded"`
	Tasks             []releaseTaskDTO             `json:"tasks"`
	Platforms         map[string]platformReadiness `json:"platforms"`
}

func toReleaseTaskDTO(t domain.ReleaseTask) releaseTaskDTO {
	dto := releaseTaskDTO{
		ID:        t.ID,
		Version:   t.Version,
		Plugin:    t.Plugin,
		Position:  t.Position,
		Required:  t.Required,
		State:     t.State,
		Attempts:  t.Attempts,
		LastError: t.LastError,
		Log:       t.Log,
		CreatedAt: t.CreatedAt.UTC(),
		UpdatedAt: t.UpdatedAt.UTC(),
	}
	if t.FinishedAt != nil {
		f := t.FinishedAt.UTC()
		dto.FinishedAt = &f
	}
	return dto
}

func toReleaseTaskDTOs(tasks []domain.ReleaseTask) []releaseTaskDTO {
	out := make([]releaseTaskDTO, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, toReleaseTaskDTO(t))
	}
	return out
}

func computeReadiness(v domain.Version, tasks []domain.ReleaseTask) versionReadiness {
	out := versionReadiness{
		Version:   v.Version,
		Status:    v.Status,
		Tasks:     toReleaseTaskDTOs(tasks),
		Platforms: map[string]platformReadiness{},
	}
	for _, t := range tasks {
		if t.Required {
			out.RequiredTasks++
			if t.State == domain.TaskSucceeded {
				out.RequiredSucceeded++
			}
		}
	}
	for _, a := range v.Artifacts {
		pr := out.Platforms[a.Platform]
		pr.Artifacts++
		if a.Ready {
			pr.ReadyArtifacts++
		}
		out.Platforms[a.Platform] = pr
	}
	platforms := make([]string, 0, len(out.Platforms))
	for p := range out.Platforms {
		platforms = append(platforms, p)
	}
	sort.Strings(platforms)
	allPlatformsReady := len(platforms) > 0
	for _, p := range platforms {
		pr := out.Platforms[p]
		pr.Ready = pr.ReadyArtifacts > 0
		out.Platforms[p] = pr
		if !pr.Ready {
			allPlatformsReady = false
		}
	}
	out.Ready = out.RequiredTasks > 0 && out.RequiredSucceeded == out.RequiredTasks && allPlatformsReady
	return out
}

func (h *Handler) v1AdminListTasks(c *echo.Context) error {
	version := c.Param("version")
	if !domain.ValidVersion(version) {
		return errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
	}
	ctx := c.Request().Context()
	if _, err := h.store.GetVersion(ctx, version); errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	} else if err != nil {
		return err
	}
	tasks, err := h.store.ListReleaseTasks(ctx, version)
	if err != nil {
		return err
	}
	return writeJSON(c, http.StatusOK, struct {
		Tasks []releaseTaskDTO `json:"tasks"`
	}{Tasks: toReleaseTaskDTOs(tasks)})
}

func (h *Handler) v1AdminReadiness(c *echo.Context) error {
	version := c.Param("version")
	if !domain.ValidVersion(version) {
		return errAPI(http.StatusBadRequest, "invalid_version", "Version must be a normalized SemVer.")
	}
	ctx := c.Request().Context()
	v, err := h.store.GetVersion(ctx, version)
	if errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	}
	if err != nil {
		return err
	}
	tasks, err := h.store.ListReleaseTasks(ctx, version)
	if err != nil {
		return err
	}
	return writeJSON(c, http.StatusOK, computeReadiness(v, tasks))
}

func (h *Handler) v1AdminRetryTask(c *echo.Context) error {
	operator, apiErr := h.adminOperator(c)
	if apiErr != nil {
		return apiErr
	}
	id := c.Param("id")
	ctx := c.Request().Context()
	task, err := h.store.GetReleaseTask(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "task_not_found", "Task does not exist.")
	}
	if err != nil {
		return err
	}
	if task.State != domain.TaskFailed {
		return errAPI(http.StatusConflict, "task_not_retryable", "Only failed tasks can be retried.")
	}
	version, err := h.store.GetVersion(ctx, task.Version)
	if errors.Is(err, store.ErrNotFound) {
		return errAPI(http.StatusNotFound, "version_not_found", "Version does not exist.")
	}
	if err != nil {
		return err
	}
	if version.Status != domain.StatusPending {
		return errAPI(http.StatusConflict, "version_not_pending", "Only tasks of pending versions can be retried.")
	}
	updated, err := h.store.RetryReleaseTask(ctx, id, h.now())
	switch {
	case errors.Is(err, store.ErrNotFound):
		return errAPI(http.StatusNotFound, "task_not_found", "Task does not exist.")
	case errors.Is(err, store.ErrTaskNotRetryable):
		return errAPI(http.StatusConflict, "task_not_retryable", "Only failed tasks can be retried.")
	case err != nil:
		return err
	}
	dto := toReleaseTaskDTO(updated)
	if err := h.appendAudit(c, operator, "task_retry", version.Version, domain.LegacyEditionChannel(version), "",
		map[string]any{"state": task.State, "attempts": task.Attempts, "plugin": task.Plugin},
		map[string]any{"state": dto.State, "attempts": dto.Attempts, "plugin": dto.Plugin}); err != nil {
		return err
	}
	if h.worker != nil {
		h.worker.Wake()
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return writeJSON(c, http.StatusOK, dto)
}
