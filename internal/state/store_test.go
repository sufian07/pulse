package state_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sufian07/pulse/internal/alert"
	"github.com/sufian07/pulse/internal/monitor"
	"github.com/sufian07/pulse/internal/state"
	"github.com/sufian07/pulse/internal/status"
)

var down = state.Target{
	URL:      "https://shop.test",
	Snapshot: monitor.Snapshot{State: monitor.Down, Since: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)},
}

func open(t *testing.T, path string) *state.Store {
	t.Helper()
	store, err := state.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func record(t *testing.T, store *state.Store, name string, target state.Target, event *alert.Event) {
	t.Helper()
	if err := store.Record(name, target, event); err != nil {
		t.Fatal(err)
	}
}

func TestStateAndItsAlertSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pulse.json")
	record(t, open(t, path), "shop", down, &alert.Event{ID: "a1", Target: "shop", To: "down"})

	reopened := open(t, path)

	if got, ok := reopened.Target("shop"); !ok || got != down {
		t.Errorf("target = %+v, %v", got, ok)
	}
	if got, ok := reopened.Next(); !ok || got.ID != "a1" || got.Target != "shop" {
		t.Errorf("next alert = %+v, %v", got, ok)
	}
}

func TestAlertsComeOutInOrderAndOnlyOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pulse.json")
	store := open(t, path)
	for _, id := range []string{"a1", "a2"} {
		record(t, store, "shop", down, &alert.Event{ID: id})
	}

	var got []string
	for {
		event, ok := store.Next()
		if !ok {
			break
		}
		got = append(got, event.ID)
		if err := store.Done(event.ID); err != nil {
			t.Fatal(err)
		}
	}

	if len(got) != 2 || got[0] != "a1" || got[1] != "a2" {
		t.Errorf("alerts = %v", got)
	}
	if _, ok := open(t, path).Next(); ok {
		t.Error("a sent alert came back after a restart")
	}
}

func TestAFirstStartHasNothingSaved(t *testing.T) {
	store := open(t, filepath.Join(t.TempDir(), "new.json"))

	if _, ok := store.Target("shop"); ok {
		t.Error("found a target in a new store")
	}
}

func TestWithoutAPathStateStaysInMemory(t *testing.T) {
	store := open(t, "")
	record(t, store, "shop", down, &alert.Event{ID: "a1"})

	if _, ok := store.Next(); !ok {
		t.Error("the alert is missing")
	}
}

func TestADamagedFileIsAnErrorNotAFreshStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pulse.json")
	if err := os.WriteFile(path, []byte(`{"targets": {"sh`), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := state.Open(path); err == nil {
		t.Error("a damaged file was accepted")
	}
}

func TestAFailedWriteKeepsTheOldFileAndTheNewState(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	store := open(t, filepath.Join(dir, "pulse.json"))
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	err := store.Record("shop", down, &alert.Event{ID: "a1"})

	if err == nil {
		t.Error("a failed write was not reported")
	}
	// The alert must still go out, even if the disk is broken.
	if _, ok := store.Next(); !ok {
		t.Error("the alert was dropped because the disk failed")
	}
}

func TestChangedWakesAWaiter(t *testing.T) {
	store := open(t, "")
	changed := store.Changed()

	record(t, store, "shop", down, &alert.Event{ID: "a1"})

	select {
	case <-changed:
	default:
		t.Error("nothing was signalled")
	}
}

func TestTargetsNoLongerWatchedAreForgotten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pulse.json")
	store := open(t, path)
	record(t, store, "shop", down, nil)
	record(t, store, "old", down, &alert.Event{ID: "a1", Target: "old"})

	if err := store.Keep([]string{"shop"}); err != nil {
		t.Fatal(err)
	}

	reopened := open(t, path)
	if _, ok := reopened.Target("old"); ok {
		t.Error("a removed target kept its state")
	}
	if _, ok := reopened.Target("shop"); !ok {
		t.Error("a watched target lost its state")
	}
	if _, ok := reopened.Next(); !ok {
		t.Error("an alert already raised must still go out")
	}
}

func TestHistorySurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pulse.json")
	store := open(t, path)
	point := status.Point{At: down.Since, OK: true, Slow: true, Latency: 1234 * time.Millisecond}

	if err := store.SaveHistory(map[string][]status.Point{"shop": {point}}); err != nil {
		t.Fatal(err)
	}

	if got := open(t, path).History("shop"); len(got) != 1 || got[0] != point {
		t.Errorf("history = %+v", got)
	}
}
