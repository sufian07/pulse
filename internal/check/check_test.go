package check_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sufian07/pulse/internal/check"
)

func serve(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server.URL
}

func target(url string) check.Target {
	return check.Target{Name: "site", URL: url, Timeout: time.Second, SlowAfter: 500 * time.Millisecond}
}

func TestCheckStatus(t *testing.T) {
	tests := []struct {
		name   string
		status int
		expect int
		wantOK bool
	}{
		{"200 is fine by default", 200, 0, true},
		{"204 is fine by default", 204, 0, true},
		{"404 is a failure by default", 404, 0, false},
		{"503 is a failure by default", 503, 0, false},
		{"an expected 401 is fine", 401, 401, true},
		{"200 fails when 401 is expected", 200, 401, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url := serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tt.status) })
			tgt := target(url)
			tgt.ExpectStatus = tt.expect

			got := check.New().Check(context.Background(), tgt)

			if got.OK != tt.wantOK || got.Status != tt.status {
				t.Errorf("got OK=%v status=%d, want OK=%v status=%d", got.OK, got.Status, tt.wantOK, tt.status)
			}
			if !tt.wantOK && got.Error == "" {
				t.Error("a failure should say what went wrong")
			}
		})
	}
}

func TestCheckTimeout(t *testing.T) {
	release := make(chan struct{})
	url := serve(t, func(_ http.ResponseWriter, _ *http.Request) { <-release })
	defer close(release)
	tgt := target(url)
	tgt.Timeout = 50 * time.Millisecond

	started := time.Now()
	got := check.New().Check(context.Background(), tgt)

	if got.OK || got.Error != "timed out after 50ms" {
		t.Errorf("got OK=%v error=%q", got.OK, got.Error)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Errorf("took %v, the timeout was not applied", elapsed)
	}
}

func TestCheckConnectionRefused(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()

	got := check.New().Check(context.Background(), target(url))

	if got.OK || got.Status != 0 || got.Error == "" {
		t.Errorf("got %+v, want a failure without a status", got)
	}
}

func TestCheckMarksSlowResponses(t *testing.T) {
	url := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(60 * time.Millisecond)
		w.WriteHeader(200)
	})
	tgt := target(url)
	tgt.SlowAfter = 20 * time.Millisecond

	got := check.New().Check(context.Background(), tgt)

	if !got.OK || !got.Slow || got.Latency < 60*time.Millisecond {
		t.Errorf("got OK=%v slow=%v latency=%v", got.OK, got.Slow, got.Latency)
	}
}

func TestCheckStopsReadingHugeBodies(t *testing.T) {
	chunk := []byte(strings.Repeat("x", 32<<10))
	stopped := make(chan int, 1)
	url := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		sent := 0
		for range 10_000 { // about 320 MB, if anyone read it all
			n, err := w.Write(chunk)
			sent += n
			if err != nil {
				break
			}
		}
		stopped <- sent
	})
	tgt := target(url)
	tgt.Timeout = 5 * time.Second

	if got := check.New().Check(context.Background(), tgt); !got.OK {
		t.Fatalf("got %+v", got)
	}
	select {
	case sent := <-stopped:
		if sent > 100<<20 {
			t.Errorf("server managed to send %d MB", sent>>20)
		}
	case <-time.After(5 * time.Second):
		t.Error("the connection was never closed")
	}
}

func TestCheckIdentifiesItself(t *testing.T) {
	agent := make(chan string, 1)
	url := serve(t, func(_ http.ResponseWriter, r *http.Request) { agent <- r.UserAgent() })

	check.New().Check(context.Background(), target(url))

	if got := <-agent; !strings.HasPrefix(got, "pulse/") {
		t.Errorf("User-Agent = %q", got)
	}
}
