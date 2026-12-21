// Package monitor turns single check results into states worth telling someone about.
package monitor

import (
	"fmt"
	"slices"
	"time"

	"github.com/sufian07/pulse/internal/check"
)

type State int

const (
	Unknown State = iota
	Up
	Degraded // answering correctly, but slowly
	Down
)

var stateNames = []string{"unknown", "up", "degraded", "down"}

func (s State) String() string { return stateNames[s] }

func (s State) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

func (s *State) UnmarshalText(text []byte) error {
	index := slices.Index(stateNames, string(text))
	if index < 0 {
		return fmt.Errorf("unknown state %q", text)
	}
	*s = State(index)
	return nil
}

// Snapshot is what must survive a restart. Streaks are not part of it: after a
// restart, a change of state has to be proven again.
type Snapshot struct {
	State State     `json:"state"`
	Since time.Time `json:"since"`
}

// Rules say how many results in a row it takes to change state, which is what
// keeps one lost packet, or a flapping target, from raising an alert.
type Rules struct {
	FailAfter    int
	SlowAfter    int
	RecoverAfter int
}

// Transition is a change of state.
type Transition struct {
	From   State
	To     State
	At     time.Time
	Reason string
	Lasted time.Duration // how long From lasted
}

// Tracker follows one target. It does no I/O and reads no clock, so its behaviour
// depends only on the results it is given. It is not safe for concurrent use.
type Tracker struct {
	rules Rules
	state State
	since time.Time

	// Current streaks. A streak's start is when the new state really began.
	failed, ok, slow, fast streak
}

type streak struct {
	count int
	start time.Time
}

func (s *streak) add(at time.Time) {
	if s.count == 0 {
		s.start = at
	}
	s.count++
}

func NewTracker(rules Rules) *Tracker {
	return &Tracker{rules: rules}
}

// RestoreTracker continues from a snapshot.
func RestoreTracker(rules Rules, snapshot Snapshot) *Tracker {
	return &Tracker{rules: rules, state: snapshot.State, since: snapshot.Since}
}

func (t *Tracker) Snapshot() Snapshot { return Snapshot{State: t.state, Since: t.since} }

// Observe takes the next result and reports whether the state changed.
func (t *Tracker) Observe(result check.Result) (Transition, bool) {
	t.count(result)

	switch {
	case t.failed.count >= t.rules.FailAfter && t.state != Down:
		return t.change(Down, t.failed.start, result.At, result.Error), true

	case t.state == Unknown && result.OK:
		return t.change(Up, result.At, result.At, "first successful check"), true

	case t.state == Down && t.ok.count >= t.rules.RecoverAfter:
		if t.slow.count >= t.rules.RecoverAfter {
			return t.change(Degraded, result.At, result.At, "responding again, but slowly"), true
		}
		return t.change(Up, result.At, result.At, "responding again"), true

	case t.state == Up && t.slow.count >= t.rules.SlowAfter:
		return t.change(Degraded, t.slow.start, result.At, "responding slowly"), true

	case t.state == Degraded && t.fast.count >= t.rules.RecoverAfter:
		return t.change(Up, result.At, result.At, "responding quickly again"), true
	}
	return Transition{}, false
}

func (t *Tracker) count(result check.Result) {
	if !result.OK {
		t.failed.add(result.At)
		t.ok, t.slow, t.fast = streak{}, streak{}, streak{}
		return
	}
	t.failed = streak{}
	t.ok.add(result.At)
	if result.Slow {
		t.slow.add(result.At)
		t.fast = streak{}
	} else {
		t.fast.add(result.At)
		t.slow = streak{}
	}
}

func (t *Tracker) change(to State, began, at time.Time, reason string) Transition {
	transition := Transition{From: t.state, To: to, At: at, Reason: reason}
	if t.state != Unknown {
		transition.Lasted = began.Sub(t.since)
	}
	t.state, t.since = to, began
	return transition
}
