// Pulse watches web addresses and reports when they go down, slow down or recover.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/sufian07/pulse/internal/alert"
	"github.com/sufian07/pulse/internal/app"
	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/config"
)

func main() {
	path := flag.String("config", "pulse.json", "configuration file")
	once := flag.Bool("once", false, "check every target once, print a table, and exit 1 if any failed")
	duration := flag.Duration("for", 0, "stop after this long, such as 5m (default: keep running)")
	export := flag.String("export", "", "when stopping, write the status page to this directory")
	flag.Parse()

	// The first Ctrl+C (or a container stop) shuts down cleanly; a second one kills.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop)
	if *duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *duration)
		defer cancel()
	}

	healthy, err := run(ctx, *path, *once, *export, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pulse:", err)
		os.Exit(2)
	}
	if !healthy {
		os.Exit(1)
	}
}

func run(ctx context.Context, path string, once bool, exportDir string, out io.Writer) (healthy bool, err error) {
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

	options := app.Options{Config: cfg, ExportDir: exportDir, Log: slog.New(slog.NewTextHandler(out, nil))}
	hookline, err := config.HooklineFromEnv(os.Getenv)
	if err != nil {
		return false, err
	}
	if hookline.URL != "" {
		options.Alerts = alert.NewHookline(hookline.URL, hookline.Secret)
	}
	if cfg.Listen != "" {
		// Opened here, so an address already in use stops Pulse at startup.
		if options.Listener, err = net.Listen("tcp", cfg.Listen); err != nil {
			return false, err
		}
	}
	return true, app.Run(ctx, options)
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
