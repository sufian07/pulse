package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/config"
	"github.com/sufian07/pulse/internal/monitor"
)

func TestReadFillsInDefaults(t *testing.T) {
	got, err := config.Read(strings.NewReader(`{"targets": [{"name": "site", "url": "https://example.com"}]}`))
	if err != nil {
		t.Fatal(err)
	}

	want := check.Target{
		Name: "site", URL: "https://example.com",
		Interval: time.Minute, Timeout: 10 * time.Second, SlowAfter: 2 * time.Second,
	}
	if got.Targets[0] != want {
		t.Errorf("target = %+v, want %+v", got.Targets[0], want)
	}
	if got.Workers != 10 || got.Rules != (monitor.Rules{FailAfter: 3, SlowAfter: 3, RecoverAfter: 2}) {
		t.Errorf("workers = %d, rules = %+v", got.Workers, got.Rules)
	}
}

func TestReadUsesGivenValues(t *testing.T) {
	got, err := config.Read(strings.NewReader(`{
		"workers": 3,
		"rules": {"fail_after": 5, "slow_after": 4, "recover_after": 1},
		"targets": [{"name": "api", "url": "http://localhost:8080/health",
			"interval": "15s", "timeout": "3s", "slow_after": "500ms", "expect_status": 401}]
	}`))
	if err != nil {
		t.Fatal(err)
	}

	want := check.Target{
		Name: "api", URL: "http://localhost:8080/health", ExpectStatus: 401,
		Interval: 15 * time.Second, Timeout: 3 * time.Second, SlowAfter: 500 * time.Millisecond,
	}
	if got.Targets[0] != want || got.Workers != 3 || got.Rules != (monitor.Rules{FailAfter: 5, SlowAfter: 4, RecoverAfter: 1}) {
		t.Errorf("got %+v", got)
	}
}

func TestReadRejectsMistakes(t *testing.T) {
	one := func(fields string) string {
		return `{"targets": [{"name": "a", "url": "https://a.test"` + fields + `}]}`
	}
	tests := []struct {
		name, input, want string
	}{
		{"no targets", `{"targets": []}`, "at least one target"},
		{"no name", `{"targets": [{"url": "https://a.test"}]}`, "needs a name"},
		{"duplicate name", `{"targets": [{"name": "a", "url": "https://a.test"}, {"name": "a", "url": "https://b.test"}]}`, "used twice"},
		{"not a web address", `{"targets": [{"name": "a", "url": "ftp://a.test"}]}`, "http or https"},
		{"no host", `{"targets": [{"name": "a", "url": "https://"}]}`, "http or https"},
		{"misspelt field", one(`, "intervall": "5s"`), "intervall"},
		{"bad duration", one(`, "interval": "soon"`), "soon"},
		{"interval too short", one(`, "interval": "100ms"`), "at least 1s"},
		{"timeout longer than interval", one(`, "interval": "5s", "timeout": "6s"`), "longer than its interval"},
		{"impossible status", one(`, "expect_status": 20`), "expect_status"},
		{"negative rule", `{"rules": {"fail_after": -1}, "targets": [{"name": "a", "url": "https://a.test"}]}`, "fail_after"},
		{"bad listen address", `{"listen": "8080", "targets": [{"name": "a", "url": "https://a.test"}]}`, "listen"},
		{"not JSON", `targets:`, "invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := config.Read(strings.NewReader(tt.input))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestHooklineSettings(t *testing.T) {
	const url, secret = "https://hookline.test/in/token", "s3cret"
	tests := []struct {
		name, url, secret string
		wantURL           string
		wantErr           string
	}{
		{"both", url, secret, url, ""},
		{"neither turns alerts off", "", "", "", ""},
		{"line breaks pasted along are ignored", url + "\r\n", secret + "\n", url, ""},
		{"only the address", url, "", "", "PULSE_HOOKLINE_SECRET"},
		{"only the secret", "", secret, "", "PULSE_HOOKLINE_URL"},
		{"plain http to another machine", "http://hookline.test/in/token", secret, "", "https"},
		{"plain http to this machine", "http://localhost:3000/in/token", secret, "http://localhost:3000/in/token", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"PULSE_HOOKLINE_URL": tt.url, "PULSE_HOOKLINE_SECRET": tt.secret}

			got, err := config.HooklineFromEnv(func(key string) string { return env[key] })

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || strings.Contains(err.Error(), "token") {
					t.Errorf("error = %v, want it to mention %q and no token", err, tt.wantErr)
				}
				return
			}
			if err != nil || got.URL != tt.wantURL || (got.URL != "" && got.Secret != secret) {
				t.Errorf("got %+v, %v", got, err)
			}
		})
	}
}
