package app

import (
	"context"
	"log/slog"

	"github.com/hillfolk/dockreaper/app/config"
	"github.com/hillfolk/dockreaper/app/docker"
	"github.com/hillfolk/dockreaper/app/notify"
	"github.com/hillfolk/dockreaper/app/policy"
	"github.com/hillfolk/dockreaper/app/reaper"
	"github.com/hillfolk/dockreaper/app/store"
)

// App holds wired application dependencies shared across CLI commands.
type App struct {
	Config   *config.Config
	Docker   docker.Client
	Store    *store.Store
	Tracker  *store.TrackerRepository
	History  *store.HistoryRepository
	Policy   *policy.Evaluator
	Notifier notify.Notifier
	Reaper   *reaper.Service
}

// New initializes the SQLite store, Docker REST client, exclusion evaluator,
// webhook notifier, and Reaper service. Callers should defer app.Close().
func New(ctx context.Context, cfg *config.Config, logger *slog.Logger) (*App, error) {
	s, err := store.Connect(cfg.DBDSN)
	if err != nil {
		return nil, err
	}
	if err := s.EnsureSchema(ctx); err != nil {
		_ = s.Close()
		return nil, err
	}

	dc, err := docker.NewHTTPClient(cfg.DockerHost)
	if err != nil {
		_ = s.Close()
		return nil, err
	}

	pol, err := policy.NewEvaluator(cfg.Exclude)
	if err != nil {
		_ = s.Close()
		return nil, err
	}

	tracker := store.NewTrackerRepository(s)
	history := store.NewHistoryRepository(s)
	notifier := notify.NewWebhookNotifier(cfg.Notifications.Webhook)
	svc := reaper.NewService(cfg, dc, tracker, history, pol, notifier, logger)

	return &App{
		Config:   cfg,
		Docker:   dc,
		Store:    s,
		Tracker:  tracker,
		History:  history,
		Policy:   pol,
		Notifier: notifier,
		Reaper:   svc,
	}, nil
}

// Close releases the SQLite database connection pool.
func (a *App) Close() error {
	if a == nil || a.Store == nil {
		return nil
	}
	return a.Store.Close()
}
