// Package telegram implements the Telegram transport for the chat service.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// APIError describes a rejected Telegram request without exposing the token.
type APIError struct {
	Code        int
	Description string
	RetryAfter  int
}

func (e *APIError) Error() string { return fmt.Sprintf("Telegram API: %s", e.Description) }

type API struct {
	token string
	base  string
	http  *http.Client
}

// NewAPI creates a client. baseURL can point at a fake Telegram server in tests.
func NewAPI(token, baseURL string, client *http.Client) (*API, error) {
	if token == "" {
		return nil, errors.New("Telegram token is empty")
	}
	if baseURL == "" {
		baseURL = "https://api.telegram.org"
	}
	if client == nil {
		client = &http.Client{Timeout: 70 * time.Second}
	}
	return &API{token: token, base: strings.TrimRight(baseURL, "/"), http: client}, nil
}

// Call invokes one Bot API method and scrubs errors because Telegram includes
// the request URL, which contains the token, in network errors.
func (a *API) Call(ctx context.Context, method string, input, output any) error {
	body, err := json.Marshal(input)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+"/bot"+a.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return a.scrub(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.http.Do(req)
	if err != nil {
		return a.scrub(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return a.scrub(err)
	}
	var envelope struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		ErrorCode   int    `json:"error_code"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return a.scrub(fmt.Errorf("Telegram returned HTTP %d with invalid JSON", resp.StatusCode))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !envelope.OK {
		if envelope.Description == "" {
			envelope.Description = http.StatusText(resp.StatusCode)
		}
		return a.scrub(&APIError{Code: envelope.ErrorCode, Description: envelope.Description, RetryAfter: envelope.Parameters.RetryAfter})
	}
	if output != nil {
		if err = json.Unmarshal(envelope.Result, output); err != nil {
			return a.scrub(fmt.Errorf("decode Telegram %s response: %w", method, err))
		}
	}
	return nil
}

func (a *API) scrub(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(strings.ReplaceAll(err.Error(), a.token, "[redacted]"))
}
