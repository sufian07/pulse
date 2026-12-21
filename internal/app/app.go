// Package app joins the parts together: checks feed trackers, trackers feed the
// saved state, and queued alerts go out in the background.
package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/sufian07/pulse/internal/alert"
	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/config"
	"github.com/sufian07/pulse/internal/monitor"
	"github.com/sufian07/pulse/internal/scheduler"
	"github.com/sufian07/pulse/internal/state"
	"github.com/sufian07/pulse/internal/status"
	"github.com/sufian07/pulse/internal/web"
)

// How long shutdown waits for alerts still to be sent.
const drainTime = 5 * time.Second

type Options struct {
	Config   config.Config
	Alerts   alert.Sender // nil: only log
	Listener net.Listener // for the status page; nil: no page
	// ExportDir, if set, gets the status page as files when Pulse stops.
	ExportDir string
	Log       *slog.Logger
}

// Run watches the configured targets until ctx is cancelled.
func Run(ctx context.Context, options Options) error {
	cfg, log := options.Config, options.Log
	store, err := state.Open(cfg.StateFile)
	if err != nil {
		return err
	}

	board := status.NewBoard(cfg.Targets, time.Now())
	trackers := make(map[string]*monitor.Tracker, len(cfg.Targets))
	names := make([]string, 0, len(cfg.Targets))
	for _, target := range cfg.Targets {
		names = append(names, target.Name)
		trackers[target.Name] = monitor.NewTracker(cfg.Rules)
		if saved, ok := store.Target(target.Name); ok && saved.URL == target.URL {
			trackers[target.Name] = monitor.RestoreTracker(cfg.Rules, saved.Snapshot)
			board.Restore(target.Name, saved.Snapshot)
			board.RestoreHistory(target.Name, store.History(target.Name))
			log.Info("restored", "target", target.Name, "state", saved.State, "since", saved.Since)
		}
	}

	if err := store.Keep(names); err != nil {
		return err // better to learn at startup that state cannot be saved
	}

	if options.Listener != nil {
		stopPage := servePage(options.Listener, board, store, log)
		defer stopPage()
	}

	// Alerts outlive ctx briefly, so one raised by the last checks can still go out.
	dispatchCtx, stopDispatch := context.WithCancel(context.WithoutCancel(ctx))
	defer stopDispatch()
	var dispatching sync.WaitGroup
	if options.Alerts != nil {
		dispatching.Go(func() {
			alert.Dispatcher{Queue: store, Sender: options.Alerts, Log: log}.Run(dispatchCtx)
		})
	}

	log.Info("watching", "targets", len(cfg.Targets), "workers", cfg.Workers, "alerts", options.Alerts != nil)
	scheduler.Scheduler{
		Workers: cfg.Workers,
		Check:   check.New().Check,
		OnResult: func(target check.Target, result check.Result) {
			tracker := trackers[target.Name]
			transition, changed := tracker.Observe(result)
			board.Observe(target.Name, result, tracker.Snapshot())
			if !changed {
				return
			}
			logTransition(log, target, transition)

			var pending *alert.Event
			if event, worthSending := alert.NewEvent(target, transition); worthSending && options.Alerts != nil {
				pending = &event
			}
			saved := state.Target{URL: target.URL, Snapshot: tracker.Snapshot()}
			if err := store.Record(target.Name, saved, pending); err != nil {
				log.Error("could not save state", "error", err)
			}
		},
	}.Run(ctx, cfg.Targets)

	history := make(map[string][]status.Point, len(names))
	for _, target := range board.View() {
		history[target.Name] = target.History
	}
	if err := store.SaveHistory(history); err != nil {
		log.Error("could not save history", "error", err)
	}
	if options.Alerts != nil {
		drain(store)
	}
	stopDispatch()
	dispatching.Wait()
	if event, ok := store.Next(); ok {
		log.Warn("stopping with unsent alerts", "first", event.Target, "saved", cfg.StateFile != "")
	}
	log.Info("stopped")
	if options.ExportDir != "" {
		return web.Export(options.ExportDir, board, time.Now())
	}
	return nil
}

// servePage serves the status page in the background until the returned function is called.
func servePage(listener net.Listener, board *status.Board, store *state.Store, log *slog.Logger) (stop func()) {
	server := &http.Server{
		Handler:           web.Handler(web.Options{Board: board, PendingAlerts: store.Pending, Now: time.Now}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       time.Minute,
	}
	log.Info("status page", "address", listener.Addr())
	go func() {
		// The page is a convenience: if it breaks, checks and alerts carry on.
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			log.Error("status page stopped", "error", err)
		}
	}()
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}
}

// drain waits until the queue is empty, or drainTime has passed.
func drain(store *state.Store) {
	deadline := time.After(drainTime)
	for {
		changed := store.Changed()
		if _, waiting := store.Next(); !waiting {
			return
		}
		select {
		case <-changed:
		case <-deadline:
			return
		}
	}
}

func logTransition(log *slog.Logger, target check.Target, transition monitor.Transition) {
	level := slog.LevelInfo
	switch transition.To {
	case monitor.Down:
		level = slog.LevelError
	case monitor.Degraded:
		level = slog.LevelWarn
	}
	log.Log(context.Background(), level, "state changed", "target", target.Name,
		"from", transition.From, "to", transition.To,
		"reason", transition.Reason, "lasted", transition.Lasted.Round(time.Second))
}
