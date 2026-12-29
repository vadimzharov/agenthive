// Package telegram implements the Telegram transport for the chat service.
package telegram

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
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
	copyClient := *client
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &API{token: token, base: strings.TrimRight(baseURL, "/"), http: &copyClient}, nil
}

// TokenFingerprint identifies which mounted token this reader has loaded.
// It is an internal comparison value and must not be exposed to users or logs.
func (a *API) TokenFingerprint() string {
	sum := sha256.Sum256([]byte(a.token))
	return hex.EncodeToString(sum[:4])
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
		return a.scrub(unreachable(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return a.scrub(fmt.Errorf("Telegram redirected with HTTP %d", resp.StatusCode))
	}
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

// unreachable drops the request URL, which is noise for the admin who reads it.
func unreachable(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return fmt.Errorf("Telegram can't be reached: %w", err)
}

func (a *API) scrub(err error) error {
	if err == nil {
		return nil
	}
	if apiErr, ok := err.(*APIError); ok {
		copy := *apiErr
		copy.Description = strings.ReplaceAll(copy.Description, a.token, "[redacted]")
		return &copy
	}
	return errors.New(strings.ReplaceAll(err.Error(), a.token, "[redacted]"))
}

// SendDocument posts a UTF-8 text file without logging its contents.
func (a *API) SendDocument(ctx context.Context, chatID, name string, content []byte) error {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("chat_id", chatID)
	part, err := writer.CreateFormFile("document", name)
	if err != nil {
		return err
	}
	if _, err = part.Write(content); err != nil {
		return err
	}
	if err = writer.Close(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+"/bot"+a.token+"/sendDocument", &body)
	if err != nil {
		return a.scrub(err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := a.http.Do(req)
	if err != nil {
		return a.scrub(unreachable(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return a.scrub(fmt.Errorf("Telegram redirected with HTTP %d", resp.StatusCode))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return a.scrub(err)
	}
	var result struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		ErrorCode   int    `json:"error_code"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err = json.Unmarshal(data, &result); err != nil {
		return a.scrub(fmt.Errorf("Telegram returned HTTP %d with invalid JSON", resp.StatusCode))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !result.OK {
		return a.scrub(&APIError{Code: result.ErrorCode, Description: result.Description, RetryAfter: result.Parameters.RetryAfter})
	}
	return nil
}
