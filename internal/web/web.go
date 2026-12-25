// Package web serves a read-only status page, the same data as JSON, Prometheus
// metrics, and a health check of Pulse itself. None of them show target addresses or
// error texts, which can name internal hosts.
package web

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/sufian07/pulse/internal/monitor"
	"github.com/sufian07/pulse/internal/status"
)

//go:embed page.html style.css b612.woff2 icon.svg
var files embed.FS

// assets are what the page loads, by paths relative to it.
var assets = []string{"style.css", "b612.woff2", "icon.svg"}

var page = template.Must(template.ParseFS(files, "page.html"))

type Options struct {
	Board         *status.Board
	PendingAlerts func() int
	Now           func() time.Time
}

func Handler(options Options) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		// Render first, so an error cannot leave half a page behind a 200.
		var body bytes.Buffer
		if err := page.Execute(&body, newPageData(options.Board.View(), options.Now(), true)); err != nil {
			http.Error(w, "could not render the page", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = body.WriteTo(w)
	})
	for _, name := range assets {
		mux.HandleFunc("GET /"+name, func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(name, ".woff2") {
				w.Header().Set("Content-Type", "font/woff2") // not every system knows it
			}
			http.ServeFileFS(w, r, files, name)
		})
	}
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(newAPIStatus(options.Board.View(), options.Now()))
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		writeMetrics(w, options.Board.View(), options.PendingAlerts())
	})
	// Healthy means that Pulse keeps checking, not that every target is up.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		if overdue := options.Board.Overdue(options.Now()); len(overdue) > 0 {
			http.Error(w, fmt.Sprintf("%d targets are overdue for a check", len(overdue)), http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintln(w, "ok")
	})

	return withSecurityHeaders(mux)
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; font-src 'self'; img-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

type apiStatus struct {
	Updated time.Time   `json:"updated"`
	Targets []apiTarget `json:"targets"`
}

type apiTarget struct {
	Name          string        `json:"name"`
	State         monitor.State `json:"state"`
	Since         *time.Time    `json:"since"`
	LastCheck     *time.Time    `json:"last_check"`
	LastLatencyMS int64         `json:"last_latency_ms"`
	SuccessRate   float64       `json:"success_rate"`
	RecentChecks  int           `json:"recent_checks"`
}

func newAPIStatus(targets []status.Target, now time.Time) apiStatus {
	result := apiStatus{Updated: now.UTC(), Targets: make([]apiTarget, len(targets))}
	for i, target := range targets {
		result.Targets[i] = apiTarget{
			Name:          target.Name,
			State:         target.State,
			Since:         orNull(target.Since),
			LastCheck:     orNull(target.LastCheck),
			LastLatencyMS: target.LastLatency.Milliseconds(),
			SuccessRate:   target.SuccessRate(),
			RecentChecks:  len(target.History),
		}
	}
	return result
}

func orNull(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}
