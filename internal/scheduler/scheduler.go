// Package scheduler decides when targets are checked, and by how many workers.
package scheduler

import (
	"context"
	"sync"
	"time"

	"github.com/sufian07/pulse/internal/check"
)

type CheckFunc func(context.Context, check.Target) check.Result

// Scheduler checks targets on their own intervals, sharing a fixed pool of workers.
type Scheduler struct {
	Workers int
	Check   CheckFunc
	// OnResult is called from one goroutine at a time, so it needs no locking.
	OnResult func(check.Target, check.Result)
}

type job struct {
	target check.Target
	done   chan struct{}
}

type outcome struct {
	target check.Target
	result check.Result
}

// Run checks targets until ctx is cancelled. It then starts nothing new, lets
// running checks finish, reports their results, and returns.
func (s Scheduler) Run(ctx context.Context, targets []check.Target) {
	jobs := make(chan job)
	outcomes := make(chan outcome)

	var schedules, workers sync.WaitGroup
	for i, target := range targets {
		// Spread first checks over the interval instead of firing them all at once.
		offset := target.Interval * time.Duration(i) / time.Duration(len(targets))
		schedules.Go(func() { schedule(ctx, target, offset, jobs) })
	}

	// Running checks outlive a cancelled ctx; their own timeouts still apply.
	checkCtx := context.WithoutCancel(ctx)
	for range s.Workers {
		workers.Go(func() {
			for j := range jobs {
				outcomes <- outcome{j.target, s.Check(checkCtx, j.target)}
				close(j.done)
			}
		})
	}

	go func() {
		schedules.Wait()
		close(jobs)
		workers.Wait()
		close(outcomes)
	}()

	for o := range outcomes {
		if s.OnResult != nil {
			s.OnResult(o.target, o.result)
		}
	}
}

// schedule queues one target's checks. It waits for each to finish before queueing
// the next, so a target slower than its interval is never checked twice at once.
func schedule(ctx context.Context, target check.Target, offset time.Duration, jobs chan<- job) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(offset):
	}

	ticker := time.NewTicker(target.Interval)
	defer ticker.Stop()
	for {
		j := job{target: target, done: make(chan struct{})}
		select {
		case <-ctx.Done():
			return
		case jobs <- j:
			<-j.done
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
