package app_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sufian07/pulse/internal/alert"
	"github.com/sufian07/pulse/internal/app"
	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/config"
	"github.com/sufian07/pulse/internal/monitor"
)

// site is a target whose health the test controls.
type site struct {
	*httptest.Server
	broken atomic.Bool
}

func newSite(t *testing.T) *site {
	s := &site{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if s.broken.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// hookline collects the alerts it is sent. While refusing, it answers 503.
type hookline struct {
	*httptest.Server
	refusing atomic.Bool
	alerts   chan alert.Event
}

func newHookline(t *testing.T) *hookline {
	h := &hookline{alerts: make(chan alert.Event, 100)}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.refusing.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var event alert.Event
		_ = json.NewDecoder(r.Body).Decode(&event)
		h.alerts <- event
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(h.Close)
	return h
}

func (h *hookline) expect(t *testing.T, state string) alert.Event {
	t.Helper()
	select {
	case event := <-h.alerts:
		if event.To != state {
			t.Fatalf("got a %q alert, want %q", event.To, state)
		}
		return event
	case <-time.After(10 * time.Second):
		t.Fatalf("no %q alert arrived", state)
		return alert.Event{}
	}
}

func (h *hookline) expectNone(t *testing.T, during time.Duration) {
	t.Helper()
	select {
	case event := <-h.alerts:
		t.Fatalf("unexpected alert: %+v", event)
	case <-time.After(during):
	}
}

func start(t *testing.T, s *site, h *hookline, stateFile string) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		err := app.Run(ctx, app.Options{
			Config: config.Config{
				Workers:   2,
				Rules:     monitor.Rules{FailAfter: 3, SlowAfter: 3, RecoverAfter: 2},
				Targets:   []check.Target{{Name: "shop", URL: s.URL, Interval: 10 * time.Millisecond, Timeout: time.Second}},
				StateFile: stateFile,
			},
			Alerts: alert.NewHookline(h.URL, "s"),
			Log:    slog.New(slog.DiscardHandler),
		})
		if err != nil {
			t.Error(err)
		}
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatal("Pulse did not stop")
		}
	}
}

func TestAnOutageIsReportedWhenItStartsAndEnds(t *testing.T) {
	s, h := newSite(t), newHookline(t)
	stop := start(t, s, h, "")
	defer stop()

	h.expectNone(t, 100*time.Millisecond) // a healthy start is not news
	s.broken.Store(true)
	h.expect(t, "down")
	s.broken.Store(false)
	h.expect(t, "up")
}

func TestARestartDuringAnOutageNeitherRepeatsNorForgetsIt(t *testing.T) {
	s, h := newSite(t), newHookline(t)
	file := filepath.Join(t.TempDir(), "pulse.json")
	s.broken.Store(true)
	stop := start(t, s, h, file)
	h.expect(t, "down")
	stop()

	stop = start(t, s, h, file)
	defer stop()
	h.expectNone(t, 200*time.Millisecond)

	s.broken.Store(false)
	if up := h.expect(t, "up"); up.From != "down" {
		t.Errorf("recovered from %q", up.From)
	}
}

func TestAnAlertThatCouldNotBeSentGoesOutAfterARestart(t *testing.T) {
	s, h := newSite(t), newHookline(t)
	file := filepath.Join(t.TempDir(), "pulse.json")
	s.broken.Store(true)
	h.refusing.Store(true)
	stop := start(t, s, h, file)
	time.Sleep(200 * time.Millisecond)
	stop()

	h.refusing.Store(false)
	stop = start(t, s, h, file)
	defer stop()

	h.expect(t, "down")
	h.expectNone(t, 200*time.Millisecond)
}
