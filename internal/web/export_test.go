package web_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/monitor"
	"github.com/sufian07/pulse/internal/status"
	"github.com/sufian07/pulse/internal/web"
)

func TestExport(t *testing.T) {
	board := status.NewBoard([]check.Target{{Name: "shop", URL: "http://10.0.0.7/internal", Interval: time.Minute}}, now)
	board.Observe("shop",
		check.Result{At: now.Add(-time.Minute), Error: "dial tcp 10.0.0.7: refused"},
		monitor.Snapshot{State: monitor.Down, Since: now.Add(-90 * time.Minute)})
	dir := filepath.Join(t.TempDir(), "site")

	if err := web.Export(dir, board, now); err != nil {
		t.Fatal(err)
	}

	read := func(name string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	page := read("index.html")
	wantAll(t, page, "1 of 1 targets is down", "Updated 2026-01-01 14:00:00 UTC", "Last checked at 13:59 UTC on 1 January", `href="status.json"`)
	// The files may be served from a subfolder, and nobody updates "a minute ago" in them.
	for _, wrong := range []string{`href="/`, "ago", `http-equiv="refresh"`, "every 30 seconds", "metrics", "10.0.0.7"} {
		if strings.Contains(page, wrong) {
			t.Errorf("the page contains %q", wrong)
		}
	}
	for _, name := range []string{"style.css", "b612.woff2", "icon.svg"} {
		if !strings.Contains(page+read("style.css"), name) || read(name) == "" {
			t.Errorf("%s is not used, or is empty", name)
		}
	}
	var data struct {
		Updated time.Time `json:"updated"`
		Targets []struct {
			State string `json:"state"`
		} `json:"targets"`
	}
	if err := json.Unmarshal([]byte(read("status.json")), &data); err != nil || !data.Updated.Equal(now) || data.Targets[0].State != "down" {
		t.Errorf("status.json = %+v (%v)", data, err)
	}
}
