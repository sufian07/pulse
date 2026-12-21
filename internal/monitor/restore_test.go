package monitor_test

import (
	"testing"
	"time"

	"github.com/sufian07/pulse/internal/monitor"
)

func TestARestoredOutageIsNotReportedAgain(t *testing.T) {
	// Down since 11:00; the observed checks start at 12:00.
	since := time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC)
	tracker := monitor.RestoreTracker(rules, monitor.Snapshot{State: monitor.Down, Since: since})

	transitions := observe(tracker, "xxxxoo")

	if path(transitions) != "up" {
		t.Fatalf("got %q, want only the recovery", path(transitions))
	}
	// Recovered at 12:05: the length counts from before the restart.
	if got := transitions[0].Lasted; got != 65*time.Minute {
		t.Errorf("outage lasted %v, want 65m", got)
	}
}

func TestSnapshotFollowsTheState(t *testing.T) {
	tracker := monitor.NewTracker(rules)
	observe(tracker, "oxxx")

	want := monitor.Snapshot{State: monitor.Down, Since: time.Date(2026, 1, 1, 12, 1, 0, 0, time.UTC)}
	if got := tracker.Snapshot(); got != want {
		t.Errorf("snapshot = %+v, want %+v", got, want)
	}
}
