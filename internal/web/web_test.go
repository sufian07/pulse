package web_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/monitor"
	"github.com/sufian07/pulse/internal/status"
	"github.com/sufian07/pulse/internal/web"
)

var now = time.Date(2026, 1, 1, 14, 0, 0, 0, time.UTC)

// handler serves a shop that has been down for 90 minutes and a healthy blog.
func handler(t *testing.T, names ...string) http.Handler {
	t.Helper()
	shop, blog := "shop", "blog"
	if len(names) > 0 {
		shop = names[0]
	}
	board := status.NewBoard([]check.Target{
		{Name: shop, URL: "http://10.0.0.7:8080/internal", Interval: time.Minute, Timeout: time.Second},
		{Name: blog, URL: "https://blog.test", Interval: time.Minute, Timeout: time.Second},
	}, now.Add(-2*time.Hour))
	board.Observe(shop,
		check.Result{At: now.Add(-10 * time.Second), Error: "dial tcp 10.0.0.7:8080: connection refused", Latency: 20 * time.Millisecond},
		monitor.Snapshot{State: monitor.Down, Since: now.Add(-90 * time.Minute)})
	board.Observe(blog,
		check.Result{At: now.Add(-5 * time.Second), OK: true, Status: 200, Latency: 300 * time.Millisecond},
		monitor.Snapshot{State: monitor.Up, Since: now.Add(-2 * time.Hour)})
	return web.Handler(web.Options{
		Board:         board,
		PendingAlerts: func() int { return 3 },
		Now:           func() time.Time { return now },
	})
}

func get(t *testing.T, h http.Handler, path string) (*http.Response, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	response := recorder.Result()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response, string(body)
}

func wantAll(t *testing.T, body string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(body, part) {
			t.Errorf("missing %q in:\n%s", part, body)
		}
	}
}

func TestStatusPage(t *testing.T) {
	response, body := get(t, handler(t), "/")

	if response.StatusCode != 200 || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/html") {
		t.Errorf("%d %s", response.StatusCode, response.Header.Get("Content-Type"))
	}
	wantAll(t, body, "1 of 2 targets is down", "shop", "1h 30m", "blog", "300 ms", ">300</text>", ">failed</text>")
	if policy := response.Header.Get("Content-Security-Policy"); !strings.Contains(policy, "default-src 'none'") {
		t.Errorf("Content-Security-Policy = %q", policy)
	}
}

func TestThePageCanLoadAllItUses(t *testing.T) {
	for path, kind := range map[string]string{"/style.css": "text/css", "/b612.woff2": "font/woff2", "/icon.svg": "image/svg+xml"} {
		response, body := get(t, handler(t), path)
		if response.StatusCode != 200 || !strings.HasPrefix(response.Header.Get("Content-Type"), kind) || body == "" {
			t.Errorf("%s = %d %s", path, response.StatusCode, response.Header.Get("Content-Type"))
		}
	}
	if _, body := get(t, handler(t), "/"); strings.Contains(body, "style=") || strings.Contains(body, "<script") {
		t.Error("the page contains something its own security headers block")
	}
}

func TestNothingRevealsAddressesOrErrors(t *testing.T) {
	h := handler(t)
	for _, path := range []string{"/", "/api/status", "/metrics", "/healthz"} {
		if _, body := get(t, h, path); strings.Contains(body, "10.0.0.7") || strings.Contains(body, "refused") {
			t.Errorf("%s reveals an internal address or error:\n%s", path, body)
		}
	}
}

func TestNamesAreEscaped(t *testing.T) {
	h := handler(t, "<script>alert(\"1\")</script>\n")

	if _, body := get(t, h, "/"); strings.Contains(body, "<script>alert") {
		t.Error("the page contains an unescaped name")
	}
	_, metrics := get(t, h, "/metrics")
	wantAll(t, metrics, `target="<script>alert(\"1\")</script>\n"`)
}

func TestStatusAPI(t *testing.T) {
	response, body := get(t, handler(t), "/api/status")

	var got struct {
		Targets []struct {
			Name          string    `json:"name"`
			State         string    `json:"state"`
			Since         time.Time `json:"since"`
			LastLatencyMS int64     `json:"last_latency_ms"`
			SuccessRate   float64   `json:"success_rate"`
		} `json:"targets"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if response.Header.Get("Content-Type") != "application/json" || len(got.Targets) != 2 {
		t.Fatalf("%s %s", response.Header.Get("Content-Type"), body)
	}
	if shop := got.Targets[0]; shop.Name != "shop" || shop.State != "down" || !shop.Since.Equal(now.Add(-90*time.Minute)) || shop.SuccessRate != 0 {
		t.Errorf("shop = %+v", shop)
	}
	if blog := got.Targets[1]; blog.State != "up" || blog.LastLatencyMS != 300 || blog.SuccessRate != 1 {
		t.Errorf("blog = %+v", blog)
	}
}

func TestMetrics(t *testing.T) {
	response, body := get(t, handler(t), "/metrics")

	if got := response.Header.Get("Content-Type"); got != "text/plain; version=0.0.4; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	wantAll(t, body,
		"# TYPE pulse_target_up gauge\n",
		`pulse_target_up{target="shop"} 0`+"\n",
		`pulse_target_up{target="blog"} 1`+"\n",
		"# TYPE pulse_checks_total counter\n",
		`pulse_checks_total{target="shop",result="failed"} 1`+"\n",
		`pulse_checks_total{target="blog",result="ok"} 1`+"\n",
		"# TYPE pulse_check_duration_seconds histogram\n",
		`pulse_check_duration_seconds_bucket{target="blog",le="0.25"} 0`+"\n",
		`pulse_check_duration_seconds_bucket{target="blog",le="0.5"} 1`+"\n",
		`pulse_check_duration_seconds_bucket{target="blog",le="+Inf"} 1`+"\n",
		`pulse_check_duration_seconds_sum{target="blog"} 0.3`+"\n",
		`pulse_check_duration_seconds_count{target="blog"} 1`+"\n",
		"pulse_alerts_pending 3\n",
	)
}

func TestHealth(t *testing.T) {
	if response, body := get(t, handler(t), "/healthz"); response.StatusCode != 200 {
		t.Errorf("%d %s", response.StatusCode, body)
	}

	board := status.NewBoard([]check.Target{{Name: "shop", Interval: time.Minute, Timeout: time.Second}}, now.Add(-time.Hour))
	stuck := web.Handler(web.Options{Board: board, PendingAlerts: func() int { return 0 }, Now: func() time.Time { return now }})
	if response, body := get(t, stuck, "/healthz"); response.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("Pulse has checked nothing for an hour, but says %d %s", response.StatusCode, body)
	}
}

func TestOnlyReading(t *testing.T) {
	recorder := httptest.NewRecorder()
	handler(t).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST / = %d", recorder.Code)
	}
	if response, _ := get(t, handler(t), "/nope"); response.StatusCode != http.StatusNotFound {
		t.Errorf("GET /nope = %d", response.StatusCode)
	}
}
