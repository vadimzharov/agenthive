package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// apiClient sends authenticated HTTP requests to the AgentHive API.
type apiClient struct {
	base string
	key  string
	http *http.Client
}

func newAPIClient(cfg *config) (*apiClient, error) {
	hc, err := newHTTPClient(cfg.ca)
	if err != nil {
		return nil, err
	}
	return &apiClient{
		base: cfg.url,
		key:  cfg.key,
		http: hc,
	}, nil
}

// do sends an HTTP request with Bearer auth and returns the body and status code.
// Uses a 60s timeout for regular requests, 330s for long-poll (?wait=) requests.
func (c *apiClient) do(method, path string, body []byte) ([]byte, int, error) {
	timeout := 60 * time.Second
	if strings.Contains(path, "wait=") {
		timeout = 330 * time.Second
	}
	return c.doWithTimeout(method, path, body, timeout)
}

func (c *apiClient) doWithTimeout(method, path string, body []byte, timeout time.Duration) ([]byte, int, error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	r, err := http.NewRequest(method, c.base+path, bodyReader)
	if err != nil {
		return nil, 0, err
	}
	if c.key != "" {
		r.Header.Set("Authorization", "Bearer "+c.key)
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	r = r.WithContext(ctx)
	resp, err := c.http.Do(r)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return b, resp.StatusCode, nil
}

// serverMessage extracts a human-readable message from an error response body.
func serverMessage(b []byte) string {
	var m map[string]any
	if json.Unmarshal(b, &m) == nil {
		if s, ok := m["error"].(string); ok {
			return s
		}
		if s, ok := m["message"].(string); ok {
			return s
		}
	}
	return strings.TrimSpace(string(b))
}

// fail prints an error to stderr and returns the exit code.
func fail(e error, code int) int {
	fmt.Fprintln(os.Stderr, "error:", e)
	return code
}
