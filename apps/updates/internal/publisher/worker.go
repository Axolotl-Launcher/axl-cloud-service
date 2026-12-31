// SPDX-FileCopyrightText: 2026 Axolotl Team
// SPDX-License-Identifier: AGPL-3.0-or-later

package publisher

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/assetsclient"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/domain"
	"github.com/Axolotl-Launcher/axl-cloud-service/apps/updates/internal/store"
)

// DefaultPollInterval is the default interval for scanning pending tasks.
const DefaultPollInterval = 2 * time.Second

// Config configures a Worker.
type Config struct {
	PollInterval time.Duration
	Assets       *assetsclient.Client
	Registry     *Registry
	Now          func() time.Time
	Logger       *slog.Logger
}

// Worker executes release tasks and auto-publishes versions once every
// required task succeeded.
type Worker struct {
	store        store.Store
	assets       *assetsclient.Client
	registry     *Registry
	pollInterval time.Duration
	now          func() time.Time
	logger       *slog.Logger
	wake         chan struct{}
}

// New creates a Worker. The caller must start Run in a goroutine or invoke
// ProcessTasks directly (useful for deterministic tests).
func New(st store.Store, cfg Config) *Worker {
	interval := cfg.PollInterval
	if interval <= 0 {
		interval = DefaultPollInterval
	}
	assets := cfg.Assets
	if assets == nil {
		assets = assetsclient.New("", "", nil)
	}
	reg := cfg.Registry
	if reg == nil {
		reg = DefaultRegistry()
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Worker{
		store:        st,
		assets:       assets,
		registry:     reg,
		pollInterval: interval,
		now:          now,
		logger:       logger,
		wake:         make(chan struct{}, 1),
	}
}

// Wake requests an immediate task scan.
func (w *Worker) Wake() {
	if w == nil {
		return
	}
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Run processes pending tasks on startup, on Wake and on the poll interval
// until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) {
	if w == nil {
		return
	}
	w.processSafely(ctx)
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.processSafely(ctx)
		case <-w.wake:
			w.processSafely(ctx)
		}
	}
}

func (w *Worker) processSafely(ctx context.Context) {
	if err := w.ProcessTasks(ctx); err != nil && !errors.Is(err, context.Canceled) {
		w.logger.Warn("release task processing failed", "error", err)
	}
}

func (w *Worker) pluginEnv() PluginEnv {
	return PluginEnv{
		Store:  w.store,
		Assets: w.assets,
		Now:    func() time.Time { return w.now().UTC() },
		Logger: w.logger,
	}
}

// ProcessTasks runs one deterministic pass over all pending tasks and
// publishes pending versions whose required tasks have all succeeded.
func (w *Worker) ProcessTasks(ctx context.Context) error {
	if w == nil {
		return nil
	}
	versions, err := w.store.ListVersions(ctx)
	if err != nil {
		return fmt.Errorf("list versions: %w", err)
	}
	tasks, err := w.store.ListAllReleaseTasks(ctx)
	if err != nil {
		return fmt.Errorf("list release tasks: %w", err)
	}
	byVersion := map[string][]domain.ReleaseTask{}
	for _, t := range tasks {
		byVersion[t.Version] = append(byVersion[t.Version], t)
	}
	sort.SliceStable(versions, func(i, j int) bool { return versions[i].Version < versions[j].Version })
	versionSet := map[string]bool{}
	for _, v := range versions {
		versionSet[v.Version] = true
	}
	versionsWithTasks := make([]string, 0, len(byVersion))
	for version := range byVersion {
		if versionSet[version] {
			versionsWithTasks = append(versionsWithTasks, version)
		}
	}
	sort.Strings(versionsWithTasks)

	env := w.pluginEnv()
	for _, version := range versionsWithTasks {
		if err := w.processVersion(ctx, env, version, byVersion[version]); err != nil {
			return err
		}
	}
	return nil
}

func (w *Worker) processVersion(ctx context.Context, env PluginEnv, version string, tasks []domain.ReleaseTask) error {
	current, err := w.store.GetVersion(ctx, version)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	if current.Status != domain.StatusPending {
		return nil
	}
	for i := range tasks {
		task := tasks[i]
		if task.State != domain.TaskPending {
			continue
		}
		// Reload the version before every task: revoked versions can never be
		// resurrected and must not be touched further.
		latest, err := w.store.GetVersion(ctx, version)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil
			}
			return err
		}
		if latest.Status == domain.StatusRevoked {
			w.logger.Info("skipping tasks for revoked version", "version", version)
			return nil
		}
		if latest.Status != domain.StatusPending {
			return nil
		}
		prereqOK := true
		for j := 0; j < i; j++ {
			if tasks[j].Required && tasks[j].State != domain.TaskSucceeded {
				prereqOK = false
				break
			}
		}
		if !prereqOK {
			continue
		}
		claimed, err := w.store.ClaimReleaseTask(ctx, task.ID, w.now().UTC())
		if errors.Is(err, store.ErrTaskNotPending) || errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("claim task %s: %w", task.ID, err)
		}
		plugin, ok := w.registry.Get(claimed.Plugin)
		var runLog string
		var runErr error
		if !ok {
			runErr = fmt.Errorf("unknown plugin %q", claimed.Plugin)
		} else {
			runLog, runErr = plugin.Run(ctx, env, version, claimed)
		}
		state := domain.TaskSucceeded
		lastError := ""
		if runErr != nil {
			state = domain.TaskFailed
			lastError = runErr.Error()
			if runLog == "" {
				runLog = lastError
			}
		}
		finished, err := w.store.FinishReleaseTask(ctx, claimed.ID, state, lastError, runLog, w.now().UTC())
		if err != nil {
			return fmt.Errorf("finish task %s: %w", claimed.ID, err)
		}
		tasks[i] = finished
		if state == domain.TaskFailed {
			w.logger.Warn("release task failed", "version", version, "plugin", claimed.Plugin, "task", claimed.ID, "error", lastError)
		}
	}

	latest, err := w.store.GetVersion(ctx, version)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	if latest.Status != domain.StatusPending {
		return nil
	}
	freshTasks, err := w.store.ListReleaseTasks(ctx, version)
	if err != nil {
		return err
	}
	requiredOK := true
	for _, t := range freshTasks {
		if t.Required && t.State != domain.TaskSucceeded {
			requiredOK = false
			break
		}
	}
	if !requiredOK {
		return nil
	}
	published, err := w.store.PublishPendingVersion(ctx, version, w.now().UTC())
	if err != nil {
		return fmt.Errorf("publish version %s: %w", version, err)
	}
	if published {
		w.logger.Info("published version after required tasks succeeded", "version", version)
	}
	return nil
}
