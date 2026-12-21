package app_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sufian07/pulse/internal/app"
	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/config"
	"github.com/sufian07/pulse/internal/monitor"
)

func TestTheStatusPageFollowsTheChecksAndStopsWithPulse(t *testing.T) {
	s := newSite(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- app.Run(ctx, app.Options{
			Config: config.Config{
				Workers: 1,
				Rules:   monitor.Rules{FailAfter: 3, SlowAfter: 3, RecoverAfter: 2},
				Targets: []check.Target{{Name: "shop", URL: s.URL, Interval: 10 * time.Millisecond, Timeout: time.Second}},
			},
			Listener: listener,
			Log:      slog.New(slog.DiscardHandler),
		})
	}()
	metrics := "http://" + listener.Addr().String() + "/metrics"

	waitFor(t, metrics, `pulse_target_up{target="shop"} 1`)
	s.broken.Store(true)
	waitFor(t, metrics, `pulse_target_up{target="shop"} 0`)

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Pulse did not stop")
	}
	if _, err := http.Get(metrics); err == nil {
		t.Error("the page still answers after Pulse stopped")
	}
}

func waitFor(t *testing.T, url, text string) {
	t.Helper()
	var body []byte
	for range 100 {
		if response, err := http.Get(url); err == nil {
			body, _ = io.ReadAll(response.Body)
			response.Body.Close()
			if strings.Contains(string(body), text) {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%q never appeared in:\n%s", text, body)
}
