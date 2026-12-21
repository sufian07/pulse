package monitor_test

import (
	"strings"
	"testing"
	"time"

	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/monitor"
)

var rules = monitor.Rules{FailAfter: 3, SlowAfter: 3, RecoverAfter: 2}

// observe feeds one letter per check, a minute apart: o = ok, s = slow, x = failed.
func observe(tracker *monitor.Tracker, checks string) []monitor.Transition {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	var transitions []monitor.Transition
	for _, c := range checks {
		result := check.Result{At: at, OK: c != 'x', Slow: c == 's'}
		if c == 'x' {
			result.Error = "got status 503"
		}
		if transition, changed := tracker.Observe(result); changed {
			transitions = append(transitions, transition)
		}
		at = at.Add(time.Minute)
	}
	return transitions
}

func path(transitions []monitor.Transition) string {
	var states []string
	for _, t := range transitions {
		states = append(states, t.To.String())
	}
	return strings.Join(states, " > ")
}

func TestTracker(t *testing.T) {
	tests := []struct {
		name   string
		checks string
		want   string
	}{
		{"the first good check is enough to be up", "o", "up"},
		{"a new target is not down until it has failed enough", "xx", ""},
		{"a new target that keeps failing is down", "xxx", "down"},
		{"a single failure is not an outage", "oxo", "up"},
		{"failures that are not in a row are not an outage", "oxxoxxoxx", "up"},
		{"enough failures in a row are an outage", "oxxx", "up > down"},
		{"an ongoing outage is reported once", "oxxxxxxx", "up > down"},
		{"one good check does not end an outage", "oxxxo", "up > down"},
		{"enough good checks end an outage", "oxxxoo", "up > down > up"},
		{"a flapping target stays down", "oxxxoxoxox", "up > down"},
		{"a few slow checks are ignored", "osso", "up"},
		{"enough slow checks in a row are degraded", "osss", "up > degraded"},
		{"a degraded target recovers", "osssoo", "up > degraded > up"},
		{"one fast check does not end degraded", "osssoss", "up > degraded"},
		{"a degraded target can go down", "osssxxx", "up > degraded > down"},
		{"an outage that ends slowly is degraded, not up", "oxxxss", "up > down > degraded"},
		{"a failure breaks a slow streak", "ossxss", "up"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := path(observe(monitor.NewTracker(rules), tt.checks)); got != tt.want {
				t.Errorf("%s: got %q, want %q", tt.checks, got, tt.want)
			}
		})
	}
}

func TestTransitionExplainsTheChange(t *testing.T) {
	transitions := observe(monitor.NewTracker(rules), "oxxxxxoo")
	down, up := transitions[1], transitions[2]

	if down.From != monitor.Up || down.Reason != "got status 503" {
		t.Errorf("down: %+v", down)
	}
	// Failing since 12:01, recovered at 12:07: the outage started with the first failure.
	if up.From != monitor.Down || up.Lasted != 6*time.Minute {
		t.Errorf("up: from %v after %v, want from down after 6m", up.From, up.Lasted)
	}
}
