package scheduler_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/scheduler"
)

// These tests run in synctest bubbles: time is fake, so an hour passes instantly
// and every run is identical.

type recorder struct {
	mu       sync.Mutex
	running  map[string]int
	total    int
	maxTotal int
	overlap  bool
	starts   map[string][]time.Time
}

func newRecorder() *recorder {
	return &recorder{running: map[string]int{}, starts: map[string][]time.Time{}}
}

func (r *recorder) check(took time.Duration) scheduler.CheckFunc {
	return func(_ context.Context, target check.Target) check.Result {
		r.mu.Lock()
		r.total++
		r.running[target.Name]++
		r.maxTotal = max(r.maxTotal, r.total)
		r.overlap = r.overlap || r.running[target.Name] > 1
		r.starts[target.Name] = append(r.starts[target.Name], time.Now())
		r.mu.Unlock()

		time.Sleep(took)

		r.mu.Lock()
		r.total--
		r.running[target.Name]--
		r.mu.Unlock()
		return check.Result{At: time.Now(), OK: true}
	}
}

func targets(n int, interval time.Duration) []check.Target {
	list := make([]check.Target, n)
	for i := range list {
		list[i] = check.Target{Name: fmt.Sprintf("t%d", i), Interval: interval}
	}
	return list
}

func runFor(d time.Duration, s scheduler.Scheduler, list []check.Target) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	s.Run(ctx, list)
}

func TestChecksEachTargetAtItsInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := newRecorder()
		list := []check.Target{{Name: "often", Interval: 10 * time.Second}, {Name: "rarely", Interval: time.Minute}}

		runFor(10*time.Minute-time.Millisecond, scheduler.Scheduler{Workers: 2, Check: rec.check(time.Second)}, list)

		if often, rarely := len(rec.starts["often"]), len(rec.starts["rarely"]); often != 60 || rarely != 10 {
			t.Errorf("often ran %d times (want 60), rarely %d (want 10)", often, rarely)
		}
	})
}

func TestNeverRunsMoreChecksThanWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := newRecorder()

		runFor(5*time.Minute, scheduler.Scheduler{Workers: 4, Check: rec.check(10 * time.Second)}, targets(40, time.Minute))

		if rec.maxTotal != 4 {
			t.Errorf("ran %d checks at once, want exactly the 4 workers", rec.maxTotal)
		}
	})
}

func TestNeverOverlapsChecksOfOneTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := newRecorder()

		runFor(10*time.Minute, scheduler.Scheduler{Workers: 5, Check: rec.check(25 * time.Second)}, targets(1, 10*time.Second))

		if rec.overlap {
			t.Error("a slow target was checked twice at once")
		}
	})
}

func TestSpreadsTheFirstChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := newRecorder()

		runFor(time.Minute-time.Millisecond, scheduler.Scheduler{Workers: 60, Check: rec.check(0)}, targets(60, time.Minute))

		perSecond := map[int64]int{}
		for _, starts := range rec.starts {
			perSecond[starts[0].Unix()]++
		}
		if len(rec.starts) != 60 || len(perSecond) != 60 {
			t.Errorf("%d targets started in %d different seconds, want 60 in 60", len(rec.starts), len(perSecond))
		}
	})
}

func TestKeepsUpWith500ChecksAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		results := 0
		s := scheduler.Scheduler{
			Workers:  10,
			Check:    newRecorder().check(time.Second),
			OnResult: func(check.Target, check.Result) { results++ },
		}

		runFor(10*time.Minute-time.Millisecond, s, targets(500, time.Minute))

		if results != 5000 {
			t.Errorf("finished %d checks in 10 minutes, want 5000", results)
		}
	})
}

func TestStoppingLetsRunningChecksFinish(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		var cancelled bool
		results := 0
		s := scheduler.Scheduler{
			Workers: 1,
			Check: func(ctx context.Context, _ check.Target) check.Result {
				time.Sleep(5 * time.Second)
				cancelled = ctx.Err() != nil
				return check.Result{OK: true}
			},
			OnResult: func(check.Target, check.Result) { results++ },
		}
		started := time.Now()
		time.AfterFunc(2*time.Second, cancel)

		s.Run(ctx, targets(1, time.Minute))

		if elapsed := time.Since(started); elapsed != 5*time.Second || results != 1 || cancelled {
			t.Errorf("stopped after %v with %d results, check cancelled=%v; want 5s, 1, false", elapsed, results, cancelled)
		}
	})
}
