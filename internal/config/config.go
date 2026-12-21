// Package config reads and checks Pulse's JSON configuration.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"time"

	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/monitor"
)

const (
	defaultWorkers   = 10
	defaultInterval  = time.Minute
	defaultTimeout   = 10 * time.Second
	defaultSlowAfter = 2 * time.Second
	minInterval      = time.Second
)

type Config struct {
	Workers   int
	Rules     monitor.Rules
	Targets   []check.Target
	StateFile string // empty: state is lost at restart
	Listen    string // address of the status page; empty: no page
}

// The file format, kept apart from the types the rest of the program uses.
type file struct {
	Workers int `json:"workers"`
	Rules   struct {
		FailAfter    int `json:"fail_after"`
		SlowAfter    int `json:"slow_after"`
		RecoverAfter int `json:"recover_after"`
	} `json:"rules"`
	Targets   []target `json:"targets"`
	StateFile string   `json:"state_file"`
	Listen    string   `json:"listen"`
}

type target struct {
	Name         string   `json:"name"`
	URL          string   `json:"url"`
	Interval     duration `json:"interval"`
	Timeout      duration `json:"timeout"`
	SlowAfter    duration `json:"slow_after"`
	ExpectStatus int      `json:"expect_status"`
}

// duration reads "30s" or "1m30s".
type duration time.Duration

func (d *duration) UnmarshalText(text []byte) error {
	parsed, err := time.ParseDuration(string(text))
	*d = duration(parsed)
	return err
}

// Read reads a configuration, fills in defaults, and rejects anything that looks
// like a mistake, so a typo stops Pulse at startup instead of silencing it.
func Read(r io.Reader) (Config, error) {
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	var f file
	if err := decoder.Decode(&f); err != nil {
		return Config{}, fmt.Errorf("reading configuration: %w", err)
	}

	var problems []error
	positive := func(name string, value, fallback int) int {
		if value < 0 {
			problems = append(problems, fmt.Errorf("%s must be positive", name))
		}
		if value == 0 {
			return fallback
		}
		return value
	}
	config := Config{
		StateFile: f.StateFile,
		Listen:    f.Listen,
		Workers:   positive("workers", f.Workers, defaultWorkers),
		Rules: monitor.Rules{
			FailAfter:    positive("rules.fail_after", f.Rules.FailAfter, 3),
			SlowAfter:    positive("rules.slow_after", f.Rules.SlowAfter, 3),
			RecoverAfter: positive("rules.recover_after", f.Rules.RecoverAfter, 2),
		},
	}

	if f.Listen != "" {
		if _, _, err := net.SplitHostPort(f.Listen); err != nil {
			problems = append(problems, errors.New(`listen must look like "127.0.0.1:8080", or ":8080" for every network`))
		}
	}
	if len(f.Targets) == 0 {
		problems = append(problems, errors.New("add at least one target"))
	}
	seen := map[string]bool{}
	for i, t := range f.Targets {
		if t.Name == "" {
			problems = append(problems, fmt.Errorf("target %d needs a name", i+1))
			continue
		}
		if seen[t.Name] {
			problems = append(problems, fmt.Errorf("target name %q is used twice", t.Name))
		}
		seen[t.Name] = true

		converted, err := t.convert()
		if err != nil {
			problems = append(problems, fmt.Errorf("target %q: %w", t.Name, err))
		}
		config.Targets = append(config.Targets, converted)
	}

	if err := errors.Join(problems...); err != nil {
		return Config{}, err
	}
	return config, nil
}

func (t target) convert() (check.Target, error) {
	interval := or(time.Duration(t.Interval), defaultInterval)
	converted := check.Target{
		Name:         t.Name,
		URL:          t.URL,
		Interval:     interval,
		Timeout:      or(time.Duration(t.Timeout), min(defaultTimeout, interval)),
		SlowAfter:    or(time.Duration(t.SlowAfter), defaultSlowAfter),
		ExpectStatus: t.ExpectStatus,
	}

	parsed, err := url.Parse(t.URL)
	switch {
	case err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https"):
		return converted, errors.New("url must be a full http or https address")
	case converted.Interval < minInterval:
		return converted, fmt.Errorf("interval must be at least %v", minInterval)
	case converted.Timeout < 0 || converted.SlowAfter < 0:
		return converted, errors.New("timeout and slow_after must be positive")
	case converted.Timeout > converted.Interval:
		return converted, errors.New("timeout is longer than its interval")
	case t.ExpectStatus != 0 && (t.ExpectStatus < 100 || t.ExpectStatus > 599):
		return converted, errors.New("expect_status must be from 100 to 599")
	}
	return converted, nil
}

func or(value, fallback time.Duration) time.Duration {
	if value == 0 {
		return fallback
	}
	return value
}
