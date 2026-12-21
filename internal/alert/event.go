// Package alert tells Hookline (https://github.com/sufian07/hookline) about changes.
package alert

import (
	"crypto/rand"
	"time"

	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/monitor"
)

// Event is one alert, and the JSON body Hookline receives.
type Event struct {
	// ID is also the idempotency key: a resent alert is recognised as the same one.
	ID     string    `json:"id"`
	Target string    `json:"target"`
	URL    string    `json:"url"`
	From   string    `json:"from"`
	To     string    `json:"to"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	// LastedSeconds is how long the previous state lasted; for a recovery, the outage.
	LastedSeconds int64 `json:"lasted_seconds"`
}

// Type is what Hookline subscriptions filter on, such as "target.down".
func (e Event) Type() string { return "target." + e.To }

// NewEvent describes a transition, and says whether anyone needs to hear of it. A
// target found healthy at startup is not news.
func NewEvent(target check.Target, transition monitor.Transition) (event Event, worthSending bool) {
	return Event{
		ID:            rand.Text(),
		Target:        target.Name,
		URL:           target.URL,
		From:          transition.From.String(),
		To:            transition.To.String(),
		Reason:        transition.Reason,
		At:            transition.At.UTC(),
		LastedSeconds: int64(transition.Lasted / time.Second),
	}, transition.From != monitor.Unknown || transition.To != monitor.Up
}
