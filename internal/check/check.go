// Package check makes one HTTP request to a target and says how it went.
package check

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	userAgent = "pulse/1.0 (+https://github.com/sufian07/pulse)"
	// Enough to let small responses finish, so their connection can be reused.
	maxBodyBytes = 64 << 10
)

// Target is something to watch.
type Target struct {
	Name         string
	URL          string
	Interval     time.Duration
	Timeout      time.Duration
	SlowAfter    time.Duration // zero: never slow
	ExpectStatus int           // zero: any 2xx
}

// Result is the outcome of one check.
type Result struct {
	At      time.Time
	Latency time.Duration
	Status  int // zero when there was no response
	OK      bool
	Slow    bool   // responded correctly, but slower than SlowAfter
	Error   string // why it failed; empty when OK
}

// Checker makes checks. It is safe for concurrent use.
type Checker struct {
	client *http.Client
}

func New() *Checker {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 2
	return &Checker{client: &http.Client{Transport: transport}}
}

// Check never returns an error: a target that cannot be reached is a result too.
func (c *Checker) Check(ctx context.Context, target Target) Result {
	started := time.Now()
	status, err := c.get(ctx, target)
	result := Result{At: started, Latency: time.Since(started), Status: status}

	switch {
	case err != nil:
		result.Error = describe(err, target.Timeout)
	case !expected(status, target.ExpectStatus):
		result.Error = fmt.Sprintf("got status %d", status)
	default:
		result.OK = true
		result.Slow = target.SlowAfter > 0 && result.Latency > target.SlowAfter
	}
	return result
}

func (c *Checker) get(ctx context.Context, target Target) (int, error) {
	if target.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, target.Timeout)
		defer cancel()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.URL, nil)
	if err != nil {
		return 0, err
	}
	request.Header.Set("User-Agent", userAgent)

	response, err := c.client.Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	// The status is already known, so a body that fails to arrive does not change it.
	_, _ = io.CopyN(io.Discard, response.Body, maxBodyBytes)
	return response.StatusCode, nil
}

func expected(status, want int) bool {
	if want != 0 {
		return status == want
	}
	return status >= 200 && status < 300
}

func describe(err error, timeout time.Duration) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("timed out after %v", timeout)
	}
	// Drop the "Get https://...:" prefix: the target is known from context.
	var urlError *url.Error
	if errors.As(err, &urlError) {
		return urlError.Err.Error()
	}
	return err.Error()
}
