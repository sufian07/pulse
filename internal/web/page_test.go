package web

import (
	"testing"
	"time"

	"github.com/sufian07/pulse/internal/monitor"
	"github.com/sufian07/pulse/internal/status"
)

var noon = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func ok(latency time.Duration) status.Point {
	return status.Point{At: noon, OK: true, Latency: latency}
}

func TestADialPutsTheNewestCheckAtTheTop(t *testing.T) {
	history := []status.Point{ok(20 * time.Millisecond), {At: noon, OK: true, Slow: true, Latency: 3 * time.Second}, {At: noon, Latency: time.Second}}

	got := marks(history)

	if len(got) != status.HistoryLength {
		t.Fatalf("%d marks", len(got))
	}
	for i, want := range []pageMark{{Kind: "bad", Angle: 0}, {Kind: "slow", Angle: -6}, {Kind: "good", Angle: -12}, {Kind: "none", Angle: -18}} {
		if got[i].Kind != want.Kind || got[i].Angle != want.Angle {
			t.Errorf("mark %d = %+v, want %+v", i, got[i], want)
		}
	}
	if want := "1 Jan 12:00:00: failed, 1000 ms"; got[0].Title != want {
		t.Errorf("title = %q, want %q", got[0].Title, want)
	}
	if last := got[len(got)-1]; last.Angle != -354 {
		t.Errorf("the last mark is at %d degrees", last.Angle)
	}
}

func TestASlowerAnswerGetsALongerMark(t *testing.T) {
	for latency, want := range map[time.Duration]int{
		0: shortest, time.Millisecond: shortest, 10 * time.Millisecond: shortest,
		100 * time.Millisecond: 15, time.Second: 25,
		10 * time.Second: longest, time.Minute: longest,
	} {
		if got := markLength(latency); got != want {
			t.Errorf("%s = %d, want %d", latency, got, want)
		}
	}
}

func TestTheDialAfterARestart(t *testing.T) {
	// History is restored before the first new check, when LastCheck is still empty.
	target := status.Target{State: monitor.Up, Since: noon, History: []status.Point{ok(55 * time.Millisecond)}}

	got := newPageTarget(target, noon.Add(2*time.Hour), true)

	if got.Reading != "55" || got.Unit != "ms" || got.LastCheck != "2h 0m ago" {
		t.Errorf("%+v", got)
	}
}

func TestATargetWithoutChecks(t *testing.T) {
	got := newPageTarget(status.Target{Name: "shop"}, noon, true)

	if got.Reading != "–" || got.Label != "waiting" || got.SuccessRate != "" || got.Marks[0].Kind != "none" {
		t.Errorf("%+v", got)
	}
}

func TestOnlyAPerfectRecordIsAHundredPercent(t *testing.T) {
	history := make([]status.Point, 0, 300)
	for range 299 {
		history = append(history, ok(time.Millisecond))
	}
	history = append(history, status.Point{At: noon})

	if got, want := successRate(status.Target{History: history}), "99% of the last 300 checks succeeded"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if got, want := successRate(status.Target{History: history[:60]}), "100% of the last 60 checks succeeded"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}
