package app_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sufian07/pulse/internal/app"
	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/config"
	"github.com/sufian07/pulse/internal/monitor"
)

// This is how Pulse runs as a scheduled job: short runs that share a state file.
func TestShortRunsAddUp(t *testing.T) {
	s := newSite(t)
	dir := t.TempDir()
	recentChecks := func() int {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond) // several checks each, even on a slow machine
		defer cancel()
		err := app.Run(ctx, app.Options{
			Config: config.Config{
				Workers:   1,
				Rules:     monitor.Rules{FailAfter: 3, SlowAfter: 3, RecoverAfter: 2},
				Targets:   []check.Target{{Name: "shop", URL: s.URL, Interval: 40 * time.Millisecond, Timeout: time.Second}},
				StateFile: filepath.Join(dir, "pulse.json"),
			},
			ExportDir: filepath.Join(dir, "site"),
			Log:       slog.New(slog.DiscardHandler),
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "site", "status.json"))
		if err != nil {
			t.Fatal(err)
		}
		var data struct {
			Targets []struct {
				RecentChecks int `json:"recent_checks"`
			} `json:"targets"`
		}
		if err := json.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		return data.Targets[0].RecentChecks
	}

	first := recentChecks()
	second := recentChecks()

	if first == 0 || second <= first {
		t.Errorf("the page showed %d checks after one run and %d after two", first, second)
	}
}
