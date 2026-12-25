package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sufian07/pulse/internal/status"
)

// Export writes the status page and all it needs to a directory, ready for any static web host.
func Export(dir string, board *status.Board, now time.Time) error {
	targets := board.View()
	var html bytes.Buffer
	if err := page.Execute(&html, newPageData(targets, now, false)); err != nil {
		return fmt.Errorf("exporting the status page: %w", err)
	}
	data, err := json.MarshalIndent(newAPIStatus(targets, now), "", "  ")
	if err != nil {
		return fmt.Errorf("exporting the status page: %w", err)
	}
	site := map[string][]byte{"index.html": html.Bytes(), "status.json": data}
	for _, name := range assets {
		if site[name], err = files.ReadFile(name); err != nil {
			return fmt.Errorf("exporting the status page: %w", err)
		}
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("exporting the status page: %w", err)
	}
	for name, content := range site {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil {
			return fmt.Errorf("exporting the status page: %w", err)
		}
	}
	return nil
}
