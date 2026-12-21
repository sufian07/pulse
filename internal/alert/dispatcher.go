package alert

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

const (
	firstWait   = time.Second
	longestWait = 5 * time.Minute
)

// Queue holds alerts to send, oldest first.
type Queue interface {
	Next() (Event, bool)
	Done(id string) error
	Changed() <-chan struct{}
}

type Sender interface {
	Send(context.Context, Event) error
}

// Dispatcher sends queued alerts one at a time. An alert that fails holds up the ones
// behind it, on purpose: "up" arriving before its "down" would be worse than late.
type Dispatcher struct {
	Queue  Queue
	Sender Sender
	Log    *slog.Logger // optional
}

// Run sends alerts until ctx is cancelled. Unsent alerts stay in the queue.
func (d Dispatcher) Run(ctx context.Context) {
	log := d.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}

	wait := firstWait
	for ctx.Err() == nil {
		changed := d.Queue.Changed()
		event, ok := d.Queue.Next()
		if !ok {
			select {
			case <-ctx.Done():
			case <-changed:
			}
			continue
		}

		err := d.Sender.Send(ctx, event)
		if err != nil && !errors.Is(err, ErrRefused) {
			if ctx.Err() != nil {
				return
			}
			log.Warn("alert not sent, will retry", "target", event.Target, "to", event.To, "in", wait, "error", err)
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
			wait = min(wait*2, longestWait)
			continue
		}

		if err != nil {
			log.Error("alert dropped", "target", event.Target, "to", event.To, "error", err)
		} else {
			log.Info("alert sent", "target", event.Target, "to", event.To)
		}
		if err := d.Queue.Done(event.ID); err != nil {
			log.Error("could not save state", "error", err)
		}
		wait = firstWait
	}
}
