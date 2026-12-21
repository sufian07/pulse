package alert

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Long enough for a sleeping free-plan service to wake up.
const sendTimeout = 90 * time.Second

// ErrRefused means that sending the same alert again cannot help.
var ErrRefused = errors.New("alert refused")

// Hookline sends events to a Hookline source.
type Hookline struct {
	url    string
	secret []byte
	client *http.Client
}

// NewHookline takes a source's ingest URL, which contains its token, and its signing secret.
func NewHookline(ingestURL, secret string) *Hookline {
	return &Hookline{
		url:    ingestURL,
		secret: []byte(secret),
		client: &http.Client{
			Timeout:       sendTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (h *Hookline) Send(ctx context.Context, event Event) error {
	body, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url, bytes.NewReader(body))
	if err != nil {
		return withoutURL(err)
	}
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Hookline-Timestamp", timestamp)
	request.Header.Set("X-Hookline-Signature", h.sign(timestamp, body))
	request.Header.Set("X-Hookline-Event", event.Type())
	request.Header.Set("X-Hookline-Idempotency-Key", event.ID)

	response, err := h.client.Do(request)
	if err != nil {
		return withoutURL(err)
	}
	defer response.Body.Close()

	switch status := response.StatusCode; {
	case status >= 200 && status < 300:
		return nil
	case status == 400, status == 409, status == 413, status == 422:
		return fmt.Errorf("%w: hookline answered %d", ErrRefused, status)
	default:
		return fmt.Errorf("hookline answered %d", status)
	}
}

func (h *Hookline) sign(timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, h.secret)
	mac.Write([]byte(timestamp + "."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// withoutURL drops the address from an error, because it contains the source's token
// and errors end up in logs.
func withoutURL(err error) error {
	var urlError *url.Error
	if errors.As(err, &urlError) {
		return fmt.Errorf("sending to hookline: %w", urlError.Err)
	}
	return errors.New("sending to hookline failed")
}
