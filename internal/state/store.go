// Package state remembers what Pulse knew, so a restart neither repeats nor forgets
// an outage. It is a small JSON file: Pulse is its only writer and rewrites it only
// when something changes, so a database would add nothing.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/sufian07/pulse/internal/alert"
	"github.com/sufian07/pulse/internal/monitor"
	"github.com/sufian07/pulse/internal/status"
)

// Target is the last known state of a target. URL is kept so that a name reused for
// another address does not inherit its state.
type Target struct {
	URL string `json:"url"`
	monitor.Snapshot
}

type contents struct {
	Targets map[string]Target `json:"targets"`
	Pending []alert.Event     `json:"pending_alerts"`
	// History is saved only when Pulse stops, so a crash loses some of it. That costs
	// a few bars on the status page, and spares a write for every check.
	History map[string][]status.Point `json:"history,omitempty"`
}

// Store holds target states and the alerts still to be sent. It is safe for
// concurrent use. When a write to disk fails, the change is kept in memory and the
// error returned: a broken disk must not stop alerts.
type Store struct {
	path string

	mu      sync.Mutex
	data    contents
	changed chan struct{}
}

// Open reads the file at path, if there is one. An empty path keeps state in memory.
func Open(path string) (*Store, error) {
	store := &Store{path: path, changed: make(chan struct{})}
	store.data.Targets = map[string]Target{}
	if path == "" {
		return store, nil
	}

	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading saved state: %w", err)
	}
	if err := json.Unmarshal(raw, &store.data); err != nil {
		return nil, fmt.Errorf("saved state in %s is damaged; move the file away to start fresh: %w", path, err)
	}
	if store.data.Targets == nil {
		store.data.Targets = map[string]Target{}
	}
	return store, nil
}

func (s *Store) Target(name string) (Target, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	target, ok := s.data.Targets[name]
	return target, ok
}

// Record saves a target's new state and, if event is not nil, its alert. Both go in
// one write, so a crash cannot keep one and lose the other.
func (s *Store) Record(name string, target Target, event *alert.Event) error {
	return s.update(func(data *contents) {
		data.Targets[name] = target
		if event != nil {
			data.Pending = append(data.Pending, *event)
		}
	})
}

// Keep forgets every target not named, so that one removed from the configuration and
// added back much later starts afresh. Alerts already raised still go out.
func (s *Store) Keep(names []string) error {
	return s.update(func(data *contents) {
		maps.DeleteFunc(data.Targets, func(name string, _ Target) bool { return !slices.Contains(names, name) })
		maps.DeleteFunc(data.History, func(name string, _ []status.Point) bool { return !slices.Contains(names, name) })
	})
}

// History returns the recent results saved for a target.
func (s *Store) History(name string) []status.Point {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.History[name]
}

func (s *Store) SaveHistory(history map[string][]status.Point) error {
	return s.update(func(data *contents) { data.History = history })
}

// Next returns the oldest alert still to be sent.
func (s *Store) Next() (alert.Event, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data.Pending) == 0 {
		return alert.Event{}, false
	}
	return s.data.Pending[0], true
}

// Pending counts the alerts still to be sent.
func (s *Store) Pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.data.Pending)
}

// Done removes an alert that needs no more sending.
func (s *Store) Done(id string) error {
	return s.update(func(data *contents) {
		data.Pending = slices.DeleteFunc(data.Pending, func(event alert.Event) bool { return event.ID == id })
	})
}

// Changed returns a channel that is closed at the next change. Take it before
// looking at the store, so that no change can slip in between.
func (s *Store) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

func (s *Store) update(change func(*contents)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.data)
	close(s.changed)
	s.changed = make(chan struct{})
	return s.save()
}

// save replaces the file in one step, so a crash leaves the old one or the new one,
// never half of each.
func (s *Store) save() error {
	if s.path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return fmt.Errorf("saving state: %w", err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(s.path), filepath.Base(s.path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("saving state: %w", err)
	}
	defer os.Remove(temporary.Name()) // does nothing once renamed

	_, err = temporary.Write(raw)
	if err == nil {
		err = temporary.Sync()
	}
	if err = errors.Join(err, temporary.Close()); err == nil {
		err = os.Rename(temporary.Name(), s.path)
	}
	if err != nil {
		return fmt.Errorf("saving state: %w", err)
	}
	return nil
}
