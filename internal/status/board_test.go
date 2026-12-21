package status_test

import (
	"testing"
	"time"

	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/monitor"
	"github.com/sufian07/pulse/internal/status"
)

var (
	start = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	shop  = check.Target{Name: "shop", Interval: time.Minute, Timeout: 10 * time.Second}
	blog  = check.Target{Name: "blog", Interval: time.Hour, Timeout: 10 * time.Second}
)

func up(since time.Time) monitor.Snapshot { return monitor.Snapshot{State: monitor.Up, Since: since} }

func TestTargetsAppearInConfiguredOrderBeforeTheirFirstCheck(t *testing.T) {
	board := status.NewBoard([]check.Target{shop, blog}, start)

	got := board.View()

	if len(got) != 2 || got[0].Name != "shop" || got[1].Name != "blog" || got[0].State != monitor.Unknown {
		t.Errorf("view = %+v", got)
	}
}

func TestObserve(t *testing.T) {
	board := status.NewBoard([]check.Target{shop}, start)
	board.Observe("shop", check.Result{At: start, OK: true, Latency: 80 * time.Millisecond}, up(start))
	board.Observe("shop", check.Result{At: start.Add(time.Minute), Latency: time.Second}, up(start))

	got := board.View()[0]

	if got.State != monitor.Up || !got.Since.Equal(start) || got.LastLatency != time.Second || !got.LastCheck.Equal(start.Add(time.Minute)) {
		t.Errorf("target = %+v", got)
	}
	if got.Checks != 2 || got.Failures != 1 || got.SuccessRate() != 0.5 {
		t.Errorf("checks=%d failures=%d rate=%v", got.Checks, got.Failures, got.SuccessRate())
	}
}

func TestHistoryKeepsTheLatestResults(t *testing.T) {
	board := status.NewBoard([]check.Target{shop}, start)
	for i := range status.HistoryLength + 5 {
		at := start.Add(time.Duration(i) * time.Minute)
		board.Observe("shop", check.Result{At: at, OK: i >= 5}, up(start)) // only the oldest five failed
	}

	got := board.View()[0]

	if len(got.History) != status.HistoryLength || got.SuccessRate() != 1 {
		t.Errorf("%d results, success rate %v; want %d, all good", len(got.History), got.SuccessRate(), status.HistoryLength)
	}
	if !got.History[0].At.Before(got.History[1].At) {
		t.Error("history must run from oldest to newest")
	}
}

func TestAViewDoesNotChangeLater(t *testing.T) {
	board := status.NewBoard([]check.Target{shop}, start)
	board.Observe("shop", check.Result{At: start, OK: true}, up(start))
	view := board.View()

	for range status.HistoryLength * 2 {
		board.Observe("shop", check.Result{At: start, OK: false}, up(start))
	}

	if !view[0].History[0].OK || len(view[0].History) != 1 {
		t.Error("a view changed after it was taken")
	}
}

func TestOverdue(t *testing.T) {
	board := status.NewBoard([]check.Target{shop, blog}, start)
	board.Observe("shop", check.Result{At: start, OK: true}, up(start))

	if got := board.Overdue(start.Add(2 * time.Minute)); len(got) != 0 {
		t.Errorf("overdue after 2 minutes: %v", got)
	}
	// Two missed intervals plus a timeout; blog's first check is not due for an hour.
	if got := board.Overdue(start.Add(3 * time.Minute)); len(got) != 1 || got[0] != "shop" {
		t.Errorf("overdue after 3 minutes: %v, want shop", got)
	}
}

func TestRestoredHistoryContinues(t *testing.T) {
	before := status.NewBoard([]check.Target{shop}, start)
	before.Observe("shop", check.Result{At: start, OK: false, Latency: time.Second}, up(start))
	after := status.NewBoard([]check.Target{shop}, start.Add(time.Hour))

	after.RestoreHistory("shop", before.View()[0].History)
	after.Observe("shop", check.Result{At: start.Add(time.Hour), OK: true}, up(start))

	got := after.View()[0]
	if len(got.History) != 2 || got.History[0].OK || !got.History[1].OK {
		t.Errorf("history = %+v", got.History)
	}
	// Totals are counters for Prometheus, which expects them to restart from zero.
	if got.Checks != 1 {
		t.Errorf("checks = %d, want 1", got.Checks)
	}
	if overdue := after.Overdue(start.Add(time.Hour + time.Minute)); len(overdue) != 0 {
		t.Errorf("overdue = %v right after a restart", overdue)
	}
}

func TestRestoredHistoryIsLimited(t *testing.T) {
	board := status.NewBoard([]check.Target{shop}, start)

	board.RestoreHistory("shop", make([]status.Point, status.HistoryLength*2))

	if got := len(board.View()[0].History); got != status.HistoryLength {
		t.Errorf("restored %d results, want %d", got, status.HistoryLength)
	}
}
