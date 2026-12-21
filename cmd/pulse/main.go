// Pulse watches web addresses and reports when they go down, slow down or recover.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/config"
	"github.com/sufian07/pulse/internal/monitor"
	"github.com/sufian07/pulse/internal/scheduler"
)

func main() {
	path := flag.String("config", "pulse.json", "configuration file")
	once := flag.Bool("once", false, "check every target once, print a table, and exit 1 if any failed")
	flag.Parse()

	// The first Ctrl+C (or a container stop) shuts down cleanly; a second one kills.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop)

	healthy, err := run(ctx, *path, *once, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pulse:", err)
		os.Exit(2)
	}
	if !healthy {
		os.Exit(1)
	}
}

func run(ctx context.Context, path string, once bool, out io.Writer) (healthy bool, err error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	cfg, err := config.Read(file)
	if err != nil {
		return false, err
	}

	if once {
		return checkOnce(ctx, cfg, out), nil
	}
	watch(ctx, cfg, slog.New(slog.NewTextHandler(out, nil)))
	return true, nil
}

// watch runs until ctx is cancelled, logging every change of state.
func watch(ctx context.Context, cfg config.Config, log *slog.Logger) {
	trackers := make(map[string]*monitor.Tracker, len(cfg.Targets))
	for _, target := range cfg.Targets {
		trackers[target.Name] = monitor.NewTracker(cfg.Rules)
	}

	log.Info("watching", "targets", len(cfg.Targets), "workers", cfg.Workers)
	scheduler.Scheduler{
		Workers: cfg.Workers,
		Check:   check.New().Check,
		OnResult: func(target check.Target, result check.Result) {
			transition, changed := trackers[target.Name].Observe(result)
			if !changed {
				return
			}
			level := slog.LevelInfo
			if transition.To == monitor.Down {
				level = slog.LevelError
			} else if transition.To == monitor.Degraded {
				level = slog.LevelWarn
			}
			log.Log(ctx, level, "state changed", "target", target.Name,
				"from", transition.From, "to", transition.To,
				"reason", transition.Reason, "lasted", transition.Lasted.Round(time.Second))
		},
	}.Run(ctx, cfg.Targets)
	log.Info("stopped")
}

func checkOnce(ctx context.Context, cfg config.Config, out io.Writer) bool {
	checker := check.New()
	results := make([]check.Result, len(cfg.Targets))
	slots := make(chan struct{}, cfg.Workers)
	var group sync.WaitGroup
	for i, target := range cfg.Targets {
		group.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			results[i] = checker.Check(ctx, target)
		})
	}
	group.Wait()

	healthy := true
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "TARGET\tRESULT\tSTATUS\tLATENCY\tDETAIL")
	for i, result := range results {
		verdict := "ok"
		if !result.OK {
			verdict, healthy = "FAILED", false
		} else if result.Slow {
			verdict = "slow"
		}
		fmt.Fprintf(table, "%s\t%s\t%d\t%v\t%s\n",
			cfg.Targets[i].Name, verdict, result.Status, result.Latency.Round(time.Millisecond), result.Error)
	}
	table.Flush()
	return healthy
}
