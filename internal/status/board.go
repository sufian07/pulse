// Package status keeps the current picture of every target, for the web page and metrics.
package status

import (
	"slices"
	"sync"
	"time"

	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/monitor"
)

// HistoryLength is how many recent results are kept per target.
const HistoryLength = 60

// Buckets are the upper bounds of the check duration histogram.
var Buckets = []time.Duration{
	100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond,
	time.Second, 2500 * time.Millisecond, 5 * time.Second, 10 * time.Second,
}

// Point is one past result. It leaves out the error on purpose: errors can name
// internal hosts, and what is here may end up on a public page.
type Point struct {
	At      time.Time     `json:"at"`
	OK      bool          `json:"ok"`
	Slow    bool          `json:"slow,omitempty"`
	Latency time.Duration `json:"latency_ns"`
}

// Target is everything known about one target.
type Target struct {
	Name        string
	State       monitor.State
	Since       time.Time
	LastCheck   time.Time // zero before the first check
	LastLatency time.Duration
	History     []Point // oldest first

	// Totals since Pulse started.
	Checks, Failures uint64
	TotalLatency     time.Duration
	WithinBucket     []uint64 // checks at or under each of Buckets
}

// SuccessRate is the share of recent checks that succeeded, from 0 to 1.
func (t Target) SuccessRate() float64 {
	if len(t.History) == 0 {
		return 0
	}
	good := 0
	for _, point := range t.History {
		if point.OK {
			good++
		}
	}
	return float64(good) / float64(len(t.History))
}

type entry struct {
	Target
	started  time.Time
	patience time.Duration // how long without a check is too long
}

// Board is safe for concurrent use.
type Board struct {
	mu      sync.RWMutex
	entries []*entry
	byName  map[string]*entry
}

func NewBoard(targets []check.Target, now time.Time) *Board {
	board := &Board{byName: make(map[string]*entry, len(targets))}
	for _, target := range targets {
		e := &entry{
			Target:   Target{Name: target.Name, WithinBucket: make([]uint64, len(Buckets))},
			started:  now,
			patience: 2*target.Interval + target.Timeout,
		}
		board.entries = append(board.entries, e)
		board.byName[target.Name] = e
	}
	return board
}

// Restore shows a state remembered from before a restart.
func (b *Board) Restore(name string, snapshot monitor.Snapshot) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e, ok := b.byName[name]; ok {
		e.State, e.Since = snapshot.State, snapshot.Since
	}
}

// RestoreHistory puts back recent results from before a restart. Totals stay at zero:
// Prometheus expects counters to restart, and handles it.
func (b *Board) RestoreHistory(name string, history []Point) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e, ok := b.byName[name]; ok {
		e.History = slices.Clone(history[max(0, len(history)-HistoryLength):])
	}
}

// Observe adds a result, together with the state it led to.
func (b *Board) Observe(name string, result check.Result, snapshot monitor.Snapshot) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.byName[name]
	if !ok {
		return
	}
	e.State, e.Since = snapshot.State, snapshot.Since
	e.LastCheck, e.LastLatency = result.At, result.Latency
	if len(e.History) == HistoryLength {
		e.History = slices.Delete(e.History, 0, 1)
	}
	e.History = append(e.History, Point{At: result.At, OK: result.OK, Slow: result.Slow, Latency: result.Latency})

	e.Checks++
	if !result.OK {
		e.Failures++
	}
	e.TotalLatency += result.Latency
	for i, bound := range Buckets {
		if result.Latency <= bound {
			e.WithinBucket[i]++
		}
	}
}

// View returns a copy of every target, in configured order.
func (b *Board) View() []Target {
	b.mu.RLock()
	defer b.mu.RUnlock()
	view := make([]Target, len(b.entries))
	for i, e := range b.entries {
		view[i] = e.Target
		view[i].History = slices.Clone(e.History)
		view[i].WithinBucket = slices.Clone(e.WithinBucket)
	}
	return view
}

// Overdue names the targets that have gone unchecked for too long, which means that
// Pulse itself is stuck, whatever state the targets are in.
func (b *Board) Overdue(now time.Time) []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var names []string
	for _, e := range b.entries {
		last := e.LastCheck
		if last.IsZero() {
			last = e.started
		}
		if now.Sub(last) > e.patience {
			names = append(names, e.Name)
		}
	}
	return names
}
