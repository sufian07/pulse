package config

import (
	"errors"
	"net/url"
	"strings"
)

// Hookline says where alerts go. The zero value means nowhere.
type Hookline struct {
	URL    string // a source's ingest URL, including its token
	Secret string
}

// HooklineFromEnv reads the alert settings. They come from the environment, not the
// configuration file, because both are secrets. Surrounding whitespace is dropped: a
// line break pasted along with a secret is invisible, but breaks every signature.
func HooklineFromEnv(getenv func(string) string) (Hookline, error) {
	h := Hookline{
		URL:    strings.TrimSpace(getenv("PULSE_HOOKLINE_URL")),
		Secret: strings.TrimSpace(getenv("PULSE_HOOKLINE_SECRET")),
	}
	switch {
	case h == Hookline{}:
		return h, nil
	case h.URL == "":
		return Hookline{}, errors.New("PULSE_HOOKLINE_SECRET is set, but PULSE_HOOKLINE_URL is not")
	case h.Secret == "":
		return Hookline{}, errors.New("PULSE_HOOKLINE_URL is set, but PULSE_HOOKLINE_SECRET is not")
	}

	parsed, err := url.Parse(h.URL)
	if err != nil || parsed.Host == "" || !(parsed.Scheme == "https" || parsed.Scheme == "http" && isLocal(parsed.Hostname())) {
		return Hookline{}, errors.New("PULSE_HOOKLINE_URL must be an https address")
	}
	return h, nil
}

func isLocal(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}
