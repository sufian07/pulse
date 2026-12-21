package alert_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sufian07/pulse/internal/alert"
	"github.com/sufian07/pulse/internal/check"
	"github.com/sufian07/pulse/internal/monitor"
)

var (
	at     = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	target = check.Target{Name: "shop", URL: "https://shop.test/health"}
)

func TestNewEvent(t *testing.T) {
	event, worth := alert.NewEvent(target, monitor.Transition{
		From: monitor.Down, To: monitor.Up, At: at, Reason: "responding again", Lasted: 90 * time.Second,
	})

	if !worth || event.Type() != "target.up" || event.Target != "shop" || event.From != "down" || event.LastedSeconds != 90 {
		t.Errorf("event = %+v, worth sending = %v", event, worth)
	}
	other, _ := alert.NewEvent(target, monitor.Transition{From: monitor.Up, To: monitor.Down, At: at})
	if event.ID == "" || event.ID == other.ID {
		t.Errorf("IDs must be unique: %q and %q", event.ID, other.ID)
	}
}

func TestOnlyBadFirstImpressionsAreWorthAnAlert(t *testing.T) {
	if _, worth := alert.NewEvent(target, monitor.Transition{From: monitor.Unknown, To: monitor.Up}); worth {
		t.Error("a target that is fine at startup raised an alert")
	}
	if _, worth := alert.NewEvent(target, monitor.Transition{From: monitor.Unknown, To: monitor.Down}); !worth {
		t.Error("a target that is down at startup raised no alert")
	}
}

func TestHooklineRequest(t *testing.T) {
	var got *http.Request
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	event := alert.Event{ID: "evt-1", Target: "shop", URL: target.URL, From: "up", To: "down", Reason: "got status 503", At: at}

	if err := alert.NewHookline(server.URL+"/in/token", "s3cret").Send(context.Background(), event); err != nil {
		t.Fatal(err)
	}

	// Computed here from Hookline's documentation, not with Pulse's own code.
	timestamp := got.Header.Get("X-Hookline-Timestamp")
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write([]byte(timestamp + "." + string(body)))
	want := map[string]string{
		"X-Hookline-Signature":       "sha256=" + hex.EncodeToString(mac.Sum(nil)),
		"X-Hookline-Event":           "target.down",
		"X-Hookline-Idempotency-Key": "evt-1",
		"Content-Type":               "application/json",
	}
	for header, value := range want {
		if got.Header.Get(header) != value {
			t.Errorf("%s = %q, want %q", header, got.Header.Get(header), value)
		}
	}
	var sent alert.Event
	if err := json.Unmarshal(body, &sent); err != nil || sent != event {
		t.Errorf("body = %s (%v)", body, err)
	}
}

func TestHooklineErrors(t *testing.T) {
	tests := []struct {
		status    int
		wantErr   bool
		permanent bool
	}{
		{202, false, false},
		{401, true, false}, // may be fixed in Hookline without restarting Pulse
		{409, true, true},
		{422, true, true},
		{429, true, false},
		{503, true, false},
	}
	for _, tt := range tests {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tt.status) }))
		err := alert.NewHookline(server.URL, "s").Send(context.Background(), alert.Event{ID: "x"})
		server.Close()

		if (err != nil) != tt.wantErr || errors.Is(err, alert.ErrRefused) != tt.permanent {
			t.Errorf("%d: err = %v", tt.status, err)
		}
	}
}

func TestErrorsDoNotLeakTheIngestToken(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL + "/in/secret-token"
	server.Close()

	err := alert.NewHookline(url, "s").Send(context.Background(), alert.Event{ID: "x"})

	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Errorf("error = %v", err)
	}
}

// queue is a minimal in-memory alert.Queue.
type queue struct {
	events  []alert.Event
	changed chan struct{}
}

func (q *queue) Next() (alert.Event, bool) {
	if len(q.events) == 0 {
		return alert.Event{}, false
	}
	return q.events[0], true
}
func (q *queue) Done(string) error        { q.events = q.events[1:]; return nil }
func (q *queue) Changed() <-chan struct{} { return q.changed }

type senderFunc func(context.Context, alert.Event) error

func (f senderFunc) Send(ctx context.Context, event alert.Event) error { return f(ctx, event) }

func dispatchFor(d time.Duration, q *queue, send senderFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	alert.Dispatcher{Queue: q, Sender: send}.Run(ctx)
}

func TestDispatcherRetriesInOrderWithGrowingWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		var tries []string
		var times []time.Duration
		q := &queue{events: []alert.Event{{ID: "down"}, {ID: "up"}}, changed: make(chan struct{})}

		dispatchFor(time.Hour, q, func(_ context.Context, event alert.Event) error {
			tries = append(tries, event.ID)
			times = append(times, time.Since(started))
			if len(tries) <= 4 {
				return errors.New("unavailable")
			}
			return nil
		})

		// "up" must wait for "down", or the receiver would see them the wrong way round.
		if strings.Join(tries, " ") != "down down down down down up" {
			t.Errorf("tries = %v", tries)
		}
		want := []time.Duration{0, 1 * time.Second, 3 * time.Second, 7 * time.Second, 15 * time.Second, 15 * time.Second}
		for i := range want {
			if times[i] != want[i] {
				t.Errorf("times = %v, want %v", times, want)
				break
			}
		}
	})
}

func TestDispatcherNeverWaitsLongerThanFiveMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tries := 0
		q := &queue{events: []alert.Event{{ID: "a"}}, changed: make(chan struct{})}

		dispatchFor(24*time.Hour, q, func(context.Context, alert.Event) error { tries++; return errors.New("down") })

		// 24 hours at one try every 5 minutes is 288, plus the quick early ones.
		if tries < 288 || tries > 300 {
			t.Errorf("tried %d times in a day", tries)
		}
	})
}

func TestDispatcherSkipsAnAlertThatWillNeverBeAccepted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent []string
		q := &queue{events: []alert.Event{{ID: "bad"}, {ID: "good"}}, changed: make(chan struct{})}

		dispatchFor(time.Minute, q, func(_ context.Context, event alert.Event) error {
			sent = append(sent, event.ID)
			if event.ID == "bad" {
				return alert.ErrRefused
			}
			return nil
		})

		if strings.Join(sent, " ") != "bad good" {
			t.Errorf("sent = %v", sent)
		}
	})
}
